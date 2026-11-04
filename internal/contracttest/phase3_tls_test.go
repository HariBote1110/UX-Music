package contracttest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/pairingservice"
	"ux-music-sidecar/internal/phase3adapters"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/server"
)

func TestPhase3SyncPinnedTLS(t *testing.T) {
	for _, tr := range transports {
		if !allows(t, tr, "runSync") {
			continue
		}
		t.Run(string(tr), func(t *testing.T) {
			verifier := &phase3CredentialVerifier{}
			bDir := t.TempDir()
			b, be, source := scannedLibraryWithOptions(t, ipc, server.APIRuntimeOptions{DataDir: bDir, Verifier: verifier})
			verifier.delegate = b.runtime.CredentialVerifier()
			bid := invoke[api.Identity](t, be, "getIdentity", map[string]any{}).DeviceId
			aDir := t.TempDir()
			repo, err := repository.Open(aDir, repository.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { repo.Close() })
			a := newFixture(t, server.APIRuntimeOptions{DataDir: aDir, Phase3: phase3adapters.Options{Repository: repo}})
			ae := newEndpoint(t, a, tr)
			aid := invoke[api.Identity](t, ae, "getIdentity", map[string]any{}).DeviceId
			syncPeerSeed(t, a, bid)
			syncPeerSeed(t, b, aid)
			for _, peer := range []struct {
				e  *endpoint
				id string
			}{{ae, bid}, {be, aid}} {
				invoke[api.PeerAuthorisation](t, peer.e, "setSyncPeerAuthorisation", pathInput(peer.id, api.PeerAuthorisationSet{ExpectedRevision: "0", AllowedOwnerIds: []string{aid, bid}, AllowedOriginIds: []string{aid, bid}, MayRelay: true}))
			}
			// Only the external credentials are seeded. Both peer clients and the verifier are production implementations.
			token := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
			hash := sha256.Sum256([]byte(token))
			for _, peer := range []struct {
				f   *fixture
				dir string
				id  string
			}{{a, aDir, bid}, {b, bDir, aid}} {
				secrets, err := pairingservice.NewFileSecretStore(filepath.Join(peer.dir, "secrets"))
				if err != nil {
					t.Fatal("secret store creation failed")
				}
				if err := secrets.Put("peer", []byte(token)); err != nil {
					t.Fatal("secret storage failed")
				}
				credential := stored[api.CredentialRecord](t, peer.f, storage.Credentials, peer.id)
				credential.CreatedAt, credential.ExpiresAt = fixedTime, fixedTime.Add(24*time.Hour)
				credential.TokenHash, credential.SecretRef = hex.EncodeToString(hash[:]), "peer"
				put(t, peer.f, entity(t, storage.Credentials, peer.id, credential))
			}
			var mediaReads atomic.Int64
			handler := b.runtime.LANHandler()
			tlsServer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				recorded := httptest.NewRecorder()
				handler.ServeHTTP(recorded, r)
				operation := ""
				switch {
				case r.URL.Path == "/v1/sync/snapshots":
					operation = "createSyncSnapshot"
				case strings.HasPrefix(r.URL.Path, "/v1/sync/snapshots/"):
					operation = "readSyncSnapshot"
				case r.URL.Path == "/v1/sync/changes":
					operation = "listSyncChanges"
				case r.URL.Path == "/v1/sync/acks":
					operation = "ackSyncChanges"
				case r.URL.Path == "/v1/media-resolutions":
					operation = "resolveMedia"
				case strings.HasPrefix(r.URL.Path, "/v1/assets/"):
					mediaReads.Add(1)
					operation = "readMedia"
				}
				if operation == "" {
					t.Error("unexpected peer operation")
				} else {
					recordInvocation(operation, lan)
					if operation == "readMedia" {
						httpResponseSchema(t, operation, recorded.Code, "application/octet-stream")
					} else {
						validateHTTPResponse(t, operation, recorded.Code, recorded.Body.Bytes())
					}
				}
				for key, values := range recorded.Header() {
					w.Header()[key] = values
				}
				w.WriteHeader(recorded.Code)
				_, _ = w.Write(recorded.Body.Bytes())
			}))
			// Handshake failures must never log a filesystem path or peer credentials.
			tlsServer.Config.ErrorLog = log.New(io.Discard, "", 0)
			tlsServer.TLS, err = b.runtime.TLSConfig(context.Background())
			if err != nil {
				t.Fatal("TLS identity failed")
			}
			tlsServer.StartTLS()
			t.Cleanup(tlsServer.Close)
			pinHash := sha256.Sum256(tlsServer.Certificate().RawSubjectPublicKeyInfo)
			pin := base64.RawURLEncoding.EncodeToString(pinHash[:])
			peer := stored[api.PeerAuthorisationRecord](t, a, storage.PeerAuthorisations, bid)
			peer.Reachability.Addresses = []string{strings.TrimPrefix(tlsServer.URL, "https://")}
			peer.Reachability.SpkiFingerprint = &pin
			put(t, a, entity(t, storage.PeerAuthorisations, bid, peer))
			policy := invoke[api.SyncPolicy](t, ae, "getSyncPolicy", map[string]any{})
			invoke[api.SyncPolicy](t, ae, "setSyncPolicy", map[string]any{"body": api.SyncPolicySet{ExpectedRevision: policy.Revision, Enabled: true, PeerIds: []string{bid}, Direction: "pull", CatalogueOnly: true, Encoding: api.DiscEncoding{Format: "flac"}}})
			j := invoke[api.Job](t, ae, "runSync", map[string]any{"body": api.SyncRunCreate{PeerIds: []string{bid}, Direction: "pull", CatalogueOnly: true, Encoding: api.DiscEncoding{Format: "flac"}}})
			awaitJob(t, ae, j)
			track := invoke[api.Track](t, ae, "getTrack", pathInput(source.Id, nil))
			if track.Availability.LocalAudio || mediaReads.Load() != 0 {
				t.Fatal("catalogue-first sync fetched audio")
			}
			j = invoke[api.Job](t, ae, "downloadTracks", map[string]any{"body": api.DownloadCreate{TargetDeviceId: aid, TrackIds: []string{track.Id}}})
			awaitJob(t, ae, j)
			track = invoke[api.Track](t, ae, "getTrack", pathInput(track.Id, nil))
			if !track.Availability.LocalAudio || mediaReads.Load() == 0 {
				t.Fatal("pinned TLS media download missing")
			}
		})
	}
}

package mediadownloads

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/deviceservice"
	"ux-music-sidecar/internal/storage"
)

type testSecrets struct{}

func (testSecrets) Get(string) ([]byte, error) { return []byte("test-token"), nil }
func TestPeerMediaPinning(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprint(shared), func(t *testing.T) { testPeerMediaPinning(t, shared) })
	}
}
func testPeerMediaPinning(t *testing.T, shared bool) {
	f := setup(t)
	var reads atomic.Int32
	data := f.peer.data
	hash := f.peer.hash
	var ready api.MediaReady
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing authorisation")
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/v1/media-resolutions" {
			json.NewEncoder(w).Encode(map[string]any{"result": ready})
			return
		}
		if r.URL.Path != "/v1/media/test" {
			w.WriteHeader(404)
			return
		}
		off := 0
		if s := r.Header.Get("Range"); s != "" {
			if s != "bytes="+strconv.Itoa(len(data)/2)+"-" {
				t.Error(s)
			}
			off = len(data) / 2
			w.Header().Set("Content-Range", "bytes "+strconv.Itoa(off)+"-"+strconv.Itoa(len(data)-1)+"/"+strconv.Itoa(len(data)))
		}
		w.Header().Set("ETag", `"`+hash+`"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)-off))
		if off > 0 {
			w.WriteHeader(206)
		}
		if reads.Add(1) == 1 {
			w.Write(data[:len(data)/2])
			return
		}
		w.Write(data[off:])
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	server.StartTLS()
	defer server.Close()
	cert := server.Certificate()
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	pin := base64.RawURLEncoding.EncodeToString(sum[:])
	ready = api.MediaReady{Kind: "ready", AssetId: assetID(hash), Sha256: hash, Etag: `"` + hash + `"`, ByteSize: strconv.Itoa(len(data)), ContentType: "audio/mpeg", Profile: "original", RenditionId: "original", Seekable: true, Lease: api.MediaLease{AssetId: assetID(hash), CredentialGeneration: "1", Etag: `"` + hash + `"`, ExpiresAt: time.Now().Add(5 * time.Minute), LeaseId: "lse_test", RenditionId: "original", Renewable: true, SubjectDeviceId: "dev_host", TtlSeconds: 300, Url: "/v1/media/test"}}
	record := api.PeerAuthorisationRecord{DeviceId: "dev_peer", Roles: []string{}, UpdatedAt: time.Now()}
	record.Reachability.Addresses = []string{strings.TrimPrefix(server.URL, "https://")}
	record.Reachability.SpkiFingerprint = &pin
	f.put(storage.PeerAuthorisations, "dev_peer", record)
	f.put(storage.Credentials, "dev_peer", api.CredentialRecord{SecretRef: "secret"})
	opts := PeerOptions{Repository: f.repo, Secrets: testSecrets{}}
	if shared {
		opts.Client = deviceservice.NewPinningClient()
	}
	peer := NewHTTPSPeerMedia(opts)
	media, e := peer.Resolve(context.Background(), "dev_peer", "trk_remote")
	f.check(e)
	f.validate("MediaReady", media)
	r, e := peer.Read(f.ctx, "dev_peer", media, 0)
	f.check(e)
	first, e := io.ReadAll(r)
	r.Close()
	if e == nil {
		t.Fatal("expected interrupted body")
	}
	r, e = peer.Read(f.ctx, "dev_peer", media, int64(len(first)))
	f.check(e)
	rest, e := io.ReadAll(r)
	r.Close()
	f.check(e)
	actual := sha256.Sum256(append(first, rest...))
	if hex.EncodeToString(actual[:]) != hash {
		t.Fatal("hash")
	}
	wrong := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	record.Reachability.SpkiFingerprint = &wrong
	f.put(storage.PeerAuthorisations, "dev_peer", record)
	if _, e = peer.Resolve(f.ctx, "dev_peer", "trk_remote"); e == nil {
		t.Fatal("wrong pin accepted")
	}
}

package contracttest

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/phase3adapters"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/server"
)

func TestP4K2ReadModel(t *testing.T) {
	eachPhase2Transport(t, func(t *testing.T, tr transport) {
		f := phase2Fixture(t, server.APIRuntimeOptions{})
		e := newEndpoint(t, f, tr)
		identity := invoke[api.Identity](t, e, "getIdentity", map[string]any{})
		id := newSession(t, e, identity.DeviceId, []string{"track_a"})
		s := invoke[map[string]any](t, e, "getPlaybackSession", pathInput(id, nil))
		if _, ok := s["outputId"]; !ok {
			t.Error("missing outputId")
		}
		anchor := s["positionAnchor"].(map[string]any)
		track := stored[api.Track](t, f, storage.Tracks, "track_a")
		if _, ok := anchor["durationMs"]; !ok {
			t.Fatal("missing durationMs")
		}
		if track.DurationSeconds != nil && anchor["durationMs"] != *track.DurationSeconds*1000 {
			t.Fatalf("duration=%v track=%+v", anchor, track)
		}
	})
}
func TestP4K2EmbedDocument(t *testing.T) {
	for _, tr := range []transport{ipc, bridge, wails} {
		t.Run(string(tr), func(t *testing.T) {
			f := newFixture(t, server.APIRuntimeOptions{})
			e := newEndpoint(t, f, tr)
			track := invoke[api.Track](t, e, "registerYouTube", map[string]any{"body": map[string]any{"videoId": "dQw4w9WgXcQ"}})
			identity := invoke[api.Identity](t, e, "getIdentity", map[string]any{})
			id := newSession(t, e, identity.DeviceId, []string{track.Id})
			d := invoke[map[string]any](t, e, "beginEmbedSession", map[string]any{"body": api.EmbedSessionCreate{PlaybackSessionId: id, VideoId: "dQw4w9WgXcQ"}})
			u, _ := d["documentUrl"].(string)
			parsed, err := url.Parse(u)
			if err != nil || parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" || len(parsed.Path) < 40 {
				t.Fatalf("documentUrl=%q", u)
			}
			response, err := http.Get(u)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(response.Body)
			response.Body.Close()
			if response.StatusCode != http.StatusOK || !strings.Contains(string(body), track.Id[len("yt_"):]) || response.Header.Get("Cache-Control") != "no-store" {
				t.Fatalf("document status=%d", response.StatusCode)
			}
			report := map[string]any{"kind": "position", "engineInstanceId": d["engineInstanceId"], "authorityEpoch": d["authorityEpoch"], "deviceSequence": d["deviceSequence"], "positionSeconds": 1}
			ack := invoke[api.ReportAck](t, e, "reportEmbedEngine", pathInput(d["sessionId"].(string), map[string]any{"sessionId": d["sessionId"], "state": "active", "report": report}))
			if ack.AcceptedThrough != d["deviceSequence"] {
				t.Fatalf("report not applied: %+v", ack)
			}
			invoke[api.MutationReceipt](t, e, "endEmbedSession", pathInput(d["sessionId"].(string), map[string]any{"id": d["sessionId"]}))
			response, err = http.Get(u)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != http.StatusNotFound {
				t.Fatalf("ended document status=%d", response.StatusCode)
			}
		})
	}
}
func TestP4K2CodePairPeerAfterHostApproval(t *testing.T) {
	b := newFixture(t, server.APIRuntimeOptions{Clock: time.Now})
	be := newEndpoint(t, b, ipc)
	inv := invoke[api.PairingInvitation](t, be, "createPairingInvitation", map[string]any{"body": api.PairingInvitationCreate{Mode: "code"}})
	tlsServer := httptest.NewUnstartedServer(b.runtime.LANHandler())
	var err error
	tlsServer.TLS, err = b.runtime.TLSConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	tlsServer.StartTLS()
	defer tlsServer.Close()
	pinHash := sha256.Sum256(tlsServer.Certificate().RawSubjectPublicKeyInfo)
	aDir := t.TempDir()
	repo, err := repository.Open(aDir, repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	a := newFixture(t, server.APIRuntimeOptions{DataDir: aDir, Clock: time.Now, Phase3: phase3adapters.Options{Repository: repo}})
	ae := newEndpoint(t, a, bridge)
	job := invoke[api.Job](t, ae, "pairPeer", map[string]any{"body": api.PeerPairingRequest{Address: strings.TrimPrefix(tlsServer.URL, "https://"), SpkiFingerprint: base64.RawURLEncoding.EncodeToString(pinHash[:]), InvitationId: inv.InvitationId, Secret: *inv.Code}})
	deadline := time.Now().Add(waitLimit)
	var pending api.PairingSessionPage
	for time.Now().Before(deadline) {
		pending = invoke[api.PairingSessionPage](t, be, "listPairingSessions", map[string]any{})
		if len(pending.Items) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(pending.Items) != 1 {
		t.Fatal("pending pairing missing")
	}
	// Let the initial confirmation reach the host before local approval.
	time.Sleep(150 * time.Millisecond)
	current := invoke[api.Job](t, ae, "getJob", pathInput(job.JobId, nil))
	if current.Status == "failed" {
		t.Fatalf("pairPeer failed before host approval: %+v", current.Error)
	}
	invoke[api.PairingSession](t, be, "approvePairingSession", pathInput(pending.Items[0].SessionId, nil))
	awaitJob(t, ae, job)
	devices := invoke[api.DevicePage](t, be, "listDevices", map[string]any{})
	aid := invoke[api.Identity](t, ae, "getIdentity", map[string]any{}).DeviceId
	found := false
	for _, device := range devices.Items {
		found = found || device.DeviceId == aid
	}
	if !found {
		t.Fatal("host did not register approved peer")
	}
}

func TestP4K2ControllerInvalidations(t *testing.T) {
	eachPhase2Transport(t, func(t *testing.T, tr transport) {
		f := phase2Fixture(t, server.APIRuntimeOptions{})
		writer := newEndpoint(t, f, tr)
		identity := invoke[api.Identity](t, writer, "getIdentity", map[string]any{})
		id := newSession(t, writer, identity.DeviceId, []string{"track_a"})
		local := writer
		if tr != bridge {
			local = newEndpoint(t, f, bridge)
		}
		actions := []string{"prepare", "play", "pause", "stop", "seek", "setProcessing", "setVolume"}
		invoke[api.EngineAttachment](t, local, "attachPlaybackEngine", map[string]any{"body": api.EngineAttach{TargetDeviceId: identity.DeviceId, EngineInstanceId: "controller-event-engine", BootEpoch: "controller-event-boot", Profile: api.EngineProfile{Kind: "host", AcceptedProfiles: []string{"original"}, SupportedActions: actions}, SupportedActions: actions}})
		observer := newEndpoint(t, f, ipc)
		observer.subscribe(t, []string{"playback"})
		for _, kind := range []string{"pause", "play", "seek"} {
			invoke[api.CommandReceipt](t, writer, "commandPlayback", commandInput(t, writer, id, kind, "event-"+kind, map[string]any{"positionSeconds": 1}))
			var event api.EventEnvelope
			select {
			case raw := <-observer.frames:
				validateHTTPResponse(t, "subscribeEvents", 200, raw)
				if err := json.Unmarshal(raw, &event); err != nil {
					t.Fatal(err)
				}
			case <-time.After(waitLimit):
				t.Fatal("playback invalidation missing")
			}
			current := session(t, observer, id)
			if event.Kind != "playback.transitioned" || event.Revision == nil || *event.Revision != current.Revision {
				t.Fatalf("%s event=%+v session=%+v", kind, event, current)
			}
		}
	})
}

func TestP4K2PreampContract(t *testing.T) {
	eachPhase2Transport(t, func(t *testing.T, tr transport) {
		f := phase2Fixture(t, server.APIRuntimeOptions{})
		e := newEndpoint(t, f, tr)
		id := newSession(t, e, invoke[api.Identity](t, e, "getIdentity", map[string]any{}).DeviceId, []string{"track_a"})
		processing := map[string]any{"equaliser": map[string]any{"enabled": true, "preampDb": -6, "bands": []any{}}, "normalisation": false, "liveCorrection": false, "targetLufs": -18}
		got := invoke[api.PlaybackProcessing](t, e, "setPlaybackProcessing", pathInput(id, map[string]any{"expectedRevision": session(t, e, id).Revision, "processing": processing}))
		persisted := stored[api.PlaybackRuntimeRecord](t, f, storage.PlaybackRuntime, id)
		if persisted.Processing == nil || !reflect.DeepEqual(*persisted.Processing, got) {
			t.Fatal("processing not persisted")
		}
		eq := processing["equaliser"].(map[string]any)
		for _, bad := range []any{nil, -25, 25} {
			if bad == nil {
				delete(eq, "preampDb")
			} else {
				eq["preampDb"] = bad
			}
			requireCode(t, e.call(t, "setPlaybackProcessing", fmt.Sprint("invalid-preamp-", bad), jsonBytes(t, pathInput(id, map[string]any{"expectedRevision": session(t, e, id).Revision, "processing": processing}))), "invalid_request")
		}
	})
}

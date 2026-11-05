package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/playback"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/events"
)

var runtimePlaybackOperations = []string{"createPlaybackSession", "listPlaybackSessions", "getPlaybackSession", "closePlaybackSession", "commandPlayback", "replaceQueue", "editQueue", "getQueue", "setQueuePolicy", "setPlaybackProcessing", "setPlaybackOutput", "claimPlaybackTarget", "attachPlaybackEngine", "detachPlaybackEngine", "reportPlaybackEngine", "listPlaybackDirectives", "appendPlayObservations", "listPlayHistory", "listOutputs", "resolveMedia", "inspectMedia", "readMedia", "createOfflinePlaybackPlan", "reviseOfflinePlaybackPlan", "getOfflinePlaybackPlan", "listOfflinePlanEntries", "listOfflinePlanTransitions", "ackOfflinePlaybackPlan", "activateOfflinePlaybackPlan", "retireOfflinePlaybackPlan"}

func lanPlaybackCall(t *testing.T, r *APIRuntime, op string, body any, id string) json.RawMessage {
	t.Helper()
	var operation registry.Operation
	for _, o := range registry.Operations {
		if o.ID == op {
			operation = o
			break
		}
	}
	raw, _ := json.Marshal(body)
	path := strings.ReplaceAll(operation.Path, "{id}", id)
	request := httptest.NewRequest(operation.Method, path, bytes.NewReader(raw))
	request.Header.Set("Authorization", "Bearer test")
	request.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.LANHandler().ServeHTTP(w, request)
	if w.Code < 200 || w.Code >= 300 {
		t.Fatalf("%s: %d %s", op, w.Code, w.Body.String())
	}
	var envelope struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	return envelope.Result
}
func TestRuntimePlaybackWiring(t *testing.T) {
	principal := apicore.DevicePrincipal("dev_remote", apicore.DefaultDeviceGrant())
	principal.CredentialGeneration = "1"
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), Verifier: runtimeVerifier{principal}})
	paths := seedHostTracks(t, r)
	caps := playbackCall(t, r, "getCapabilities", struct{}{}).(api.Capabilities)
	available := map[string]bool{}
	for _, o := range caps.Operations {
		available[string(o.OperationId)] = o.Available
	}
	for _, op := range runtimePlaybackOperations {
		if !available[op] {
			t.Errorf("%s unavailable", op)
		}
	}
	for _, op := range []string{"downloadTracks", "evictCache"} {
		if !available[op] {
			t.Errorf("%s unavailable", op)
		}
	}
	var session api.PlaybackSession
	_ = json.Unmarshal(lanPlaybackCall(t, r, "createPlaybackSession", map[string]any{"targetDeviceId": principal.DeviceID}, ""), &session)
	lanPlaybackCall(t, r, "replaceQueue", map[string]any{"expectedRevision": session.Revision, "source": map[string]any{"kind": "inlineTrackIds", "trackIds": []string{"a"}}}, session.SessionId)
	var resolution api.MediaResolution
	_ = json.Unmarshal(lanPlaybackCall(t, r, "resolveMedia", map[string]any{"resource": map[string]any{"kind": "track", "trackId": "a"}, "acceptedProfiles": []string{"original"}, "purpose": "download"}, ""), &resolution)
	ready, err := resolution.AsMediaReady()
	if err != nil || ready.Kind != "ready" {
		t.Fatalf("media %+v %v", ready, err)
	}
	data, _ := os.ReadFile(paths[0])
	var combined []byte
	for _, span := range []string{"bytes=0-3", "bytes=4-"} {
		q := httptest.NewRequest("GET", ready.Lease.Url, nil)
		q.Header.Set("Range", span)
		w := httptest.NewRecorder()
		r.LANHandler().ServeHTTP(w, q)
		if w.Code != 206 {
			t.Fatalf("range %d %s", w.Code, w.Body.String())
		}
		combined = append(combined, w.Body.Bytes()...)
	}
	if sha256.Sum256(combined) != sha256.Sum256(data) {
		t.Fatal("range digest mismatch")
	}
	for _, o := range registry.Operations {
		if containsTransport(o.Transports, registry.LAN) {
			continue
		}
		q := httptest.NewRequest(o.Method, strings.ReplaceAll(o.Path, "{id}", "probe"), nil)
		w := httptest.NewRecorder()
		r.LANHandler().ServeHTTP(w, q)
		if w.Code != 404 {
			t.Errorf("local %s exposed", o.ID)
		}
	}
}
func containsTransport(v []registry.Transport, w registry.Transport) bool {
	for _, x := range v {
		if x == w {
			return true
		}
	}
	return false
}
func TestDeviceRevocation(t *testing.T) {
	p := apicore.DevicePrincipal("dev_download", apicore.DefaultDeviceGrant())
	p.CredentialGeneration = "1"
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), Verifier: runtimeVerifier{p}})
	paths := seedHostTracks(t, r)
	data := bytes.Repeat([]byte("0123456789abcdef"), 4*1024*1024)
	if err := os.WriteFile(paths[0], data, 0600); err != nil {
		t.Fatal(err)
	}
	sub, err := r.Broker.Subscribe(context.Background(), events.SubscribeRequest{Principal: p, Topics: []string{"playback"}})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	var resolution api.MediaResolution
	_ = json.Unmarshal(lanPlaybackCall(t, r, "resolveMedia", map[string]any{"resource": map[string]any{"kind": "track", "trackId": "a"}, "acceptedProfiles": []string{"original"}, "purpose": "download"}, ""), &resolution)
	ready, _ := resolution.AsMediaReady()
	srv := httptest.NewServer(r.LANHandler())
	defer srv.Close()
	response, err := http.Get(srv.URL + ready.Lease.Url)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatal(response.Status)
	}
	if _, err = io.ReadFull(response.Body, make([]byte, 1024)); err != nil {
		t.Fatal(err)
	}
	r.RevokeDevice(p.DeviceID)
	select {
	case <-sub.Done():
	case <-time.After(time.Second):
		t.Fatal("subscription remains open")
	}
	rest, err := io.ReadAll(response.Body)
	if err == nil && len(rest)+1024 == len(data) {
		t.Fatal("download completed after revocation")
	}
	q := httptest.NewRequest("GET", ready.Lease.Url, nil)
	w := httptest.NewRecorder()
	r.LANHandler().ServeHTTP(w, q)
	if w.Code != 401 {
		t.Fatal(fmt.Sprintf("revoked lease status %d", w.Code))
	}
}

func TestRuntimePlaybackWiringTargetLease(t *testing.T) {
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t)})
	seedHostTracks(t, r)
	record := api.CredentialRecord{DeviceId: "dev_target", CredentialGeneration: "7", Scopes: []api.FeatureScope{"media.read"}, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour), SecretRef: "test", TokenHash: strings.Repeat("a", 64)}
	raw, _ := json.Marshal(record)
	if _, err := r.repo.Commit(context.Background(), repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.Credentials, ID: record.DeviceId, Value: raw}}}); err != nil {
		t.Fatal(err)
	}
	resolver := runtimeMediaResolver{repo: r.repo, media: r.Media, host: r.hostDeviceID, clock: time.Now}
	resolution, err := resolver.Resolve(context.Background(), application.Caller{Principal: apicore.LocalPrincipal()}, "a", record.DeviceId, api.EngineProfile{Kind: "native", AcceptedProfiles: []string{"original"}})
	if err != nil {
		t.Fatal(err)
	}
	ready, _ := resolution.AsMediaReady()
	entry, available, err := (runtimeOfflineAssets{resolver: resolver}).ResolveSnapshotAsset(context.Background(), application.Caller{Principal: apicore.LocalPrincipal()}, "a", api.EngineProfile{Kind: "iPhone", AcceptedProfiles: []string{"original"}}, playback.OfflineSnapshot{Session: api.PlaybackSession{TargetDeviceId: record.DeviceId}, Queue: api.PlaybackQueueRecord{Policy: api.QueuePolicy{Analysed: true}}, Runtime: api.PlaybackRuntimeRecord{Processing: &api.PlaybackProcessing{Normalisation: true, TargetLufs: -14}}})
	if err != nil || !available || entry.GainDb == nil || *entry.GainDb != 6 || entry.AssetId != ready.AssetId {
		t.Fatalf("target asset=%+v %v %v", entry, available, err)
	}
	if ready.Lease.SubjectDeviceId != record.DeviceId || ready.Lease.CredentialGeneration != "7" {
		t.Fatalf("lease %+v", ready.Lease)
	}
	u, err := url.Parse(ready.Lease.Url)
	if err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(api.ReadMediaRequest{Path: api.ReadMediaPath{Id: ready.AssetId, RenditionId: ready.RenditionId}})
	grant, err := r.Media.LeaseVerifier().VerifyLease(context.Background(), u.Query().Get("lease"), &apicore.Request{OperationID: "readMedia", Input: input})
	if err != nil {
		t.Fatal(err)
	}
	if len(grant.Principal.Scopes) != 1 || !grant.Principal.Scopes.Has("media.read") {
		t.Fatalf("scopes %+v", grant.Principal)
	}
	r.Close()
	select {
	case <-grant.Done:
	case <-time.After(time.Second):
		t.Fatal("shutdown retained lease")
	}
}

func TestRecoverOnBootFailure(t *testing.T) {
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	if _, err := r.repo.Commit(context.Background(), repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.PlaybackSessions, ID: "broken", Value: []byte(`"invalid session"`)}}}); err != nil {
		t.Fatal(err)
	}
	r.Close()
	if next, err := NewAPIRuntime(context.Background(), APIRuntimeOptions{DataDir: dir}); err == nil {
		next.Close()
		t.Fatal("runtime served after recovery failure")
	}
}

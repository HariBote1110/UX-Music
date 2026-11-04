package server

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/events"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/store"
)

func TestRuntimeEventsAndLifecycle(t *testing.T) {
	dir := runtimeData(t)
	clock := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir, Clock: func() time.Time { return clock }})
	first := invokeRuntime(t, r, "readEventBatch", "event-start", apitypes.ReadEventBatchRequest{Query: apitypes.ReadEventBatchQuery{Topics: []string{"local.settings"}}}).Body.(apicore.ResponseEnvelope).Result.(apitypes.EventBatch)
	invokeRuntime(t, r, "updateSettings", "event-write", settingsRequest(t, "0", `"playback":{"defaultVolume":{"kind":"set","value":0.5}}`))
	page := invokeRuntime(t, r, "readEventBatch", "event-read", apitypes.ReadEventBatchRequest{Query: apitypes.ReadEventBatchQuery{Topics: []string{"local.settings"}, Cursor: first.NextCursor}}).Body.(apicore.ResponseEnvelope).Result.(apitypes.EventBatch)
	if len(page.Items) != 1 || page.Items[0].Kind != "local.settings.changed" || !page.Items[0].OccurredAt.Equal(clock) || page.Items[0].Revision == nil || *page.Items[0].Revision != "2" {
		t.Fatalf("event: %+v", page)
	}
	wrong := apicore.DevicePrincipal("dev_other", apicore.ScopeSet{"library.read": {}})
	_, err := r.Broker.Subscribe(context.Background(), events.SubscribeRequest{Principal: wrong, Topics: []string{"local.settings"}, After: *page.NextCursor})
	if err == nil {
		t.Fatal("device subscribed to local settings")
	}
	// Invalidate entity changes even when a producer has no change-log entries.
	sub, err := r.Broker.Subscribe(context.Background(), events.SubscribeRequest{Principal: apicore.LocalPrincipal(), Topics: []string{"library"}})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	raw, _ := json.Marshal(apitypes.LibraryRoot{RootId: "root-test", GrantId: "grant-test", DisplayName: "Test", Available: true})
	for _, deleted := range []bool{false, true} {
		snap, e := r.repo.Snapshot(context.Background())
		if e != nil {
			t.Fatal(e)
		}
		revision := snap.Revision()
		snap.Close()
		_, e = r.repo.Commit(context.Background(), repository.CommitRequest{ExpectedRevision: revision, Entities: []repository.EntityChange{{Collection: storage.LibraryRoots, ID: "root-test", Value: raw, Delete: deleted}}})
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		frame, e := sub.Next(ctx)
		cancel()
		if e != nil {
			t.Fatal(e)
		}
		if frame.Error != nil || frame.Envelope == nil || frame.Envelope.ResourceId != "root-test" || frame.Envelope.Kind != "library.changed" {
			t.Fatalf("invalidation: %+v", frame)
		}
	}
	facade := r.Wails(discardRuntimeEmitter{})
	if facade != r.Wails(discardRuntimeEmitter{}) {
		t.Fatal("Wails facade is not lazy singleton")
	}
	response, e := facade.Invoke(context.Background(), `{"requestId":"wails-settings","operationId":"getSettings","input":{}}`)
	if e != nil || !strings.Contains(response, `"ok":true`) {
		t.Fatalf("Wails %s %v", response, e)
	}
	subscription, e := facade.Subscribe(context.Background(), `{"topics":["local.settings"]}`)
	if e != nil {
		t.Fatal(e)
	}
	if e = facade.Unsubscribe(subscription); e != nil {
		t.Fatal(e)
	}
	core := r.NativeBridge()
	if core == nil || core != r.NativeBridge() {
		t.Fatal("native core is not lazy singleton")
	}
	r.Close()
	r.Close()
	if r.NativeBridge() != nil || r.Wails(discardRuntimeEmitter{}) != nil {
		t.Fatal("closed runtime created a transport")
	}
}

type discardRuntimeEmitter struct{}

func (discardRuntimeEmitter) Emit(context.Context, string, ...any) {}

func TestRuntimeConcurrentPorts(t *testing.T) {
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	const callers = 12
	var wg sync.WaitGroup
	identities := make(chan string, callers)
	failures := make(chan error, callers*3)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			q := apicore.Request{OperationID: "getIdentity", RequestID: fmt.Sprintf("identity-%d", i), Transport: registry.Bridge, Principal: apicore.LocalPrincipal(), Input: json.RawMessage(`{}`)}
			result, e := r.Dispatcher.Invoke(context.Background(), q)
			if e != nil {
				failures <- e
				return
			}
			identities <- result.Body.(apicore.ResponseEnvelope).Result.(apitypes.Identity).DeviceId
			raw, _ := json.Marshal(settingsRequest(t, "0", `"playback":{"defaultVolume":{"kind":"set","value":0.5}}`))
			q.OperationID = "updateSettings"
			q.RequestID = "same-concurrent-replay"
			q.Input = raw
			// Dispatcher rejects duplicate in-flight request IDs. Retry after the
			// original invocation completes; durable replay must never add a commit.
			deadline := time.Now().Add(10 * time.Second)
			for {
				if time.Now().After(deadline) {
					failures <- fmt.Errorf("concurrent replay exceeded deadline")
					return
				}
				_, e = r.Dispatcher.Invoke(context.Background(), q)
				if e == nil {
					break
				}
				if e.Code != "resource_busy" {
					failures <- e
					return
				}
				time.Sleep(time.Millisecond)
			}
		}(i)
	}
	wg.Wait()
	close(identities)
	close(failures)
	for err := range failures {
		t.Error(err)
	}
	id := ""
	for got := range identities {
		if id == "" {
			id = got
		}
		if id != got {
			t.Fatal("concurrent identity creation")
		}
	}
	snap, err := r.repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	if snap.Revision() != "2" {
		t.Fatalf("identity and replay must commit once each, got revision %s", snap.Revision())
	}
}

func TestRuntimeReceiptSurvivesReopen(t *testing.T) {
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	q := settingsRequest(t, "0", `"playback":{"defaultShuffle":{"kind":"set","value":true}}`)
	original := invokeRuntime(t, r, "updateSettings", "receipt-reopen", q).Body.(apicore.ResponseEnvelope).Result.(apitypes.Settings)
	cleared := invokeRuntime(t, r, "updateSettings", "receipt-clear", settingsRequest(t, original.Revision, `"playback":{"defaultShuffle":{"kind":"clear"},"defaultVolume":{"kind":"set","value":0}}`)).Body.(apicore.ResponseEnvelope).Result.(apitypes.Settings)
	if cleared.Playback.DefaultShuffle || cleared.Playback.DefaultVolume != 0 {
		t.Fatal(cleared)
	}
	r.Close()
	if err := store.Instance.Close(); err != nil {
		t.Fatal(err)
	}
	next := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	replay := invokeRuntime(t, next, "updateSettings", "receipt-reopen", q).Body.(apicore.ResponseEnvelope).Result.(apitypes.Settings)
	if replay.Revision != original.Revision || !replay.Playback.DefaultShuffle {
		t.Fatal("receipt lost after reopen")
	}
	current := invokeRuntime(t, next, "getSettings", "current", apitypes.GetSettingsRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.Settings)
	if current.Revision != cleared.Revision || current.Playback.DefaultShuffle {
		t.Fatal("replay overwrote newer settings")
	}
}

func TestRuntimeJobCancellation(t *testing.T) {
	dir := runtimeData(t)
	var counter *countingRepository
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir, RepositoryDecorator: func(repo repository.Repository) repository.Repository {
		counter = &countingRepository{Repository: repo}
		return counter
	}})
	identity := invokeRuntime(t, r, "getIdentity", "job-owner", apitypes.GetIdentityRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.Identity)
	owner := apicore.LocalPrincipal()
	owner.DeviceID = identity.DeviceId
	job, err := r.Jobs.Accept(context.Background(), jobs.AcceptRequest{OperationID: "scanLibrary", Owner: owner})
	if err != nil {
		t.Fatal(err)
	}
	counter.mu.Lock()
	before := len(counter.commits)
	counter.mu.Unlock()
	sub, err := r.Broker.Subscribe(context.Background(), events.SubscribeRequest{Principal: owner, Topics: []string{"jobs"}})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	result := invokeRuntime(t, r, "cancelJob", "job-cancel", apitypes.CancelJobRequest{Path: apitypes.CancelJobPath{Id: job.JobId}, Body: apitypes.JobCancel{ExpectedRevision: job.Revision}}).Body.(apicore.ResponseEnvelope).Result.(apitypes.Job)
	if result.Status != "cancelled" {
		t.Fatal(result)
	}
	counter.mu.Lock()
	if count := len(counter.commits) - before; count != 1 {
		t.Errorf("cancel commits = %d; want 1", count)
	}
	counter.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	frame, err := sub.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if frame.Error != nil || frame.Envelope.Kind != "jobs.completed" {
		t.Fatalf("job event: %+v", frame)
	}
}

func TestRuntimeLocalIPC(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix listener is unavailable")
	}
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	listener, err := net.Listen("unix", filepath.Join(t.TempDir(), "api.sock"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.ServeLocalIPC(ctx, listener) }()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", listener.Addr().String())
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: time.Second}
	response, err := client.Get("http://local/v1/local/settings")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatal(response.StatusCode)
	}
	r.Close()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("IPC did not stop with runtime")
	}
}

// P1-11 can inject credentials without opening a product listener.
type runtimeVerifier struct{ principal apicore.Principal }

func (v runtimeVerifier) Verify(context.Context, string) (apicore.Principal, error) {
	return v.principal, nil
}
func TestRuntimeLANCredentials(t *testing.T) {
	dir := runtimeData(t)
	principal := apicore.DevicePrincipal("dev_lan_test", apicore.ScopeSet{"library.write": {}})
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir, Verifier: runtimeVerifier{principal}})
	job, err := r.Jobs.Accept(context.Background(), jobs.AcceptRequest{OperationID: "updateTrackMetadata", Owner: principal})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("GET", "/v1/jobs/"+job.JobId, nil)
	request.Header.Set("Authorization", "Bearer test-credential")
	response := httptest.NewRecorder()
	r.LANHandler().ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatalf("LAN job: %d %s", response.Code, response.Body.String())
	}
}

func TestRuntimeSubscriptions(t *testing.T) {
	dir := runtimeData(t)
	principal := apicore.DevicePrincipal("dev_subscriber", apicore.ScopeSet{"library.read": {}})
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir, Verifier: runtimeVerifier{principal}})
	t.Run("bridge", func(t *testing.T) {
		core := r.NativeBridge()
		completions := make(chan []byte, 1)
		frames := make(chan []byte, 2)
		core.SetCompletionHandler(func(_ uint64, _ int32, raw []byte) { completions <- append([]byte(nil), raw...) })
		core.SetEventHandler(func(_ uint64, action uint32, raw []byte) {
			if action == nativebridge.EventData {
				frames <- append([]byte(nil), raw...)
			}
		})
		if status := core.Invoke([]byte(`{"requestId":"bridge-subscribe","operationId":"subscribeEvents","input":{"query":{"topics":["local.settings"]}}}`), 501); status != nativebridge.OK {
			t.Fatal(status)
		}
		defer core.Cancel(501)
		select {
		case raw := <-completions:
			var response struct {
				OK     bool `json:"ok"`
				Result struct {
					SubscriptionID string `json:"subscriptionId"`
				} `json:"result"`
			}
			if err := json.Unmarshal(raw, &response); err != nil || !response.OK || response.Result.SubscriptionID != "501" {
				t.Fatalf("subscription completion: %s (%v)", raw, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("subscription invoke did not complete")
		}
		invokeRuntime(t, r, "updateSettings", "bridge-event-write", settingsRequest(t, "0", `"playback":{"defaultVolume":{"kind":"set","value":0.4}}`))
		select {
		case raw := <-frames:
			var event apitypes.EventEnvelope
			if err := json.Unmarshal(raw, &event); err != nil || event.Kind != "local.settings.changed" || event.Lane != events.Invalidation {
				t.Fatalf("bridge event: %s (%v)", raw, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("bridge invalidation was not delivered")
		}
	})
	t.Run("wails", func(t *testing.T) {
		emitter := runtimeRecordingEmitter{frames: make(chan apitypes.EventEnvelope, 1)}
		facade := r.Wails(emitter)
		raw, err := facade.Invoke(context.Background(), `{"requestId":"wails-capabilities","operationId":"getCapabilities","input":{}}`)
		if err != nil {
			t.Fatal(err)
		}
		var response struct {
			OK     bool `json:"ok"`
			Result struct {
				Result apitypes.Capabilities `json:"result"`
			} `json:"result"`
		}
		if err = json.Unmarshal([]byte(raw), &response); err != nil || !response.OK {
			t.Fatal(raw, err)
		}
		requireSubscriptionCapability(t, response.Result.Result)
		id, err := facade.Subscribe(context.Background(), `{"topics":["local.settings"]}`)
		if err != nil {
			t.Fatal(err)
		}
		defer facade.Unsubscribe(id)
		settings := invokeRuntime(t, r, "getSettings", "wails-current", apitypes.GetSettingsRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.Settings)
		invokeRuntime(t, r, "updateSettings", "wails-event-write", settingsRequest(t, settings.Revision, `"playback":{"defaultVolume":{"kind":"set","value":0.6}}`))
		select {
		case frame := <-emitter.frames:
			if frame.Kind != "local.settings.changed" {
				t.Fatal(frame)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Wails invalidation was not delivered")
		}
		if err = facade.Unsubscribe(id); err != nil {
			t.Fatal(err)
		}
		acknowledgement, err := facade.Invoke(context.Background(), `{"requestId":"wails-invoke-subscribe","operationId":"subscribeEvents","input":{"query":{"topics":["local.settings"]}}}`)
		if err != nil {
			t.Fatal(err)
		}
		var opened struct {
			OK     bool   `json:"ok"`
			Result string `json:"result"`
		}
		if err = json.Unmarshal([]byte(acknowledgement), &opened); err != nil || !opened.OK || opened.Result == "" {
			t.Fatal(acknowledgement, err)
		}
		defer facade.Unsubscribe(opened.Result)
		settings = invokeRuntime(t, r, "getSettings", "wails-invoke-current", apitypes.GetSettingsRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.Settings)
		invokeRuntime(t, r, "updateSettings", "wails-invoke-event-write", settingsRequest(t, settings.Revision, `"playback":{"defaultVolume":{"kind":"set","value":0.7}}`))
		select {
		case frame := <-emitter.frames:
			if frame.Kind != "local.settings.changed" {
				t.Fatal(frame)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Wails invoke subscription did not survive its request")
		}

	})
	t.Run("lan", func(t *testing.T) {
		server := httptest.NewServer(r.LANHandler())
		defer server.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		request, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/v1/events?topics=library", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer subscription-test")
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != 200 || response.Header.Get("Content-Type") != "text/event-stream" {
			t.Fatalf("SSE: %d %s", response.StatusCode, response.Header.Get("Content-Type"))
		}
		snap, err := r.repo.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		revision := snap.Revision()
		snap.Close()
		raw, _ := json.Marshal(apitypes.LibraryRoot{RootId: "subscription-root", GrantId: "subscription-grant", DisplayName: "Test", Available: true})
		if _, err = r.repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: revision, Entities: []repository.EntityChange{{Collection: storage.LibraryRoots, ID: "subscription-root", Value: raw}}}); err != nil {
			t.Fatal(err)
		}
		reader := bufio.NewReader(response.Body)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(line, "data: ") {
				var frame apitypes.EventEnvelope
				if err = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &frame); err != nil || frame.Kind != "library.changed" {
					t.Fatalf("SSE frame: %s %v", line, err)
				}
				break
			}
		}
	})
}

type runtimeRecordingEmitter struct{ frames chan apitypes.EventEnvelope }

func (e runtimeRecordingEmitter) Emit(_ context.Context, _ string, values ...any) {
	for _, v := range values {
		if event, ok := v.(*apitypes.EventEnvelope); ok {
			e.frames <- *event
		}
	}
}
func requireSubscriptionCapability(t *testing.T, capabilities apitypes.Capabilities) {
	t.Helper()
	for _, op := range capabilities.Operations {
		if op.OperationId == "subscribeEvents" && op.Available {
			return
		}
	}
	t.Fatal("subscribeEvents is not advertised")
}

// An ordinary mutation response still passes through facade response validation.
type runtimeInvalidSettings struct{ application.SettingsService }

func (runtimeInvalidSettings) UpdateSettings(context.Context, application.Caller, apitypes.UpdateSettingsRequest) (apitypes.Settings, error) {
	return apitypes.Settings{}, nil
}
func TestRuntimeResponseValidation(t *testing.T) {
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir, Ports: application.Deps{Settings: runtimeInvalidSettings{}}})
	_, failure := r.Dispatcher.Invoke(context.Background(), apicore.Request{OperationID: "updateSettings", Transport: registry.Bridge, Principal: apicore.LocalPrincipal(), RequestID: "invalid-settings", Input: json.RawMessage(`{"body":{"expectedRevision":"0"}}`)})
	if failure == nil || failure.Code != "internal_error" {
		t.Fatalf("invalid DTO passed the runtime: %+v", failure)
	}
}

func TestRuntimeIPCSubscriptions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix listener is unavailable")
	}
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	listener, err := net.Listen("unix", filepath.Join(t.TempDir(), "s"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.ServeLocalIPC(ctx, listener) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(time.Second):
			t.Error("IPC server did not stop")
		}
	}()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", listener.Addr().String())
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	request, err := http.NewRequestWithContext(ctx, "GET", "http://local/v1/events?topics=local.settings", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("IPC subscription status = %d", response.StatusCode)
	}
	invokeRuntime(t, r, "updateSettings", "ipc-subscription-write", settingsRequest(t, "0", `"playback":{"defaultShuffle":{"kind":"set","value":true}}`))
	reader := bufio.NewReader(response.Body)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(line, "data: ") {
			var frame apitypes.EventEnvelope
			if err = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &frame); err != nil || frame.Kind != "local.settings.changed" {
				t.Fatalf("IPC frame: %s %v", line, err)
			}
			break
		}
	}
}

func TestRuntimeEnvelopeMetadata(t *testing.T) {
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	first := invokeRuntime(t, r, "getIdentity", "metadata-first", apitypes.GetIdentityRequest{}).Body.(apicore.ResponseEnvelope)
	if first.RequestID != "metadata-first" || first.Operation != "getIdentity" || first.APIMajor != 1 || first.EventWatermark != r.Broker.Watermark() {
		t.Fatalf("envelope: %+v", first)
	}
	cursor, err := base64.RawURLEncoding.DecodeString(first.SnapshotCursor)
	if err != nil || string(cursor) != "r1:1" {
		t.Fatalf("cursor %q: %v", cursor, err)
	}
	invokeRuntime(t, r, "updateSettings", "metadata-write", settingsRequest(t, "0", `"playback":{"defaultVolume":{"kind":"set","value":0.5}}`))
	next := invokeRuntime(t, r, "getIdentity", "metadata-next", apitypes.GetIdentityRequest{}).Body.(apicore.ResponseEnvelope)
	cursor, err = base64.RawURLEncoding.DecodeString(next.SnapshotCursor)
	if err != nil || string(cursor) != "r1:2" || next.EventWatermark != r.Broker.Watermark() || next.EventWatermark == "0" {
		t.Fatalf("fresh envelope: %+v (%q, %v)", next, cursor, err)
	}
}

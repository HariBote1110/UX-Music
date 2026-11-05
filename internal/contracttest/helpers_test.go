package contracttest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/internal/wailsapi"
	"ux-music-sidecar/server"
)

const waitLimit = 5 * time.Second

var fixedTime = time.Now().UTC().Truncate(time.Second)

type transport string

const (
	lan    transport = "lan"
	ipc    transport = "ipc"
	bridge transport = "bridge"
	wails  transport = "wails"
)

var transports = []transport{lan, ipc, bridge, wails}

func (tr transport) projection() registry.Transport {
	if tr == ipc {
		return registry.Bridge
	}
	return registry.Transport(tr)
}
func operation(t *testing.T, id string) registry.Operation {
	t.Helper()
	op, ok := registry.Lookup(id)
	if !ok {
		t.Fatalf("unknown operation %s", id)
	}
	return op
}
func allows(t *testing.T, tr transport, id string) bool {
	return slices.Contains(operation(t, id).Transports, tr.projection())
}
func devicePrincipal() apicore.Principal {
	scopes := apicore.ScopeSet{}
	for _, s := range registry.DefaultDeviceScopes {
		scopes[s] = struct{}{}
	}
	return apicore.DevicePrincipal("dev_contract", scopes)
}

type credentialVerifier struct{}

func (credentialVerifier) Verify(context.Context, string) (apicore.Principal, error) {
	return devicePrincipal(), nil
}

type fixture struct {
	runtime *server.APIRuntime
	repo    repository.Repository
	close   func()
}

// Store and config are process globals. These tests deliberately run serially.
func newFixture(t *testing.T, o server.APIRuntimeOptions) *fixture {
	t.Setenv("UXM_USER_DATA_PATH", t.TempDir())
	t.Helper()
	previousStore, previousDir := store.Instance, config.GetUserDataPath()
	store.Instance = &store.Store{}
	instance := store.Instance
	if o.DataDir == "" {
		o.DataDir = t.TempDir()
	}
	if o.Clock == nil {
		o.Clock = func() time.Time { return fixedTime }
	}
	o.Phase3 = phase3TestOptions(o.Phase3)
	if o.Verifier == nil {
		o.Verifier = credentialVerifier{}
	}
	f := &fixture{}
	var once sync.Once
	f.close = func() {
		once.Do(func() {
			if f.runtime != nil {
				f.runtime.Close()
			}
			if err := instance.Close(); err != nil {
				t.Error(err)
			}
			store.Instance = previousStore
			config.SetUserDataPath(previousDir)
		})
	}
	t.Cleanup(f.close)
	var err error
	f.runtime, err = server.NewAPIRuntime(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if o.Phase3.Repository != nil {
		f.repo = o.Phase3.Repository
		return f
	}
	f.repo, err = instance.Repository()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

type response struct {
	Class  int             `json:"statusClass"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  map[string]any  `json:"error,omitempty"`
}

func (r response) code() string { s, _ := r.Error["code"].(string); return s }
func jsonBytes(t *testing.T, v any) []byte {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func decodeResponse(t *testing.T, raw []byte, status int, completion bool) response {
	t.Helper()
	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  map[string]any  `json:"error"`
		Status int             `json:"status"`
		OK     bool            `json:"ok"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("response %q: %v", raw, err)
	}
	out := response{Error: envelope.Error}
	if out.Error != nil {
		if completion {
			code, _ := out.Error["code"].(string)
			constructor := apicore.ErrorConstructors[code]
			if constructor == nil {
				t.Fatalf("unknown error %s", code)
			}
			status = constructor().HTTPStatus()
		}
	} else if completion {
		if !envelope.OK {
			t.Fatalf("missing completion outcome: %s", raw)
		}
		out.Result = envelope.Result
		status = envelope.Status
	} else {
		out.Result = append(json.RawMessage(nil), raw...)
	}
	out.Class = status / 100
	return out
}

type endpoint struct {
	engineInstance   string
	token            string
	tr               transport
	f                *fixture
	client           *http.Client
	base             string
	core             *nativebridge.Core
	facade           *wailsapi.Facade
	completions      chan []byte
	frames           chan []byte
	next             uint64
	settingsRevision string
}
type recordingEmitter struct{ frames chan []byte }

func (e recordingEmitter) Emit(_ context.Context, _ string, values ...any) {
	for _, v := range values {
		if event, ok := v.(*apitypes.EventEnvelope); ok {
			raw, _ := json.Marshal(event)
			e.frames <- raw
		}
	}
}
func newEndpoint(t *testing.T, f *fixture, tr transport) *endpoint {
	t.Helper()
	e := &endpoint{tr: tr, f: f, frames: make(chan []byte, 64), completions: make(chan []byte, 4)}
	switch tr {
	case lan:
		s := httptest.NewServer(f.runtime.LANHandler())
		t.Cleanup(s.Close)
		e.client = s.Client()
		e.base = s.URL
	case ipc:
		// A short basename leaves room for Darwin's Unix socket path limit.
		listener, err := net.Listen("unix", filepath.Join(t.TempDir(), "s"))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- f.runtime.ServeLocalIPC(ctx, listener) }()
		ht := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", listener.Addr().String())
		}}
		e.client = &http.Client{Transport: ht}
		e.base = "http://local"
		t.Cleanup(func() {
			cancel()
			ht.CloseIdleConnections()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(waitLimit):
				t.Error("IPC shutdown timed out")
			}
		})
	case bridge:
		e.core = f.runtime.NativeBridge()
		e.core.SetCompletionHandler(func(_ uint64, _ int32, raw []byte) { e.completions <- append([]byte(nil), raw...) })
		e.core.SetEventHandler(func(_ uint64, action uint32, raw []byte) {
			if action == nativebridge.EventData {
				e.frames <- append([]byte(nil), raw...)
			}
		})
	case wails:
		e.facade = f.runtime.Wails(recordingEmitter{e.frames})
	default:
		t.Fatalf("unknown transport %s", tr)
	}
	return e
}
func requestURL(t *testing.T, op registry.Operation, input []byte) (string, []byte) {
	t.Helper()
	var groups map[string]json.RawMessage
	if err := json.Unmarshal(input, &groups); err != nil {
		t.Fatal(err)
	}
	path := op.Path
	var paths map[string]string
	_ = json.Unmarshal(groups["path"], &paths)
	for _, part := range strings.Split(op.Path, "/") {
		if strings.HasPrefix(part, "{") {
			key := strings.Trim(part, "{}")
			v := paths[key]
			if v == "" {
				v = "contract-unknown"
			}
			path = strings.ReplaceAll(path, part, url.PathEscape(v))
		}
	}
	query := url.Values{}
	var values map[string]any
	_ = json.Unmarshal(groups["query"], &values)
	for k, v := range values {
		if a, ok := v.([]any); ok {
			for _, x := range a {
				query.Add(k, fmt.Sprint(x))
			}
		} else {
			query.Set(k, fmt.Sprint(v))
		}
	}
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	return path, groups["body"]
}
func (e *endpoint) call(t *testing.T, id, key string, input []byte) response {
	recordInvocation(id, e.tr)
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
	defer cancel()
	if e.client != nil {
		op := operation(t, id)
		path, body := requestURL(t, op, input)
		req, err := http.NewRequestWithContext(ctx, op.Method, e.base+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		token := e.token
		if token == "" {
			token = "contract"
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Request-Id", key)
		res, err := e.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		validateHTTPResponse(t, id, res.StatusCode, raw)
		if id == "getIdentity" && e.tr == lan {
			t.Logf("LAN GET /v1/identity: %s", bytes.TrimSpace(raw))
		}
		return decodeResponse(t, raw, res.StatusCode, false)
	}
	raw := jsonBytes(t, nativebridge.InvokeRequest{RequestID: key, OperationID: id, Input: input})
	if e.tr == wails {
		out, err := e.facade.Invoke(ctx, string(raw))
		if err != nil {
			t.Fatal(err)
		}
		return validateCompletion(t, id, []byte(out))
	}
	e.next++
	if status := e.core.Invoke(raw, e.next); status != nativebridge.OK {
		t.Fatalf("Invoke status %d", status)
	}
	select {
	case out := <-e.completions:
		return validateCompletion(t, id, out)
	case <-ctx.Done():
		t.Fatal("completion timed out")
	}
	return response{}
}

// Only these exact JSON pointers may vary across otherwise identical runtimes.
// Event cursors include a broker-specific authentication tag. Page snapshot
// cursors are generated IDs. Their presence is retained.
func normalise(t *testing.T, raw []byte, pointers ...string) []byte {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	for _, pointer := range pointers {
		parts := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
		parent := v
		for i, p := range parts {
			p = strings.ReplaceAll(strings.ReplaceAll(p, "~1", "/"), "~0", "~")
			if m, ok := parent.(map[string]any); ok {
				child, exists := m[p]
				if !exists {
					break
				}
				if i == len(parts)-1 {
					m[p] = "<volatile>"
				} else {
					parent = child
				}
			} else {
				break
			}
		}
	}
	return jsonBytes(t, v)
}
func canonicalResponse(t *testing.T, r response) []byte {
	if len(r.Result) > 0 {
		var envelope map[string]json.RawMessage
		if err := json.Unmarshal(r.Result, &envelope); err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"requestId", "snapshotCursor", "eventWatermark"} {
			var value string
			if err := json.Unmarshal(envelope[field], &value); err != nil || value == "" {
				t.Fatalf("missing envelope %s: %s", field, r.Result)
			}
		}
		r.Result = normalise(t, r.Result, "/requestId", "/snapshotCursor", "/eventWatermark", "/result/deviceId", "/result/revision", "/result/snapshotCursor")
	}
	return jsonBytes(t, r)
}
func requireSame(t *testing.T, label string, got, want []byte) {
	t.Helper()
	if !bytes.Equal(got, want) {
		t.Errorf("%s\ngot  %s\nwant %s", label, got, want)
	}
}
func requireCode(t *testing.T, r response, code string) {
	t.Helper()
	if r.code() != code {
		t.Fatalf("error code = %q, want %q: %s", r.code(), code, jsonBytes(t, r))
	}
}

type state struct {
	revision uint64
	entities map[string]map[string]json.RawMessage
}

func snapshot(t *testing.T, repo repository.Repository) state {
	t.Helper()
	s, err := repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	revision, err := strconv.ParseUint(s.Revision(), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	out := state{revision: revision, entities: map[string]map[string]json.RawMessage{}}
	collections := []string{storage.Legacy}
	for collection := range storage.Schemas {
		collections = append(collections, collection)
	}
	for _, collection := range collections {
		after := ""
		for {
			items, next := s.List(collection, repository.ListOptions{After: after, Limit: 100})
			for _, item := range items {
				if out.entities[collection] == nil {
					out.entities[collection] = map[string]json.RawMessage{}
				}
				out.entities[collection][item.ID] = append(json.RawMessage(nil), item.Value...)
			}
			if next == "" {
				break
			}
			if next == after {
				t.Fatal("snapshot pagination did not advance")
			}
			after = next
		}
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

type effect struct {
	Delta   uint64                                `json:"revisionDelta"`
	Changed map[string]map[string]json.RawMessage `json:"changed"`
}

func difference(t *testing.T, before, after state) effect {
	t.Helper()
	if after.revision < before.revision {
		t.Fatal("revision decreased")
	}
	out := effect{Delta: after.revision - before.revision, Changed: map[string]map[string]json.RawMessage{}}
	collections := map[string]bool{}
	for c := range before.entities {
		collections[c] = true
	}
	for c := range after.entities {
		collections[c] = true
	}
	for c := range collections {
		ids := map[string]bool{}
		for id := range before.entities[c] {
			ids[id] = true
		}
		for id := range after.entities[c] {
			ids[id] = true
		}
		for id := range ids {
			a, b := after.entities[c][id], before.entities[c][id]
			if bytes.Equal(a, b) {
				continue
			}
			if out.Changed[c] == nil {
				out.Changed[c] = map[string]json.RawMessage{}
			}
			if a == nil {
				out.Changed[c][id] = json.RawMessage(`null`)
			} else {
				pointers := []string{"/revision"}
				if c == storage.LocalIdentity {
					pointers = append(pointers, "/deviceId")
				}
				out.Changed[c][id] = normalise(t, a, pointers...)
			}
		}
	}
	return out
}
func requireNoEffect(t *testing.T, before, after state) {
	t.Helper()
	got := difference(t, before, after)
	if got.Delta != 0 || len(got.Changed) != 0 {
		t.Errorf("unexpected repository effect: %s", jsonBytes(t, got))
	}
}

// Each subscription is opened through the transport under test before invoking.
func (e *endpoint) subscribe(t *testing.T, topics []string) func() {
	recordInvocation("subscribeEvents", e.tr)
	t.Helper()
	e.settingsRevision = fmt.Sprint(snapshot(t, e.f.repo).revision + 1)
	query := map[string]any{"topics": topics}
	if e.engineInstance != "" {
		query["engineInstanceId"] = e.engineInstance
	}
	if e.client != nil {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		path, _ := requestURL(t, operation(t, "subscribeEvents"), jsonBytes(t, map[string]any{"query": query}))
		req, err := http.NewRequestWithContext(ctx, "GET", e.base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		token := e.token
		if token == "" {
			token = "contract"
		}
		req.Header.Set("Authorization", "Bearer "+token)
		// Bound establishment without placing a deadline on the long-lived stream.
		timer := time.AfterFunc(waitLimit, cancel)
		res, err := e.client.Do(req)
		timer.Stop()
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != 200 {
			raw, _ := io.ReadAll(res.Body)
			res.Body.Close()
			validateHTTPResponse(t, "subscribeEvents", res.StatusCode, raw)
			t.Fatalf("subscription %d: %s", res.StatusCode, raw)
		}
		if contentType := res.Header.Get("Content-Type"); contentType != "text/event-stream" {
			res.Body.Close()
			t.Fatalf("subscription content type = %q", contentType)
		}
		httpResponseSchema(t, "subscribeEvents", 200, "text/event-stream")
		done := make(chan struct{})
		closeStream := func() {
			cancel()
			res.Body.Close()
			select {
			case <-done:
			case <-time.After(waitLimit):
				t.Error("SSE reader did not stop")
			}
		}
		t.Cleanup(closeStream)
		go func() {
			defer close(done)
			scanner := bufio.NewScanner(res.Body)
			for scanner.Scan() {
				line := scanner.Text()
				if strings.HasPrefix(line, "data: ") {
					select {
					case e.frames <- []byte(strings.TrimPrefix(line, "data: ")):
					case <-ctx.Done():
						return
					}
				}
			}
		}()
		return closeStream
	}
	if e.tr == wails {
		ctx, cancel := context.WithCancel(context.Background())
		id, err := e.facade.Subscribe(ctx, string(jsonBytes(t, query)))
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		if handle, err := strconv.ParseUint(id, 10, 64); err != nil || handle == 0 {
			t.Fatalf("invalid Wails subscription handle: %q", id)
		}
		closeStream := func() { cancel(); _ = e.facade.Unsubscribe(id) }
		t.Cleanup(closeStream)
		return closeStream
	}
	result := e.call(t, "subscribeEvents", fmt.Sprintf("subscription_%d", phase2Requests.Add(1)), jsonBytes(t, map[string]any{"query": query}))
	requireCode(t, result, "")
	handle := e.next
	closeStream := func() { e.core.Cancel(handle) }
	t.Cleanup(closeStream)
	return closeStream
}
func (e *endpoint) events(t *testing.T, count int) []json.RawMessage {
	t.Helper()
	out := []json.RawMessage{}
	if count > 0 {
		for range count {
			select {
			case raw := <-e.frames:
				validateHTTPResponse(t, "subscribeEvents", 200, raw)
				var envelope apitypes.EventEnvelope
				if err := json.Unmarshal(raw, &envelope); err != nil {
					t.Fatal(err)
				}
				if envelope.EventId == "" || envelope.Cursor == nil || *envelope.Cursor == "" || !envelope.OccurredAt.Equal(fixedTime) {
					t.Errorf("invalid event metadata: %s", raw)
				}
				if envelope.Kind == "local.settings.changed" {
					var payload struct {
						SettingsRevision string `json:"settingsRevision"`
					}
					var wire struct {
						Payload json.RawMessage `json:"payload"`
					}
					if err := json.Unmarshal(raw, &wire); err != nil {
						t.Fatal(err)
					}
					if err := json.Unmarshal(wire.Payload, &payload); err != nil {
						t.Fatal(err)
					}
					if envelope.Revision == nil || *envelope.Revision != e.settingsRevision || payload.SettingsRevision != e.settingsRevision {
						t.Errorf("invalid settings event revision: %s", raw)
					}
				}
				out = append(out, normalise(t, raw, "/eventId", "/occurredAt", "/revision", "/cursor", "/payload/settingsRevision"))
			case <-time.After(waitLimit):
				t.Fatal("expected event was not delivered")
			}
		}
	}
	// A quiet window detects unexpected and duplicate frames, including async callbacks.
	timer := time.NewTimer(25 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case raw := <-e.frames:
			t.Errorf("unexpected event: %s", raw)
			out = append(out, normalise(t, raw, "/eventId", "/occurredAt", "/revision", "/cursor", "/payload/settingsRevision"))
		case <-timer.C:
			return out
		}
	}
}
func requireCollections(t *testing.T, got effect, delta uint64, want ...string) {
	t.Helper()
	keys := []string{}
	for c := range got.Changed {
		keys = append(keys, c)
		if len(got.Changed[c]) != 1 {
			t.Errorf("changed entities in %s: %s", c, jsonBytes(t, got.Changed[c]))
		}
		if _, ok := got.Changed[c][storage.SingletonID]; !ok {
			t.Errorf("missing singleton in %s", c)
		}
	}
	slices.Sort(keys)
	slices.Sort(want)
	if got.Delta != delta || !slices.Equal(keys, want) {
		t.Errorf("effect %s, want delta %d and collections %v", jsonBytes(t, got), delta, want)
	}
}

var responseSpec = sync.OnceValues(func() (*openapi3.T, error) {
	return openapi3.NewLoader().LoadFromData(registry.Spec)
})

func httpResponse(t *testing.T, id string, status int) *openapi3.Response {
	t.Helper()
	doc, err := responseSpec()
	if err != nil {
		t.Fatal(err)
	}
	op := operation(t, id)
	response := doc.Paths.Value(op.Path).GetOperation(op.Method).Responses.Value(strconv.Itoa(status))
	if response == nil {
		t.Fatalf("%s has no response schema for %d", id, status)
	}
	return response.Value
}

func httpResponseSchema(t *testing.T, id string, status int, contentType string) *openapi3.Schema {
	t.Helper()
	media := httpResponse(t, id, status).Content.Get(contentType)
	if media == nil || media.Schema == nil {
		t.Fatalf("%s %d has no %s schema", id, status, contentType)
	}
	return media.Schema.Value
}

func validateHTTPResponse(t *testing.T, id string, status int, raw []byte) {
	t.Helper()
	var schema *openapi3.Schema
	if id == "" {
		// OPTIONS has no operation in the spec; router failures use the common schema.
		doc, err := responseSpec()
		if err != nil {
			t.Fatal(err)
		}
		schema = doc.Components.Schemas["FailureResponse"].Value
	} else if operation(t, id).Method == http.MethodHead {
		httpResponse(t, id, status)
		// HTTP HEAD responses never carry a body, including failures.
		if len(raw) != 0 {
			t.Fatalf("%s HEAD response has a body: %s", id, raw)
		}
		return
	} else {
		contentType := "application/json"
		if id == "subscribeEvents" && status == 200 {
			contentType = "text/event-stream"
		}
		schema = httpResponseSchema(t, id, status, contentType)
		if contentType == "text/event-stream" {
			if err := schema.VisitJSON(string(raw)); err != nil {
				t.Fatalf("%s HTTP %d stream violates contract: %v", id, status, err)
			}
			doc, err := responseSpec()
			if err != nil {
				t.Fatal(err)
			}
			schema = doc.Components.Schemas["EventEnvelope"].Value
		}
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("%s HTTP %d response: %v; body: %s", id, status, err, raw)
	}
	if err := schema.VisitJSON(value); err != nil {
		t.Errorf("%s HTTP %d response violates contract: %v; body: %s", id, status, err, raw)
	}
}

func resultDTO(t *testing.T, raw []byte) json.RawMessage {
	t.Helper()
	var envelope struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || len(envelope.Result) == 0 {
		t.Fatalf("missing result envelope: %s (%v)", raw, err)
	}
	return envelope.Result
}

// Native completion errors carry ApiError directly; successes carry the same
// operation response envelope as HTTP. Validate both without changing the wire.
func validateCompletion(t *testing.T, id string, raw []byte) response {
	t.Helper()
	r := decodeResponse(t, raw, 0, true)
	if r.Error != nil {
		doc, err := responseSpec()
		if err != nil {
			t.Fatal(err)
		}
		if err := doc.Components.Schemas["ApiError"].Value.VisitJSON(r.Error); err != nil {
			t.Fatalf("%s error violates contract: %v; %s", id, err, raw)
		}
	} else if id == "readRelay" {
		doc, err := responseSpec()
		if err != nil {
			t.Fatal(err)
		}
		var value any
		if err := json.Unmarshal(r.Result, &value); err != nil {
			t.Fatal(err)
		}
		if err := doc.Components.Schemas[operation(t, id).ResponseSchema].Value.VisitJSON(value); err != nil {
			t.Fatalf("native relay descriptor violates contract: %v", err)
		}
	} else if id == "subscribeEvents" {
		// Native stream establishment returns a transport handle, not an HTTP
		// stream body. The contract schema applies to every subsequent frame.
		var ack struct {
			SubscriptionID string `json:"subscriptionId"`
		}
		if err := json.Unmarshal(r.Result, &ack); err != nil {
			t.Fatal(err)
		}
		if handle, err := strconv.ParseUint(ack.SubscriptionID, 10, 64); err != nil || handle == 0 {
			t.Fatalf("invalid bridge subscription handle: %s", r.Result)
		}
	} else {
		var completion struct {
			Status int `json:"status"`
		}
		if err := json.Unmarshal(raw, &completion); err != nil {
			t.Fatal(err)
		}
		validateHTTPResponse(t, id, completion.Status, r.Result)
	}
	return r
}

package invoke

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// shortSocketDir keeps the Unix socket path under the macOS sun_path limit.
func shortSocketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "uxt-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// serve starts an HTTP server on a Unix socket whose handler is h.
func serve(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	sock := filepath.Join(shortSocketDir(t), "api.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return sock
}

func TestBuildPathSubstitutesAndEscapesParams(t *testing.T) {
	got, err := BuildPath("/v1/playlists/{id}/entries/{entryId}", map[string]string{"id": "pl_1", "entryId": "a/b c"})
	if err != nil {
		t.Fatalf("BuildPath: %v", err)
	}
	if want := "/v1/playlists/pl_1/entries/a%2Fb%20c"; got != want {
		t.Fatalf("BuildPath = %q, want %q", got, want)
	}
}

func TestBuildPathRejectsMissingAndExtraParams(t *testing.T) {
	if _, err := BuildPath("/v1/tracks/{id}", nil); err == nil {
		t.Error("missing path param: want error")
	}
	if _, err := BuildPath("/v1/tracks", map[string]string{"id": "x"}); err == nil {
		t.Error("extra path param: want error")
	}
}

func TestUnknownOperationIsFailure(t *testing.T) {
	inv := &Invoker{}
	res := inv.Invoke(context.Background(), "noSuchOperation", Input{})
	if res.Outcome != OutcomeFail || !strings.Contains(res.Message, "noSuchOperation") {
		t.Fatalf("result = %+v, want fail naming the operation", res)
	}
}

func TestSuccessWithValidEnvelopePasses(t *testing.T) {
	sock := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/tracks" {
			http.NotFound(w, r)
			return
		}
		if got := r.URL.Query().Get("limit"); got != "5" {
			t.Errorf("query limit = %q, want 5", got)
		}
		writeJSON(w, http.StatusOK, listTracksEnvelope(r.Header.Get("X-Request-Id")))
	})
	inv, err := New(sock)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	res := inv.Invoke(context.Background(), "listTracks", Input{Query: url.Values{"limit": {"5"}}})
	if res.Outcome != OutcomePass {
		t.Fatalf("outcome = %s (schema=%q message=%q), want pass", res.Outcome, res.SchemaError, res.Message)
	}
	if res.Status != http.StatusOK || res.RequestID == "" {
		t.Fatalf("status=%d requestID=%q", res.Status, res.RequestID)
	}
}

func TestEachCallGetsUniqueRequestID(t *testing.T) {
	sock := serve(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, listTracksEnvelope(r.Header.Get("X-Request-Id")))
	})
	inv, err := New(sock)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a := inv.Invoke(context.Background(), "listTracks", Input{})
	b := inv.Invoke(context.Background(), "listTracks", Input{})
	if a.RequestID == "" || a.RequestID == b.RequestID {
		t.Fatalf("request IDs not unique: %q %q", a.RequestID, b.RequestID)
	}
}

func TestSchemaViolationOnSuccessStatusFails(t *testing.T) {
	sock := serve(t, func(w http.ResponseWriter, r *http.Request) {
		env := listTracksEnvelope(r.Header.Get("X-Request-Id"))
		delete(env, "snapshotCursor") // required by ListTracksResponse
		writeJSON(w, http.StatusOK, env)
	})
	inv, err := New(sock)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	res := inv.Invoke(context.Background(), "listTracks", Input{})
	if res.Outcome != OutcomeFail {
		t.Fatalf("outcome = %s, want fail", res.Outcome)
	}
	if res.SchemaError == "" {
		t.Fatalf("schema error empty; want the validation message")
	}
}

func TestUnexpectedFailureStatusFailsWithErrorCode(t *testing.T) {
	sock := serve(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusInternalServerError, failureBody(r.Header.Get("X-Request-Id"), "internal"))
	})
	inv, err := New(sock)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	res := inv.Invoke(context.Background(), "listTracks", Input{})
	if res.Outcome != OutcomeFail || res.ErrorCode != "internal" || res.Status != http.StatusInternalServerError {
		t.Fatalf("result = %+v, want fail with code internal", res)
	}
	if res.ErrorMessage != "test" {
		t.Fatalf("ErrorMessage = %q, want the product's error.message verbatim", res.ErrorMessage)
	}
}

func TestCapabilityUnavailableIsUnavailable(t *testing.T) {
	sock := serve(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusConflict, failureBody(r.Header.Get("X-Request-Id"), "capability_unavailable"))
	})
	inv, err := New(sock)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	res := inv.Invoke(context.Background(), "listTracks", Input{})
	if res.Outcome != OutcomeUnavailable || res.ErrorCode != "capability_unavailable" {
		t.Fatalf("result = %+v, want unavailable", res)
	}
}

func TestTransportErrorIsFail(t *testing.T) {
	inv, err := New(filepath.Join(shortSocketDir(t), "missing.sock"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	res := inv.Invoke(context.Background(), "listTracks", Input{})
	if res.Outcome != OutcomeFail || res.TransportError == "" {
		t.Fatalf("result = %+v, want fail with transport error", res)
	}
}

func listTracksEnvelope(requestID string) map[string]any {
	return map[string]any{
		"apiMajor":       1,
		"requestId":      requestID,
		"operation":      "listTracks",
		"result":         map[string]any{"items": []any{}, "revision": "0", "snapshotCursor": "c1", "eventWatermark": "0"},
		"snapshotCursor": "c1",
		"eventWatermark": "0",
	}
}

func failureBody(requestID, code string) map[string]any {
	return map[string]any{
		"apiMajor":  1,
		"requestId": requestID,
		"error":     map[string]any{"code": code, "message": "test", "retryable": false},
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	raw, _ := json.Marshal(v)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func TestRequiredQueryParams(t *testing.T) {
	inv, err := New(filepath.Join(shortSocketDir(t), "unused.sock"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if got := inv.RequiredQueryParams("readEventBatch"); len(got) != 1 || got[0] != "topics" {
		t.Errorf("readEventBatch required query = %v, want [topics]", got)
	}
	if got := inv.RequiredQueryParams("listTracks"); len(got) != 0 {
		t.Errorf("listTracks required query = %v, want none", got)
	}
	if got := inv.RequiredQueryParams("noSuchOperation"); got != nil {
		t.Errorf("unknown operation required query = %v, want nil", got)
	}
}

package apihttp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"ux-music-sidecar/internal/apicore"
)

func TestInjectRelayLeaseMergesQuery(t *testing.T) {
	out, err := injectRelayLease(json.RawMessage(`{"path":{"id":"r"},"query":{"format":"aac"}}`), "http://peer/v1/relays/r/stream?lease=abc")
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Query map[string]string `json:"query"`
	}
	if err := json.Unmarshal(out, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Query["lease"] != "abc" || decoded.Query["format"] != "aac" {
		t.Fatalf("query after injection: %v", decoded.Query)
	}
}

func TestInjectRelayLeaseHandlesNullInput(t *testing.T) {
	out, err := injectRelayLease(json.RawMessage(`null`), "http://peer/stream?lease=abc")
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Query map[string]string `json:"query"`
	}
	if err := json.Unmarshal(out, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Query["lease"] != "abc" {
		t.Fatalf("query after injection: %s", out)
	}
}

func TestInjectRelayLeaseWithoutLeaseLeavesInput(t *testing.T) {
	in := json.RawMessage(`{"query":{"format":"aac"}}`)
	out, err := injectRelayLease(in, "http://peer/stream")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != string(in) {
		t.Fatalf("input changed: %s", out)
	}
}

type failingRelayReader struct{ calls int }

func (r *failingRelayReader) Next(context.Context) ([]byte, error) {
	r.calls++
	if r.calls == 1 {
		return []byte{0xff, 0xf1, 0x50, 0x80, 0x01, 0x3f, 0xfc}, nil
	}
	return nil, errors.New("upstream failed")
}
func (r *failingRelayReader) Close() error { return nil }

type failingRelaySource struct{ reader *failingRelayReader }

func (s failingRelaySource) OpenRelay(context.Context, *apicore.Request) (FrameReader, error) {
	return s.reader, nil
}

// A relay that fails mid-stream must not look like a cleanly finished one:
// the response is already committed, so the handler aborts the connection
// and the client sees a truncated body rather than a normal EOF.
func TestRelayMidStreamFailureAbortsResponse(t *testing.T) {
	h := &Router{options: RouterOptions{Relay: failingRelaySource{&failingRelayReader{}}}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.serveRelay(w, r, &apicore.Request{OperationID: "readRelay"})
	}))
	defer server.Close()
	resp, err := server.Client().Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err == nil {
		t.Fatalf("mid-stream failure looked like a clean end: %q", body)
	}
	if len(body) == 0 {
		t.Fatal("first frame lost")
	}
}

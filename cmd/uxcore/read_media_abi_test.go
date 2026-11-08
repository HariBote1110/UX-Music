package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"
	"ux-music-sidecar/internal/nativebridge"
)

type abiMemSource struct{ data []byte }

func (m abiMemSource) Open(context.Context, *apicore.Request) (apihttp.Rendition, error) {
	return apihttp.Rendition{Content: bytes.NewReader(m.data), ETag: `"etag"`, ContentType: "image/png"}, nil
}

func TestReadMediaBodyServesWholeRangeAndErrors(t *testing.T) {
	data := []byte("0123456789abcdef")
	d, e := apicore.NewDispatcher(apicore.Options{})
	if e != nil {
		t.Fatal(e)
	}
	headers := func(context.Context, *apicore.Request) (apicore.Result, error) {
		return apicore.Result{Status: 200, Body: api.MediaHeaders{Etag: `"etag"`, ContentLength: "0", AcceptRanges: "bytes", ContentType: "image/png"}}, nil
	}
	if e = d.Register("readMedia", headers); e != nil {
		t.Fatal(e)
	}
	c := nativebridge.NewCore(d, nil, nativebridge.Options{})
	c.SetByteSource(abiMemSource{data: data})
	t.Cleanup(func() { c.Shutdown(time.Second) })

	if got, status := readMediaBody(c, []byte(`{"path":{"id":"ast_x","renditionId":"original"}}`), true); status != nativebridge.OK || !bytes.Equal(got, data) {
		t.Fatalf("whole: status %d %q", status, got)
	}
	if got, status := readMediaBody(c, []byte(`{"path":{"id":"ast_x","renditionId":"original"},"headers":{"Range":"bytes=2-5"}}`), true); status != nativebridge.OK || string(got) != "2345" {
		t.Fatalf("range: status %d %q", status, got)
	}
	if got, status := readMediaBody(c, []byte(`{"path":{"id":"ast_x"}}`), true); status != nativebridge.Failed || !strings.Contains(string(got), `"code":"invalid_request"`) {
		t.Fatalf("bad request: status %d %s", status, got)
	}
	if got, status := readMediaBody(c, nil, false); status != nativebridge.Failed || !strings.Contains(string(got), `"code":"invalid_request"`) {
		t.Fatalf("oversized input: status %d %s", status, got)
	}
}

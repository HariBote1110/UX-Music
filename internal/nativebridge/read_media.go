package nativebridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"
)

// MaxReadMediaBytes bounds the bytes one synchronous readMedia call may return.
const MaxReadMediaBytes = 32 << 20

var errReadMediaTooLarge = errors.New("readMedia exceeds the synchronous byte limit")

// SetByteSource installs the byte source that ReadMedia reads from.
func (c *Core) SetByteSource(src apihttp.ByteSource) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.options.Bytes = src
}

// ReadMedia serves the readMedia operation for the native byte adapter. The
// request is a ReadMediaRequest. It runs through the dispatcher as the local
// bridge principal, so authorisation and validation match invoke. It returns the
// whole rendition, or the single range named by headers.Range. Conditional
// headers are not forwarded.
func (c *Core) ReadMedia(ctx context.Context, request []byte) ([]byte, *apicore.APIError) {
	c.mu.Lock()
	src := c.options.Bytes
	c.mu.Unlock()
	if src == nil {
		return nil, apicore.DependencyUnavailable()
	}
	var mu sync.Mutex
	var out []byte
	complete := func(ctx context.Context, r *apicore.Request) (apicore.Result, error) {
		var in apitypes.ReadMediaRequest
		if err := json.Unmarshal(r.Input, &in); err != nil {
			return apicore.Result{}, apicore.InvalidRequest()
		}
		rendition, err := src.Open(ctx, r)
		// Close is released even when Open also reports an error: a source
		// may hand back a usable rendition alongside the failure.
		if rendition.Close != nil {
			defer rendition.Close()
		}
		if err != nil {
			return apicore.Result{}, err
		}
		if rendition.Content == nil {
			return apicore.Result{}, apicore.InternalError()
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
		if err != nil {
			return apicore.Result{}, apicore.InternalError()
		}
		// As the HTTP router does, a multi-range request is served as the whole rendition.
		if in.Headers != nil && in.Headers.Range != nil && !strings.Contains(*in.Headers.Range, ",") {
			req.Header.Set("Range", *in.Headers.Range)
		}
		w := &readMediaWriter{header: http.Header{}}
		if rendition.ContentType != "" {
			w.header.Set("Content-Type", rendition.ContentType)
		}
		http.ServeContent(w, req, "", rendition.ModTime, rendition.Content)
		if w.tooLarge {
			return apicore.Result{}, apicore.PayloadTooLarge()
		}
		switch w.status {
		case http.StatusOK, http.StatusPartialContent:
		case http.StatusRequestedRangeNotSatisfiable:
			return apicore.Result{}, apicore.RangeUnsatisfiable()
		default:
			return apicore.Result{}, apicore.InternalError()
		}
		mu.Lock()
		out = w.body.Bytes()
		mu.Unlock()
		headers := apitypes.MediaHeaders{Etag: rendition.ETag, ContentLength: strconv.Itoa(w.body.Len()), AcceptRanges: "bytes", ContentType: rendition.ContentType}
		return apicore.Result{Status: http.StatusOK, Body: headers}, nil
	}
	if _, aerr := c.dispatcher.InvokeWithCompletion(ctx, apicore.Request{OperationID: "readMedia", Input: request, Transport: "bridge", Principal: apicore.LocalPrincipal()}, complete); aerr != nil {
		return nil, aerr
	}
	mu.Lock()
	defer mu.Unlock()
	return out, nil
}

// readMediaWriter captures a ServeContent response and stops once the body
// would exceed MaxReadMediaBytes, so a large rendition is never fully read.
type readMediaWriter struct {
	header   http.Header
	status   int
	body     bytes.Buffer
	tooLarge bool
}

func (w *readMediaWriter) Header() http.Header { return w.header }
func (w *readMediaWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
}
func (w *readMediaWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if w.body.Len()+len(p) > MaxReadMediaBytes {
		w.tooLarge = true
		return 0, errReadMediaTooLarge
	}
	return w.body.Write(p)
}

package apihttp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
)

// Rendition owns an immutable, seekable representation. Close releases it.
type Rendition struct {
	Content     io.ReadSeeker
	ETag        string
	ModTime     time.Time
	ContentType string
	Close       func() error
}
type ByteSource interface {
	Open(context.Context, *apicore.Request) (Rendition, error)
}

// FrameReader returns one complete ADTS frame per call and observes cancellation.
type FrameReader interface {
	Next(context.Context) ([]byte, error)
	Close() error
}
type RelaySource interface {
	OpenRelay(context.Context, *apicore.Request) (FrameReader, error)
}

// Write receives canonical offset/size metadata in Request.Input. It must check
// ownership and offset atomically, and return the UploadOffset result DTO.
type UploadSink interface {
	Write(context.Context, *apicore.Request, io.Reader) (apicore.Result, error)
}

func (h *Router) serveMedia(w http.ResponseWriter, r *http.Request, req *apicore.Request, result apicore.Result) {
	if h.options.Bytes == nil {
		if req.OperationID == "inspectMedia" {
			h.mediaHeaders(w, r, result)
			return
		}
		writeFailure(w, r, apicore.DependencyUnavailable())
		return
	}
	media, e := h.options.Bytes.Open(r.Context(), req)
	if e != nil {
		writeFailure(w, r, apiError(e))
		return
	}
	if media.Close != nil {
		defer media.Close()
	}
	if media.Content == nil {
		writeFailure(w, r, apicore.InternalError())
		return
	}
	size, e := media.Content.Seek(0, io.SeekEnd)
	if e != nil {
		writeFailure(w, r, apicore.InternalError())
		return
	}
	if _, e = media.Content.Seek(0, io.SeekStart); e != nil {
		writeFailure(w, r, apicore.InternalError())
		return
	}
	w.Header().Set("ETag", media.ETag)
	w.Header().Set("Content-Type", media.ContentType)
	w.Header().Set("Accept-Ranges", "bytes")
	if strings.Contains(r.Header.Get("Range"), ",") {
		r = r.Clone(r.Context())
		r.Header = r.Header.Clone()
		r.Header.Del("Range")
	}
	http.ServeContent(&rangeWriter{ResponseWriter: w, request: r, etag: media.ETag, size: size}, r, "", media.ModTime, media.Content)
}
func (h *Router) mediaHeaders(w http.ResponseWriter, r *http.Request, result apicore.Result) {
	raw, e := json.Marshal(result.Body)
	if e != nil {
		writeFailure(w, r, apicore.InternalError())
		return
	}
	var headers apitypes.MediaHeaders
	if json.Unmarshal(raw, &headers) != nil || headers.Etag == "" {
		writeFailure(w, r, apicore.InternalError())
		return
	}
	w.Header().Set("ETag", headers.Etag)
	w.Header().Set("Content-Length", string(headers.ContentLength))
	w.Header().Set("Accept-Ranges", string(headers.AcceptRanges))
	w.Header().Set("Content-Type", headers.ContentType)
	status := result.Status
	if status == 0 {
		status = 200
	}
	w.WriteHeader(status)
}

// ServeContent's 416 is converted to the API failure contract, retaining validators.
type rangeWriter struct {
	http.ResponseWriter
	request *http.Request
	etag    string
	size    int64
	failed  bool
}

func (w *rangeWriter) WriteHeader(status int) {
	if status == 416 {
		w.failed = true
		w.Header().Set("ETag", w.etag)
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Range", "bytes */"+strconv.FormatInt(w.size, 10))
		w.Header().Del("Content-Length")
		writeFailure(w.ResponseWriter, w.request, apicore.RangeUnsatisfiable())
		return
	}
	w.ResponseWriter.WriteHeader(status)
}
func (w *rangeWriter) Write(b []byte) (int, error) {
	if w.failed {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}
func (h *Router) serveRelay(w http.ResponseWriter, r *http.Request, req *apicore.Request) {
	if r.Header.Get("Range") != "" {
		writeFailure(w, r, apicore.RangeNotSupported())
		return
	}
	if h.options.Relay == nil {
		writeFailure(w, r, apicore.DependencyUnavailable())
		return
	}
	reader, e := h.options.Relay.OpenRelay(r.Context(), req)
	if e != nil {
		writeFailure(w, r, apiError(e))
		return
	}
	defer reader.Close()
	w.Header().Set("Content-Type", "audio/aac")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Accept-Ranges", "none")
	c := http.NewResponseController(w)
	if c.Flush() != nil {
		return
	}
	for {
		frame, e := reader.Next(r.Context())
		if errors.Is(e, io.EOF) {
			return
		}
		if e == nil && frame == nil {
			e = errors.New("relay reader returned no frame")
		}
		if e != nil {
			// The response is already committed, so a clean chunked
			// termination would make a truncated stream look complete.
			// Abort the connection instead — unless the client itself
			// went away, in which case nothing can be signalled.
			if r.Context().Err() != nil {
				return
			}
			if h.options.Logger != nil {
				h.options.Logger.Error("relay stream failed mid-response", "detail", e)
			}
			panic(http.ErrAbortHandler)
		}
		if _, e = w.Write(frame); e != nil {
			return
		}
		if c.Flush() != nil {
			return
		}
	}
}

// injectRelayLease merges the lease carried by a stream descriptor into the
// request input's query object, preserving any other query parameters. A
// descriptor URL without a lease leaves the input unchanged.
func injectRelayLease(input json.RawMessage, leaseURL string) (json.RawMessage, error) {
	u, err := url.Parse(leaseURL)
	if err != nil {
		return nil, err
	}
	lease := u.Query().Get("lease")
	if lease == "" {
		return input, nil
	}
	var object map[string]any
	if err := json.Unmarshal(input, &object); err != nil {
		return nil, err
	}
	if object == nil {
		object = map[string]any{}
	}
	query, _ := object["query"].(map[string]any)
	if query == nil {
		query = map[string]any{}
	}
	query["lease"] = lease
	object["query"] = query
	return json.Marshal(object)
}

type uploadTransferKey struct{}

// WithUploadTransfer marks an invocation whose completion owns a binary body.
func WithUploadTransfer(ctx context.Context) context.Context {
	return context.WithValue(ctx, uploadTransferKey{}, true)
}
func HasUploadTransfer(ctx context.Context) bool {
	v, _ := ctx.Value(uploadTransferKey{}).(bool)
	return v
}

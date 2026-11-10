// Package apihttp adapts contract operations to HTTP without application logic.
package apihttp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"net/url"
	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
)

type RouterOptions struct {
	Dispatcher        *apicore.Dispatcher
	Context           func(context.Context, *http.Request) context.Context
	Lifetime          context.Context
	Verifier          CredentialVerifier
	Leases            LeaseVerifier
	Events            EventSource
	Bytes             ByteSource
	Relay             RelaySource
	Uploads           UploadSink
	Clock             func() time.Time
	Logger            *slog.Logger
	HeartbeatInterval time.Duration
}
type route struct {
	registry.Operation
	parameters openapi3.Parameters
	jsonBody   bool
	lease      bool
}
type Router struct {
	options   RouterOptions
	mux       *http.ServeMux
	paths     *http.ServeMux
	routes    []string
	maxJSON   int64
	transport registry.Transport
}

func NewRouter(o RouterOptions) (http.Handler, error) { return newRouter(o, registry.LAN) }

// NewBridgeRouter is for a peer-authenticated local listener only.
func NewBridgeRouter(o RouterOptions) (http.Handler, error) { return newRouter(o, registry.Bridge) }
func newRouter(o RouterOptions, transport registry.Transport) (http.Handler, error) {
	if o.Dispatcher == nil {
		return nil, errors.New("dispatcher required")
	}
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.HeartbeatInterval <= 0 {
		o.HeartbeatInterval = 15 * time.Second
	}
	doc, e := openapi3.NewLoader().LoadFromData(registry.Spec)
	if e != nil {
		return nil, e
	}
	limits := doc.Components.Schemas["Limits"].Value.Properties["maxJsonBytes"].Value.Enum
	if len(limits) != 1 {
		return nil, errors.New("missing JSON size limit")
	}
	n, e := strconv.ParseFloat(fmt.Sprint(limits[0]), 64)
	if e != nil {
		return nil, e
	}
	h := &Router{options: o, mux: http.NewServeMux(), paths: http.NewServeMux(), maxJSON: int64(n), transport: transport}
	allowed := map[string][]string{}
	for _, op := range registry.Operations {
		if !slices.Contains(op.Transports, transport) {
			continue
		}
		p := doc.Paths.Value(op.Path)
		source := p.GetOperation(op.Method)
		r := route{Operation: op, parameters: append(append(openapi3.Parameters{}, p.Parameters...), source.Parameters...)}
		if source.RequestBody != nil {
			r.jsonBody = source.RequestBody.Value.Content["application/json"] != nil
		}
		for _, param := range r.parameters {
			if param.Value.In == "query" && param.Value.Name == "lease" {
				r.lease = true
			}
		}
		pattern := op.Method + " " + op.Path
		h.routes = append(h.routes, pattern)
		allowed[op.Path] = append(allowed[op.Path], op.Method)
		h.mux.HandleFunc(pattern, func(w http.ResponseWriter, req *http.Request) {
			if req.Method != r.Method {
				h.fallback(w, req)
				return
			}
			h.invoke(w, req, r)
		})
	}
	for path, methods := range allowed {
		slices.Sort(methods)
		allow := strings.Join(methods, ", ")
		h.paths.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Allow", allow)
			writeFailure(w, r, apicore.MethodNotAllowed())
		})
	}
	h.paths.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { writeFailure(w, r, apicore.NotFound()) })
	h.mux.HandleFunc("/", h.fallback)
	return h, nil
}
func (h *Router) Routes() []string                                 { return slices.Clone(h.routes) }
func (h *Router) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }
func (h *Router) fallback(w http.ResponseWriter, r *http.Request)  { h.paths.ServeHTTP(w, r) }

// WriteNotFound writes the contract not_found failure. The LAN listener uses it for
// operations that this transport does not expose (for example local-only operations).
func WriteNotFound(w http.ResponseWriter, r *http.Request) {
	writeFailure(w, r, apicore.NotFound())
}

func writeFailure(w http.ResponseWriter, r *http.Request, e *apicore.APIError) {
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(e.RetryAfter.Seconds()))))
	}
	status := e.HTTPStatus()
	if status < 400 {
		status = 500
	}
	writeJSON(w, status, e.ToDTO(r.Header.Get("X-Request-Id")))
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	raw, e := json.Marshal(v)
	if e != nil {
		status = 500
		raw, _ = json.Marshal(apicore.InternalError().ToDTO(""))
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(raw, '\n'))
}
func apiError(e error) *apicore.APIError {
	var a *apicore.APIError
	if errors.As(e, &a) {
		return a
	}
	return apicore.InternalError()
}
func (h *Router) invoke(w http.ResponseWriter, r *http.Request, op route) {
	in, e := h.input(w, r, op)
	if e != nil {
		writeFailure(w, r, e)
		return
	}
	req := apicore.Request{OperationID: op.ID, Transport: h.transport, RequestID: r.Header.Get("X-Request-Id"), Input: in}
	parent := r.Context()
	if h.options.Context != nil {
		parent = h.options.Context(parent, r)
	}
	ctx, cancel := context.WithCancel(parent)
	if h.options.Lifetime != nil {
		if h.options.Lifetime.Err() != nil {
			cancel()
		}
		stop := context.AfterFunc(h.options.Lifetime, cancel)
		defer stop()
	}
	defer cancel()
	r = r.WithContext(ctx)
	grant, err := h.principal(ctx, r, &req, op)
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	req.Principal = grant.Principal
	if !grant.ExpiresAt.IsZero() {
		remaining := grant.ExpiresAt.Sub(h.options.Clock())
		if remaining <= 0 {
			writeFailure(w, r, apicore.CredentialExpired())
			return
		}
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, remaining)
		defer stop()
		r = r.WithContext(ctx)
	}
	if op.ID == "writeUpload" {
		ctx = WithUploadTransfer(ctx)
	}
	// Interrupt blocked stream writes on cancellation or lease invalidation.
	exited := make(chan struct{})
	finished := make(chan struct{})
	defer func() { close(finished); <-exited }()
	go func() {
		defer close(exited)
		select {
		case <-ctx.Done():
		case <-grant.Done:
			cancel()
		case <-finished:
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now())
	}()
	var complete apicore.Handler
	if op.ID == "writeUpload" {
		complete = func(ctx context.Context, request *apicore.Request) (apicore.Result, error) {
			if h.options.Uploads == nil {
				return apicore.Result{}, apicore.DependencyUnavailable()
			}
			return h.options.Uploads.Write(ctx, request, r.Body)
		}
	}
	result, a := h.options.Dispatcher.InvokeWithCompletion(ctx, req, complete)
	if a != nil {
		writeFailure(w, r, a)
		return
	}
	switch {
	case op.CallClass == registry.Subscription:
		h.serveEvents(w, r, &req)
	case op.ID == "readMedia" || op.ID == "inspectMedia":
		h.serveMedia(w, r, &req, result)
	case op.ID == "readRelay":
		if !r.URL.Query().Has("lease") {
			if descriptor, ok := result.Body.(apitypes.RelayStreamDescriptor); ok && descriptor.Lease != nil {
				var input map[string]any
				_ = json.Unmarshal(req.Input, &input)
				u, err := url.Parse(descriptor.Lease.Url)
				if err != nil {
					writeFailure(w, r, apicore.InternalError())
					return
				}
				input["query"] = map[string]any{"lease": u.Query().Get("lease")}
				req.Input, _ = json.Marshal(input)
			}
		}
		h.serveRelay(w, r, &req)
	default:
		status := result.Status
		if status == 0 {
			status = op.SuccessStatus
		}
		writeJSON(w, status, result.Body)
	}
}

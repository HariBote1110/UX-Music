package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/getkin/kin-openapi/openapi3"
	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"
)

// Runtime-owned operations use the same registry transport, principal and
// headless checks as facade operations. This table is immutable after startup.
type runtimeCapabilities struct {
	apicore.CapabilityProvider
	handlers map[string]apicore.Handler
}

func (p runtimeCapabilities) OperationAvailability(id string) (bool, string) {
	if p.handlers[id] != nil {
		return true, ""
	}
	return p.CapabilityProvider.OperationAvailability(id)
}

func (r *APIRuntime) newDispatcher(o APIRuntimeOptions) (*apicore.Dispatcher, error) {
	// RegisterAll owns a fixed capabilities handler. Keep it on a private
	// dispatcher and delegate ordinary operations through its response validator.
	// The shared transport dispatcher owns capabilities and stream hand-offs.
	facadeDispatcher, err := apicore.NewDispatcher(apicore.Options{Capabilities: r.Facade, ValidateResponses: true, Headless: o.Headless, Clock: o.Clock})
	if err != nil {
		return nil, err
	}
	if err = r.Facade.RegisterAll(facadeDispatcher); err != nil {
		return nil, err
	}
	spec, err := openapi3.NewLoader().LoadFromData(registry.Spec)
	if err != nil {
		return nil, err
	}
	handlers := map[string]apicore.Handler{"subscribeEvents": r.openSubscription, "readMedia": r.readMedia, "readRelay": r.readRelay, "writeUpload": func(ctx context.Context, request *apicore.Request) (apicore.Result, error) {
		if !apihttp.HasUploadTransfer(ctx) {
			return apicore.Result{}, apicore.InvalidRequest()
		}
		return apicore.Result{Status: 200}, nil
	}}
	provider := runtimeCapabilities{CapabilityProvider: r.Facade, handlers: handlers}
	handlers["getCapabilities"] = func(ctx context.Context, request *apicore.Request) (apicore.Result, error) {
		snap, err := r.repo.Snapshot(ctx)
		if err != nil {
			return apicore.Result{}, err
		}
		defer snap.Close()
		capabilities := apicore.BuildCapabilities(r.Dispatcher, provider, snap.Revision(), *request)
		if err = snap.Err(); err != nil {
			return apicore.Result{}, err
		}
		raw, err := json.Marshal(capabilities)
		if err != nil {
			return apicore.Result{}, err
		}
		var value any
		if err = json.Unmarshal(raw, &value); err != nil {
			return apicore.Result{}, err
		}
		if err = spec.Components.Schemas["Capabilities"].Value.VisitJSON(value); err != nil {
			return apicore.Result{}, err
		}
		return apicore.Result{Status: 200, Body: capabilities}, nil
	}
	// The outer dispatcher alone wraps and validates JSON success envelopes.
	// Stream acknowledgements bypass this validation; the broker validates frames.
	dispatcher, err := apicore.NewDispatcher(apicore.Options{Capabilities: provider, Envelope: runtimeEnvelopeSource{r}, ValidateResponses: true, Headless: o.Headless, Clock: o.Clock})
	if err != nil {
		return nil, err
	}
	for _, id := range r.Facade.RegisteredOperations() {
		if handlers[id] != nil {
			continue
		}
		if err = dispatcher.Register(id, func(ctx context.Context, request *apicore.Request) (apicore.Result, error) {
			result, failure := facadeDispatcher.Invoke(ctx, *request)
			if failure != nil {
				return apicore.Result{}, failure
			}
			return result, nil
		}); err != nil {
			return nil, err
		}
	}
	for id, handler := range handlers {
		if err = dispatcher.Register(id, handler); err != nil {
			return nil, err
		}
	}
	return dispatcher, nil
}

type runtimeHTTPSubscription struct{}

// Local IPC uses apihttp's SSE hand-off despite having the bridge principal.
func runtimeIPCHandler(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		handler.ServeHTTP(w, request.WithContext(context.WithValue(request.Context(), runtimeHTTPSubscription{}, true)))
	})
}
func (r *APIRuntime) openSubscription(ctx context.Context, request *apicore.Request) (apicore.Result, error) {
	switch request.Transport {
	case registry.LAN:
		return apicore.Result{Status: 200}, nil
	case registry.Bridge:
		if httpSubscription, _ := ctx.Value(runtimeHTTPSubscription{}).(bool); httpSubscription {
			return apicore.Result{Status: 200}, nil
		}
		core := r.NativeBridge()
		if core == nil {
			return apicore.Result{}, apicore.Cancelled()
		}
		return core.OpenSubscription(ctx, request)
	case registry.Wails:
		r.mu.Lock()
		facade := r.wails
		r.mu.Unlock()
		if facade == nil {
			return apicore.Result{}, apicore.CapabilityUnavailable()
		}
		input, err := apicore.DecodeInput[apitypes.SubscribeEventsRequest](request)
		if err != nil {
			return apicore.Result{}, apicore.InvalidRequest()
		}
		raw, err := json.Marshal(input.Query)
		if err != nil {
			return apicore.Result{}, err
		}
		id, err := facade.Subscribe(r.ctx, string(raw))
		if err == nil && ctx.Err() != nil {
			_ = facade.Unsubscribe(id)
			return apicore.Result{}, apicore.Cancelled()
		}
		return apicore.Result{Status: 200, Body: id}, err
	default:
		return apicore.Result{}, apicore.NotFound()
	}
}

type runtimeEnvelopeSource struct{ runtime *APIRuntime }

func (s runtimeEnvelopeSource) Watermark(context.Context) (string, error) {
	return s.runtime.Broker.Watermark(), nil
}
func (s runtimeEnvelopeSource) SnapshotCursor(ctx context.Context) (string, error) {
	snap, err := s.runtime.repo.Snapshot(ctx)
	if err != nil {
		return "", err
	}
	revision := snap.Revision()
	if err = errors.Join(snap.Err(), snap.Close()); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString([]byte("r1:" + revision)), nil
}

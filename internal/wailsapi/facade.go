package wailsapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"ux-music-sidecar/internal/apihttp"

	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/nativebridge"
)

// Emitter is implemented by the host using runtime.EventsEmit.
type Emitter interface {
	Emit(context.Context, string, ...any)
}
type Facade struct {
	lifetime   context.Context
	uploads    apihttp.UploadSink
	dispatcher *apicore.Dispatcher
	source     nativebridge.EventSource
	emitter    Emitter
	mu         sync.Mutex
	subs       map[string]nativebridge.Subscription
	next       atomic.Uint64
}

func New(d *apicore.Dispatcher, s nativebridge.EventSource, e Emitter, uploads ...apihttp.UploadSink) *Facade {
	var sink apihttp.UploadSink
	if len(uploads) > 0 {
		sink = uploads[0]
	}
	return &Facade{lifetime: context.Background(), uploads: sink, dispatcher: d, source: s, emitter: e, subs: map[string]nativebridge.Subscription{}}
}

// NewWithLifetime binds request cancellation to the runtime owner.
func NewWithLifetime(ctx context.Context, d *apicore.Dispatcher, s nativebridge.EventSource, e Emitter, uploads ...apihttp.UploadSink) *Facade {
	f := New(d, s, e, uploads...)
	f.lifetime = ctx
	return f
}
func (f *Facade) requestContext(ctx context.Context) (context.Context, func()) {
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(f.lifetime, cancel)
	if f.lifetime.Err() != nil {
		cancel()
	}
	return child, func() { stop(); cancel() }
}

func (f *Facade) Invoke(ctx context.Context, requestJSON string) (string, error) {
	ctx, finish := f.requestContext(ctx)
	defer finish()
	r, e := nativebridge.DecodeRequest([]byte(requestJSON))
	if e != nil {
		return "", e
	}
	result, apiErr := f.dispatcher.Invoke(ctx, apicore.Request{RequestID: r.RequestID, OperationID: r.OperationID, Input: r.Input, Transport: "wails", Principal: apicore.LocalPrincipal()})
	b, _ := nativebridge.EncodeCompletion(r.RequestID, result, apiErr)
	return string(b), nil
}

// InvokeUpload keeps binary bytes outside the JSON contract request.
func (f *Facade) InvokeUpload(ctx context.Context, requestJSON string, body []byte) (string, error) {
	ctx, finish := f.requestContext(ctx)
	defer finish()
	r, e := nativebridge.DecodeRequest([]byte(requestJSON))
	if e != nil {
		return "", e
	}
	if r.OperationID != "writeUpload" || f.uploads == nil {
		return "", apicore.InvalidRequest()
	}
	result, apiErr := f.dispatcher.InvokeWithCompletion(apihttp.WithUploadTransfer(ctx), apicore.Request{RequestID: r.RequestID, OperationID: r.OperationID, Input: r.Input, Transport: "wails", Principal: apicore.LocalPrincipal()}, func(ctx context.Context, req *apicore.Request) (apicore.Result, error) {
		return f.uploads.Write(ctx, req, bytes.NewReader(body))
	})
	raw, _ := nativebridge.EncodeCompletion(r.RequestID, result, apiErr)
	return string(raw), nil
}
func (f *Facade) Subscribe(ctx context.Context, requestJSON string) (string, error) {
	if f.source == nil || f.emitter == nil {
		return "", apicore.CapabilityUnavailable()
	}
	r, e := nativebridge.DecodeSubscription([]byte(requestJSON))
	if e != nil {
		return "", e
	}
	sub, e := f.source.Subscribe(ctx, r)
	if e != nil {
		return "", e
	}
	id := fmt.Sprint(f.next.Add(1))
	f.mu.Lock()
	f.subs[id] = sub
	f.mu.Unlock()
	// The subscription outlives this call, so its goroutine runs on the
	// facade lifetime, not the caller's context: a request-scoped caller
	// context would cancel Next as soon as Subscribe returns and silently
	// drop every event. The lifetime ending still terminates the loop.
	go func() {
		defer func() { sub.Close(); f.mu.Lock(); delete(f.subs, id); f.mu.Unlock() }()
		ctx, stop := context.WithCancel(f.lifetime)
		defer stop()
		for {
			frame, e := sub.Next(ctx)
			if e != nil {
				f.emitter.Emit(ctx, id, map[string]any{"action": "closed"})
				return
			}
			if frame.Error != nil {
				b, _ := json.Marshal(frame.Error.ToDTO(""))
				f.emitter.Emit(ctx, id, map[string]any{"action": "closed", "error": json.RawMessage(b)})
				return
			}
			f.emitter.Emit(ctx, id, frame.Envelope)
		}
	}()
	return id, nil
}
func (f *Facade) Unsubscribe(id string) error {
	f.mu.Lock()
	sub := f.subs[id]
	f.mu.Unlock()
	if sub != nil {
		sub.Close()
	}
	return nil
}
func (f *Facade) CancelRequest(requestID string) bool {
	return f.dispatcher.Cancel(apicore.LocalPrincipal(), requestID)
}

package wailsapi

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"

	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/nativebridge"
)

// Emitter is implemented by the host using runtime.EventsEmit.
type Emitter interface {
	Emit(context.Context, string, ...any)
}
type Facade struct {
	dispatcher *apicore.Dispatcher
	source     nativebridge.EventSource
	emitter    Emitter
	mu         sync.Mutex
	subs       map[string]nativebridge.Subscription
	next       atomic.Uint64
}

func New(d *apicore.Dispatcher, s nativebridge.EventSource, e Emitter) *Facade {
	return &Facade{dispatcher: d, source: s, emitter: e, subs: map[string]nativebridge.Subscription{}}
}
func (f *Facade) Invoke(ctx context.Context, requestJSON string) (string, error) {
	r, e := nativebridge.DecodeRequest([]byte(requestJSON))
	if e != nil {
		return "", e
	}
	result, apiErr := f.dispatcher.Invoke(ctx, apicore.Request{RequestID: r.RequestID, OperationID: r.OperationID, Input: r.Input, Transport: "wails", Principal: apicore.LocalPrincipal()})
	b, _ := nativebridge.EncodeCompletion(r.RequestID, result, apiErr)
	return string(b), nil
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
	go func() {
		defer func() { sub.Close(); f.mu.Lock(); delete(f.subs, id); f.mu.Unlock() }()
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

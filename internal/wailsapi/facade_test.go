package wailsapi

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"testing"
	"time"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/events"
	"ux-music-sidecar/internal/nativebridge"
)

func TestTransportMethods(t *testing.T) {
	typ := reflect.TypeOf(&Facade{})
	want := []string{"CancelRequest", "Invoke", "InvokeUpload", "Subscribe", "Unsubscribe"}
	if typ.NumMethod() != len(want) {
		t.Fatal(typ.NumMethod())
	}
	for i, n := range want {
		if typ.Method(i).Name != n {
			t.Fatal(typ.Method(i).Name)
		}
	}
}
func TestRegistryDispatch(t *testing.T) {
	d, e := apicore.NewDispatcher(apicore.Options{})
	if e != nil {
		t.Fatal(e)
	}
	d.Register("getIdentity", func(context.Context, *apicore.Request) (apicore.Result, error) {
		return apicore.Result{Status: 200, Body: map[string]any{"value": 1}}, nil
	})
	f := New(d, nil, nil)
	for _, op := range []string{"getIdentity", "redeemPairingInvitation", "unknown"} {
		r, e := d.Invoke(context.Background(), apicore.Request{RequestID: "id", OperationID: op, Input: json.RawMessage(`{}`), Transport: "wails", Principal: apicore.LocalPrincipal()})
		want, _ := nativebridge.EncodeCompletion("id", r, e)
		b, err := f.Invoke(context.Background(), `{"requestId":"id","operationId":"`+op+`","input":{}}`)
		if err != nil || b != string(want) {
			t.Fatalf("%s %v want %s", b, err, want)
		}
	}
}

func TestCancellation(t *testing.T) {
	d, e := apicore.NewDispatcher(apicore.Options{})
	if e != nil {
		t.Fatal(e)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	d.Register("getIdentity", func(ctx context.Context, r *apicore.Request) (apicore.Result, error) {
		close(entered)
		<-release
		return apicore.Result{Status: 200}, nil
	})
	f := New(d, nil, nil)
	done := make(chan string, 1)
	go func() {
		b, _ := f.Invoke(context.Background(), `{"requestId":"cancel","operationId":"getIdentity","input":{}}`)
		done <- b
	}()
	<-entered
	if !f.CancelRequest("cancel") {
		t.Fatal("cancel")
	}
	b := <-done
	var v struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	json.Unmarshal([]byte(b), &v)
	if v.Error.Code != "cancelled" {
		t.Fatal(b)
	}
	if f.CancelRequest("cancel") {
		t.Fatal("late cancellation")
	}
	close(release)
}

type envelopeSource struct{}

func (envelopeSource) Watermark(context.Context) (string, error)      { return "3", nil }
func (envelopeSource) SnapshotCursor(context.Context) (string, error) { return "snapshot", nil }

func TestEnvelopeCompletion(t *testing.T) {
	d, err := apicore.NewDispatcher(apicore.Options{Envelope: envelopeSource{}})
	if err != nil {
		t.Fatal(err)
	}
	if err = d.Register("getIdentity", func(context.Context, *apicore.Request) (apicore.Result, error) {
		return apicore.Result{Status: 200, Body: map[string]string{"value": "identity"}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	f := New(d, nil, nil)
	got, err := f.Invoke(context.Background(), `{"requestId":"wails-id","operationId":"getIdentity","input":{}}`)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"requestId":"wails-id","ok":true,"status":200,"result":{"apiMajor":1,"requestId":"wails-id","operation":"getIdentity","result":{"value":"identity"},"snapshotCursor":"snapshot","eventWatermark":"3"}}`
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestRuntimeLifetimeCancelsWailsInvocation(t *testing.T) {
	d, err := apicore.NewDispatcher(apicore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	exited := make(chan struct{})
	d.Register("getIdentity", func(ctx context.Context, _ *apicore.Request) (apicore.Result, error) {
		close(entered)
		<-ctx.Done()
		close(exited)
		return apicore.Result{}, ctx.Err()
	})
	lifetime, stop := context.WithCancel(context.Background())
	defer stop()
	f := NewWithLifetime(lifetime, d, nil, nil)
	done := make(chan string, 1)
	go func() {
		result, _ := f.Invoke(context.Background(), `{"requestId":"lifetime","operationId":"getIdentity","input":{}}`)
		done <- result
	}()
	<-entered
	stop()
	result := <-done
	var v struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(result), &v) != nil || v.Error.Code != "cancelled" {
		t.Fatal(result)
	}
	<-exited
}

type lifetimeFakeSub struct {
	ctxs chan context.Context
	done chan struct{}
	once sync.Once
}

func (s *lifetimeFakeSub) Next(ctx context.Context) (events.Frame, error) {
	s.ctxs <- ctx
	<-ctx.Done()
	return events.Frame{}, ctx.Err()
}
func (s *lifetimeFakeSub) Close()                { s.once.Do(func() { close(s.done) }) }
func (s *lifetimeFakeSub) Done() <-chan struct{} { return s.done }
func (s *lifetimeFakeSub) Cursor() string        { return "" }

type lifetimeFakeSource struct{ sub nativebridge.Subscription }

func (s lifetimeFakeSource) Subscribe(context.Context, events.SubscribeRequest) (nativebridge.Subscription, error) {
	return s.sub, nil
}

type lifetimeFakeEmitter struct {
	closed chan struct{}
	once   sync.Once
}

func (e *lifetimeFakeEmitter) Emit(_ context.Context, _ string, args ...any) {
	for _, a := range args {
		if m, ok := a.(map[string]any); ok && m["action"] == "closed" {
			e.once.Do(func() { close(e.closed) })
		}
	}
}

func TestSubscribeOutlivesCallerContext(t *testing.T) {
	d, err := apicore.NewDispatcher(apicore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	sub := &lifetimeFakeSub{ctxs: make(chan context.Context, 1), done: make(chan struct{})}
	emitter := &lifetimeFakeEmitter{closed: make(chan struct{})}
	lifetime, endLifetime := context.WithCancel(context.Background())
	f := NewWithLifetime(lifetime, d, lifetimeFakeSource{sub: sub}, emitter)
	caller, cancelCaller := context.WithCancel(context.Background())
	id, err := f.Subscribe(caller, `{"topics":["library"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if id == "" {
		t.Fatal("empty subscription id")
	}
	nextCtx := <-sub.ctxs
	cancelCaller()
	if err := nextCtx.Err(); err != nil {
		t.Fatalf("subscription context died with the caller context: %v", err)
	}
	endLifetime()
	select {
	case <-emitter.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("subscription did not close when the facade lifetime ended")
	}
}

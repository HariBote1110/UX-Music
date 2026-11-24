package nativebridge

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
	"ux-music-sidecar/internal/apicore"
)

func testRegistry(t *testing.T, h apicore.Handler) *apicore.Dispatcher {
	t.Helper()
	d, e := apicore.NewDispatcher(apicore.Options{})
	if e != nil {
		t.Fatal(e)
	}
	if e = d.Register("getIdentity", h); e != nil {
		t.Fatal(e)
	}
	return d
}
func wire(id, op string) []byte {
	return []byte(fmt.Sprintf(`{"requestId":%q,"operationId":%q,"input":{}}`, id, op))
}
func receive(t *testing.T, ch <-chan []byte) []byte {
	t.Helper()
	select {
	case b := <-ch:
		return b
	case <-time.After(3 * time.Second):
		t.Fatal("completion timeout")
		return nil
	}
}
func TestRegistryDispatch(t *testing.T) {
	for _, failure := range []bool{false, true} {
		d := testRegistry(t, func(context.Context, *apicore.Request) (apicore.Result, error) {
			if failure {
				return apicore.Result{}, apicore.ResourceBusy()
			}
			return apicore.Result{Status: 200, Body: map[string]any{"value": "registry"}}, nil
		})
		ch := make(chan []byte, 4)
		c := NewCore(d, nil, Options{Completion: func(_ uint64, _ int32, b []byte) { ch <- b }})
		for i, op := range []string{"getIdentity", "redeemPairingInvitation"} {
			id := fmt.Sprint(i)
			r, e := d.Invoke(context.Background(), apicore.Request{RequestID: id, OperationID: op, Input: json.RawMessage(`{}`), Transport: "bridge", Principal: apicore.LocalPrincipal()})
			if rc := c.Invoke(wire(id, op), uint64(i)); rc != OK {
				t.Fatal(rc)
			}
			want, _ := EncodeCompletion(id, r, e)
			if got := receive(t, ch); string(got) != string(want) {
				t.Fatalf("got %s want %s", got, want)
			}
		}
		c.Shutdown(time.Second)
	}
}
func TestCancellation(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	ch := make(chan []byte, 3)
	d := testRegistry(t, func(context.Context, *apicore.Request) (apicore.Result, error) {
		close(entered)
		<-release
		return apicore.Result{Status: 200}, nil
	})
	c := NewCore(d, nil, Options{Completion: func(_ uint64, _ int32, b []byte) { ch <- b }})
	defer c.Shutdown(time.Second)
	if c.Invoke(wire("cancel", "getIdentity"), 1) != OK {
		t.Fatal("invoke")
	}
	<-entered
	c.Cancel(1)
	if b := receive(t, ch); !containsCode(b, "cancelled") {
		t.Fatalf("%s", b)
	}
	c.Cancel(1)
	close(release)
	if c.Shutdown(time.Second) != OK {
		t.Fatal("shutdown")
	}
	if len(ch) != 0 {
		t.Fatal("duplicate completion")
	}
}
func containsCode(b []byte, code string) bool {
	var v struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(b, &v)
	return v.Error.Code == code
}
func TestCallbackBarrier(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var count atomic.Int32
	d := testRegistry(t, func(context.Context, *apicore.Request) (apicore.Result, error) {
		return apicore.Result{Status: 200}, nil
	})
	c := NewCore(d, nil, Options{Workers: 4, Capacity: 32, Completion: func(_ uint64, _ int32, _ []byte) {
		if count.Add(1) == 1 {
			close(entered)
			<-release
		}
	}})
	for i := 0; i < 100; i++ {
		rc := c.Invoke(wire(fmt.Sprint(i), "getIdentity"), uint64(i))
		if rc != OK && rc != RateLimited {
			t.Fatal(rc)
		}
	}
	<-entered
	done := make(chan int32, 1)
	go func() { done <- c.Shutdown(time.Millisecond) }()
	select {
	case <-done:
		t.Fatal("barrier returned during callback")
	case <-time.After(15 * time.Millisecond):
	}
	close(release)
	if rc := <-done; rc != TimedOut {
		t.Fatal(rc)
	}
	n := count.Load()
	time.Sleep(10 * time.Millisecond)
	if count.Load() != n {
		t.Fatal("late callback")
	}
	if c.Invoke(wire("late", "getIdentity"), 1000) != ShuttingDown {
		t.Fatal("accepted after shutdown")
	}
}
func TestDialogClose(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		d, e := apicore.NewDispatcher(apicore.Options{})
		if e != nil {
			t.Fatal(e)
		}
		actions := make(chan uint32, 4)
		ch := make(chan []byte, 1)
		c := NewCore(d, nil, Options{Completion: func(_ uint64, _ int32, b []byte) { ch <- b }, Dialog: func(_ uint64, a uint32, _ []byte) { actions <- a }})
		if e = d.Register("selectLocalFiles", func(ctx context.Context, r *apicore.Request) (apicore.Result, error) {
			b, e := c.RequestDialog(ctx, r.RequestID, r.Input)
			return apicore.Result{Status: 200, Body: b}, e
		}); e != nil {
			t.Fatal(e)
		}
		ms := 300000
		if timeout {
			ms = 10
		}
		b := []byte(fmt.Sprintf(`{"requestId":"dialog","operationId":"selectLocalFiles","input":{"body":{"kind":"file","purpose":"import","timeoutMilliseconds":%d}}}`, ms))
		if c.Invoke(b, 8) != OK {
			t.Fatal("invoke")
		}
		select {
		case a := <-actions:
			if a != DialogOpen {
				t.Fatal(a)
			}
		case b := <-ch:
			t.Fatalf("unexpected completion %s", b)
		case <-time.After(time.Second):
			t.Fatal("no dialog")
		}
		if !timeout {
			c.Cancel(8)
		}
		if a := <-actions; a != DialogClose {
			t.Fatal(a)
		}
		code := "cancelled"
		if timeout {
			code = "deadline_exceeded"
		}
		if b := receive(t, ch); !containsCode(b, code) {
			t.Fatalf("%s", b)
		}
		c.Shutdown(time.Second)
	}
	d, _ := apicore.NewDispatcher(apicore.Options{Headless: true})
	ch := make(chan []byte, 1)
	c := NewCore(d, nil, Options{Completion: func(_ uint64, _ int32, b []byte) { ch <- b }})
	c.Invoke(wire("headless", "selectLocalFiles"), 1)
	if b := receive(t, ch); !containsCode(b, "capability_unavailable") {
		t.Fatalf("%s", b)
	}
	c.Shutdown(time.Second)
}

func TestQueuedCancellationAndHandlerLifetime(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	ch := make(chan []byte, 3)
	d := testRegistry(t, func(context.Context, *apicore.Request) (apicore.Result, error) {
		return apicore.Result{Status: 200}, nil
	})
	c := NewCore(d, nil, Options{Workers: 1, Capacity: 1, Completion: func(h uint64, _ int32, b []byte) {
		ch <- b
		if h == 1 {
			close(entered)
			<-release
		}
	}})
	if c.Invoke(wire("one", "getIdentity"), 1) != OK {
		t.Fatal("invoke")
	}
	<-entered
	if c.Invoke(wire("two", "getIdentity"), 2) != OK {
		t.Fatal("queued")
	}
	if c.Invoke(wire("three", "getIdentity"), 3) != RateLimited {
		t.Fatal("capacity")
	}
	c.Cancel(2)
	c.SetCompletionHandler(nil)
	close(release)
	// The original callback is owned by both accepted calls even after replacement.
	receive(t, ch)
	if b := receive(t, ch); !containsCode(b, "cancelled") {
		t.Fatalf("%s", b)
	}
	c.Shutdown(time.Second)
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
	ch := make(chan []byte, 1)
	c := NewCore(d, nil, Options{Completion: func(_ uint64, _ int32, raw []byte) { ch <- raw }})
	defer c.Shutdown(time.Second)
	if status := c.Invoke(wire("bridge-id", "getIdentity"), 1); status != OK {
		t.Fatal(status)
	}
	got := receive(t, ch)
	want := `{"requestId":"bridge-id","ok":true,"status":200,"result":{"apiMajor":1,"requestId":"bridge-id","operation":"getIdentity","result":{"value":"identity"},"snapshotCursor":"snapshot","eventWatermark":"3"}}`
	if string(got) != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

// When the user's answer and a cancellation land in the same window,
// RequestDialog must return the answer: it was really given, and dropping
// it makes the host report a cancellation for a completed interaction.
func TestDialogResultBeatsSimultaneousCancel(t *testing.T) {
	d, e := apicore.NewDispatcher(apicore.Options{})
	if e != nil {
		t.Fatal(e)
	}
	type outcome struct {
		body string
		err  error
	}
	outcomes := make(chan outcome, 20)
	var c *Core
	c = NewCore(d, nil, Options{
		Completion: func(uint64, int32, []byte) {},
		Dialog: func(h uint64, a uint32, _ []byte) {
			if a != DialogOpen {
				return
			}
			if rc := c.DialogResult(h, []byte(`{"paths":["/tmp/a"]}`)); rc != OK {
				outcomes <- outcome{err: fmt.Errorf("dialog result rejected: %d", rc)}
				return
			}
			c.Cancel(h)
		},
	})
	if e = d.Register("selectLocalFiles", func(ctx context.Context, r *apicore.Request) (apicore.Result, error) {
		b, err := c.RequestDialog(ctx, r.RequestID, r.Input)
		outcomes <- outcome{string(b), err}
		return apicore.Result{Status: 200, Body: b}, err
	}); e != nil {
		t.Fatal(e)
	}
	for i := range 20 {
		id := fmt.Sprintf("dlg-%d", i)
		raw := []byte(fmt.Sprintf(`{"requestId":%q,"operationId":"selectLocalFiles","input":{"body":{"kind":"file","purpose":"import","timeoutMilliseconds":300000}}}`, id))
		if rc := c.Invoke(raw, uint64(100+i)); rc != OK {
			t.Fatal(rc)
		}
		select {
		case o := <-outcomes:
			if o.err != nil || o.body != `{"paths":["/tmp/a"]}` {
				t.Fatalf("iteration %d: body=%q err=%v", i, o.body, o.err)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("iteration %d: no dialog outcome", i)
		}
	}
	c.Shutdown(time.Second)
}

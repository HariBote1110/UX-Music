package apicore

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"ux-music-sidecar/api/generated/registry"
)

func emptyInputOperation(t *testing.T) registry.Operation {
	t.Helper()
	spec := doc(t)
	return selectOp(t, func(o registry.Operation) bool {
		return !o.GUIOnly && len(spec.Components.Schemas[o.RequestSchema].Value.Required) == 0
	})
}

func TestCallClassAlreadyCancelled(t *testing.T) {
	d := dispatcher(t, Options{})
	o := emptyInputOperation(t)
	called := make(chan struct{}, 1)
	register(t, d, o, func(context.Context, *Request) (Result, error) { called <- struct{}{}; return Result{}, nil })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, e := d.Invoke(ctx, request(o))
	code(t, e, "cancelled")
	// A pre-cancelled context must never start work.
	time.Sleep(10 * time.Millisecond)
	select {
	case <-called:
		t.Fatal("cancelled request reached handler")
	default:
	}
}

func TestRegistryConcurrentFlights(t *testing.T) {
	d := dispatcher(t, Options{})
	o := emptyInputOperation(t)
	register(t, d, o, func(ctx context.Context, _ *Request) (Result, error) {
		select {
		case <-ctx.Done():
			return Result{}, ctx.Err()
		default:
			return Result{Status: 200}, nil
		}
	})
	var wg sync.WaitGroup
	for i := range registry.Operations {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r := request(o)
			r.RequestID = fmt.Sprintf("flight-%d", i)
			_, e := d.Invoke(context.Background(), r)
			if e != nil {
				t.Errorf("%s: %v", r.RequestID, e)
			}
			if d.Cancel(r.Principal, r.RequestID) {
				t.Errorf("late cancel: %s", r.RequestID)
			}
		}(i)
	}
	wg.Wait()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.inFlight) != 0 {
		t.Fatal("in-flight entries leaked")
	}
}

func TestCallClassDuplicateAndUncooperativeHandler(t *testing.T) {
	d := dispatcher(t, Options{})
	o := emptyInputOperation(t)
	entered, release, exited := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer func() {
		close(release)
		select {
		case <-exited:
		case <-time.After(time.Second):
			t.Error("handler did not exit")
		}
	}()
	register(t, d, o, func(context.Context, *Request) (Result, error) {
		close(entered)
		<-release
		close(exited)
		return Result{}, nil
	})
	r := request(o)
	done := make(chan *APIError, 1)
	go func() { _, e := d.Invoke(context.Background(), r); done <- e }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("handler did not start")
	}
	_, e := d.Invoke(context.Background(), r)
	code(t, e, "resource_busy")
	if !d.Cancel(r.Principal, r.RequestID) {
		t.Fatal("cancel missed")
	}
	select {
	case e := <-done:
		code(t, e, "cancelled")
	case <-time.After(time.Second):
		t.Fatal("cancel waited for handler")
	}
	if d.Cancel(r.Principal, r.RequestID) {
		t.Fatal("late cancellation")
	}
}

func TestCallClassTimeoutNumberForms(t *testing.T) {
	d := dispatcher(t, Options{})
	o := selectOp(t, func(o registry.Operation) bool { return o.CallClass == registry.UserInteraction })
	for _, number := range []string{"1000", "1000.0", "1e3"} {
		input := map[string]any{"body": map[string]any{"timeoutMilliseconds": json.Number(number)}}
		if got := d.callDuration(d.operations[o.ID], input); got != time.Second {
			t.Errorf("%s: %v", number, got)
		}
	}
}

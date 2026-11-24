package apicore

import (
	"context"
	"encoding/hex"
	"reflect"
	"testing"
	"time"

	"ux-music-sidecar/api/generated/registry"
)

func concurrentCalls(t *testing.T, principals []Principal, requestID string) {
	t.Helper()
	d := dispatcher(t, Options{})
	o := selectOp(t, func(o registry.Operation) bool {
		return !o.GUIOnly && len(doc(t).Components.Schemas[o.RequestSchema].Value.Required) == 0 && authorise(Principal{}, d.operations[o.ID]) == nil
	})
	started := make(chan struct{}, len(principals))
	release := make(chan struct{})
	register(t, d, o, func(ctx context.Context, r *Request) (Result, error) {
		if r.RequestID != requestID {
			t.Errorf("request ID exposed internal value: %q", r.RequestID)
		}
		if r.Principal.Kind == Anonymous || r.Principal.Kind == "" {
			d.mu.Lock()
			count := len(d.inFlight)
			d.mu.Unlock()
			if count != 0 {
				t.Errorf("anonymous request registered: %d flights", count)
			}
			if d.Cancel(r.Principal, requestID) {
				t.Error("anonymous request was cancellable")
			}
		}
		started <- struct{}{}
		select {
		case <-release:
			return Result{Status: 200}, nil
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan *APIError, len(principals))
	for _, p := range principals {
		r := request(o)
		r.RequestID, r.Principal = requestID, p
		go func() { _, e := d.Invoke(ctx, r); done <- e }()
		select {
		case <-started:
		case e := <-done:
			t.Fatalf("concurrent request failed: %+v", e)
		case <-ctx.Done():
			t.Fatal("handler did not start")
		}
	}
	if requestID == "" {
		d.mu.Lock()
		keys := make([]flightKey, 0, len(d.inFlight))
		for key := range d.inFlight {
			keys = append(keys, key)
		}
		d.mu.Unlock()
		if len(keys) != len(principals) {
			t.Fatalf("internal IDs collided: %d flights", len(keys))
		}
		for _, key := range keys {
			id, err := hex.DecodeString(key.requestID)
			if err != nil || len(id) != 16 {
				t.Fatalf("invalid internal ID: %q", key.requestID)
			}
			if d.Cancel(principals[0], key.requestID) {
				t.Fatal("generated ID was cancellable")
			}
		}
		if d.Cancel(principals[0], "") {
			t.Fatal("empty ID was cancellable")
		}
	}
	// Each handler remains in flight until every request has entered.
	close(release)
	for range principals {
		select {
		case e := <-done:
			if e != nil {
				t.Fatalf("request failed: %+v", e)
			}
		case <-ctx.Done():
			t.Fatal("request did not complete")
		}
	}
}

func TestCallClassConcurrentEmptyRequestIDs(t *testing.T) {
	concurrentCalls(t, []Principal{LocalPrincipal(), LocalPrincipal(), LocalPrincipal()}, "")
}

func TestCallClassSameIDDifferentPrincipals(t *testing.T) {
	concurrentCalls(t, []Principal{
		LocalPrincipal(),
		DevicePrincipal("a", DefaultDeviceGrant()),
		DevicePrincipal("b", DefaultDeviceGrant()),
	}, "shared")
}

func TestCallClassAnonymousSameID(t *testing.T) {
	concurrentCalls(t, []Principal{{}, {Kind: Anonymous}}, "shared")
}

func TestCallClassCancelOwnerOnly(t *testing.T) {
	d := dispatcher(t, Options{})
	o := selectOp(t, func(o registry.Operation) bool {
		return !o.GUIOnly && len(doc(t).Components.Schemas[o.RequestSchema].Value.Required) == 0 && authorise(Principal{}, d.operations[o.ID]) == nil
	})
	started := make(chan struct{})
	register(t, d, o, func(ctx context.Context, _ *Request) (Result, error) {
		close(started)
		<-ctx.Done()
		return Result{}, ctx.Err()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	r := request(o)
	r.Principal = DevicePrincipal("a", DefaultDeviceGrant())
	done := make(chan *APIError, 1)
	go func() { _, e := d.Invoke(ctx, r); done <- e }()
	select {
	case <-started:
	case e := <-done:
		t.Fatalf("handler not reached: %+v", e)
	case <-ctx.Done():
		t.Fatal("handler did not start")
	}
	for _, p := range []Principal{DevicePrincipal("b", DefaultDeviceGrant()), LocalPrincipal(), {}, {Kind: Anonymous}} {
		if d.Cancel(p, r.RequestID) {
			t.Fatalf("non-owner cancelled request: %+v", p)
		}
	}
	if !d.Cancel(r.Principal, r.RequestID) {
		t.Fatal("owner cancellation missed")
	}
	select {
	case e := <-done:
		code(t, e, "cancelled")
	case <-ctx.Done():
		t.Fatal("owner cancellation did not complete")
	}
	if d.Cancel(r.Principal, r.RequestID) {
		t.Fatal("late cancellation")
	}
}

func TestCallClassFakeClockDeadline(t *testing.T) {
	for _, year := range []int{2000, 2100} {
		fakeNow := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
		t.Run(fakeNow.Format("2006"), func(t *testing.T) {
			d := dispatcher(t, Options{Clock: func() time.Time { return fakeNow }})
			o := selectOp(t, func(o registry.Operation) bool {
				body := doc(t).Components.Schemas[o.RequestSchema].Value.Properties["body"]
				return o.CallClass == registry.Command && !o.GUIOnly && body != nil && reflect.DeepEqual(body.Value.Required, []string{"id"})
			})
			d.deadlineOverride = func(time.Duration) time.Duration { return 50 * time.Millisecond }
			started := make(chan time.Duration, 1)
			register(t, d, o, func(ctx context.Context, _ *Request) (Result, error) {
				deadline, ok := ctx.Deadline()
				if !ok {
					t.Error("missing deadline")
				}
				started <- time.Until(deadline)
				<-ctx.Done()
				return Result{}, ctx.Err()
			})
			r := request(o)
			r.Input = sampleInput(t, o)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_, e := d.Invoke(ctx, r)
			code(t, e, "deadline_exceeded")
			select {
			case remaining := <-started:
				if remaining <= 0 || remaining > 50*time.Millisecond {
					t.Fatalf("timeout affected by fake clock: %v", remaining)
				}
			default:
				t.Fatal("fake clock prevented handler from starting")
			}
		})
	}
}

func TestTypedNilHandlerErrorIsNotSuccess(t *testing.T) {
	d := dispatcher(t, Options{})
	o := emptyInputOperation(t)
	register(t, d, o, func(context.Context, *Request) (Result, error) {
		var typed *APIError
		return Result{Status: 200}, typed
	})
	_, e := d.Invoke(context.Background(), request(o))
	code(t, e, "internal_error")
}

func TestParseContractSpecRejectsMissingSchemas(t *testing.T) {
	for _, spec := range []string{
		`{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{}}`,
		`{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{},"components":{"schemas":{}}}`,
		`{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{},"components":{"schemas":{"ErrorCode":{"type":"string","enum":["internal_error"]}}}}`,
	} {
		if _, err := parseContractSpec([]byte(spec)); err == nil {
			t.Fatalf("spec without required schemas accepted: %s", spec)
		}
	}
}

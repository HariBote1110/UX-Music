package apicore

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
)

func dispatcher(t *testing.T, opts Options) *Dispatcher {
	t.Helper()
	d, e := NewDispatcher(opts)
	if e != nil {
		t.Fatal(e)
	}
	return d
}
func selectOp(t *testing.T, pred func(registry.Operation) bool) registry.Operation {
	t.Helper()
	for _, o := range registry.Operations {
		if pred(o) {
			return o
		}
	}
	t.Fatal("no matching operation")
	return registry.Operation{}
}
func request(o registry.Operation) Request {
	return Request{RequestID: "test", OperationID: o.ID, Transport: o.Transports[0], Principal: LocalPrincipal(), Input: json.RawMessage(`{}`)}
}
func code(t *testing.T, e *APIError, want string) {
	t.Helper()
	if e == nil || e.Code != want {
		t.Fatalf("error=%+v, want %s", e, want)
	}
}
func register(t *testing.T, d *Dispatcher, o registry.Operation, h Handler) {
	t.Helper()
	if e := d.Register(o.ID, h); e != nil {
		t.Fatal(e)
	}
}
func noop(context.Context, *Request) (Result, error) {
	return Result{Status: 200, Body: map[string]any{}}, nil
}

var testDocument = sync.OnceValues(func() (*openapi3.T, error) {
	return openapi3.NewLoader().LoadFromData(registry.Spec)
})

func doc(t *testing.T) *openapi3.T {
	t.Helper()
	d, e := testDocument()
	if e != nil {
		t.Fatal(e)
	}
	return d
}

func TestRegistryAll(t *testing.T) {
	d := dispatcher(t, Options{})
	if len(d.operations) != len(registry.Operations) {
		t.Fatal("operation set differs")
	}
	for _, o := range registry.Operations {
		for _, tr := range o.Transports {
			r := request(o)
			r.Transport = tr
			_, e := d.Invoke(context.Background(), r)
			code(t, e, "capability_unavailable")
			details, ok := e.Details.(apitypes.CapabilityErrorDetails)
			if !ok || details.Reason != "notImplemented" {
				t.Fatalf("%s: %+v", o.ID, e)
			}
		}
	}
	if d.Register("unknown", noop) == nil {
		t.Fatal("unknown accepted")
	}
	o := registry.Operations[0]
	register(t, d, o, noop)
	if d.Register(o.ID, noop) == nil {
		t.Fatal("duplicate accepted")
	}
	_, e := d.Invoke(context.Background(), Request{OperationID: "unknown"})
	code(t, e, "not_found")
}
func TestPrincipalScopes(t *testing.T) {
	p := DevicePrincipal("device", ScopeSet{"library.write": {}, "local": {}, "devices.manage": {}})
	if p.Scopes.Has("local") || p.Scopes.Has("devices.manage") || !p.Scopes.Has("library.write") {
		t.Fatal(p)
	}
	grant := DefaultDeviceGrant()
	if !grant.Has("library.write") || grant.Has("local") || grant.Has("devices.manage") {
		t.Fatal(grant)
	}
	local := LocalPrincipal()
	for _, v := range doc(t).Components.Schemas["FeatureScope"].Value.Enum {
		if !local.Scopes.Has(v.(string)) {
			t.Fatal(v)
		}
	}
	d := dispatcher(t, Options{})
	o := selectOp(t, func(o registry.Operation) bool { return slices.Contains(o.Scopes, "local") })
	r := request(o)
	r.Transport = registry.Bridge
	r.Principal = p
	_, e := d.Invoke(context.Background(), r)
	code(t, e, "permission_denied")
	for _, pr := range []Principal{{}, p, local} {
		r.Transport = registry.LAN
		r.Principal = pr
		_, e = d.Invoke(context.Background(), r)
		code(t, e, "not_found")
	}
	o = selectOp(t, func(o registry.Operation) bool { return slices.Contains(o.Scopes, "authenticated") })
	r = request(o)
	r.Principal = Principal{}
	_, e = d.Invoke(context.Background(), r)
	code(t, e, "unauthenticated")
	for _, o := range registry.Operations {
		if !d.operations[o.ID].anyScope {
			continue
		}
		for _, s := range o.Scopes {
			r = request(o)
			r.Principal = DevicePrincipal("device", ScopeSet{s: {}})
			_, e = d.Invoke(context.Background(), r)
			code(t, e, "capability_unavailable")
		}
	}
}
func TestCallClassDeadlineAndCancel(t *testing.T) {
	o := selectOp(t, func(o registry.Operation) bool {
		schema := doc(t).Components.Schemas[o.RequestSchema].Value
		body := schema.Properties["body"]
		return o.CallClass == registry.Command && !o.GUIOnly && body != nil && reflect.DeepEqual(body.Value.Required, []string{"id"})
	})
	d := dispatcher(t, Options{})
	d.deadlineOverride = func(time.Duration) time.Duration { return 10 * time.Millisecond }
	register(t, d, o, func(ctx context.Context, _ *Request) (Result, error) { <-ctx.Done(); return Result{}, ctx.Err() })
	r := request(o)
	r.Input = sampleInput(t, o)
	_, e := d.Invoke(context.Background(), r)
	code(t, e, "deadline_exceeded")
	if d.Cancel(LocalPrincipal(), "test") {
		t.Fatal("late cancellation")
	}
	sub := selectOp(t, func(o registry.Operation) bool { return o.CallClass == registry.Subscription })
	d = dispatcher(t, Options{})
	started := make(chan struct{})
	register(t, d, sub, func(ctx context.Context, _ *Request) (Result, error) {
		if _, ok := ctx.Deadline(); ok {
			t.Error("subscription deadline")
		}
		close(started)
		<-ctx.Done()
		return Result{}, nil
	})
	r = request(sub)
	r.Input = sampleInput(t, sub)
	done := make(chan *APIError, 1)
	go func() { _, e := d.Invoke(context.Background(), r); done <- e }()
	select {
	case <-started:
	case e := <-done:
		t.Fatalf("handler not reached: %+v", e)
	case <-time.After(time.Second):
		t.Fatal("handler not started")
	}
	if !d.Cancel(r.Principal, r.RequestID) {
		t.Fatal("cancel missed")
	}
	code(t, <-done, "cancelled")
	if d.Cancel(r.Principal, r.RequestID) {
		t.Fatal("late cancellation")
	}
}
func TestCallClassDurations(t *testing.T) {
	d := dispatcher(t, Options{})
	for _, o := range registry.Operations {
		m := d.operations[o.ID]
		if o.CallClass == registry.UserInteraction {
			if got := d.callDuration(m, map[string]any{}); got != 5*time.Minute {
				t.Fatal(got)
			}
			if got := d.callDuration(m, map[string]any{"body": map[string]any{"timeoutMilliseconds": json.Number("1800000")}}); got != 15*time.Minute {
				t.Fatal(got)
			}
		}
		if o.CallClass == registry.Transfer || o.CallClass == registry.Subscription {
			if d.callDuration(m, nil) != 0 {
				t.Fatal(o.ID)
			}
		}
	}
}
func TestCapabilityVisibility(t *testing.T) {
	d := dispatcher(t, Options{Headless: true})
	o := selectOp(t, func(o registry.Operation) bool { return o.GUIOnly })
	_, e := d.Invoke(context.Background(), request(o))
	code(t, e, "capability_unavailable")
	if e.RequiredCapability == "" {
		t.Fatal("missing capability")
	}
	c := BuildCapabilities(d, nil, "9007199254740993", Request{Transport: registry.LAN, Principal: LocalPrincipal()})
	expected := 0
	for _, o := range registry.Operations {
		if slices.Contains(o.Transports, registry.LAN) {
			expected++
		}
	}
	if len(c.Operations) != expected {
		t.Fatal(len(c.Operations), expected)
	}
	for _, a := range c.Operations {
		o, _ := registry.Lookup(string(a.OperationId))
		if !slices.Contains(o.Transports, registry.LAN) {
			t.Fatal(o.ID)
		}
	}
}
func TestErrorContract(t *testing.T) {
	d := doc(t)
	s := d.Components.Schemas["ErrorCode"].Value
	var statuses map[string]*int
	b, _ := json.Marshal(s.Extensions["x-http-status"])
	if e := json.Unmarshal(b, &statuses); e != nil {
		t.Fatal(e)
	}
	expected := map[string]bool{}
	for _, v := range s.Enum {
		expected[v.(string)] = true
	}
	actual := map[string]bool{}
	for name, constructor := range ErrorConstructors {
		e := constructor()
		actual[e.Code] = true
		if name != e.Code {
			t.Fatal(name)
		}
		want := 0
		if statuses[name] != nil {
			want = *statuses[name]
		}
		if e.HTTPStatus() != want {
			t.Fatal(name, e.HTTPStatus(), want)
		}
		raw, _ := json.Marshal(e.ToDTO("test"))
		var value any
		json.Unmarshal(raw, &value)
		if err := d.Components.Schemas["FailureResponse"].Value.VisitJSON(value); err != nil {
			t.Fatal(name, err)
		}
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatal(actual, expected)
	}
}
func TestErrorHandlerAndValidation(t *testing.T) {
	o := selectOp(t, func(o registry.Operation) bool {
		return len(doc(t).Components.Schemas[o.RequestSchema].Value.Required) == 0
	})
	d := dispatcher(t, Options{})
	register(t, d, o, func(context.Context, *Request) (Result, error) { panic("secret") })
	_, e := d.Invoke(context.Background(), request(o))
	code(t, e, "internal_error")
	if e.Message == "secret" {
		t.Fatal("leaked panic")
	}
	o = selectOp(t, func(o registry.Operation) bool {
		return len(doc(t).Components.Schemas[o.RequestSchema].Value.Required) > 0
	})
	register(t, d, o, noop)
	_, e = d.Invoke(context.Background(), request(o))
	code(t, e, "invalid_request")
	if _, ok := e.Details.(apitypes.ValidationErrorDetails); !ok {
		t.Fatal(e)
	}
}
func TestTransportIdentical(t *testing.T) {
	o := selectOp(t, func(o registry.Operation) bool {
		return len(o.Transports) == 3 && len(doc(t).Components.Schemas[o.RequestSchema].Value.Required) > 0
	})
	d := dispatcher(t, Options{})
	register(t, d, o, noop)
	var previous []byte
	for _, tr := range o.Transports {
		r := request(o)
		r.Transport = tr
		_, e := d.Invoke(context.Background(), r)
		code(t, e, "invalid_request")
		b, _ := json.Marshal(e.ToDTO(r.RequestID))
		if previous != nil && !reflect.DeepEqual(b, previous) {
			t.Fatal(string(b), string(previous))
		}
		previous = b
	}
}
func TestRegistryConcurrent(t *testing.T) {
	d := dispatcher(t, Options{})
	var wg sync.WaitGroup
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, o := range registry.Operations {
				d.Invoke(context.Background(), request(o))
				d.Cancel(LocalPrincipal(), "test")
			}
		}()
	}
	wg.Wait()
}
func TestErrorOrdinary(t *testing.T) {
	o := selectOp(t, func(o registry.Operation) bool {
		return len(doc(t).Components.Schemas[o.RequestSchema].Value.Required) == 0
	})
	d := dispatcher(t, Options{ValidateResponses: true})
	register(t, d, o, func(context.Context, *Request) (Result, error) { return Result{}, errors.New("secret") })
	_, e := d.Invoke(context.Background(), request(o))
	code(t, e, "internal_error")
}

// sampleInput builds simple fixtures from required schema properties, without operation IDs.
func sampleInput(t *testing.T, o registry.Operation) json.RawMessage {
	t.Helper()
	var sample func(*openapi3.Schema) any
	sample = func(s *openapi3.Schema) any {
		if len(s.Enum) > 0 {
			return s.Enum[0]
		}
		if s.Type.Is("object") {
			value := map[string]any{}
			for _, key := range s.Required {
				value[key] = sample(s.Properties[key].Value)
			}
			return value
		}
		if s.Type.Is("array") {
			return []any{}
		}
		if s.Type.Is("integer") {
			if s.Min != nil {
				return *s.Min
			}
			return 1
		}
		if s.Type.Is("boolean") {
			return false
		}
		return "sample"
	}
	b, err := json.Marshal(sample(doc(t).Components.Schemas[o.RequestSchema].Value))
	if err != nil {
		t.Fatal(err)
	}
	value, err := decodeJSON(b)
	if err != nil {
		t.Fatal(err)
	}
	if err := doc(t).Components.Schemas[o.RequestSchema].Value.VisitJSON(value); err != nil {
		t.Fatal(err)
	}
	return b
}

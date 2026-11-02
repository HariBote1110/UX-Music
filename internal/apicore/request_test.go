package apicore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
)

func TestErrorDecodeInputNumbers(t *testing.T) {
	r := &Request{Input: json.RawMessage(`{"revision":"9007199254740993","number":9007199254740993}`)}
	input, e := DecodeInput[map[string]any](r)
	if e != nil {
		t.Fatal(e)
	}
	if input["revision"] != "9007199254740993" || input["number"] != json.Number("9007199254740993") {
		t.Fatalf("precision lost: %#v", input)
	}
	r.Input = json.RawMessage(`{} {}`)
	if _, e := DecodeInput[map[string]any](r); e == nil {
		t.Fatal("multiple JSON values accepted")
	}
}

func TestErrorTypedAndResponseValidation(t *testing.T) {
	o := emptyInputOperation(t)
	for _, wrapped := range []bool{false, true} {
		d := dispatcher(t, Options{})
		expected := RevisionConflict()
		expected.CurrentRevision = "9007199254740993"
		register(t, d, o, func(context.Context, *Request) (Result, error) {
			if wrapped {
				return Result{}, fmt.Errorf("private detail: %w", expected)
			}
			return Result{}, expected
		})
		_, e := d.Invoke(context.Background(), request(o))
		if e != expected {
			t.Fatalf("typed error changed: %v", e)
		}
	}
	for _, body := range []any{nil, make(chan int), map[string]any{}} {
		d := dispatcher(t, Options{ValidateResponses: true})
		register(t, d, o, func(context.Context, *Request) (Result, error) { return Result{Body: body}, nil })
		_, e := d.Invoke(context.Background(), request(o))
		code(t, e, "internal_error")
	}
	d := dispatcher(t, Options{})
	register(t, d, o, func(context.Context, *Request) (Result, error) { return Result{}, errors.New("private detail") })
	_, e := d.Invoke(context.Background(), request(o))
	code(t, e, "internal_error")
	if e.Message != InternalError().Message {
		t.Fatal("private message leaked")
	}
}

type unavailableProvider struct{}

func (unavailableProvider) OperationAvailability(string) (bool, string) {
	return false, "providerOffline"
}
func (unavailableProvider) Limits() apitypes.Limits { return apitypes.Limits{MaxInlineTrackIds: 5000} }

func TestCapabilityProviderAndPrincipal(t *testing.T) {
	d := dispatcher(t, Options{Capabilities: unavailableProvider{}})
	o := emptyInputOperation(t)
	r := request(o)
	r.Input = json.RawMessage(`invalid JSON`)
	_, e := d.Invoke(context.Background(), r)
	code(t, e, "capability_unavailable")
	if e.Details.(apitypes.CapabilityErrorDetails).Reason != "providerOffline" {
		t.Fatal(e)
	}
	r.Transport, r.Principal = registry.LAN, DevicePrincipal("device", ScopeSet{})
	capabilities := BuildCapabilities(d, nil, "9007199254740993", r)
	expected := 0
	for _, entry := range registry.Operations {
		op := d.operations[entry.ID]
		visible := false
		for _, tr := range op.Transports {
			if tr == r.Transport {
				visible = true
			}
		}
		authorised := true
		for _, scope := range entry.Scopes {
			if scope != "public" && scope != "authenticated" {
				authorised = false
			}
		}
		if visible && authorised {
			expected++
		}
	}
	if len(capabilities.Operations) != expected || capabilities.Limits.MaxInlineTrackIds != 5000 || capabilities.Revision != "9007199254740993" {
		t.Fatal(capabilities)
	}
	for _, item := range capabilities.Operations {
		if item.Available || item.UnavailableReason == nil {
			t.Fatal(item)
		}
	}
}

package apicore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"testing"

	"ux-music-sidecar/api/generated/registry"
)

type envelopeSource struct {
	order                   []string
	watermark, cursor       string
	watermarkErr, cursorErr error
}

func (s *envelopeSource) Watermark(context.Context) (string, error) {
	s.order = append(s.order, "watermark")
	return s.watermark, s.watermarkErr
}
func (s *envelopeSource) SnapshotCursor(context.Context) (string, error) {
	s.order = append(s.order, "snapshot")
	return s.cursor, s.cursorErr
}
func identityResult() any {
	return map[string]any{"apiMajor": 1, "contractVersion": "1.0.0", "contractFingerprint": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "deviceId": "dev_test", "displayName": "Test", "roles": []string{"host"}}
}

func TestSuccessEnvelope(t *testing.T) {
	for _, status := range []int{0, 200} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			source := &envelopeSource{watermark: "7", cursor: "cjE6OQ"}
			d := dispatcher(t, Options{Envelope: source, ValidateResponses: true})
			op, _ := registry.Lookup("getIdentity")
			register(t, d, op, func(context.Context, *Request) (Result, error) {
				source.order = append(source.order, "handler")
				source.watermark = "8"
				return Result{Status: status, Body: identityResult()}, nil
			})
			r := request(op)
			result, err := d.Invoke(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			raw, e := json.Marshal(result.Body)
			if e != nil {
				t.Fatal(e)
			}
			var actual map[string]any
			if e = json.Unmarshal(raw, &actual); e != nil {
				t.Fatal(e)
			}
			expected := map[string]any{"apiMajor": float64(1), "requestId": r.RequestID, "operation": op.ID, "result": identityResult(), "snapshotCursor": "cjE6OQ", "eventWatermark": "7"}
			expectedRaw, _ := json.Marshal(expected)
			var want map[string]any
			_ = json.Unmarshal(expectedRaw, &want)
			if !reflect.DeepEqual(actual, want) {
				t.Fatalf("got %s, want %s", raw, expectedRaw)
			}
			if !reflect.DeepEqual(source.order, []string{"watermark", "handler", "snapshot"}) {
				t.Fatal(source.order)
			}
			if result.Status != status {
				t.Fatalf("status changed: %d", result.Status)
			}
		})
	}
}

func TestEnvelopeValidation(t *testing.T) {
	for _, field := range []string{"watermark", "cursor", "result"} {
		t.Run(field, func(t *testing.T) {
			source := &envelopeSource{watermark: "0", cursor: "snapshot"}
			body := identityResult()
			op, _ := registry.Lookup("getIdentity")
			r := request(op)
			switch field {
			case "watermark":
				source.watermark = "invalid"
			case "cursor":
				source.cursor = ""
			case "result":
				body = map[string]any{}
			}
			d := dispatcher(t, Options{Envelope: source, ValidateResponses: true})
			register(t, d, op, func(context.Context, *Request) (Result, error) { return Result{Body: body}, nil })
			result, err := d.Invoke(context.Background(), r)
			code(t, err, "internal_error")
			if result.Body != nil {
				t.Fatal("invalid response leaked")
			}
		})
	}
}

func TestEnvelopeSourceFailure(t *testing.T) {
	for _, stage := range []string{"watermark", "handler", "snapshot"} {
		t.Run(stage, func(t *testing.T) {
			source := &envelopeSource{watermark: "0", cursor: "snapshot"}
			failure := errors.New("source failed")
			if stage == "watermark" {
				source.watermarkErr = failure
			}
			if stage == "snapshot" {
				source.cursorErr = failure
			}
			d := dispatcher(t, Options{Envelope: source})
			op, _ := registry.Lookup("getIdentity")
			register(t, d, op, func(context.Context, *Request) (Result, error) {
				source.order = append(source.order, "handler")
				if stage == "handler" {
					return Result{}, PermissionDenied()
				}
				return Result{Body: identityResult()}, nil
			})
			_, err := d.Invoke(context.Background(), request(op))
			want := "internal_error"
			if stage == "handler" {
				want = "permission_denied"
			}
			code(t, err, want)
			order := []string{"watermark"}
			if stage != "watermark" {
				order = append(order, "handler")
			}
			if stage == "snapshot" {
				order = append(order, "snapshot")
			}
			if !reflect.DeepEqual(source.order, order) {
				t.Fatal(source.order)
			}
		})
	}
}

func TestNilEnvelopeSource(t *testing.T) {
	d := dispatcher(t, Options{ValidateResponses: true})
	op, _ := registry.Lookup("getIdentity")
	body := identityResult()
	register(t, d, op, func(context.Context, *Request) (Result, error) { return Result{Body: body}, nil })
	result, err := d.Invoke(context.Background(), request(op))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Body, body) {
		t.Fatal(result)
	}
}

func TestEnvelopeSelectionFromSpec(t *testing.T) {
	source := &envelopeSource{watermark: "0", cursor: "snapshot"}
	d := dispatcher(t, Options{Envelope: source})
	body := map[string]string{"sentinel": "body"}
	for _, op := range registry.Operations {
		specOp := doc(t).Paths.Value(op.Path).GetOperation(op.Method)
		for status, response := range specOp.Responses.Map() {
			statusCode, err := strconv.Atoi(status)
			if err != nil || statusCode < 200 || statusCode >= 300 {
				continue
			}
			media := response.Value.Content.Get("application/json")
			wrapped := media != nil && media.Schema != nil && media.Schema.Value.Properties["result"] != nil
			source.order = nil
			r := request(op)
			result, failure := d.execute(context.Background(), func(context.Context, *Request) (Result, error) {
				source.order = append(source.order, "handler")
				return Result{Status: statusCode, Body: body}, nil
			}, &r, d.operations[op.ID])
			if failure != nil {
				t.Fatalf("%s %s: %v", op.ID, status, failure)
			}
			envelope, ok := result.Body.(ResponseEnvelope)
			if ok != wrapped {
				t.Fatalf("%s %s envelope selection: %+v", op.ID, status, result.Body)
			}
			wantOrder := []string{"handler"}
			if wrapped {
				wantOrder = []string{"watermark", "handler", "snapshot"}
				if envelope.Operation != op.ID || envelope.RequestID != r.RequestID || envelope.EventWatermark != "0" || envelope.SnapshotCursor != "snapshot" || !reflect.DeepEqual(envelope.Result, body) {
					t.Fatalf("%s %s: %+v", op.ID, status, envelope)
				}
			} else if !reflect.DeepEqual(result.Body, body) {
				t.Fatalf("%s %s altered body: %+v", op.ID, status, result.Body)
			}
			if !reflect.DeepEqual(source.order, wantOrder) {
				t.Fatalf("%s %s call order: %v", op.ID, status, source.order)
			}
		}
	}
}

func TestStreamWithEnvelopeSource(t *testing.T) {
	source := &envelopeSource{watermark: "0", cursor: "snapshot"}
	d := dispatcher(t, Options{Envelope: source, ValidateResponses: true})
	// Subscription acknowledgements are handed to transports, not EventEnvelope DTOs.
	op, _ := registry.Lookup("subscribeEvents")
	register(t, d, op, func(context.Context, *Request) (Result, error) { return Result{Status: 200, Body: "subscription"}, nil })
	r := request(op)
	r.Input = json.RawMessage(`{"query":{"topics":["library"]}}`)
	result, err := d.Invoke(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if result.Body != "subscription" || len(source.order) != 0 {
		t.Fatalf("stream wrapped: %+v %v", result, source.order)
	}
}

func TestEnvelopeCompletionBoundary(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			source := &envelopeSource{watermark: "7", cursor: "snapshot"}
			d := dispatcher(t, Options{Envelope: source, ValidateResponses: true})
			op, _ := registry.Lookup("getIdentity")
			register(t, d, op, func(context.Context, *Request) (Result, error) {
				source.order = append(source.order, "handler")
				return Result{}, nil
			})
			result, err := d.InvokeWithCompletion(context.Background(), request(op), func(context.Context, *Request) (Result, error) {
				source.order = append(source.order, "complete")
				source.watermark = "8"
				if fail {
					return Result{}, PermissionDenied()
				}
				return Result{Status: 200, Body: identityResult()}, nil
			})
			wantOrder := []string{"watermark", "handler", "complete"}
			if fail {
				code(t, err, "permission_denied")
			} else {
				if err != nil {
					t.Fatal(err)
				}
				wantOrder = append(wantOrder, "snapshot")
				if result.Body.(ResponseEnvelope).EventWatermark != "7" {
					t.Fatal(result)
				}
			}
			if !reflect.DeepEqual(source.order, wantOrder) {
				t.Fatal(source.order)
			}
		})
	}
}

func TestEnvelopeGeneratedRequestID(t *testing.T) {
	source := &envelopeSource{watermark: "0", cursor: "snapshot"}
	d := dispatcher(t, Options{Envelope: source, ValidateResponses: true})
	op, _ := registry.Lookup("getIdentity")
	var seen string
	register(t, d, op, func(_ context.Context, r *Request) (Result, error) {
		seen = r.RequestID
		return Result{Body: identityResult()}, nil
	})
	r := request(op)
	r.RequestID = ""
	result, err := d.Invoke(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(result.Body)
	var envelope map[string]any
	_ = json.Unmarshal(raw, &envelope)
	if seen == "" || envelope["requestId"] != seen {
		t.Fatalf("request ID not propagated: %s (%q)", raw, seen)
	}
}

package apicore

import (
	"context"
	"encoding/json"

	"ux-music-sidecar/api/generated/registry"
)

type Transport = registry.Transport

type Request struct {
	RequestID   string
	OperationID string
	Transport   Transport
	Principal   Principal
	Input       json.RawMessage
}

type Result struct {
	Status int
	Body   any
}
type Handler func(context.Context, *Request) (Result, error)

func DecodeInput[T any](r *Request) (T, error) {
	var value T
	err := decodeJSONInto(r.Input, &value)
	return value, err
}

// EnvelopeSource supplies response metadata around a handler invocation.
type EnvelopeSource interface {
	Watermark(context.Context) (string, error)
	SnapshotCursor(context.Context) (string, error)
}

// ResponseEnvelope is the common JSON success response defined by the contract.
type ResponseEnvelope struct {
	APIMajor       int    `json:"apiMajor"`
	RequestID      string `json:"requestId"`
	Operation      string `json:"operation"`
	Result         any    `json:"result"`
	SnapshotCursor string `json:"snapshotCursor"`
	EventWatermark string `json:"eventWatermark"`
}

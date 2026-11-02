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

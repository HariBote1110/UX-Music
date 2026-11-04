package server

import (
	"context"
	"io"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/uploadservice"
)

type runtimeUploads struct{ runtime *APIRuntime }

func (s runtimeUploads) Write(ctx context.Context, request *apicore.Request, body io.Reader) (apicore.Result, error) {
	return s.runtime.writeUpload(uploadservice.WithUploadBody(ctx, body), request)
}
func (r *APIRuntime) writeUpload(ctx context.Context, request *apicore.Request) (apicore.Result, error) {
	in, err := apicore.DecodeInput[api.WriteUploadRequest](request)
	if err != nil {
		return apicore.Result{}, apicore.InvalidRequest()
	}
	out, err := r.uploadPort.WriteUpload(ctx, application.Caller{Principal: request.Principal, RequestID: request.RequestID}, in)
	op, _ := registry.Lookup(request.OperationID)
	return apicore.Result{Status: op.SuccessStatus, Body: out}, err
}

type runtimeLeases struct{ media, relay apihttp.LeaseVerifier }

func (s runtimeLeases) VerifyLease(ctx context.Context, secret string, req *apicore.Request) (apihttp.LeaseGrant, error) {
	if req.OperationID == "readRelay" {
		return s.relay.VerifyLease(ctx, secret, req)
	}
	return s.media.VerifyLease(ctx, secret, req)
}

func (r *APIRuntime) readRelay(ctx context.Context, request *apicore.Request) (apicore.Result, error) {
	q, err := apicore.DecodeInput[api.ReadRelayRequest](request)
	if err != nil {
		return apicore.Result{}, apicore.InvalidRequest()
	}
	if q.Query != nil && q.Query.Lease != nil {
		_, err := r.composition.Relays().VerifyLease(ctx, *q.Query.Lease, request)
		return apicore.Result{Status: 200}, err
	}
	descriptor, err := r.relayPort.ReadRelay(ctx, application.Caller{Principal: request.Principal, RequestID: request.RequestID}, q)
	return apicore.Result{Status: 200, Body: descriptor}, err
}

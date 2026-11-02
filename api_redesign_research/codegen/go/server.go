package spike

import (
	"context"
	"strings"

	"uxm-api-spike/gen"
)

// This disposable server exercises generated response writers, not domain logic.
type spikeServer struct {
	page    gen.TrackPage
	failure gen.FailureResponse
	media   string
}

var _ gen.StrictServerInterface = (*spikeServer)(nil)

func (s *spikeServer) failureWith(code gen.ErrorCode) gen.FailureResponse {
	f := s.failure
	f.Error.Code = code
	f.Error.Details = nil
	return f
}
func (s *spikeServer) ListTracks(context.Context, gen.ListTracksRequestObject) (gen.ListTracksResponseObject, error) {
	return gen.ListTracks200JSONResponse(s.page), nil
}
func (s *spikeServer) UpdateTrackMetadata(_ context.Context, r gen.UpdateTrackMetadataRequestObject) (gen.UpdateTrackMetadataResponseObject, error) {
	if r.Params.IfMatch != `"`+s.page.Items[0].Revision+`"` {
		return gen.UpdateTrackMetadata412JSONResponse(s.failureWith(gen.PreconditionFailed)), nil
	}
	return gen.UpdateTrackMetadata200JSONResponse(s.page.Items[0]), nil
}
func (s *spikeServer) ReadMedia(_ context.Context, r gen.ReadMediaRequestObject) (gen.ReadMediaResponseObject, error) {
	etag, accept := `"fixture-rendition"`, "bytes"
	if r.Params.Range == nil {
		return gen.ReadMedia200AudioResponse{Body: strings.NewReader(s.media), ContentType: "audio/flac", ContentLength: int64(len(s.media)), Headers: gen.ReadMedia200ResponseHeaders{ETag: &etag, AcceptRanges: &accept}}, nil
	}
	// A single supported range suffices for the generated streaming writer probe.
	if *r.Params.Range != "bytes=0-3" {
		return gen.ReadMedia416JSONResponse(s.failureWith(gen.RangeUnsatisfiable)), nil
	}
	contentRange := "bytes 0-3/10"
	return gen.ReadMedia206AudioResponse{Body: strings.NewReader(s.media[:4]), ContentType: "audio/flac", ContentLength: 4, Headers: gen.ReadMedia206ResponseHeaders{ETag: &etag, AcceptRanges: &accept, ContentRange: &contentRange}}, nil
}
func (s *spikeServer) Invoke(context.Context, gen.InvokeRequestObject) (gen.InvokeResponseObject, error) {
	var r gen.CallResponse
	if e := r.FromFailureResponse(s.failure); e != nil {
		return nil, e
	}
	return gen.Invoke200JSONResponse(r), nil
}
func (s *spikeServer) SubscribeEvents(context.Context, gen.SubscribeEventsRequestObject) (gen.SubscribeEventsResponseObject, error) {
	return gen.SubscribeEvents200TexteventStreamResponse{Body: strings.NewReader(": spike\n\n")}, nil
}

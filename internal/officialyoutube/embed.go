package officialyoutube

import (
	"context"
	"strconv"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
)

type embedState struct {
	descriptor   api.EmbedSessionDescriptor
	owner, epoch string
	sequence     uint64
	closed       bool
	beginHash    string
	beginKey     string
}

func (s *Service) BeginEmbedSession(ctx context.Context, c application.Caller, q api.BeginEmbedSessionRequest) (api.EmbedSessionDescriptor, error) {
	if c.Principal.Kind != apicore.Local {
		return api.EmbedSessionDescriptor{}, apicore.PermissionDenied()
	}
	if c.RequestID == "" || !videoPattern.MatchString(q.Body.VideoId) || s.validate("BeginEmbedSessionRequest", q) != nil {
		return api.EmbedSessionDescriptor{}, apicore.InvalidRequest()
	}
	if s.options.Playback == nil {
		return api.EmbedSessionDescriptor{}, apicore.CapabilityUnavailable()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := subject(c) + c.RequestID
	for _, state := range s.sessions {
		if state.beginKey == key {
			if state.beginHash != digest(q) {
				return api.EmbedSessionDescriptor{}, apicore.PreconditionFailed()
			}
			if state.closed || !s.options.Clock().Before(state.descriptor.ExpiresAt) {
				return api.EmbedSessionDescriptor{}, apicore.PreconditionFailed()
			}
			return state.descriptor, nil
		}
	}
	d, epoch, e := s.options.Playback.Begin(ctx, c, q.Body)
	if e != nil {
		return api.EmbedSessionDescriptor{}, failure(e)
	}
	// The backend session exists from this point. A descriptor rejected here
	// is never stored, so end the session instead of orphaning it. The
	// duplicate-session path below is the exception: its ID names the live
	// tracked session, which must not be ended.
	abandon := func() { _ = s.options.Playback.End(ctx, c, d) }
	if s.validate("EmbedSessionDescriptor", d) != nil || d.OfficialVideoId != q.Body.VideoId || d.OriginPolicy != "officialOnly" || !s.options.Clock().Before(d.ExpiresAt) {
		abandon()
		return api.EmbedSessionDescriptor{}, apicore.InternalError()
	}
	epochNumber, e := strconv.ParseUint(epoch, 10, 64)
	if e != nil {
		abandon()
		return api.EmbedSessionDescriptor{}, apicore.InternalError()
	}
	descriptorEpoch, e := strconv.ParseUint(d.AuthorityEpoch, 10, 64)
	if e != nil || descriptorEpoch != epochNumber {
		abandon()
		return api.EmbedSessionDescriptor{}, apicore.InternalError()
	}
	first, err := strconv.ParseUint(d.DeviceSequence, 10, 64)
	if err != nil || first == 0 {
		abandon()
		return api.EmbedSessionDescriptor{}, apicore.InternalError()
	}
	if _, ok := s.sessions[d.SessionId]; ok {
		return api.EmbedSessionDescriptor{}, apicore.PreconditionFailed()
	}
	s.sessions[d.SessionId] = &embedState{descriptor: d, owner: subject(c), epoch: epoch, sequence: first - 1, beginKey: key, beginHash: digest(q)}
	return d, nil
}
func (s *Service) EndEmbedSession(ctx context.Context, c application.Caller, q api.EndEmbedSessionRequest) (api.MutationReceipt, error) {
	if c.Principal.Kind != apicore.Local {
		return api.MutationReceipt{}, apicore.PermissionDenied()
	}
	if c.RequestID == "" || q.Path.Id != q.Body.Id || s.validate("EndEmbedSessionRequest", q) != nil {
		return api.MutationReceipt{}, apicore.InvalidRequest()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.sessions[q.Path.Id]
	if !ok || state.owner != subject(c) {
		return api.MutationReceipt{}, apicore.NotFound()
	}
	if !state.closed {
		if e := s.options.Playback.End(ctx, c, state.descriptor); e != nil {
			return api.MutationReceipt{}, failure(e)
		}
		state.closed = true
	}
	return api.MutationReceipt{RequestId: c.RequestID, AcceptedRevision: state.epoch, CommitId: state.descriptor.SessionId}, nil
}
func (s *Service) ReportEmbedEngine(ctx context.Context, c application.Caller, q api.ReportEmbedEngineRequest) (api.ReportAck, error) {
	if c.Principal.Kind != apicore.Local {
		return api.ReportAck{}, apicore.PermissionDenied()
	}
	if c.RequestID == "" || q.Path.Id != q.Body.SessionId || q.Body.Report == nil || s.validate("ReportEmbedEngineRequest", q) != nil {
		return api.ReportAck{}, apicore.InvalidRequest()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.sessions[q.Path.Id]
	if !ok || state.owner != subject(c) {
		return api.ReportAck{}, apicore.NotFound()
	}
	r := q.Body.Report
	n, e := strconv.ParseUint(r.DeviceSequence, 10, 64)
	if e != nil || n <= state.sequence || r.AuthorityEpoch != state.epoch || r.EngineInstanceId != state.descriptor.EngineInstanceId || state.closed || !s.options.Clock().Before(state.descriptor.ExpiresAt) {
		return api.ReportAck{}, apicore.PreconditionFailed()
	}
	ack, e := s.options.Playback.Report(ctx, c, state.descriptor, q.Body)
	if e != nil {
		return api.ReportAck{}, failure(e)
	}
	if s.validate("ReportAck", ack) != nil {
		return api.ReportAck{}, apicore.InternalError()
	}
	state.sequence = n
	return ack, nil
}

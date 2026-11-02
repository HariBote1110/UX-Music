package server

import (
	"context"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/playback"
)

// The core's offline execution marker predates the public offlineExecuting
// enum. Keep that internal marker out of the public response validator.
type runtimePlaybackView struct{ *playback.Core }

func publicPlaybackSession(s api.PlaybackSession) api.PlaybackSession {
	if s.ExecutionMode == "offline" {
		s.ExecutionMode = "offlineExecuting"
	}
	return s
}
func (v runtimePlaybackView) GetPlaybackSession(ctx context.Context, c application.Caller, r api.GetPlaybackSessionRequest) (api.PlaybackSession, error) {
	s, e := v.Core.GetPlaybackSession(ctx, c, r)
	return publicPlaybackSession(s), e
}
func (v runtimePlaybackView) ListPlaybackSessions(ctx context.Context, c application.Caller, r api.ListPlaybackSessionsRequest) (api.PlaybackSessionPage, error) {
	p, e := v.Core.ListPlaybackSessions(ctx, c, r)
	for i := range p.Items {
		p.Items[i] = publicPlaybackSession(p.Items[i])
	}
	return p, e
}
func (v runtimePlaybackView) CreatePlaybackSession(ctx context.Context, c application.Caller, r api.CreatePlaybackSessionRequest) (api.PlaybackSession, error) {
	s, e := v.Core.CreatePlaybackSession(ctx, c, r)
	return publicPlaybackSession(s), e
}
func (v runtimePlaybackView) ClosePlaybackSession(ctx context.Context, c application.Caller, r api.ClosePlaybackSessionRequest) (api.PlaybackSession, error) {
	s, e := v.Core.ClosePlaybackSession(ctx, c, r)
	return publicPlaybackSession(s), e
}
func (v runtimePlaybackView) ClaimPlaybackTarget(ctx context.Context, c application.Caller, r api.ClaimPlaybackTargetRequest) (api.PlaybackSession, error) {
	s, e := v.Core.ClaimPlaybackTarget(ctx, c, r)
	return publicPlaybackSession(s), e
}
func (v runtimePlaybackView) SetPlaybackOutput(ctx context.Context, c application.Caller, r api.SetPlaybackOutputRequest) (api.PlaybackSession, error) {
	s, e := v.Core.SetPlaybackOutput(ctx, c, r)
	return publicPlaybackSession(s), e
}

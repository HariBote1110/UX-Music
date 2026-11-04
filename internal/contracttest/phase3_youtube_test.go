package contracttest

import (
	"context"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/officialyoutube"
	"ux-music-sidecar/internal/phase3adapters"
	"ux-music-sidecar/server"
)

type phase3YouTube struct{}

func (phase3YouTube) Video(_ context.Context, id string) (api.YouTubeResolutionResult, error) {
	return api.YouTubeResolutionResult{Kind: "youTubeResolutionResult", VideoId: id, Title: "Official", CanonicalUrl: "https://www.youtube.com/watch?v=" + id, Captions: []string{}, Thumbnails: ptr([]api.YouTubeThumbnail{{Url: "https://i.ytimg.com/vi/" + id + "/default.jpg", Width: 120, Height: 90}})}, nil
}
func (p phase3YouTube) Playlist(ctx context.Context, _ string) (officialyoutube.PlaylistMetadata, error) {
	v, _ := p.Video(ctx, "abcdefghijk")
	return officialyoutube.PlaylistMetadata{Title: "Official playlist", Items: []officialyoutube.PlaylistVideo{{VideoID: v.VideoId, Metadata: &v}}}, nil
}
func TestPhase3OfficialYouTube(t *testing.T) {
	for _, tr := range transports {
		t.Run(string(tr), func(t *testing.T) {
			f := newFixture(t, server.APIRuntimeOptions{Phase3: phase3adapters.Options{YouTube: phase3YouTube{}}})
			e := newEndpoint(t, f, tr)
			j := invoke[api.Job](t, e, "resolveYouTube", map[string]any{"body": api.YouTubeResolve{Url: "https://youtu.be/dQw4w9WgXcQ"}})
			j = awaitJob(t, e, j)
			result, err := j.Result.AsYouTubeResolutionResult()
			if err != nil || result.Thumbnails == nil || len(*result.Thumbnails) != 1 {
				t.Fatal("official thumbnails missing")
			}
			track := invoke[api.Track](t, e, "registerYouTube", map[string]any{"body": api.YouTubeRegistration{ResolutionJobId: &j.JobId}})
			j = invoke[api.Job](t, e, "importYouTubePlaylist", map[string]any{"body": api.YouTubePlaylistImport{Url: "https://www.youtube.com/playlist?list=PL1234567890123"}})
			awaitJob(t, e, j)
			r := e.call(t, "resolveYouTube", "unofficial", jsonBytes(t, map[string]any{"body": api.YouTubeResolve{Url: "https://unofficial.invalid/audio.mp3"}}))
			requireCode(t, r, "invalid_request")
			if !allows(t, tr, "beginEmbedSession") {
				return
			}
			identity := invoke[api.Identity](t, e, "getIdentity", map[string]any{})
			id := newSession(t, e, identity.DeviceId, []string{track.Id})
			d := invoke[api.EmbedSessionDescriptor](t, e, "beginEmbedSession", map[string]any{"body": api.EmbedSessionCreate{PlaybackSessionId: id, VideoId: "dQw4w9WgXcQ"}})
			s := session(t, e, id)
			invoke[api.ReportAck](t, e, "reportEmbedEngine", pathInput(d.SessionId, api.EmbedEngineReport{SessionId: d.SessionId, State: "active", Report: &api.EngineReport{Kind: "position", EngineInstanceId: *s.EngineInstanceId, AuthorityEpoch: s.AuthorityEpoch, DeviceSequence: "1", PositionSeconds: ptr(1.0)}}))
			invoke[api.MutationReceipt](t, e, "endEmbedSession", pathInput(d.SessionId, api.EmbedSessionIdRequest{Id: d.SessionId}))
		})
	}
}

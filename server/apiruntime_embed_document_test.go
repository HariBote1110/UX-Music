package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
)

func TestP4K2EmbedDocumentLifetime(t *testing.T) {
	now := time.Now().UTC()
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), Clock: func() time.Time { return now }})
	track := playbackCall(t, r, "registerYouTube", map[string]any{"body": map[string]any{"videoId": "dQw4w9WgXcQ"}}).(api.Track)
	session := playbackCall(t, r, "createPlaybackSession", map[string]any{"body": map[string]any{"targetDeviceId": r.hostDeviceID}}).(api.PlaybackSession)
	playbackCall(t, r, "replaceQueue", map[string]any{"path": map[string]any{"id": session.SessionId}, "body": map[string]any{"expectedRevision": session.Revision, "source": map[string]any{"kind": "inlineTrackIds", "trackIds": []string{track.Id}}}})
	begin := func() api.EmbedSessionDescriptor {
		return playbackCall(t, r, "beginEmbedSession", map[string]any{"body": api.EmbedSessionCreate{PlaybackSessionId: session.SessionId, VideoId: "dQw4w9WgXcQ"}}).(api.EmbedSessionDescriptor)
	}
	first := begin()
	parsed, _ := url.Parse(first.DocumentUrl)
	status := func(path, host string) int {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = host
		w := httptest.NewRecorder()
		r.embed.serveDocument(w, req)
		return w.Code
	}
	if status(parsed.Path, parsed.Host) != http.StatusOK {
		t.Fatal("active document missing")
	}
	if status(parsed.Path, "attacker.invalid") != http.StatusNotFound || status(parsed.Path+"wrong", parsed.Host) != http.StatusNotFound || status("/embed?v=dQw4w9WgXcQ", parsed.Host) != http.StatusNotFound {
		t.Fatal("document accepted unbound request")
	}
	second := begin()
	if second.DocumentUrl == first.DocumentUrl || second.EngineInstanceId == first.EngineInstanceId {
		t.Fatal("session capabilities reused")
	}
	if status(parsed.Path, parsed.Host) != http.StatusNotFound {
		t.Fatal("replaced engine still serves document")
	}
	parsed, _ = url.Parse(second.DocumentUrl)
	now = second.ExpiresAt
	if status(parsed.Path, parsed.Host) != http.StatusNotFound {
		t.Fatal("expired document still served")
	}
	r.Close()
	if _, err := http.Get(second.DocumentUrl); err == nil {
		t.Fatal("document listener survived runtime close")
	}
}

func TestP4K2DurationAndOutput(t *testing.T) {
	p := &testHostPlayer{}
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), HostPlayer: p, hostTicks: make(chan time.Time)})
	seedHostTracks(t, r)
	id := hostSession(t, r, r.hostDeviceID)
	hostCommand(t, r, id, "play", t.Name(), nil)
	waitHost(t, func() bool {
		s := playbackSession(t, r, id)
		snapshot := p.Snapshot()
		return s.PositionAnchor.DurationMs != nil && *s.PositionAnchor.DurationMs == snapshot.Duration*1000 && s.OutputId != nil && *s.OutputId == "hostAudio"
	})
	s := playbackSession(t, r, id)
	view, err := r.Playback.OfflineSnapshot(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	playbackCall(t, r, "detachPlaybackEngine", api.DetachPlaybackEngineRequest{Path: api.DetachPlaybackEnginePath{Id: *view.Runtime.AttachmentId}, Body: api.EngineDetach{AttachmentId: *view.Runtime.AttachmentId, Reason: "test", LastReportSequence: view.Runtime.LastAcceptedReportSequence}})
	if got := playbackSession(t, r, id); got.OutputId != nil {
		t.Fatalf("detached output=%v previous=%v", got.OutputId, s.OutputId)
	}
}

func TestP4K2DocumentCannotRestartAfterClose(t *testing.T) {
	s := &runtimeEmbed{sessions: map[string]runtimeEmbedSession{}}
	s.close()
	s.mu.Lock()
	err := s.startDocumentServer()
	s.mu.Unlock()
	defer s.close()
	if err == nil {
		t.Fatal("closed runtime restarted the document listener")
	}
}

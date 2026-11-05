package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"sync"
	"time"
	"ux-music-sidecar/internal/playback"
	"ux-music-sidecar/internal/repository"

	"github.com/google/uuid"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/storage"
)

type runtimeEmbedSession struct {
	playback, attachment, path string
	descriptor                 api.EmbedSessionDescriptor
}
type runtimeEmbed struct {
	runtime        *APIRuntime
	clock          func() time.Time
	mu             sync.Mutex
	sessions       map[string]runtimeEmbedSession
	closed         bool
	documentServer *http.Server
	documentOrigin string
	documentDone   chan struct{}
}

func (s *runtimeEmbed) Begin(ctx context.Context, c application.Caller, q api.EmbedSessionCreate) (api.EmbedSessionDescriptor, string, error) {
	snapshot, err := s.runtime.Playback.OfflineSnapshot(ctx, q.PlaybackSessionId)
	if err != nil {
		return api.EmbedSessionDescriptor{}, "", err
	}
	if snapshot.Session.State != "open" || snapshot.Session.TargetDeviceId != s.runtime.hostDeviceID || snapshot.Runtime.CurrentEntryId == nil {
		return api.EmbedSessionDescriptor{}, "", apicore.PreconditionFailed()
	}
	trackID := ""
	for _, entry := range snapshot.Queue.Entries {
		if entry.EntryId == *snapshot.Runtime.CurrentEntryId {
			trackID = entry.TrackId
		}
	}
	snap, err := s.runtime.repo.Snapshot(ctx)
	if err != nil {
		return api.EmbedSessionDescriptor{}, "", err
	}
	track, err := runtimeRead[api.Track](snap, storage.Tracks, trackID)
	snap.Close()
	if err != nil {
		return api.EmbedSessionDescriptor{}, "", err
	}
	source, err := track.Source.AsYouTubeTrackSource()
	if err != nil || source.VideoId != q.VideoId {
		return api.EmbedSessionDescriptor{}, "", apicore.PreconditionFailed()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.startDocumentServer(); err != nil {
		return api.EmbedSessionDescriptor{}, "", err
	}
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		return api.EmbedSessionDescriptor{}, "", err
	}
	path := "/embed/" + base64.RawURLEncoding.EncodeToString(token)
	id := "embed_" + uuid.NewString()
	actions := []string{"officialEmbed", "play", "pause", "stop", "seek"}
	attachment, err := s.runtime.Playback.AttachPlaybackEngine(ctx, c, api.AttachPlaybackEngineRequest{Body: api.EngineAttach{TargetDeviceId: snapshot.Session.TargetDeviceId, EngineInstanceId: id, BootEpoch: s.runtime.bootEpoch, Profile: api.EngineProfile{Kind: "host", AcceptedProfiles: []string{}, SupportedActions: actions}, SupportedActions: actions}})
	if err != nil {
		return api.EmbedSessionDescriptor{}, "", err
	}
	d := api.EmbedSessionDescriptor{SessionId: id, OfficialVideoId: q.VideoId, OriginPolicy: "officialOnly", DocumentUrl: s.documentOrigin + path, EngineInstanceId: id, AuthorityEpoch: attachment.AuthorityEpoch, DeviceSequence: "1", ExpiresAt: s.clock().Add(5 * time.Minute)}
	s.sessions[id] = runtimeEmbedSession{playback: q.PlaybackSessionId, attachment: attachment.AttachmentId, path: path, descriptor: d}
	return d, d.AuthorityEpoch, nil
}
func (s *runtimeEmbed) End(ctx context.Context, c application.Caller, d api.EmbedSessionDescriptor) error {
	s.mu.Lock()
	entry, ok := s.sessions[d.SessionId]
	s.mu.Unlock()
	if !ok {
		return apicore.NotFound()
	}
	_, err := s.runtime.Playback.DetachPlaybackEngine(ctx, c, api.DetachPlaybackEngineRequest{Path: api.DetachPlaybackEnginePath{Id: entry.attachment}, Body: api.EngineDetach{AttachmentId: entry.attachment, Reason: "closed"}})
	if err == nil {
		s.runtime.composition.SourceChanged(entry.playback)
		s.mu.Lock()
		delete(s.sessions, d.SessionId)
		s.mu.Unlock()
	}
	return err
}
func (s *runtimeEmbed) Report(ctx context.Context, c application.Caller, d api.EmbedSessionDescriptor, q api.EmbedEngineReport) (api.ReportAck, error) {
	s.mu.Lock()
	entry, ok := s.sessions[d.SessionId]
	s.mu.Unlock()
	if !ok || q.Report == nil {
		return api.ReportAck{}, apicore.NotFound()
	}
	var body api.EngineReportBatch
	if err := body.FromOnlineEngineReportBatch(api.OnlineEngineReportBatch{Kind: "online", Reports: []api.EngineReport{*q.Report}}); err != nil {
		return api.ReportAck{}, err
	}
	result, err := s.runtime.Playback.ReportPlaybackEngine(ctx, c, api.ReportPlaybackEngineRequest{Path: api.ReportPlaybackEnginePath{Id: entry.playback}, Body: body})
	if err != nil {
		return api.ReportAck{}, err
	}
	return result.AsReportAck()
}

type runtimeGain struct{ runtime *APIRuntime }

func (g runtimeGain) CurrentGain(ctx context.Context) (string, *float64, *float64, bool, error) {
	snap, err := g.runtime.repo.Snapshot(ctx)
	if err != nil {
		return "", nil, nil, false, err
	}
	defer snap.Close()
	after := ""
	for {
		entities, next := snap.List(storage.PlaybackSessions, repository.ListOptions{After: after, Limit: 200})
		for _, entity := range entities {
			var session api.PlaybackSession
			if err := json.Unmarshal(entity.Value, &session); err != nil {
				return "", nil, nil, false, err
			}
			if session.State == "closed" {
				continue
			}
			state, err := g.runtime.Playback.OfflineSnapshot(ctx, session.SessionId)
			if err != nil {
				return "", nil, nil, false, err
			}
			if state.Runtime.CurrentEntryId == nil {
				continue
			}
			for _, entry := range state.Queue.Entries {
				if entry.EntryId != *state.Runtime.CurrentEntryId {
					continue
				}
				measured, ok, err := (runtimeLoudness{repo: g.runtime.repo}).IntegratedLoudness(ctx, entry.TrackId)
				if err != nil {
					return "", nil, nil, false, err
				}
				gain := playback.NormalisationGainDb(state.Runtime.Processing, measured, ok && state.Queue.Policy.Analysed)
				return session.SessionId, gain, &measured, gain != nil, nil
			}
		}
		if next == "" {
			break
		}
		after = next
	}
	return "", nil, nil, false, snap.Err()
}

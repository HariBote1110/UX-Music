package phase3adapters

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"os"
	"path/filepath"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/librarymetadata"
	"ux-music-sidecar/internal/loudnessjobs"
	"ux-music-sidecar/internal/lyricsservice"
	"ux-music-sidecar/internal/officialyoutube"
	"ux-music-sidecar/internal/platformservice"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func read[T any](s repository.Snapshot, col, id string) (T, error) {
	var out T
	b, ok := s.Get(col, id)
	if s.Err() != nil {
		return out, apicore.InternalError()
	}
	if !ok {
		return out, apicore.NotFound()
	}
	if json.Unmarshal(b, &out) != nil {
		return out, apicore.InternalError()
	}
	return out, nil
}

type snapshotTracks struct{}

func (snapshotTracks) LookupTrack(_ context.Context, s repository.Snapshot, id api.TrackId) (api.Track, error) {
	return read[api.Track](s, storage.Tracks, id)
}
func (snapshotTracks) LookupAlbum(_ context.Context, s repository.Snapshot, id api.AlbumId) (api.Album, error) {
	return read[api.Album](s, storage.Albums, id)
}

type directoryGrant struct{ platform *platformservice.Service }

func (g directoryGrant) resolve(ctx context.Context, c application.Caller, id api.GrantId) (string, error) {
	paths, kind, err := g.platform.ResolveGrant(ctx, c, id)
	if err != nil {
		return "", err
	}
	if kind != "directory" || len(paths) != 1 {
		return "", apicore.InvalidRequest()
	}
	return paths[0], nil
}

type lyricsFiles struct{ c *Composition }

func (f lyricsFiles) Read(ctx context.Context, c application.Caller, kindSource, grant string) (lyricsservice.ImportFile, error) {
	if kindSource == "upload" {
		file, asset, err := f.c.upload.OpenCommittedUpload(ctx, c, grant, "lyrics")
		if err != nil {
			return lyricsservice.ImportFile{}, err
		}
		defer file.Close()
		b, err := io.ReadAll(io.LimitReader(file, 8<<20+1))
		if err != nil || len(b) > 8<<20 {
			return lyricsservice.ImportFile{}, apicore.InvalidRequest()
		}
		contentType, _, err := mime.ParseMediaType(asset.ContentType)
		if err != nil {
			return lyricsservice.ImportFile{}, apicore.InvalidRequest()
		}
		extension := ".txt"
		switch contentType {
		case "text/vtt":
			extension = ".vtt"
		case "application/x-subrip":
			extension = ".srt"
		case "application/x-lrc", "text/lrc":
			extension = ".lrc"
		}
		return lyricsservice.ImportFile{Name: "lyrics" + extension, Text: b}, nil
	}
	if kindSource != "grant" || grant == "" {
		return lyricsservice.ImportFile{}, apicore.CapabilityUnavailable()
	}
	if c.Principal.Kind == apicore.Local && c.Principal.DeviceID == f.c.host {
		c.Principal.DeviceID = ""
	}
	paths, kind, err := f.c.platform.ResolveGrant(ctx, c, grant)
	if err != nil {
		return lyricsservice.ImportFile{}, err
	}
	if kind != "file" || len(paths) != 1 {
		return lyricsservice.ImportFile{}, apicore.InvalidRequest()
	}
	file, err := os.Open(paths[0])
	if err != nil {
		return lyricsservice.ImportFile{}, apicore.PermissionDenied()
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, 8<<20+1))
	if err != nil || len(b) > 8<<20 {
		return lyricsservice.ImportFile{}, apicore.InvalidRequest()
	}
	return lyricsservice.ImportFile{Name: filepath.Base(paths[0]), Text: b}, nil
}

type artworkStore struct{ c *Composition }

var _ librarymetadata.ArtworkStore = artworkStore{}

func (a artworkStore) Put(ctx context.Context, id string, b []byte) error {
	// The public artwork ID is content addressed. Keep bytes private to the data directory.
	return a.c.storeArtwork(ctx, id, b)
}
func (a artworkStore) Get(ctx context.Context, id string) ([]byte, error) {
	return a.c.loadArtwork(ctx, id)
}

type lateLeases struct{ c *Composition }

func (l lateLeases) ActiveLease(id string) bool {
	m := l.c.current().Media
	return m != nil && m.ActiveLease(id)
}

type queueReader struct{}

func (queueReader) ReadQueue(ctx context.Context, c application.Caller, s repository.Snapshot, id string) (api.PlaybackQueueRecord, error) {
	if err := ctx.Err(); err != nil {
		return api.PlaybackQueueRecord{}, err
	}
	session, err := read[api.PlaybackSession](s, storage.PlaybackSessions, id)
	if err != nil {
		return api.PlaybackQueueRecord{}, err
	}
	if c.Principal.Kind != apicore.Local && (c.Principal.Kind != apicore.Device || session.TargetDeviceId != c.Principal.DeviceID) {
		return api.PlaybackQueueRecord{}, apicore.NotFound()
	}
	return read[api.PlaybackQueueRecord](s, storage.PlaybackQueues, id)
}

type lateSessions struct{ c *Composition }

func (l lateSessions) GetPlaybackSession(ctx context.Context, c application.Caller, q api.GetPlaybackSessionRequest) (api.PlaybackSession, error) {
	p := l.c.current().Playback
	if p == nil {
		return api.PlaybackSession{}, apicore.DependencyUnavailable()
	}
	if !c.Principal.Scopes.Has("playback.read") {
		if !c.Principal.Scopes.Has("playback.control") {
			return api.PlaybackSession{}, apicore.PermissionDenied()
		}
		scopes := apicore.ScopeSet{}
		for scope := range c.Principal.Scopes {
			scopes[scope] = struct{}{}
		}
		scopes["playback.read"] = struct{}{}
		c.Principal.Scopes = scopes
	}
	return p.GetPlaybackSession(ctx, c, q)
}

type pairedDevices struct{ c *Composition }

func (p pairedDevices) Paired(ctx context.Context, id string) (string, bool, error) {
	s, err := p.c.options.Repository.Snapshot(ctx)
	if err != nil {
		return "", false, apicore.InternalError()
	}
	defer s.Close()
	cr, err := read[api.CredentialRecord](s, storage.Credentials, id)
	if err != nil {
		return "", false, err
	}
	device, err := read[api.Device](s, storage.Devices, id)
	if err != nil {
		return "", false, err
	}
	return cr.CredentialGeneration, device.RevokedAt == nil && cr.RevokedAt == nil && !cr.NeedsPairing && p.c.options.Clock().Before(cr.ExpiresAt), nil
}

type runnerJobs struct {
	*jobs.Service
	c *Composition
}

func (j runnerJobs) Notify(n jobs.Notification) {
	if publisher := j.c.current().Events; publisher != nil {
		publisher.Notify(n)
	}
}

type lateGain struct{ c *Composition }

func (g lateGain) CurrentGain(ctx context.Context) (string, *float64, *float64, bool, error) {
	p := g.c.current().PlaybackGain
	if p == nil {
		return "", nil, nil, false, nil
	}
	return p.CurrentGain(ctx)
}

type lateDiagnostics struct{ c *Composition }

func (d lateDiagnostics) PlaybackGainDiagnostics(ctx context.Context, c application.Caller) (platformservice.PlaybackSample, error) {
	return d.c.loudness.PlaybackGainDiagnostics(ctx, c)
}

var _ loudnessjobs.PlaybackGainReader = lateGain{}

type lateEmbed struct{ c *Composition }

func (e lateEmbed) Begin(ctx context.Context, c application.Caller, q api.EmbedSessionCreate) (api.EmbedSessionDescriptor, string, error) {
	p := e.c.current().EmbedPlayback
	if p == nil {
		return api.EmbedSessionDescriptor{}, "", apicore.CapabilityUnavailable()
	}
	return p.Begin(ctx, c, q)
}
func (e lateEmbed) End(ctx context.Context, c application.Caller, q api.EmbedSessionDescriptor) error {
	p := e.c.current().EmbedPlayback
	if p == nil {
		return apicore.CapabilityUnavailable()
	}
	return p.End(ctx, c, q)
}
func (e lateEmbed) Report(ctx context.Context, c application.Caller, q api.EmbedSessionDescriptor, r api.EmbedEngineReport) (api.ReportAck, error) {
	p := e.c.current().EmbedPlayback
	if p == nil {
		return api.ReportAck{}, apicore.CapabilityUnavailable()
	}
	return p.Report(ctx, c, q, r)
}

var _ officialyoutube.EmbedPlayback = lateEmbed{}

// CancelJob is the runtime hook for the applied-proposal cancellation barrier.
// H2 calls it from its JobService adapter.
func (c *Composition) CancelJob(ctx context.Context, caller application.Caller, q api.CancelJobRequest) (api.Job, error) {
	j, err := c.options.Jobs.Get(ctx, caller.Principal, q.Path.Id)
	if err != nil {
		return j, err
	}
	if j.Revision != q.Body.ExpectedRevision {
		conflict := apicore.RevisionConflict()
		conflict.CurrentRevision = j.Revision
		return api.Job{}, conflict
	}
	if j.OperationId == "proposeSyncMutation" && j.Status == "succeeded" {
		return c.runner.CancelAppliedProposal(ctx, caller, j.JobId)
	}
	return c.options.Jobs.CancelAtRevision(ctx, caller.Principal, q.Path.Id, q.Body.ExpectedRevision)
}

type lyricsAssets struct{ c *Composition }

func (a lyricsAssets) Prepare(ctx context.Context, caller application.Caller, asset api.Asset, data []byte) (api.MediaLease, error) {
	a.c.mu.Lock()
	if a.c.closed {
		a.c.mu.Unlock()
		return api.MediaLease{}, apicore.Cancelled()
	}
	m := a.c.runtime.Media
	if m == nil {
		a.c.mu.Unlock()
		return api.MediaLease{}, apicore.DependencyUnavailable()
	}
	subject := caller.Principal.DeviceID
	if caller.Principal.Kind == apicore.Local {
		subject = a.c.host
	}
	a.c.subjects[subject] = struct{}{}
	a.c.wg.Add(1)
	a.c.mu.Unlock()
	defer a.c.wg.Done()
	ref, err := a.c.blobs.Create(ctx)
	if err != nil {
		return api.MediaLease{}, apicore.InternalError()
	}
	defer a.c.blobs.RemoveStaging(context.WithoutCancel(ctx), ref)
	if err = a.c.blobs.Append(ctx, ref, 0, bytes.NewReader(data), int64(len(data))); err == nil {
		err = a.c.blobs.Promote(ctx, ref, asset.Sha256)
	}
	if err != nil {
		return api.MediaLease{}, apicore.InternalError()
	}
	return m.PublishBlobAsset(ctx, caller, asset)
}

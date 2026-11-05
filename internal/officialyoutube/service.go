// Package officialyoutube registers official player sources and official metadata.
package officialyoutube

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type JobService interface {
	AcceptInCommit(context.Context, jobs.AcceptRequest, jobs.CommitExtras) (api.Job, error)
	Start(string, jobs.Runner) error
}
type MetadataProvider interface {
	Video(context.Context, string) (api.YouTubeResolutionResult, error)
	Playlist(context.Context, string) (PlaylistMetadata, error)
}
type PlaylistMetadata struct {
	Title string
	Items []PlaylistVideo
}
type PlaylistVideo struct {
	VideoID    string
	SkipReason string
	Metadata   *api.YouTubeResolutionResult
}
type PlaylistWriter interface {
	CreatePlaylist(context.Context, application.Caller, api.CreatePlaylistRequest) (api.Playlist, error)
	AddPlaylistEntries(context.Context, application.Caller, api.AddPlaylistEntriesRequest) (api.Playlist, error)
}

// Begin supplies the authoritative epoch and a session-scoped loopback document URL. The adapter
// checks playback ownership and the current queue entry before creating a player.
type EmbedPlayback interface {
	Begin(context.Context, application.Caller, api.EmbedSessionCreate) (api.EmbedSessionDescriptor, string, error)
	End(context.Context, application.Caller, api.EmbedSessionDescriptor) error
	Report(context.Context, application.Caller, api.EmbedSessionDescriptor, api.EmbedEngineReport) (api.ReportAck, error)
}
type Options struct {
	Repository repository.Repository
	Clock      func() time.Time
	Random     io.Reader
	Jobs       JobService
	Provider   MetadataProvider
	Playlists  PlaylistWriter
	Playback   EmbedPlayback
	APIKey     func() string
}
type Service struct {
	options  Options
	schemas  openapi3.Schemas
	mu       sync.Mutex
	sessions map[string]*embedState
}

func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Random == nil {
		o.Random = rand.Reader
	}
	if o.Provider == nil {
		o.Provider = &HTTPProvider{APIKey: o.APIKey}
	}
	doc, e := openapi3.NewLoader().LoadFromData(registry.Spec)
	if e != nil {
		panic(e)
	}
	return &Service{options: o, schemas: doc.Components.Schemas, sessions: map[string]*embedState{}}
}
func ptr[T any](v T) *T   { return &v }
func raw(v any) []byte    { b, _ := json.Marshal(v); return b }
func digest(v any) string { h := sha256.Sum256(raw(v)); return hex.EncodeToString(h[:]) }
func subject(c application.Caller) string {
	return digest([]string{string(c.Principal.Kind), c.Principal.DeviceID, c.Principal.CredentialGeneration})
}
func failure(e error) error {
	if e == nil {
		return nil
	}
	var a *apicore.APIError
	if errors.As(e, &a) {
		return a
	}
	if errors.Is(e, context.Canceled) {
		return apicore.Cancelled()
	}
	if errors.Is(e, context.DeadlineExceeded) {
		return apicore.DeadlineExceeded()
	}
	return apicore.InternalError()
}
func (s *Service) validate(name string, v any) error {
	var x any
	if json.Unmarshal(raw(v), &x) != nil || s.schemas[name].Value.VisitJSON(x) != nil {
		return apicore.InvalidRequest()
	}
	return nil
}

var videoPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
var playlistPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{13,64}$`)

func officialURL(input string) (*url.URL, error) {
	u, e := url.Parse(input)
	if e != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Port() != "" {
		return nil, apicore.InvalidRequest()
	}
	switch strings.ToLower(u.Host) {
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com", "youtu.be":
		u.Host = strings.ToLower(u.Host)
		return u, nil
	}
	return nil, apicore.InvalidRequest()
}
func ParseVideoID(input string) (string, error) {
	if videoPattern.MatchString(input) {
		return input, nil
	}
	u, e := officialURL(input)
	if e != nil {
		return "", e
	}
	id := ""
	if u.Host == "youtu.be" {
		id = strings.TrimPrefix(u.Path, "/")
	} else {
		switch {
		case u.Path == "/watch":
			if len(u.Query()["v"]) != 1 {
				return "", apicore.InvalidRequest()
			}
			id = u.Query().Get("v")
		case strings.HasPrefix(u.Path, "/shorts/"):
			id = strings.TrimPrefix(u.Path, "/shorts/")
		case strings.HasPrefix(u.Path, "/embed/"):
			id = strings.TrimPrefix(u.Path, "/embed/")
		}
	}
	if !videoPattern.MatchString(id) {
		return "", apicore.InvalidRequest()
	}
	return id, nil
}
func ParsePlaylistID(input string) (string, error) {
	u, e := officialURL(input)
	if e != nil {
		return "", e
	}
	if u.Host == "youtu.be" || u.Path != "/playlist" || len(u.Query()["list"]) != 1 || !playlistPattern.MatchString(u.Query().Get("list")) {
		return "", apicore.InvalidRequest()
	}
	return u.Query().Get("list"), nil
}
func canonical(id string) string { return "https://www.youtube.com/watch?v=" + id }
func put(q *repository.CommitRequest, col, id string, v any) {
	b := raw(v)
	q.Entities = append(q.Entities, repository.EntityChange{Collection: col, ID: id, Value: b})
	q.ChangeLog = append(q.ChangeLog, repository.ChangeLogEntry{Collection: col, ID: id, Value: b})
}

type receipt struct {
	Hash   string
	Result json.RawMessage
}

func mutate[T any](ctx context.Context, s *Service, c application.Caller, op string, input any, build func(repository.Snapshot, string, *repository.CommitRequest) (T, error)) (T, error) {
	var zero T
	if c.RequestID == "" {
		return zero, apicore.InvalidRequest()
	}
	key := "officialyoutube:" + digest([]string{subject(c), op, c.RequestID})
	hash := digest(input)
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return zero, failure(e)
		}
		stored, ok := snap.Receipt(key)
		if ok {
			var r receipt
			e = json.Unmarshal(stored.Response, &r)
			readErr := snap.Err()
			snap.Close()
			if e != nil || readErr != nil {
				return zero, apicore.InternalError()
			}
			if r.Hash != hash {
				return zero, apicore.PreconditionFailed()
			}
			var out T
			if json.Unmarshal(r.Result, &out) != nil {
				return zero, apicore.InternalError()
			}
			return out, nil
		}
		n, e := strconv.ParseUint(snap.Revision(), 10, 64)
		if e != nil || n == ^uint64(0) {
			snap.Close()
			return zero, apicore.ResourceBusy()
		}
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		out, e := build(snap, strconv.FormatUint(n+1, 10), &q)
		if e == nil {
			e = snap.Err()
		}
		snap.Close()
		if e != nil {
			return zero, failure(e)
		}
		q.Receipts = append(q.Receipts, repository.Receipt{Key: key, Response: raw(receipt{hash, raw(out)})})
		_, e = s.options.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return out, failure(e)
	}
	return zero, apicore.ResourceBusy()
}
func (s *Service) RegisterYouTube(ctx context.Context, c application.Caller, q api.RegisterYouTubeRequest) (api.Track, error) {
	if e := s.validate("RegisterYouTubeRequest", q); e != nil {
		return api.Track{}, e
	}
	return mutate(ctx, s, c, "registerYouTube", q, func(snap repository.Snapshot, rev string, commit *repository.CommitRequest) (api.Track, error) {
		id := ""
		var metadata *api.YouTubeResolutionResult
		if q.Body.VideoId != nil {
			if !videoPattern.MatchString(*q.Body.VideoId) {
				return api.Track{}, apicore.InvalidRequest()
			}
			id = *q.Body.VideoId
		}
		if q.Body.ResolutionJobId != nil {
			record, ok := snap.Job(*q.Body.ResolutionJobId)
			var j api.Job
			var d api.JobDefinition
			b, has := snap.Get(storage.JobDefinitions, *q.Body.ResolutionJobId)
			if !ok || !has || json.Unmarshal(record.Value, &j) != nil || json.Unmarshal(b, &d) != nil {
				return api.Track{}, apicore.NotFound()
			}
			if c.Principal.Kind != apicore.Local && (j.OwnerDeviceId != c.Principal.DeviceID || string(d.OwnerKind) != string(c.Principal.Kind)) {
				return api.Track{}, apicore.PermissionDenied()
			}
			if j.Status != "succeeded" || j.Result == nil || j.OperationId != "resolveYouTube" {
				return api.Track{}, apicore.PreconditionFailed()
			}
			m, e := j.Result.AsYouTubeResolutionResult()
			if e != nil || !videoPattern.MatchString(m.VideoId) || (id != "" && id != m.VideoId) {
				return api.Track{}, apicore.PreconditionFailed()
			}
			id = m.VideoId
			metadata = &m
		}
		return s.register(snap, rev, commit, id, metadata)
	})
}
func (s *Service) register(snap repository.Snapshot, rev string, q *repository.CommitRequest, id string, m *api.YouTubeResolutionResult) (api.Track, error) {
	if !videoPattern.MatchString(id) {
		return api.Track{}, apicore.InvalidRequest()
	}
	for after := ""; ; {
		rows, next := snap.List(storage.Tracks, repository.ListOptions{After: after, Limit: 200})
		for _, row := range rows {
			var t api.Track
			if json.Unmarshal(row.Value, &t) != nil {
				return t, apicore.InternalError()
			}
			kind, _ := t.Source.Discriminator()
			if kind == "youtube" {
				src, e := t.Source.AsYouTubeTrackSource()
				if e != nil {
					return t, apicore.InternalError()
				}
				if src.VideoId == id {
					return t, nil
				}
			}
		}
		if next == "" {
			break
		}
		after = next
	}
	t := api.Track{Id: "yt_" + id, Title: id, Artists: []api.ArtistCredit{}, Revision: rev, Statistics: api.TrackStatistics{PlayCount: "0"}, Availability: api.TrackAvailability{State: "officialPlayerRequired", LocalAudio: false, Playable: true, RemoteDeviceIds: []string{}, Revision: rev}}
	t.Metadata = api.TrackMetadata{Genres: []string{}, Composers: []api.Credit{}, OriginalTechnicalMetadata: api.OriginalTechnicalMetadata{Format: "unknown", FormatLabel: ""}}
	if m != nil {
		if m.Author != nil {
			t.Metadata.ArtistText = *m.Author
		}
		t.Title = m.Title
		t.DurationSeconds = m.DurationSeconds
	}
	_ = t.Source.FromYouTubeTrackSource(api.YouTubeTrackSource{Kind: "youtube", VideoId: id, CanonicalUrl: canonical(id), Playback: "officialEmbed", PresentationHint: "video"})
	if e := s.validate("Track", t); e != nil {
		return t, apicore.InternalError()
	}
	put(q, storage.Tracks, t.Id, t)
	return t, nil
}

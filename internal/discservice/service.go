// Package discservice owns local disc discovery, metadata selection and ripping.
package discservice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"sync"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/pkg/cdrip"
)

type GrantResolver interface {
	ResolveGrant(context.Context, application.Caller, api.GrantId) ([]string, api.FileGrantKind, error)
}
type GrantIssuer interface {
	IssueFileGrant(context.Context, application.Caller, []string) (api.GrantId, error)
}
type LibraryImporter interface {
	ImportLocalFiles(context.Context, application.Caller, api.ImportLocalFilesRequest) (api.Job, error)
}
type ArtworkImporter interface {
	ImportArtwork(context.Context, application.Caller, api.LocalFileImport) (api.Job, error)
}
type JobService interface {
	AcceptInCommit(context.Context, jobs.AcceptRequest, jobs.CommitExtras) (api.Job, error)
	Start(string, jobs.Runner) error
}
type DiscBackend interface {
	List(context.Context) ([]Drive, error)
	RipTrack(context.Context, string, cdrip.Track, api.DiscRipCreateMode, api.DiscEncoding, string) error
	Eject(context.Context, string) error
}
type Drive struct {
	ID     string
	TOC    cdrip.TOC
	CDText *cdrip.ReleaseInfo
}
type Candidate struct {
	Artist         string
	Year           *int
	Provider       string
	Metadata       api.DiscMetadata
	Score          float64
	Titles         []string
	ArtworkURL     string
	ArtworkWarning string
}
type MetadataSource interface {
	Name() string
	Search(context.Context, Drive, api.DiscMetadataSearch) ([]Candidate, error)
}
type Options struct {
	Repository repository.Repository
	Clock      func() time.Time
	Random     io.Reader
	Jobs       JobService
	Drives     DiscBackend
	Metadata   []MetadataSource
	Grants     GrantResolver
	Issuer     GrantIssuer
	Importer   LibraryImporter
	Artwork    ArtworkImporter
}
type discState struct {
	drive      Drive
	candidates map[string]Candidate
	selected   *Candidate
	revision   uint64
}
type searchState struct {
	discID     string
	candidates []Candidate
	expires    time.Time
}
type Service struct {
	options    Options
	schemas    map[string]*openapi3.SchemaRef
	mu         sync.Mutex
	mutationMu sync.Mutex
	refreshMu  sync.Mutex
	discs      map[string]*discState
	searches   map[string]searchState
	busy       map[string]string
	// startFailed holds jobs whose acceptance committed but whose Start
	// failed in this process, so a retry can start them (see accept).
	startFailed map[string]bool
}

func New(o Options) (*Service, error) {
	if o.Repository == nil {
		return nil, apicore.InvalidRequest()
	}
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Random == nil {
		o.Random = rand.Reader
	}
	spec, e := openapi3.NewLoader().LoadFromData(registry.Spec)
	if e != nil {
		return nil, failure(e)
	}
	o.Metadata = append([]MetadataSource(nil), o.Metadata...)
	return &Service{options: o, schemas: spec.Components.Schemas, discs: map[string]*discState{}, searches: map[string]searchState{}, busy: map[string]string{}, startFailed: map[string]bool{}}, nil
}
func raw(v any) []byte                { b, _ := json.Marshal(v); return b }
func clone[T any](v T) T              { var out T; _ = json.Unmarshal(raw(v), &out); return out }
func digest(v any) string             { h := sha256.Sum256(raw(v)); return hex.EncodeToString(h[:]) }
func DiscID(toc cdrip.TOC) api.DiscId { return "disc_" + digest(toc) }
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
	if errors.Is(e, cdrip.ErrNoDisc) {
		return apicore.NotFound()
	}
	if errors.Is(e, cdrip.ErrDriveBusy) {
		return apicore.ResourceBusy()
	}
	return apicore.InternalError()
}
func local(c application.Caller, mutating bool) error {
	if c.Principal.Kind != apicore.Local {
		return apicore.PermissionDenied()
	}
	if mutating && c.RequestID == "" {
		return apicore.InvalidRequest()
	}
	return nil
}
func (s *Service) validate(name string, v any) error {
	var value any
	if json.Unmarshal(raw(v), &value) != nil {
		return apicore.InvalidRequest()
	}
	if s.schemas[name].Value.VisitJSON(value) != nil {
		return apicore.InvalidRequest()
	}
	return nil
}
func increment(v string) (string, error) {
	n, e := strconv.ParseUint(v, 10, 64)
	if e != nil || n == ^uint64(0) {
		return "", apicore.InternalError()
	}
	return strconv.FormatUint(n+1, 10), nil
}
func binding(c application.Caller, op string, input any) (string, string) {
	return "disc:" + digest([]string{string(c.Principal.Kind), c.Principal.DeviceID, c.Principal.CredentialGeneration, c.RequestID}), digest(struct {
		Operation string
		Input     any
	}{op, input})
}

type receipt struct {
	Hash     string
	Response json.RawMessage
}

func replay(snap repository.Snapshot, key, hash string, out any) (bool, error) {
	r, ok := snap.Receipt(key)
	if !ok {
		return false, failure(snap.Err())
	}
	var saved receipt
	if json.Unmarshal(r.Response, &saved) != nil {
		return false, apicore.InternalError()
	}
	if saved.Hash != hash {
		return false, apicore.PreconditionFailed()
	}
	if out != nil && json.Unmarshal(saved.Response, out) != nil {
		return false, apicore.InternalError()
	}
	return true, nil
}
func addEntities(c *repository.CommitRequest, changes ...repository.EntityChange) {
	c.Entities = append(c.Entities, changes...)
	for _, v := range changes {
		c.ChangeLog = append(c.ChangeLog, repository.ChangeLogEntry{Collection: v.Collection, ID: v.ID, Value: v.Value, Delete: v.Delete})
	}
}

func (s *Service) refresh(ctx context.Context) ([]Drive, error) {
	if s.options.Drives == nil {
		return nil, apicore.DependencyUnavailable()
	}
	// Serialise enumeration with application: without this, two concurrent
	// refreshes can apply their drive lists out of order and let the older
	// list clear state the newer one just recorded.
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	drives, e := s.options.Drives.List(ctx)
	if errors.Is(e, cdrip.ErrNoDisc) {
		drives = []Drive{}
		e = nil
	}
	if e != nil {
		return nil, failure(e)
	}
	// Validate and de-duplicate before touching any state, so a malformed
	// entry cannot leave a half-applied list behind. Two drives holding
	// the same disc share one identity and are reported once.
	unique := []Drive{}
	seen := map[string]bool{}
	for _, d := range drives {
		if d.ID == "" || len(d.TOC.Tracks) == 0 {
			return nil, apicore.InternalError()
		}
		id := DiscID(d.TOC)
		if seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, d)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range unique {
		id := DiscID(d.TOC)
		if old := s.discs[id]; old != nil {
			old.drive = clone(d)
		} else {
			s.discs[id] = &discState{drive: clone(d), candidates: map[string]Candidate{}}
		}
	}
	for id, state := range s.discs {
		if !seen[id] && s.busy[state.drive.ID] == "" {
			// A drive with work in flight keeps its state even when a
			// transient enumeration omits it; the next refresh after the
			// job ends reconciles it.
			s.clearLocked(id)
		}
	}
	return clone(unique), nil
}
func (s *Service) clearLocked(id string) {
	delete(s.discs, id)
	for j, v := range s.searches {
		if v.discID == id {
			delete(s.searches, j)
		}
	}
}
func (s *Service) tokenLocked() (string, error) {
	b := make([]byte, 24)
	if _, e := io.ReadFull(s.options.Random, b); e != nil {
		return "", failure(e)
	}
	return hex.EncodeToString(b), nil
}
func (s *Service) ListDiscs(ctx context.Context, c application.Caller, q api.ListDiscsRequest) (api.DiscPage, error) {
	var out api.DiscPage
	if e := local(c, false); e != nil {
		return out, e
	}
	if e := s.validate("ListDiscsRequest", q); e != nil {
		return out, e
	}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return out, failure(e)
	}
	rev := snap.Revision()
	e = snap.Err()
	snap.Close()
	if e != nil {
		return out, failure(e)
	}
	drives, e := s.refresh(ctx)
	if e != nil {
		return out, e
	}
	out = api.DiscPage{Revision: rev, EventWatermark: rev, Items: []api.Disc{}}
	for _, d := range drives {
		m := fromRelease(d, cdrip.ReleaseInfo{Title: d.ID})
		if d.CDText != nil {
			m = fromRelease(d, *d.CDText)
		}
		out.Items = append(out.Items, api.Disc{DiscId: DiscID(d.TOC), DisplayName: m.Metadata.Title, Tracks: m.Metadata.Tracks})
	}
	s.mu.Lock()
	out.SnapshotCursor, e = s.tokenLocked()
	s.mu.Unlock()
	return out, e
}

// MetadataCandidates returns private search details for the composition layer.
func (s *Service) MetadataCandidates(ctx context.Context, c application.Caller, id api.JobId) ([]api.DiscMetadata, error) {
	if e := local(c, false); e != nil {
		return nil, e
	}
	if e := ctx.Err(); e != nil {
		return nil, failure(e)
	}
	if _, e := s.refresh(ctx); e != nil {
		return nil, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.searches[id]
	if !ok || !s.options.Clock().Before(v.expires) {
		return nil, apicore.NotFound()
	}
	out := []api.DiscMetadata{}
	for _, m := range v.candidates {
		if state := s.discs[v.discID]; state != nil && state.selected != nil && state.selected.Metadata.ReleaseId == m.Metadata.ReleaseId {
			m = *state.selected
		}
		out = append(out, clone(m.Metadata))
	}
	return out, nil
}
func fromRelease(d Drive, r cdrip.ReleaseInfo) Candidate {
	m := Candidate{Metadata: api.DiscMetadata{ReleaseId: r.ID, Title: r.Title, Tracks: []api.DiscTrack{}}, Titles: []string{}, ArtworkURL: r.Artwork, Artist: r.Artist}
	if r.Year > 0 && r.Year <= 9999 {
		year := r.Year
		m.Year = &year
	}
	for _, t := range d.TOC.Tracks {
		if !t.Audio {
			continue
		}
		track := cdrip.Track{Number: t.Number, Title: "Track " + strconv.Itoa(t.Number)}
		for _, v := range r.Tracks {
			if v.Number == t.Number {
				track = v
				break
			}
		}
		md := api.TrackMetadata{ArtistText: track.Artist, AlbumArtistText: r.Artist, Composers: []api.Credit{}, Genres: []string{}, TrackNumber: &track.Number, OriginalTechnicalMetadata: api.OriginalTechnicalMetadata{Format: "wav", FormatLabel: "CD-DA"}}
		m.Metadata.Tracks = append(m.Metadata.Tracks, api.DiscTrack{TrackNumber: t.Number, DurationSeconds: float64(t.Length) / 75, Metadata: md, Title: &track.Title})
		m.Titles = append(m.Titles, track.Title)
	}
	return m
}

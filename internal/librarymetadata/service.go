// Package librarymetadata implements metadata and artwork application operations.
package librarymetadata

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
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
	"ux-music-sidecar/internal/storage"
)

type GrantResolver interface {
	ResolveGrant(ctx context.Context, caller application.Caller, id api.GrantId) (paths []string, kind api.FileGrantKind, err error)
}
type JobAcceptor interface {
	AcceptInCommit(context.Context, jobs.AcceptRequest, jobs.CommitExtras) (api.Job, error)
	Start(string, jobs.Runner) error
}

// ArtworkStore retains immutable content addressed bytes, independently of DTOs.
type ArtworkStore interface {
	Put(context.Context, string, []byte) error
	Get(context.Context, string) ([]byte, error)
}
type TagIO interface {
	Read(context.Context, string) (TagData, error)
	Write(context.Context, string, TagWrite) error
}
type TagData struct {
	Title                string
	Album                string
	Metadata             api.TrackMetadata
	Writable             bool
	UnwritableReason     string
	HasArtwork           bool
	BitrateBitsPerSecond int
	DurationSeconds      float64
}
type TagWrite struct {
	Patch   api.TrackMetadataPatch
	Album   *string
	Artwork *[]byte
}
type Options struct {
	Repository repository.Repository
	Clock      func() time.Time
	Jobs       JobAcceptor
	Tags       TagIO
	Artwork    ArtworkStore
	Grants     GrantResolver
}
type Service struct {
	options     Options
	schemas     map[string]*openapi3.SchemaRef
	contractErr error
	acceptMu    sync.Mutex
	locksMu     sync.Mutex
	locks       map[string]*pathLock
}
type pathLock struct {
	token chan struct{}
	users int
}

func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Tags == nil {
		o.Tags = TaglibIO{}
	}
	d, e := openapi3.NewLoader().LoadFromData(registry.Spec)
	s := &Service{options: o, contractErr: e, locks: map[string]*pathLock{}}
	if e == nil {
		s.schemas = d.Components.Schemas
	}
	return s
}
func (s *Service) validate(name string, v any) error {
	if s.contractErr != nil {
		return apicore.InternalError()
	}
	var x any
	b, e := json.Marshal(v)
	if e != nil {
		return apicore.InvalidRequest()
	}
	if json.Unmarshal(b, &x) != nil {
		return apicore.InvalidRequest()
	}
	ref := s.schemas[name]
	if ref == nil {
		return apicore.InternalError()
	}
	if ref.Value.VisitJSON(x) != nil {
		return apicore.InvalidRequest()
	}
	return nil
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
func raw(v any) []byte       { b, _ := json.Marshal(v); return b }
func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func next(rev string) (string, error) {
	n, e := strconv.ParseUint(rev, 10, 64)
	if e != nil || n == ^uint64(0) {
		return "", apicore.ResourceBusy()
	}
	return strconv.FormatUint(n+1, 10), nil
}
func put(q *repository.CommitRequest, col, id string, v any) {
	b := raw(v)
	for i := range q.Entities {
		if q.Entities[i].Collection == col && q.Entities[i].ID == id {
			q.Entities[i] = repository.EntityChange{Collection: col, ID: id, Value: b}
			for j := range q.ChangeLog {
				if q.ChangeLog[j].Collection == col && q.ChangeLog[j].ID == id {
					q.ChangeLog[j] = repository.ChangeLogEntry{Collection: col, ID: id, Value: b}
				}
			}
			return
		}
	}
	q.Entities = append(q.Entities, repository.EntityChange{Collection: col, ID: id, Value: b})
	q.ChangeLog = append(q.ChangeLog, repository.ChangeLogEntry{Collection: col, ID: id, Value: b})
}
func remove(q *repository.CommitRequest, col, id string) {
	q.Entities = append(q.Entities, repository.EntityChange{Collection: col, ID: id, Delete: true})
	q.ChangeLog = append(q.ChangeLog, repository.ChangeLogEntry{Collection: col, ID: id, Delete: true})
}
func load[T any](snap repository.Snapshot, col, id string) (T, error) {
	var v T
	b, ok := snap.Get(col, id)
	if snap.Err() != nil {
		return v, failure(snap.Err())
	}
	if !ok {
		return v, apicore.NotFound()
	}
	if json.Unmarshal(b, &v) != nil {
		return v, apicore.InternalError()
	}
	return v, nil
}
func canonical(path string) string {
	p, e := filepath.EvalSymlinks(path)
	if e == nil {
		path = p
	}
	p, e = filepath.Abs(path)
	if e == nil {
		path = p
	}
	return filepath.Clean(path)
}
func (s *Service) lock(ctx context.Context, path string) (func(), error) {
	path = canonical(path)
	s.locksMu.Lock()
	l := s.locks[path]
	if l == nil {
		l = &pathLock{token: make(chan struct{}, 1)}
		l.token <- struct{}{}
		s.locks[path] = l
	}
	l.users++
	s.locksMu.Unlock()
	releaseRef := func() {
		s.locksMu.Lock()
		defer s.locksMu.Unlock()
		l.users--
		if l.users == 0 {
			delete(s.locks, path)
		}
	}
	select {
	case <-ctx.Done():
		releaseRef()
		return nil, failure(ctx.Err())
	case <-l.token:
		return func() { l.token <- struct{}{}; releaseRef() }, nil
	}
}

var metadataFields = []string{"albumArtistText", "artistText", "composerText", "composers", "discNumber", "discTotal", "genreText", "genres", "releaseDate", "trackNumber", "trackTotal"}
var writableFields = []string{"title", "albumId", "albumTitle", "artistText", "albumArtistText", "composerText", "composers", "genreText", "genres", "releaseDate", "trackNumber", "trackTotal", "discNumber", "discTotal", "artworkId"}

func fields(v any) map[string]any { var m map[string]any; _ = json.Unmarshal(raw(v), &m); return m }
func sameField(a, b any) bool {
	normal := func(v any) any {
		if n, ok := v.(float64); ok && n == 0 {
			return nil
		}
		if text, ok := v.(string); ok && text == "" {
			return nil
		}
		return v
	}
	return reflect.DeepEqual(normal(a), normal(b))
}
func (s *Service) GetTrackMetadata(ctx context.Context, c application.Caller, q api.GetTrackMetadataRequest) (api.TrackMetadataSnapshot, error) {
	out := api.TrackMetadataSnapshot{Items: []api.TrackMetadataItem{}}
	if e := s.validate("GetTrackMetadataRequest", q); e != nil {
		return out, e
	}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return out, failure(e)
	}
	defer snap.Close()
	out.Revision = snap.Revision()
	seen := map[string]bool{}
	values := []map[string]any{}
	for _, id := range q.Body.TrackIds {
		if seen[id] {
			continue
		}
		seen[id] = true
		tr, e := load[api.Track](snap, storage.Tracks, id)
		if e != nil {
			return out, e
		}
		it := api.TrackMetadataItem{TrackId: id, Metadata: tr.Metadata, MixedFields: []string{}, WritableFields: append([]string{}, writableFields...)}
		m := fields(tr.Metadata)
		m["title"] = tr.Title
		m["albumId"] = tr.AlbumId
		values = append(values, m)
		writable := false
		reason := "no readable local file"
		loc, e := load[api.FileLocator](snap, storage.FileLocators, id)
		if e == nil {
			unlock, e := s.lock(ctx, loc.Path)
			if e != nil {
				return out, e
			}
			d, err := s.options.Tags.Read(ctx, loc.Path)
			unlock()
			if err == nil {
				writable = d.Writable
				reason = normaliseLibraryOnlyReason(d.UnwritableReason)
				it.FileTitle = &d.Title
				it.FileAlbumTitle = &d.Album
				it.FileMetadata = &d.Metadata
				it.FileHasArtwork = &d.HasArtwork
				it.BitrateBitsPerSecond = &d.BitrateBitsPerSecond
				it.DurationSeconds = &d.DurationSeconds
				diff := []string{}
				if writable {
					fm := fields(d.Metadata)
					for _, key := range metadataFields {
						if !sameField(m[key], fm[key]) {
							diff = append(diff, key)
						}
					}
					if tr.Title != d.Title {
						diff = append(diff, "title")
					}
					hasArt := tr.ArtworkId != nil
					albumTitle := ""
					if _, ok := snap.Get(storage.ArtworkAssociations, id); ok {
						hasArt = true
					}
					if tr.AlbumId != nil {
						a, e := load[api.Album](snap, storage.Albums, *tr.AlbumId)
						if e == nil {
							albumTitle = a.Title
							if a.ArtworkId != nil {
								hasArt = true
							}
						} else {
							var public *apicore.APIError
							if !errors.As(e, &public) || public.Code != "not_found" {
								return out, e
							}
						}
					}
					if albumTitle != d.Album {
						diff = append(diff, "album")
					}
					if d.HasArtwork && !hasArt {
						diff = append(diff, "artwork")
					}
				}
				it.MismatchedFields = &diff
			} else {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return out, failure(err)
				}
				reason = "file tags could not be read"
			}
		} else {
			var a *apicore.APIError
			if !errors.As(e, &a) || a.Code != "not_found" {
				return out, e
			}
		}
		it.TagWritable = &writable
		if !writable {
			if reason == "" {
				reason = "file tags are not writable"
			}
			it.UnwritableReason = &reason
		}
		out.Items = append(out.Items, it)
	}
	for _, key := range append(append([]string{}, metadataFields...), "title", "albumId") {
		for i := 1; i < len(values); i++ {
			if !reflect.DeepEqual(values[0][key], values[i][key]) {
				for j := range out.Items {
					out.Items[j].MixedFields = append(out.Items[j].MixedFields, key)
				}
				break
			}
		}
	}
	return out, failure(snap.Err())
}

// Apply typed patches via their JSON union representation, retaining omitted fields.
func applyPatch(tr *api.Track, p api.TrackMetadataPatch) error {
	tm := fields(*tr)
	mm := fields(tr.Metadata)
	for key, v := range fields(p) {
		// albumTitle finds or creates an album, which needs the commit; the runner applies it.
		if key == "albumTitle" {
			continue
		}
		patch, ok := v.(map[string]any)
		if !ok {
			return apicore.InvalidRequest()
		}
		target := mm
		if key == "title" || key == "albumId" || key == "durationSeconds" {
			target = tm
		}
		switch patch["kind"] {
		case "set":
			target[key] = patch["value"]
		case "clear":
			switch key {
			case "title", "artistText", "albumArtistText", "composerText", "genreText":
				target[key] = ""
			case "genres", "composers":
				target[key] = []any{}
			default:
				delete(target, key)
			}
		default:
			return apicore.InvalidRequest()
		}
	}
	tm["metadata"] = mm
	var patched api.Track
	if json.Unmarshal(raw(tm), &patched) != nil {
		return apicore.InvalidRequest()
	}
	*tr = patched
	return nil
}
func idPatch(p *api.IdPatch, previous *string) (*string, error) {
	if p == nil || string(raw(p)) == "null" {
		return previous, nil
	}
	var v struct {
		Kind  string
		Value string
	}
	if json.Unmarshal(raw(p), &v) != nil {
		return nil, apicore.InvalidRequest()
	}
	switch v.Kind {
	case "set":
		return &v.Value, nil
	case "clear":
		return nil, nil
	}
	return nil, apicore.InvalidRequest()
}

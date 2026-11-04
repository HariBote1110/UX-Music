// Package librarycatalog reads the contract library and owns collection ordering.
package librarycatalog

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type PlaylistTracks interface {
	PlaylistTrackIds(context.Context, application.Caller, api.PlaylistId) ([]api.TrackId, api.Revision, error)
}
type RecommendationTracks interface {
	RecommendationTrackIds(context.Context, application.Caller, api.CollectionRef) ([]api.TrackId, error)
}
type BlobInventory interface {
	StatBlob(context.Context, string) (os.FileInfo, error)
}
type Options struct {
	Blobs           BlobInventory
	Repository      repository.Repository
	Clock           func() time.Time
	Playlists       PlaylistTracks
	Recommendations RecommendationTracks
	// Stat must report an error for an unreadable file. The default opens the file.
	Stat func(string) (os.FileInfo, error)
	// ResolveGrant resolves a local file-selection grant without exposing paths on the wire.
	ResolveGrant func(context.Context, application.Caller, api.GrantId) (string, error)
}
type Catalog struct {
	options   Options
	cursorKey []byte
}

func New(o Options) *Catalog {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Stat == nil {
		o.Stat = func(path string) (os.FileInfo, error) {
			f, e := os.Open(path)
			if e != nil {
				return nil, e
			}
			defer f.Close()
			return f.Stat()
		}
	}
	key := make([]byte, 32)
	if _, e := rand.Read(key); e != nil {
		panic(e)
	}
	return &Catalog{options: o, cursorKey: key}
}
func raw(v any) []byte { b, _ := json.Marshal(v); return b }
func failure(err error) error {
	if err == nil {
		return nil
	}
	var a *apicore.APIError
	if errors.As(err, &a) {
		return a
	}
	if errors.Is(err, context.Canceled) {
		return apicore.Cancelled()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return apicore.DeadlineExceeded()
	}
	return apicore.InternalError()
}
func read[T any](s repository.Snapshot, col, id string) (T, bool, error) {
	var v T
	b, ok := s.Get(col, id)
	if e := s.Err(); e != nil {
		return v, false, failure(e)
	}
	if ok {
		if e := json.Unmarshal(b, &v); e != nil {
			return v, false, apicore.InternalError()
		}
	}
	return v, ok, nil
}
func all[T any](s repository.Snapshot, col string) ([]T, error) {
	v := []T{}
	after := ""
	for {
		es, next := s.List(col, repository.ListOptions{After: after, Limit: 1000})
		for _, e := range es {
			var item T
			if json.Unmarshal(e.Value, &item) != nil {
				return nil, apicore.InternalError()
			}
			v = append(v, item)
		}
		if e := s.Err(); e != nil {
			return nil, failure(e)
		}
		if next == "" {
			return v, nil
		}
		after = next
	}
}
func scope(c application.Caller, name string) error {
	if c.Principal.Kind == apicore.Anonymous || c.Principal.Kind == "" {
		return apicore.Unauthenticated()
	}
	if !c.Principal.Scopes.Has(name) {
		return apicore.PermissionDenied()
	}
	return nil
}
func conflict(revision string) *apicore.APIError {
	e := apicore.RevisionConflict()
	e.CurrentRevision = revision
	e.Details = api.ConflictErrorDetails{Kind: "conflict", CurrentRevision: &revision, Reason: "revision_mismatch"}
	return e
}
func stale(revision string) *apicore.APIError {
	e := apicore.PreconditionFailed()
	e.CurrentRevision = revision
	e.Details = api.ConflictErrorDetails{Kind: "conflict", CurrentRevision: &revision, Reason: "snapshot_changed"}
	return e
}
func (c *Catalog) snapshot(ctx context.Context) (repository.Snapshot, error) {
	s, e := c.options.Repository.Snapshot(ctx)
	return s, failure(e)
}
func (c *Catalog) inventory(s repository.Snapshot, id api.TrackId, locator *api.FileLocator) (application.TrackInventory, error) {
	v := application.TrackInventory{RemoteDeviceIDs: []api.DeviceId{}}
	if locator != nil && locator.Path != "" {
		info, e := c.options.Stat(locator.Path)
		v.LocalAudio = e == nil && info != nil && info.Mode().IsRegular()
	}
	tr, ok, e := read[api.Track](s, storage.Tracks, id)
	if e != nil {
		return v, e
	}
	if !ok {
		return v, apicore.NotFound()
	}
	source, e := tr.Source.AsFileTrackSource()
	if e == nil && source.AssetId != nil {
		asset, exists, e := read[api.Asset](s, storage.Assets, *source.AssetId)
		if e != nil {
			return v, e
		}
		if exists {
			v.AssetID = &asset.AssetId
			cache, cached, err := read[api.CacheEntryRecord](s, storage.CacheEntries, asset.AssetId)
			if err != nil {
				return v, err
			}
			if c.options.Blobs != nil && (!cached || cache.State == "ready") {
				info, err := c.options.Blobs.StatBlob(context.Background(), asset.Sha256)
				if err == nil && info.Mode().IsRegular() && fmt.Sprint(info.Size()) == asset.ByteSize {
					v.LocalAudio = true
				}
			}
		}
	}
	rp, exists, e := read[api.ReplicaProvenance](s, storage.ReplicaProvenance, id)
	if e != nil {
		return v, e
	}
	if exists && (rp.Quarantined == nil || !*rp.Quarantined) && rp.OriginDeviceId != "" {
		v.RemoteDeviceIDs = append(v.RemoteDeviceIDs, rp.OriginDeviceId)
	}
	return v, nil
}
func (c *Catalog) TrackInventory(ctx context.Context, caller application.Caller, id api.TrackId, locator *api.FileLocator) (application.TrackInventory, error) {
	if e := scope(caller, "library.read"); e != nil {
		return application.TrackInventory{}, e
	}
	s, e := c.snapshot(ctx)
	if e != nil {
		return application.TrackInventory{}, e
	}
	defer s.Close()
	stored, ok, e := read[api.FileLocator](s, storage.FileLocators, id)
	if e != nil {
		return application.TrackInventory{}, e
	}
	if !ok {
		locator = nil
	} else {
		locator = &stored
	}
	return c.inventory(s, id, locator)
}

// inventoryProjection lets the shared projector use this request's snapshot.
type inventoryProjection struct {
	application.LibraryService
	c *Catalog
	s repository.Snapshot
}

func (p inventoryProjection) TrackInventory(_ context.Context, _ application.Caller, id api.TrackId, l *api.FileLocator) (application.TrackInventory, error) {
	return p.c.inventory(p.s, id, l)
}
func (c *Catalog) project(ctx context.Context, s repository.Snapshot, caller application.Caller, tr api.Track) (api.Track, error) {
	v, e := application.ProjectTrack(ctx, s, caller, tr, inventoryProjection{c: c, s: s})
	return v, failure(e)
}
func (c *Catalog) GetTrack(ctx context.Context, caller application.Caller, r api.GetTrackRequest) (api.Track, error) {
	if e := scope(caller, "library.read"); e != nil {
		return api.Track{}, e
	}
	s, e := c.snapshot(ctx)
	if e != nil {
		return api.Track{}, e
	}
	defer s.Close()
	v, ok, e := read[api.Track](s, storage.Tracks, r.Path.Id)
	if e != nil {
		return v, e
	}
	if !ok {
		return v, apicore.NotFound()
	}
	return c.project(ctx, s, caller, v)
}
func (c *Catalog) GetAlbum(ctx context.Context, caller application.Caller, r api.GetAlbumRequest) (api.Album, error) {
	if e := scope(caller, "library.read"); e != nil {
		return api.Album{}, e
	}
	s, e := c.snapshot(ctx)
	if e != nil {
		return api.Album{}, e
	}
	defer s.Close()
	v, ok, e := read[api.Album](s, storage.Albums, r.Path.Id)
	if e != nil {
		return v, e
	}
	if !ok {
		return v, apicore.NotFound()
	}
	v = application.ProjectAlbum(v)
	v.TracksPageRef = c.pageRef(caller, "album/"+v.Id, s.Revision())
	return v, nil
}
func (c *Catalog) GetArtist(ctx context.Context, caller application.Caller, r api.GetArtistRequest) (api.Artist, error) {
	if e := scope(caller, "library.read"); e != nil {
		return api.Artist{}, e
	}
	s, e := c.snapshot(ctx)
	if e != nil {
		return api.Artist{}, e
	}
	defer s.Close()
	v, ok, e := read[api.Artist](s, storage.Artists, r.Path.Id)
	if e != nil {
		return v, e
	}
	if !ok {
		return v, apicore.NotFound()
	}
	v = c.projectArtist(caller, s.Revision(), v)
	return v, nil
}
func (c *Catalog) GetLibraryRoots(ctx context.Context, caller application.Caller, _ api.GetLibraryRootsRequest) (api.LibraryRoots, error) {
	if caller.Principal.Kind != apicore.Local {
		return api.LibraryRoots{}, apicore.PermissionDenied()
	}
	if e := scope(caller, "local"); e != nil {
		return api.LibraryRoots{}, e
	}
	s, e := c.snapshot(ctx)
	if e != nil {
		return api.LibraryRoots{}, e
	}
	defer s.Close()
	return c.roots(s)
}
func (c *Catalog) roots(s repository.Snapshot) (api.LibraryRoots, error) {
	roots, e := all[api.LibraryRoot](s, storage.LibraryRoots)
	if e != nil {
		return api.LibraryRoots{}, e
	}
	for i := range roots {
		l, ok, e := read[api.FileLocator](s, storage.LibraryRootLocators, roots[i].RootId)
		if e != nil {
			return api.LibraryRoots{}, e
		}
		roots[i].Available = false
		if ok {
			info, e := c.options.Stat(l.Path)
			roots[i].Available = e == nil && info != nil && info.IsDir()
		}
	}
	sortRoots(roots)
	return api.LibraryRoots{Revision: s.Revision(), Roots: roots}, nil
}
func sortRoots(roots []api.LibraryRoot) {
	sort.Slice(roots, func(i, j int) bool {
		if roots[i].DisplayName == roots[j].DisplayName {
			return roots[i].RootId < roots[j].RootId
		}
		return roots[i].DisplayName < roots[j].DisplayName
	})
}
func digest(v any) string { h := sha256.Sum256(raw(v)); return hex.EncodeToString(h[:]) }

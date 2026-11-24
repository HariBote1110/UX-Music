package librarycatalog

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"strconv"
	"strings"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type receipt struct {
	Hash     string          `json:"hash"`
	Response json.RawMessage `json:"response"`
}

func nextRevision(revision string) (string, error) {
	n, e := strconv.ParseUint(revision, 10, 64)
	if e != nil || n == math.MaxUint64 {
		return "", apicore.ResourceBusy()
	}
	return strconv.FormatUint(n+1, 10), nil
}
func put(q *repository.CommitRequest, col, id string, v any) {
	b := raw(v)
	q.Entities = append(q.Entities, repository.EntityChange{Collection: col, ID: id, Value: b})
	q.ChangeLog = append(q.ChangeLog, repository.ChangeLogEntry{Collection: col, ID: id, Value: b})
}
func remove(q *repository.CommitRequest, col, id string) {
	q.Entities = append(q.Entities, repository.EntityChange{Collection: col, ID: id, Delete: true})
	q.ChangeLog = append(q.ChangeLog, repository.ChangeLogEntry{Collection: col, ID: id, Delete: true})
}
func mutate[T any](ctx context.Context, c *Catalog, caller application.Caller, op string, input any, build func(repository.Snapshot, string, *repository.CommitRequest) (T, error)) (T, error) {
	var zero T
	// Commands use the caller's request identity, as the application ports do.
	key := caller.RequestID
	if key == "" {
		return zero, apicore.InvalidRequest()
	}
	receiptKey := "librarycatalog:" + digest([]string{subject(caller), op, key})
	hash := digest(input)
	for attempt := 0; attempt < 8; attempt++ {
		if e := ctx.Err(); e != nil {
			return zero, failure(e)
		}
		s, e := c.snapshot(ctx)
		if e != nil {
			return zero, e
		}
		stored, exists := s.Receipt(receiptKey)
		if e = s.Err(); e != nil {
			s.Close()
			return zero, failure(e)
		}
		if exists {
			var r receipt
			if json.Unmarshal(stored.Response, &r) != nil {
				s.Close()
				return zero, apicore.InternalError()
			}
			s.Close()
			if r.Hash != hash {
				return zero, apicore.PreconditionFailed()
			}
			var out T
			if json.Unmarshal(r.Response, &out) != nil {
				return zero, apicore.InternalError()
			}
			return out, nil
		}
		next, e := nextRevision(s.Revision())
		if e != nil {
			s.Close()
			return zero, e
		}
		q := repository.CommitRequest{ExpectedRevision: s.Revision()}
		out, e := build(s, next, &q)
		if e == nil {
			e = failure(s.Err())
		}
		s.Close()
		if e != nil {
			return zero, e
		}
		q.Receipts = []repository.Receipt{{Key: receiptKey, Response: raw(receipt{hash, raw(out)})}}
		_, e = c.options.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			return zero, failure(e)
		}
		return out, nil
	}
	return zero, apicore.ResourceBusy()
}
func (c *Catalog) SetAlbumTrackOrder(ctx context.Context, caller application.Caller, r api.SetAlbumTrackOrderRequest) (api.Album, error) {
	if e := scope(caller, "library.write"); e != nil {
		return api.Album{}, e
	}
	if r.Body.ExpectedRevision == "" {
		return api.Album{}, apicore.InvalidRequest()
	}
	return mutate(ctx, c, caller, "setAlbumTrackOrder", r, func(s repository.Snapshot, next string, q *repository.CommitRequest) (api.Album, error) {
		a, tracks, e := c.albumTracks(ctx, s, caller, r.Path.Id)
		if e != nil {
			return a, e
		}
		if a.Revision != r.Body.ExpectedRevision {
			return a, conflict(a.Revision)
		}
		if len(r.Body.TrackIds) != len(tracks) {
			return a, apicore.InvalidRequest()
		}
		ids := map[string]bool{}
		for _, tr := range tracks {
			ids[tr.Id] = true
		}
		for _, id := range r.Body.TrackIds {
			if !ids[id] {
				return a, apicore.InvalidRequest()
			}
			delete(ids, id)
		}
		a = application.ProjectAlbum(a)
		a.TrackOrder = append([]api.TrackId{}, r.Body.TrackIds...)
		a.TrackCount = len(tracks)
		a.Revision = next
		// This commit writes albums, so the album's library revision is next.
		a.TracksPageRef = c.pageRefAt(caller, "album/"+a.Id, next, next)
		put(q, storage.Albums, a.Id, a)
		return a, nil
	})
}
func (c *Catalog) SetLibraryRoots(ctx context.Context, caller application.Caller, r api.SetLibraryRootsRequest) (api.LibraryRoots, error) {
	if caller.Principal.Kind != apicore.Local {
		return api.LibraryRoots{}, apicore.PermissionDenied()
	}
	if e := scope(caller, "local"); e != nil {
		return api.LibraryRoots{}, e
	}
	if r.Body.ExpectedRevision == "" {
		return api.LibraryRoots{}, apicore.InvalidRequest()
	}
	return mutate(ctx, c, caller, "setLibraryRoots", r, func(s repository.Snapshot, next string, q *repository.CommitRequest) (api.LibraryRoots, error) {
		out := api.LibraryRoots{Revision: next, Roots: []api.LibraryRoot{}}
		if s.Revision() != r.Body.ExpectedRevision {
			return out, conflict(s.Revision())
		}
		old, e := all[api.LibraryRoot](s, storage.LibraryRoots)
		if e != nil {
			return out, e
		}
		// A stored root keeps the grant it was written with. The id is valid after a migration and after a
		// restart, when the platform grant table no longer holds it, so the stored locator answers instead.
		type storedRoot struct {
			root api.LibraryRoot
			path string
		}
		byGrant := map[api.GrantId]storedRoot{}
		byPath := map[string]storedRoot{}
		for _, root := range old {
			l, ok, e := read[api.FileLocator](s, storage.LibraryRootLocators, root.RootId)
			if e != nil {
				return out, e
			}
			if !ok {
				continue
			}
			stored := storedRoot{root: root, path: l.Path}
			byPath[filepath.Clean(l.Path)] = stored
			if root.GrantId != "" {
				byGrant[root.GrantId] = stored
			}
		}
		kept := map[string]bool{}
		paths := map[string]bool{}
		for _, g := range r.Body.GrantIds {
			if g == "" {
				return out, apicore.InvalidRequest()
			}
			existing, known := byGrant[g]
			path := existing.path
			if !known {
				if c.options.ResolveGrant == nil {
					return out, apicore.CapabilityUnavailable()
				}
				var e error
				path, e = c.options.ResolveGrant(ctx, caller, g)
				if e != nil {
					return out, failure(e)
				}
			}
			if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
				return out, apicore.InvalidRequest()
			}
			path = filepath.Clean(path)
			if paths[path] {
				return out, apicore.InvalidRequest()
			}
			paths[path] = true
			if !known {
				existing, known = byPath[path]
			}
			var root api.LibraryRoot
			var id string
			if known {
				root = existing.root
				id = root.RootId
			} else {
				id = "root_" + digest(path)[:24]
				root = api.LibraryRoot{RootId: id, GrantId: g, DisplayName: filepath.Base(path)}
				put(q, storage.LibraryRootLocators, id, api.FileLocator{Path: path})
			}
			kept[id] = true
			info, e := c.options.Stat(path)
			root.Available = e == nil && info != nil && info.IsDir()
			put(q, storage.LibraryRoots, id, root)
			out.Roots = append(out.Roots, root)
		}
		for _, root := range old {
			if !kept[root.RootId] {
				remove(q, storage.LibraryRoots, root.RootId)
				remove(q, storage.LibraryRootLocators, root.RootId)
			}
		}
		sortRoots(out.Roots)
		return out, nil
	})
}
func (c *Catalog) SetCollectionPreferences(ctx context.Context, caller application.Caller, r api.SetCollectionPreferencesRequest) (api.CollectionPreferencePage, error) {
	if e := scope(caller, "playback.control"); e != nil {
		return api.CollectionPreferencePage{}, e
	}
	if r.Body.CollectionId == "" || r.Body.ExpectedRevision == "" || (r.Body.Shuffle != "inherit" && r.Body.Shuffle != "on" && r.Body.Shuffle != "off") {
		return api.CollectionPreferencePage{}, apicore.InvalidRequest()
	}
	return mutate(ctx, c, caller, "setCollectionPreferences", r, func(s repository.Snapshot, next string, q *repository.CommitRequest) (api.CollectionPreferencePage, error) {
		p, ok, e := read[api.CollectionPreference](s, storage.CollectionPreferences, r.Body.CollectionId)
		if e != nil {
			return api.CollectionPreferencePage{}, e
		}
		revision := "0"
		if ok {
			revision = p.Revision
		}
		if revision != r.Body.ExpectedRevision {
			return api.CollectionPreferencePage{}, conflict(revision)
		}
		p = api.CollectionPreference{CollectionId: r.Body.CollectionId, Revision: next, Shuffle: api.CollectionPreferenceShuffle(r.Body.Shuffle)}
		put(q, storage.CollectionPreferences, p.CollectionId, p)
		return api.CollectionPreferencePage{Items: []api.CollectionPreference{p}, Revision: next, EventWatermark: "0", SnapshotCursor: c.cursor(caller, "preferences", next, query{}, 0)}, nil
	})
}

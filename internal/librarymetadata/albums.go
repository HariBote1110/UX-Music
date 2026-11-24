package librarymetadata

import (
	"slices"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func updateAlbumMembership(snap repository.Snapshot, q *repository.CommitRequest, before, after *string, id, revision string) error {
	if before == nil && after == nil {
		return nil
	}
	if before != nil && after != nil && *before == *after {
		return nil
	}
	if before != nil {
		a, e := planned[api.Album](snap, q, storage.Albums, *before)
		if e != nil {
			return e
		}
		before := len(a.TrackOrder)
		a.TrackOrder = slices.DeleteFunc(a.TrackOrder, func(v string) bool { return v == id })
		if len(a.TrackOrder) < before && a.TrackCount > 0 {
			a.TrackCount--
		}
		a.Revision = revision
		a.TracksPageRef.SnapshotRevision = revision
		put(q, storage.Albums, a.Id, a)
	}
	if after != nil {
		a, e := planned[api.Album](snap, q, storage.Albums, *after)
		if e != nil {
			return e
		}
		if !slices.Contains(a.TrackOrder, id) {
			a.TrackOrder = append(a.TrackOrder, id)
			a.TrackCount++
		}
		a.Revision = revision
		a.TracksPageRef.SnapshotRevision = revision
		put(q, storage.Albums, a.Id, a)
	}
	return nil
}

// albumTitleValue reads an albumTitle patch. An empty title means no album, as reloading tags does.
func albumTitleValue(p *api.StringPatch) (string, error) {
	kind, e := p.Discriminator()
	if e != nil {
		return "", apicore.InvalidRequest()
	}
	switch kind {
	case "clear":
		return "", nil
	case "set":
		v, e := p.AsSetString()
		if e != nil {
			return "", apicore.InvalidRequest()
		}
		return v.Value, nil
	}
	return "", apicore.InvalidRequest()
}

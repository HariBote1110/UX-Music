package librarymetadata

import (
	"slices"

	api "ux-music-sidecar/api/generated/go"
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
		a.TrackOrder = slices.DeleteFunc(a.TrackOrder, func(v string) bool { return v == id })
		if a.TrackCount > 0 {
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
		}
		a.TrackCount++
		a.Revision = revision
		a.TracksPageRef.SnapshotRevision = revision
		put(q, storage.Albums, a.Id, a)
	}
	return nil
}

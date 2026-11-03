package librarycatalog

import (
	"context"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/playback"
)

var _ playback.CollectionResolver = (*Catalog)(nil)

func (c *Catalog) ResolveCollection(ctx context.Context, caller application.Caller, ref api.CollectionRef) ([]api.TrackId, error) {
	if e := scope(caller, "library.read"); e != nil {
		return nil, e
	}
	var ids []api.TrackId
	var err error
	switch ref.Kind {
	case "playlist":
		if ref.Id == nil || *ref.Id == "" {
			return nil, apicore.InvalidRequest()
		}
		if c.options.Playlists == nil {
			return nil, apicore.CapabilityUnavailable()
		}
		var revision api.Revision
		ids, revision, err = c.options.Playlists.PlaylistTrackIds(ctx, caller, *ref.Id)
		if err == nil && ref.Revision != revision {
			return nil, stale(revision)
		}
	case "recommendation":
		if ref.Id == nil || *ref.Id == "" {
			return nil, apicore.InvalidRequest()
		}
		if c.options.Recommendations == nil {
			return nil, apicore.CapabilityUnavailable()
		}
		ids, err = c.options.Recommendations.RecommendationTrackIds(ctx, caller, ref)
	case "album", "libraryQuery":
		s, e := c.snapshot(ctx)
		if e != nil {
			return nil, e
		}
		defer s.Close()
		var tracks []api.Track
		if ref.Kind == "album" {
			if ref.Id == nil || *ref.Id == "" {
				return nil, apicore.InvalidRequest()
			}
			a, tr, e := c.albumTracks(ctx, s, caller, *ref.Id)
			if e != nil {
				return nil, e
			}
			if ref.Revision != a.Revision {
				return nil, stale(a.Revision)
			}
			tracks = tr
		} else {
			if ref.Query == nil {
				return nil, apicore.InvalidRequest()
			}
			if ref.Revision != s.Revision() {
				return nil, stale(s.Revision())
			}
			q := queryOf(ref.Query)
			if q.Cursor != nil {
				return nil, apicore.InvalidRequest()
			}
			if q.SnapshotRevision != nil && *q.SnapshotRevision != s.Revision() {
				return nil, stale(s.Revision())
			}
			tracks, err = c.tracks(ctx, s, caller, q)
		}
		ids = []api.TrackId{}
		for _, tr := range tracks {
			ids = append(ids, tr.Id)
		}
	default:
		return nil, apicore.NotFound()
	}
	if err != nil {
		return nil, failure(err)
	}
	if len(ids) > 5000 {
		e := apicore.PayloadTooLarge()
		e.Details = api.LimitErrorDetails{Kind: "limit", Maximum: 5000, Actual: len(ids)}
		return nil, e
	}
	return append([]api.TrackId{}, ids...), nil
}

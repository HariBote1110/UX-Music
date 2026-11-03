package phase3adapters

import (
	"context"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/playlistservice"
)

// Keep every entry page bound to the first page's playlist revision.
type playlistTracks struct{ service *playlistservice.Service }

func (p playlistTracks) PlaylistTrackIds(ctx context.Context, caller application.Caller, id api.PlaylistId) ([]api.TrackId, api.Revision, error) {
	ids := []api.TrackId{}
	var revision api.Revision
	query := &api.ListPlaylistEntriesQuery{}
	for {
		page, err := p.service.ListPlaylistEntries(ctx, caller, api.ListPlaylistEntriesRequest{Path: api.ListPlaylistEntriesPath{Id: id}, Query: query})
		if err != nil {
			return nil, "", err
		}
		revision = page.Revision
		for _, entry := range page.Items {
			ids = append(ids, entry.TrackId)
		}
		// The catalogue reports its existing limit error, without reading unbounded pages.
		if page.NextCursor == nil || len(ids) > 5000 {
			return ids, revision, nil
		}
		query.Cursor = page.NextCursor
		query.SnapshotRevision = &revision
	}
}

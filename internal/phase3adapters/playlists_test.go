package phase3adapters

import (
	"context"
	"errors"
	"reflect"
	"testing"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
)

func TestPlaylistRevisionFromService(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	caller := application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "playlist-create"}
	p, err := c.playlist.CreatePlaylist(ctx, caller, api.CreatePlaylistRequest{Body: api.PlaylistCreate{Title: "Playlist"}})
	if err != nil {
		t.Fatal(err)
	}
	ref := api.CollectionRef{Kind: "playlist", Id: &p.Id, Revision: p.Revision}
	ids, err := c.catalog.ResolveCollection(ctx, caller, ref)
	if err != nil || !reflect.DeepEqual(ids, []string{}) {
		t.Fatalf("current: %v %v", ids, err)
	}
	caller.RequestID = "playlist-update"
	put(t, c, "tracks", "track_playlist", api.Track{Id: "track_playlist", Title: "song"})
	var source api.QueueSource
	if err = source.FromInlineTrackIds(api.InlineTrackIds{Kind: "inlineTrackIds", TrackIds: []string{"track_playlist"}}); err != nil {
		t.Fatal(err)
	}
	p, err = c.playlist.AddPlaylistEntries(ctx, caller, api.AddPlaylistEntriesRequest{Path: api.AddPlaylistEntriesPath{Id: p.Id}, Body: api.PlaylistEntriesAdd{ExpectedRevision: p.Revision, Source: source}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.catalog.ResolveCollection(ctx, caller, ref)
	var apiErr *apicore.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "precondition_failed" {
		t.Fatalf("stale: %v", err)
	}
	ref.Revision = p.Revision
	ids, err = c.catalog.ResolveCollection(ctx, caller, ref)
	if err != nil || !reflect.DeepEqual(ids, []string{"track_playlist"}) {
		t.Fatalf("updated: %v %v", ids, err)
	}
}

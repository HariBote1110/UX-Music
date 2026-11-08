package officialyoutube

import (
	"context"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/playlistservice"
	"ux-music-sidecar/internal/storage"
)

func TestPlaylistImportCountsExistingTracksInYouTubeOrder(t *testing.T) {
	s := setup(t)
	j := withJobs(t, s)
	pls := playlistservice.New(playlistservice.Options{Repository: s.options.Repository, Clock: s.options.Clock})
	s.options.Playlists = pls
	s.options.Provider = fakeProvider{list: PlaylistMetadata{Title: "Official playlist", Items: []PlaylistVideo{
		{VideoID: "abcdefghijk", Metadata: &api.YouTubeResolutionResult{Title: "New song"}},
		{VideoID: "dQw4w9WgXcQ", Metadata: &api.YouTubeResolutionResult{Title: "Existing song"}},
		{VideoID: "zzzzzzzzzzz", SkipReason: "private", Metadata: &api.YouTubeResolutionResult{Title: "Private song"}},
	}}}
	if _, e := s.RegisterYouTube(context.Background(), caller("existing"), decode[api.RegisterYouTubeRequest](`{"body":{"videoId":"dQw4w9WgXcQ"}}`)); e != nil {
		t.Fatal(e)
	}
	accepted, e := s.ImportYouTubePlaylist(context.Background(), caller("import"), decode[api.ImportYouTubePlaylistRequest](`{"body":{"url":"https://youtube.com/playlist?list=PL1234567890123"}}`))
	if e != nil {
		t.Fatal(e)
	}
	done := await(t, j, accepted.JobId)
	if done.Result == nil {
		t.Fatal(done.Error)
	}
	r, e := done.Result.AsYouTubePlaylistImportResult()
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "YouTubePlaylistImportResult", r)
	if r.ImportedCount != 1 || r.UpdatedCount != 1 || r.SkippedCount != 1 {
		t.Fatalf("counts: %+v", r)
	}
	if r.PlaylistTitle != "Official playlist" || r.PlaylistId == "" {
		t.Fatalf("playlist reference: %+v", r)
	}
	entries, e := pls.ListPlaylistEntries(context.Background(), caller("read"), decode[api.ListPlaylistEntriesRequest](`{"path":{"id":"`+string(r.PlaylistId)+`"}}`))
	if e != nil {
		t.Fatal(e)
	}
	if len(entries.Items) != 2 || string(entries.Items[0].TrackId) != "yt_abcdefghijk" || string(entries.Items[1].TrackId) != "yt_dQw4w9WgXcQ" {
		t.Fatalf("playlist order: %+v", entries.Items)
	}
	if count(t, s, storage.Tracks) != 2 {
		t.Fatal("unexpected track count")
	}
	titles := map[string]string{}
	for _, item := range jobItems(t, s, done.JobId) {
		valid(t, "JobItem", item)
		v, e := item.Result.AsYouTubeImportItemResult()
		if e != nil {
			t.Fatal(e)
		}
		valid(t, "YouTubeImportItemResult", v)
		if v.Title == nil {
			t.Fatalf("item without title: %+v", v)
		}
		titles[v.VideoId] = *v.Title
	}
	want := map[string]string{"abcdefghijk": "New song", "dQw4w9WgXcQ": "Existing song", "zzzzzzzzzzz": "Private song"}
	for id, title := range want {
		if titles[id] != title {
			t.Fatalf("title for %s = %q, want %q", id, titles[id], title)
		}
	}
}

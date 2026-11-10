package librarycatalog

import (
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// commitStatistics writes TrackStatistics rows on top of the fixture revision "1".
func commitStatistics(t *testing.T, r *observedRepo, rows map[string]string) {
	t.Helper()
	entities := []repository.EntityChange{}
	for id, raw := range rows {
		entities = append(entities, repository.EntityChange{Collection: storage.TrackStatistics, ID: id, Value: []byte(raw)})
	}
	if _, e := r.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: "1", Entities: entities}); e != nil {
		t.Fatal(e)
	}
}

func trackByID(t *testing.T, items []api.Track, id string) api.Track {
	t.Helper()
	for _, item := range items {
		if item.Id == id {
			return item
		}
	}
	t.Fatalf("track %s missing from page %+v", id, items)
	return api.Track{}
}

func TestGetTrackReturnsStoredStatistics(t *testing.T) {
	c, r, caller, _ := fixture(t)
	commitStatistics(t, r, map[string]string{"t1": `{"playCount":"5","lastPlayedAt":"2030-01-02T03:04:05Z"}`})
	tr, e := c.GetTrack(ctx, caller, decode[api.GetTrackRequest](t, `{"path":{"id":"t1"}}`))
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Track", tr)
	if tr.Statistics.PlayCount != "5" {
		t.Fatalf("playCount %q, want the TrackStatistics value 5", tr.Statistics.PlayCount)
	}
	if tr.Statistics.LastPlayedAt == nil {
		t.Fatal("lastPlayedAt not overlaid from TrackStatistics")
	}
}

func TestListTracksReturnsStoredStatistics(t *testing.T) {
	c, r, caller, _ := fixture(t)
	commitStatistics(t, r, map[string]string{"t1": `{"playCount":"5"}`})
	page, e := c.ListTracks(ctx, caller, api.ListTracksRequest{})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "TrackPage", page)
	if got := trackByID(t, page.Items, "t1").Statistics.PlayCount; got != "5" {
		t.Fatalf("listTracks playCount %q, want 5", got)
	}
	if got := trackByID(t, page.Items, "t2").Statistics.PlayCount; got != "0" {
		t.Fatalf("track without a TrackStatistics row playCount %q, want embedded 0", got)
	}
}

func TestTrackWithoutStatisticsRowKeepsEmbeddedValue(t *testing.T) {
	c, r, caller, _ := fixture(t)
	// t2 has no TrackStatistics row; its embedded value is set to 7 here.
	if _, e := r.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: "1", Entities: []repository.EntityChange{{Collection: storage.Tracks, ID: "t2", Value: []byte(`{"id":"t2","title":"Song 2","revision":"1","albumId":"a1","artists":[{"artistId":"r1","name":"Same"}],"source":{"kind":"file"},"metadata":{"albumArtistText":"Same","artistText":"Same","composerText":"","composers":[],"genreText":"","genres":[],"trackNumber":1,"originalTechnicalMetadata":{"format":"flac","formatLabel":"FLAC"}},"statistics":{"playCount":"7","skipCount":"0"},"availability":{"localAudio":true,"playable":true,"remoteDeviceIds":[],"state":"local","revision":"1"}}`)}}}); e != nil {
		t.Fatal(e)
	}
	tr, e := c.GetTrack(ctx, caller, decode[api.GetTrackRequest](t, `{"path":{"id":"t2"}}`))
	if e != nil {
		t.Fatal(e)
	}
	if tr.Statistics.PlayCount != "7" {
		t.Fatalf("GetTrack playCount %q, want embedded 7", tr.Statistics.PlayCount)
	}
	page, e := c.ListTracks(ctx, caller, api.ListTracksRequest{})
	if e != nil {
		t.Fatal(e)
	}
	if got := trackByID(t, page.Items, "t2").Statistics.PlayCount; got != "7" {
		t.Fatalf("ListTracks playCount %q, want embedded 7", got)
	}
}

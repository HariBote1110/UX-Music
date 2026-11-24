package cdrip

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A multi-disc MusicBrainz release must apply the medium that matches the
// ripped disc (identified by track count), not always the first medium,
// and artist credits must keep their join phrases.
func TestApplyMetadataSelectsMatchingMedium(t *testing.T) {
	oldMB, oldCAA := musicBrainzBaseURL, coverArtBaseURL
	oldLimiter := mbLimiter
	t.Cleanup(func() { musicBrainzBaseURL = oldMB; coverArtBaseURL = oldCAA; mbLimiter = oldLimiter })
	now := time.Unix(100, 0)
	mbLimiter = &requestLimiter{now: func() time.Time { return now }, sleep: func(d time.Duration) { now = now.Add(d) }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/cover/") {
			fmt.Fprint(w, `{"images":[]}`)
			return
		}
		fmt.Fprint(w, `{"id":"x","date":"2024-07","title":"Album","artist-credit":[{"name":"A","joinphrase":" feat. "},{"name":"B"}],"media":[
			{"tracks":[{"position":1,"title":"D1 One"},{"position":2,"title":"D1 Two"},{"position":3,"title":"D1 Three"}]},
			{"tracks":[{"position":1,"title":"D2 One","recording":{"artist-credit":[{"name":"Solo"}]}},{"position":2,"title":"D2 Two"}]}
		]}`)
	}))
	defer srv.Close()
	musicBrainzBaseURL = srv.URL
	coverArtBaseURL = srv.URL + "/cover"

	result, err := ApplyMetadata([]Track{{Number: 1, Artist: "CD-Text Artist"}, {Number: 2}}, "x")
	if err != nil {
		t.Fatal(err)
	}
	if result.Tracks[0].Title != "D2 One" || result.Tracks[1].Title != "D2 Two" {
		t.Fatalf("wrong medium applied: %+v", result.Tracks)
	}
	if result.Artist != "A feat. B" || result.Tracks[1].AlbumArtist != "A feat. B" {
		t.Fatalf("artist credit truncated: %q", result.Artist)
	}
	if result.Tracks[0].Artist != "Solo" {
		t.Fatalf("recording credit not applied: %q", result.Tracks[0].Artist)
	}
}

// A track the release lookup cannot match must keep the artist it already
// carries (e.g. from CD-Text) instead of being overwritten with the album
// artist.
func TestApplyMetadataMissKeepsTrackArtist(t *testing.T) {
	oldMB, oldCAA := musicBrainzBaseURL, coverArtBaseURL
	oldLimiter := mbLimiter
	t.Cleanup(func() { musicBrainzBaseURL = oldMB; coverArtBaseURL = oldCAA; mbLimiter = oldLimiter })
	now := time.Unix(100, 0)
	mbLimiter = &requestLimiter{now: func() time.Time { return now }, sleep: func(d time.Duration) { now = now.Add(d) }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/cover/") {
			fmt.Fprint(w, `{"images":[]}`)
			return
		}
		fmt.Fprint(w, `{"id":"x","date":"2024-07","title":"Album","artist-credit":[{"name":"Album Artist"}],"media":[{"tracks":[{"position":1,"title":"One"}]}]}`)
	}))
	defer srv.Close()
	musicBrainzBaseURL = srv.URL
	coverArtBaseURL = srv.URL + "/cover"

	result, err := ApplyMetadata([]Track{{Number: 1}, {Number: 9, Title: "Mine", Artist: "CD-Text Artist"}}, "x")
	if err != nil {
		t.Fatal(err)
	}
	if result.Tracks[1].Artist != "CD-Text Artist" || result.Tracks[1].Title != "Mine" {
		t.Fatalf("lookup miss clobbered track data: %+v", result.Tracks[1])
	}
}

// A VocaDB album's second disc must be used when the local track count
// matches it, instead of silently dropping every disc-2 track.
func TestApplyVocaDBMetadataSelectsMatchingDisc(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":1001,"name":"Two Discs","artistString":"Album Artist","releaseDate":{"year":2021},"tracks":[
			{"trackNumber":1,"discNumber":1,"song":{"name":"D1 Only","artistString":"Album Artist"}},
			{"trackNumber":1,"discNumber":2,"song":{"name":"D2 One","artistString":"Album Artist"}},
			{"trackNumber":2,"discNumber":2,"song":{"name":"D2 Two","artistString":"Album Artist"}}
		]}`)
	}))
	defer srv.Close()

	result, err := applyVocaDBMetadata(srv.URL, []Track{{Number: 1}, {Number: 2}}, "1001")
	if err != nil {
		t.Fatal(err)
	}
	if result.Tracks[0].Title != "D2 One" || result.Tracks[1].Title != "D2 Two" {
		t.Fatalf("wrong disc applied: %+v", result.Tracks)
	}
}

// StartRip must surface per-track failures instead of returning a nil
// error with a partial (here empty) path list.
func TestStartRipReportsFailedTracks(t *testing.T) {
	requirePOSIXShellScripts(t)
	dir := t.TempDir()
	cdparanoia := filepath.Join(dir, "cdparanoia")
	script := "#!/bin/sh\nif [ \"$1\" = \"-Q\" ]; then printf '  1. 2\\n'; exit 0; fi\nexit 1\n"
	if err := os.WriteFile(cdparanoia, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	ffmpeg := filepath.Join(dir, "ffmpeg")
	if err := os.WriteFile(ffmpeg, []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	r := NewRipper(cdparanoia, ffmpeg, dir)
	r.openDisc = nil
	paths, err := r.StartRip([]Track{{Number: 1, Title: "test", Artist: "artist", Sectors: 2}}, RipOptions{Format: "wav"}, dir, nil)
	if err == nil {
		t.Fatal("expected an error for a failed rip")
	}
	if len(paths) != 0 {
		t.Fatalf("expected no paths, got %v", paths)
	}
}

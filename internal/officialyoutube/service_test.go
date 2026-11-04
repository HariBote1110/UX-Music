package officialyoutube

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/playlistservice"
	"ux-music-sidecar/internal/repository"
)

var _ PlaylistWriter = (*playlistservice.Service)(nil)

func decode[T any](s string) T {
	var v T
	if e := json.Unmarshal([]byte(s), &v); e != nil {
		panic(e)
	}
	return v
}
func valid(t *testing.T, name string, v any) {
	t.Helper()
	spec, e := openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(v)
	var x any
	_ = json.Unmarshal(b, &x)
	if e = spec.Components.Schemas[name].Value.VisitJSON(x); e != nil {
		t.Fatalf("%s: %s: %v", name, b, e)
	}
}
func setup(t *testing.T) *Service {
	t.Helper()
	r, e := repository.Open(t.TempDir(), repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { r.Close() })
	now := time.Now().UTC().Truncate(time.Second)
	return New(Options{Repository: r, Clock: func() time.Time { return now }})
}
func caller(id string) application.Caller {
	return application.Caller{Principal: apicore.LocalPrincipal(), RequestID: id}
}
func TestURLForms(t *testing.T) {
	for _, u := range []string{"dQw4w9WgXcQ", "https://youtube.com/watch?v=dQw4w9WgXcQ", "https://youtu.be/dQw4w9WgXcQ", "https://YOUTU.BE/dQw4w9WgXcQ", "https://www.youtube.com/shorts/dQw4w9WgXcQ", "https://www.youtube.com/embed/dQw4w9WgXcQ", "https://music.youtube.com/watch?v=dQw4w9WgXcQ"} {
		id, e := ParseVideoID(u)
		if e != nil || id != "dQw4w9WgXcQ" {
			t.Fatal(u, id, e)
		}
	}
	for _, u := range []string{"https://evil.test/watch?v=dQw4w9WgXcQ", "https://youtube.com.evil.test/watch?v=dQw4w9WgXcQ", "https://youtube.com/watch?v=bad", "https://user@youtube.com/watch?v=dQw4w9WgXcQ", "https://youtu.be/dQw4w9WgXcQ/extra"} {
		if _, e := ParseVideoID(u); e == nil {
			t.Fatal(u)
		}
	}
	if _, e := ParsePlaylistID("https://youtube.com/playlist?list=PL1234567890123"); e != nil {
		t.Fatal(e)
	}
	if _, e := ParsePlaylistID("https://youtu.be/playlist?list=PL1234567890123"); e == nil {
		t.Fatal("short-link host accepted as playlist")
	}
}
func TestRegisterIdempotent(t *testing.T) {
	s := setup(t)
	q := decode[api.RegisterYouTubeRequest](`{"body":{"videoId":"dQw4w9WgXcQ"}}`)
	a, e := s.RegisterYouTube(context.Background(), caller("one"), q)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Track", a)
	b, e := s.RegisterYouTube(context.Background(), caller("two"), q)
	if e != nil || a.Id != b.Id {
		t.Fatal(b, e)
	}
	snap, _ := s.options.Repository.Snapshot(context.Background())
	defer snap.Close()
	rows, _ := snap.List("tracks", repository.ListOptions{Limit: 200})
	if len(rows) != 1 {
		t.Fatal(len(rows))
	}
	q.Body.VideoId = ptr("abcdefghijk")
	if _, e = s.RegisterYouTube(context.Background(), caller("one"), q); e == nil {
		t.Fatal("request identity reused")
	}
}
func TestNoUnofficialPaths(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, e := os.ReadFile(f)
		if e != nil {
			t.Fatal(e)
		}
		for _, marker := range []string{"googlevideo", "yt-dlp", "youtube-dl", "player_response", "ytInitialPlayerResponse", "/get_video_info"} {
			if strings.Contains(string(b), marker) {
				t.Fatalf("%s: %s", f, marker)
			}
		}
	}
}

func TestRegisterReplayDoesNotCommit(t *testing.T) {
	s := setup(t)
	ctx := context.Background()
	q := decode[api.RegisterYouTubeRequest](`{"body":{"videoId":"dQw4w9WgXcQ"}}`)
	first, err := s.RegisterYouTube(ctx, caller("replay"), q)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := s.options.Repository.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	revision := snap.Revision()
	snap.Close()
	replay, err := s.RegisterYouTube(ctx, caller("replay"), q)
	if err != nil {
		t.Fatal(err)
	}
	valid(t, "Track", replay)
	if digest(first) != digest(replay) {
		t.Fatal("replay changed result")
	}
	snap, err = s.options.Repository.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	if snap.Revision() != revision {
		t.Fatal("replay committed")
	}
	if _, err = s.RegisterYouTube(ctx, caller(""), q); err == nil {
		t.Fatal("empty request identity accepted")
	}
}

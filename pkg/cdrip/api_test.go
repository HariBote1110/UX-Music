package cdrip

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func fakeRipper(t *testing.T) *Ripper {
	t.Helper()
	r := NewRipper("", "", t.TempDir())
	r.openDisc = nil
	r.RunCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if name == "drutil" {
			return nil, nil
		}
		return nil, os.WriteFile(args[len(args)-1], []byte("audio"), 0600)
	}
	return r
}

func TestCDRipPartialFailureAndLayout(t *testing.T) {
	r := fakeRipper(t)
	base := t.TempDir()
	original := r.RunCommand
	var encoded []string
	r.RunCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "cdparanoia" && args[len(args)-2] == "2" {
			return nil, errors.New("bad sector")
		}
		if name == "ffmpeg" {
			encoded = append(encoded, strings.Join(args, " "))
		}
		return original(ctx, name, args...)
	}
	result := r.RipContext(context.Background(), []Track{{Number: 1, Title: "One", Artist: "Singer", AlbumArtist: "A/B", Album: "C:D", Year: 2024}, {Number: 2, Title: "Two"}, {Number: 3, Title: "Three", Artist: "Singer"}}, RipOptions{Format: "flac"}, base, nil)
	if len(result.Paths) != 2 || len(result.Failed) != 1 || result.Failed[0].TrackNumber != 2 {
		t.Fatalf("%+v", result)
	}
	if result.Paths[0] != filepath.Join(base, "CD Rips", "A_B", "C_D", "01 - One.flac") {
		t.Fatal(result.Paths)
	}
	if !strings.Contains(result.Paths[1], "Unknown Album") || !strings.Contains(encoded[0], "date=2024") {
		t.Fatal(result.Paths, encoded)
	}
	files, _ := filepath.Glob(filepath.Join(r.UserDataPath, "rip_*"))
	if len(files) != 0 {
		t.Fatal(files)
	}
}

func TestCDRipArtworkCapsAndWarnings(t *testing.T) {
	r := fakeRipper(t)
	local := filepath.Join(t.TempDir(), "cover.jpg")
	if err := os.WriteFile(local, []byte("image"), 0600); err != nil {
		t.Fatal(err)
	}
	var artworkSeen bool
	original := r.RunCommand
	r.RunCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "ffmpeg" {
			artworkSeen = strings.Count(strings.Join(args, " "), "-i ") == 2
		}
		return original(ctx, name, args...)
	}
	good := RipOptions{Format: "flac", ArtworkPath: local}
	result := r.RipContext(context.Background(), []Track{{Number: 1, Title: "One"}}, good, t.TempDir(), nil)
	if !artworkSeen || result.ArtworkWarning != "" {
		t.Fatalf("%+v seen=%v", result, artworkSeen)
	}
	large := filepath.Join(t.TempDir(), "large.jpg")
	f, err := os.Create(large)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(20*1024*1024 + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	for _, options := range []RipOptions{{ArtworkPath: large}, {ArtworkData: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(make([]byte, 20*1024*1024+1))}} {
		result = r.RipContext(context.Background(), []Track{{Number: 1}}, options, t.TempDir(), nil)
		if result.ArtworkWarning == "" || len(result.Paths) != 1 || artworkSeen {
			t.Fatalf("%+v", result)
		}
	}
	for _, status := range []int{200, 404, 500} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(status)
			fmt.Fprint(w, "bad")
		}))
		result = r.RipContext(context.Background(), []Track{{Number: 1}}, RipOptions{ArtworkURL: srv.URL}, t.TempDir(), nil)
		srv.Close()
		if result.ArtworkWarning == "" || len(result.Paths) != 1 {
			t.Fatalf("%+v", result)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(make([]byte, 20*1024*1024+1))
	}))
	defer srv.Close()
	result = r.RipContext(context.Background(), []Track{{Number: 1}}, RipOptions{ArtworkURL: srv.URL}, t.TempDir(), nil)
	if result.ArtworkWarning == "" {
		t.Fatal(result)
	}
}

func TestCDRipCancelConcurrentAndEject(t *testing.T) {
	for _, stage := range []string{"cdparanoia", "ffmpeg"} {
		t.Run(stage, func(t *testing.T) {
			r := fakeRipper(t)
			original := r.RunCommand
			started := make(chan struct{})
			var once sync.Once
			r.RunCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
				if name == stage && (strings.Contains(strings.Join(args, " "), "track2") || strings.Contains(strings.Join(args, " "), "02 -")) {
					os.WriteFile(args[len(args)-1], []byte("partial"), 0600)
					once.Do(func() { close(started) })
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return original(ctx, name, args...)
			}
			ctx, finish, err := r.BeginRip()
			if err != nil {
				t.Fatal(err)
			}
			defer finish()
			progress := make(chan RipProgress, 32)
			done := make(chan RipResult, 1)
			base := t.TempDir()
			go func() {
				done <- r.RipContext(ctx, []Track{{Number: 1}, {Number: 2}, {Number: 3}}, RipOptions{}, base, progress)
			}()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("did not start")
			}
			if _, _, err = r.BeginRip(); err == nil || err.Error() != "取り込み中です。" {
				t.Fatal(err)
			}
			if err = r.Eject(); err == nil || err.Error() != "取り込み中は取り出せません。" {
				t.Fatal(err)
			}
			r.CancelRip()
			var result RipResult
			select {
			case result = <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("cancel did not terminate runner")
			}
			if !result.Cancelled || len(result.Paths) != 1 || len(result.Failed) != 0 {
				t.Fatalf("%+v", result)
			}
			close(progress)
			cancelled := false
			for p := range progress {
				if p.TrackNumber == 2 && p.Status == "cancelled" {
					cancelled = true
				}
			}
			if !cancelled {
				t.Fatal("missing cancelled event")
			}
			filepath.Walk(base, func(path string, info os.FileInfo, err error) error {
				if err == nil && !info.IsDir() && path != result.Paths[0] {
					t.Errorf("partial remains: %s", path)
				}
				return err
			})
			files, _ := filepath.Glob(filepath.Join(r.UserDataPath, "rip_*"))
			if len(files) != 0 {
				t.Fatal(files)
			}
			finish()
			if err = r.Eject(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCDScanNoDisc(t *testing.T) {
	for _, message := range []string{"Unable to open disc. Is there an audio CD in the drive?", "No cdrom drives found", "No medium found", "Unable to open cdrom drive; -v will give more information.", "Could not find any CD-ROM drive"} {
		r := fakeRipper(t)
		r.RunCommand = func(context.Context, string, ...string) ([]byte, error) {
			return []byte(message), errors.New("exit status 1")
		}
		if _, err := r.GetTrackList(); err == nil || err.Error() != "CD が見つかりません。ディスクを入れてから再読込してください。" {
			t.Fatal(err)
		}
	}
}

func TestMetadataDatePositionAndLimiter(t *testing.T) {
	oldMB, oldCAA := musicBrainzBaseURL, coverArtBaseURL
	oldLimiter := mbLimiter
	t.Cleanup(func() { musicBrainzBaseURL = oldMB; coverArtBaseURL = oldCAA; mbLimiter = oldLimiter })
	now := time.Unix(100, 0)
	var waits []time.Duration
	mbLimiter = &requestLimiter{now: func() time.Time { return now }, sleep: func(d time.Duration) { waits = append(waits, d); now = now.Add(d) }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "UXMusic/dev ( https://github.com/HariBote1110/UX-Music )" {
			t.Errorf("UA=%s", r.Header.Get("User-Agent"))
		}
		if strings.HasPrefix(r.URL.Path, "/cover/") {
			fmt.Fprint(w, `{"images":[]}`)
			return
		}
		if strings.Contains(r.URL.RawQuery, "query=") {
			fmt.Fprint(w, `{"releases":[{"id":"x","date":"2024-07"}]}`)
			return
		}
		fmt.Fprint(w, `{"id":"x","date":"2024-07","title":"Album","artist-credit":[{"name":"Album Artist"}],"media":[{"tracks":[{"position":2,"title":"Two"},{"position":"1","title":"One"}]}]}`)
	}))
	defer srv.Close()
	musicBrainzBaseURL = srv.URL
	coverArtBaseURL = srv.URL + "/cover"
	candidates, err := SearchByText("album")
	if err != nil || candidates[0].Date != "2024-07" || candidates[0].Year != 2024 {
		t.Fatal(candidates, err)
	}
	result, err := ApplyMetadata([]Track{{Number: 1}, {Number: 2}}, "x")
	if err != nil || result.Date != "2024-07" || result.Year != 2024 || result.Tracks[0].Year != 2024 || result.Tracks[0].Title != "One" || result.Tracks[1].Title != "Two" || result.Tracks[0].AlbumArtist != "Album Artist" {
		t.Fatal(result, err)
	}
	if len(waits) != 1 || waits[0] < time.Second {
		t.Fatal(waits)
	}
}

func TestVocaDBDatePropagation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/albums" {
			fmt.Fprint(w, `{"items":[{"id":1,"releaseDate":{"year":2009,"month":12,"day":30}}]}`)
		} else {
			fmt.Fprint(w, stubAlbumDetailResponse)
		}
	}))
	defer srv.Close()
	candidates, err := searchVocaDBByText(srv.URL, "a")
	if err != nil || candidates[0].Date != "2009-12-30" || candidates[0].Year != 2009 {
		t.Fatal(candidates, err)
	}
	result, err := applyVocaDBMetadata(srv.URL, []Track{{Number: 2}, {Number: 1}}, "1001")
	if err != nil || result.Date != "2009-12-30" || result.Year != 2009 || result.Tracks[0].Year != 2009 || result.Tracks[0].Title != "ロミオとシンデレラ -Arrange-" {
		t.Fatal(result, err)
	}
}

func TestCDRipCommandContextKillsProcess(t *testing.T) {
	requirePOSIXShellScripts(t)
	for _, stage := range []string{"cdparanoia", "ffmpeg"} {
		t.Run(stage, func(t *testing.T) {
			dir := t.TempDir()
			marker := filepath.Join(dir, "started")
			// exec replaces the shell so cancellation must terminate the actual child.
			block := "printf partial > \"$last\"\nprintf ready > '" + marker + "'\nexec /bin/sleep 30\n"
			prefix := "#!/bin/sh\nlast=''\nfor arg in \"$@\"; do last=\"$arg\"; done\n"
			cd, ff := filepath.Join(dir, "cdparanoia"), filepath.Join(dir, "ffmpeg")
			cdScript := prefix + "printf wav > \"$last\"\n"
			ffScript := prefix + "printf audio > \"$last\"\n"
			if stage == "cdparanoia" {
				cdScript = prefix + block
			} else {
				ffScript = prefix + block
			}
			for path, script := range map[string]string{cd: cdScript, ff: ffScript} {
				if err := os.WriteFile(path, []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
			}
			r := NewRipper(cd, ff, dir)
			r.openDisc = nil
			ctx, finish, err := r.BeginRip()
			if err != nil {
				t.Fatal(err)
			}
			defer finish()
			base := t.TempDir()
			done := make(chan RipResult, 1)
			go func() { done <- r.RipContext(ctx, []Track{{Number: 1}}, RipOptions{}, base, nil) }()
			deadline := time.After(3 * time.Second)
			ticker := time.NewTicker(10 * time.Millisecond)
			defer ticker.Stop()
			for {
				if _, err := os.Stat(marker); err == nil {
					break
				}
				select {
				case <-deadline:
					r.CancelRip()
					t.Fatal("process did not start")
				case <-ticker.C:
				}
			}
			r.CancelRip()
			select {
			case result := <-done:
				if !result.Cancelled || len(result.Paths) != 0 {
					t.Fatal(result)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("process survived cancellation")
			}
			files, _ := filepath.Glob(filepath.Join(dir, "rip_*"))
			if len(files) != 0 {
				t.Fatal(files)
			}
			filepath.Walk(base, func(path string, info os.FileInfo, err error) error {
				if err == nil && !info.IsDir() {
					t.Errorf("partial output remains: %s", path)
				}
				return err
			})
		})
	}
}

func TestCDRipArtworkDownloadSuccessAndCancellation(t *testing.T) {
	started := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			started <- struct{}{}
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		fmt.Fprint(w, "image")
	}))
	defer srv.Close()
	r := fakeRipper(t)
	result := r.RipContext(context.Background(), []Track{{Number: 1}}, RipOptions{ArtworkURL: srv.URL}, t.TempDir(), nil)
	if result.ArtworkWarning != "" || len(result.Paths) != 1 {
		t.Fatal(result)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan RipResult, 1)
	base := t.TempDir()
	go func() {
		done <- r.RipContext(ctx, []Track{{Number: 1}}, RipOptions{ArtworkURL: srv.URL + "/slow"}, base, nil)
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("download did not start")
	}
	cancel()
	select {
	case result = <-done:
		if !result.Cancelled || len(result.Paths) != 0 {
			t.Fatal(result)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("download did not cancel")
	}
	files, _ := filepath.Glob(filepath.Join(r.UserDataPath, "temp_artwork_*"))
	if len(files) != 0 {
		t.Fatal(files)
	}
}

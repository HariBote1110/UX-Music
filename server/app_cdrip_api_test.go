package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"ux-music-sidecar/internal/scanner"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/pkg/cdrip"
	"ux-music-sidecar/pkg/normalize"
)

func TestCDRipRejectsInvalidPayload(t *testing.T) {
	for _, args := range []map[string]interface{}{nil, {}, {"tracksToRip": "bad"}, {"tracksToRip": []interface{}{}}, {"tracksToRip": []interface{}{nil}}, {"tracksToRip": []interface{}{map[string]interface{}{"number": 1}}, "options": "bad"}, {"tracksToRip": make(chan int)}} {
		_, err := (&App{}).CDStartRip(args)
		if err == nil || err.Error() != "取り込む曲が指定されていません。" {
			t.Fatalf("args=%v err=%v", args, err)
		}
	}
}

func TestCDMetadataRejectsInvalidPayload(t *testing.T) {
	a := &App{}
	for _, apply := range []func(map[string]interface{}) (interface{}, error){
		func(m map[string]interface{}) (interface{}, error) { return a.CDApplyMetadata(m) },
		func(m map[string]interface{}) (interface{}, error) { return a.CDApplyVocaDBMetadata(m) },
	} {
		if _, err := apply(map[string]interface{}{"tracks": make(chan int)}); err == nil {
			t.Fatal("expected invalid metadata payload error")
		}
	}
}

func TestCDRipImportsPartialAndCancelledResults(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(fmt.Sprint(cancelled), func(t *testing.T) {
			dir := newTempUserDataStore(t)
			library := t.TempDir()
			if err := store.Instance.Save("settings", map[string]interface{}{"libraryPath": library}); err != nil {
				t.Fatal(err)
			}
			r := cdrip.NewRipper("", "", dir)
			a := &App{ctx: context.Background(), ripper: r}
			var events []string
			var newSongs []scanner.Song
			var finished map[string]interface{}
			a.playCountsEmitter = func(_ context.Context, name string, value interface{}) {
				events = append(events, name)
				if name == "cd-rip-complete" {
					newSongs = value.([]scanner.Song)
				}
				if name == "cd-rip-finished" {
					finished = value.(map[string]interface{})
				}
			}
			r.RunCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
				if name == "cdparanoia" && args[len(args)-2] == "2" {
					if cancelled {
						a.CDCancelRip()
						return nil, ctx.Err()
					}
					return nil, errors.New("bad sector")
				}
				return nil, os.WriteFile(args[len(args)-1], []byte("audio"), 0600)
			}
			args := map[string]interface{}{"tracksToRip": []cdrip.Track{{Number: 1, Title: "One", Artist: "Artist", Album: "Album"}, {Number: 2, Title: "Two"}, {Number: 3, Title: "Three"}}, "options": cdrip.RipOptions{Format: "wav"}}
			raw, err := a.CDStartRip(args)
			if err != nil {
				t.Fatal(err)
			}
			result := raw.(map[string]interface{})
			want := 2
			if cancelled {
				want = 1
			}
			if result["count"] != want || result["cancelled"] != cancelled || len(newSongs) != want || finished["count"] != want {
				t.Fatal(result, newSongs, finished)
			}
			failures := result["failed"].([]cdrip.RipFailure)
			if (!cancelled && len(failures) != 1) || (cancelled && len(failures) != 0) {
				t.Fatal(failures)
			}
			stored, err := store.Instance.LoadSlice("library")
			if err != nil || len(stored) != want {
				t.Fatal(stored, err)
			}
			if events[len(events)-1] != "cd-rip-finished" {
				t.Fatal(events)
			}
			// Repeat with a pre-existing song and verify that only new songs are emitted.
			existingPath := filepath.Join(library, "CD Rips", "Artist", "Album", "01 - One.wav")
			if err := store.Instance.Save("library", []interface{}{map[string]interface{}{"id": "stable-id", "path": existingPath}}); err != nil {
				t.Fatal(err)
			}
			args["tracksToRip"] = []cdrip.Track{{Number: 1, Title: "One", Artist: "Artist", Album: "Album"}}
			raw, err = a.CDStartRip(args)
			if err != nil {
				t.Fatal(err)
			}
			ids := finished["updatedSongIds"].([]string)
			if len(newSongs) != 0 || len(ids) != 1 || ids[0] != "stable-id" {
				t.Fatal(newSongs, finished, raw)
			}
		})
	}
}

func TestCDRipSaveFailureNotification(t *testing.T) {
	dir := newTempUserDataStore(t)
	if err := store.Instance.Save("settings", map[string]interface{}{"libraryPath": t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "library.json"), 0700); err != nil {
		t.Fatal(err)
	}
	r := cdrip.NewRipper("", "", dir)
	r.RunCommand = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		return nil, os.WriteFile(args[len(args)-1], []byte("audio"), 0600)
	}
	notified := false
	a := &App{ctx: context.Background(), ripper: r, playCountsEmitter: func(_ context.Context, name string, _ interface{}) {
		if name == "show-notification" {
			notified = true
		}
	}}
	if _, err := a.CDStartRip(map[string]interface{}{"tracksToRip": []cdrip.Track{{Number: 1}}}); err != nil {
		t.Fatal(err)
	}
	if !notified {
		t.Fatal("missing save failure notification")
	}
}

func TestCDRipAnalysesOnlySuccessfulTracks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX shell")
	}
	dir := newTempUserDataStore(t)
	library := t.TempDir()
	if err := store.Instance.Save("settings", map[string]interface{}{"libraryPath": library}); err != nil {
		t.Fatal(err)
	}
	command := filepath.Join(dir, "analyse")
	if err := os.WriteFile(command, []byte("#!/bin/sh\nprintf 'mean_volume: -12.0 dB\\nmax_volume: -1.0 dB\\n' >&2\n"), 0700); err != nil {
		t.Fatal(err)
	}
	r := cdrip.NewRipper("", "", dir)
	r.RunCommand = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name == "cdparanoia" && args[len(args)-2] == "2" {
			return nil, errors.New("bad sector")
		}
		return nil, os.WriteFile(args[len(args)-1], []byte("audio"), 0600)
	}
	results := make(chan map[string]interface{}, 3)
	a := &App{ctx: context.Background(), ripper: r, normalizer: normalize.NewNormalizer(command, "")}
	a.playCountsEmitter = func(_ context.Context, name string, value interface{}) {
		if name == "loudness-analysis-result" {
			results <- value.(map[string]interface{})
		}
	}
	if _, err := a.CDStartRip(map[string]interface{}{"tracksToRip": []cdrip.Track{{Number: 1, Title: "One"}, {Number: 2, Title: "Two"}, {Number: 3, Title: "Three"}}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		select {
		case result := <-results:
			if result["success"] != true || strings.Contains(result["filePath"].(string), "02 -") {
				t.Fatal(result)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("missing analysis result")
		}
	}
}

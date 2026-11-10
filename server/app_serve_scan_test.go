package server

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
)

// headlessScanFixture returns a migrated runtime whose library folder holds the
// three legacy songs, plus that folder's path.
func headlessScanFixture(t *testing.T) (*APIRuntime, string, string) {
	t.Helper()
	t.Setenv("UXM_NETWORK_ISOLATED", "1")
	dir, _ := legacyFixture(t)
	raw, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		LibraryPath string `json:"libraryPath"`
	}
	if err = json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	return startLegacyRuntime(t, dir), dir, settings.LibraryPath
}

func headlessScanTrackIDs(t *testing.T, r *APIRuntime) []string {
	t.Helper()
	page := invokeRuntime(t, r, "listTracks", "headless-scan-list", apitypes.ListTracksRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.TrackPage)
	ids := make([]string, 0, len(page.Items))
	for _, track := range page.Items {
		ids = append(ids, string(track.Id))
	}
	return ids
}

// TestHeadlessInitialScanUsesContractAndSkipsLegacy: with the API runtime
// available, the headless start-up scan must run the contract scanLibrary job
// (not the legacy scanner), pick up the extra file, and leave library.json alone.
func TestHeadlessInitialScanUsesContractAndSkipsLegacy(t *testing.T) {
	r, dir, audioDir := headlessScanFixture(t)
	migrated := headlessScanTrackIDs(t, r)
	if len(migrated) != len(legacyFixtureIDs) {
		t.Fatalf("migrated tracks = %v; want %d", migrated, len(legacyFixtureIDs))
	}

	extra := filepath.Join(audioDir, "extra.wav")
	if err := os.WriteFile(extra, legacyWAV(), 0600); err != nil {
		t.Fatal(err)
	}
	legacyJSONBefore, err := os.ReadFile(filepath.Join(dir, "library.json"))
	if err != nil {
		t.Fatal(err)
	}

	legacyCalls := 0
	previous := headlessLegacyScan
	headlessLegacyScan = func(*App, []string) int {
		legacyCalls++
		return 0
	}
	t.Cleanup(func() { headlessLegacyScan = previous })

	headlessInitialScan(&App{apiRuntime: r})

	want := len(migrated) + 1
	deadline := time.Now().Add(20 * time.Second)
	var ids []string
	for {
		ids = headlessScanTrackIDs(t, r)
		if len(ids) >= want || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if legacyCalls != 0 {
		t.Fatalf("legacy scanner ran %d time(s); want 0 when the API runtime is available", legacyCalls)
	}
	legacyJSONAfter, err := os.ReadFile(filepath.Join(dir, "library.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(legacyJSONBefore, legacyJSONAfter) {
		t.Fatal("legacy library.json was rewritten by the start-up scan")
	}
	if len(ids) != want {
		t.Fatalf("tracks after headless scan = %v; want %d (migrated + extra file)", ids, want)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			t.Fatalf("duplicate track id %q in %v", id, ids)
		}
		seen[id] = true
	}
	for _, id := range migrated {
		if !seen[id] {
			t.Fatalf("migrated track %q missing after scan: %v", id, ids)
		}
	}
}

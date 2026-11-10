package parity

import (
	"reflect"
	"testing"
)

func TestCompareIDsReportsBothSidesAndCaps(t *testing.T) {
	legacy := []string{"a", "b", "c"}
	contract := []string{"b", "c", "d"}
	got := CompareIDs(legacy, contract)
	if got.LegacyCount != 3 || got.ContractCount != 3 {
		t.Fatalf("counts = %d/%d, want 3/3", got.LegacyCount, got.ContractCount)
	}
	if !reflect.DeepEqual(got.MissingFromContract, []string{"a"}) {
		t.Errorf("MissingFromContract = %v", got.MissingFromContract)
	}
	if !reflect.DeepEqual(got.MissingFromLegacy, []string{"d"}) {
		t.Errorf("MissingFromLegacy = %v", got.MissingFromLegacy)
	}

	many := make([]string, 0, 30)
	for i := 0; i < 30; i++ {
		many = append(many, string(rune('A'+i%26))+string(rune('a'+i/26)))
	}
	capped := CompareIDs(many, nil)
	if len(capped.MissingFromContract) != 20 {
		t.Errorf("list not capped at 20: %d", len(capped.MissingFromContract))
	}
}

func TestTrackFieldMismatches(t *testing.T) {
	legacy := LegacyTrack{ID: "t1", Title: "Song", Artist: "Artist", Album: "Album", Duration: 200, HasDuration: true, Path: "Music/x.wav"}
	ok := ContractTrack{ID: "t1", Title: "Song", ArtistText: "Artist", AlbumTitle: "Album", DurationSeconds: 200.6, LocalAudio: true}
	if got := TrackFieldMismatches(legacy, ok, true); len(got) != 0 {
		t.Errorf("matching track reported mismatches: %v", got)
	}

	bad := ok
	bad.Title = "Other"
	bad.DurationSeconds = 202.5
	bad.LocalAudio = false
	got := TrackFieldMismatches(legacy, bad, true)
	if len(got) != 3 {
		t.Errorf("want title, duration and availability mismatches, got %v", got)
	}

	noAlbum := LegacyTrack{ID: "t2", Title: "T", Artist: "A", Path: "Music/y.wav"}
	okNoAlbum := ContractTrack{ID: "t2", Title: "T", ArtistText: "A", DurationSeconds: 0, LocalAudio: false}
	if got := TrackFieldMismatches(noAlbum, okNoAlbum, false); len(got) != 0 {
		t.Errorf("empty legacy album and missing file should match: %v", got)
	}
}

func TestResolvePlaylistEntriesKeepsOrder(t *testing.T) {
	lines := []string{"#EXTM3U", "Music/b.wav", "", "Music/missing.wav", "Music/a.wav"}
	byPath := map[string]string{"Music/a.wav": "A", "Music/b.wav": "B"}
	resolved, unresolved := ResolvePlaylistEntries(ParseM3U8(lines), byPath)
	if !reflect.DeepEqual(resolved, []string{"B", "A"}) {
		t.Errorf("resolved = %v, want [B A]", resolved)
	}
	if unresolved != 1 {
		t.Errorf("unresolved = %d, want 1", unresolved)
	}
}

func TestComparePlaylistOrder(t *testing.T) {
	if msg := ComparePlaylistOrder([]string{"A", "B"}, []string{"A", "B"}); msg != "" {
		t.Errorf("same order reported: %s", msg)
	}
	if msg := ComparePlaylistOrder([]string{"A", "B"}, []string{"B", "A"}); msg == "" {
		t.Errorf("reversed order not reported")
	}
	if msg := ComparePlaylistOrder([]string{"A"}, []string{"A", "B"}); msg == "" {
		t.Errorf("length difference not reported")
	}
}

func TestPlayCountMismatches(t *testing.T) {
	legacy := map[string]uint64{"a": 3, "b": 0, "c": 5}
	contract := map[string]uint64{"a": 3, "b": 1, "c": 4}
	n, first := PlayCountMismatches(legacy, contract)
	if n != 2 {
		t.Errorf("mismatches = %d, want 2", n)
	}
	if len(first) != 2 || first[0] != "b: legacy 0, contract 1" || first[1] != "c: legacy 5, contract 4" {
		t.Errorf("first = %v", first)
	}
}

func TestMatchLyricsFollowsLegacyRule(t *testing.T) {
	files := map[string]string{
		"My Song.lrc":     "[00:01.00]hi",
		"Other.txt":       "plain",
		"Blank.lrc":       "   ",
		"Blank.txt":       "fallback",
		"Under Score.txt": "x",
	}
	cases := []struct {
		track      LegacyTrack
		wantName   string
		wantFormat string
		wantOK     bool
	}{
		// Path stem wins over title; underscores in the stem become spaces.
		{LegacyTrack{Path: "Music/My_Song.wav", Title: "Other"}, "My Song.lrc", "lrc", true},
		// Title is used when the stem has no file.
		{LegacyTrack{Path: "Music/nothing.wav", Title: "Other"}, "Other.txt", "plain", true},
		// A blank .lrc skips the candidate; the .txt of the same base is not tried (as the legacy lookup).
		{LegacyTrack{Path: "Music/Blank.wav"}, "", "", false},
		{LegacyTrack{Path: "Music/Under_Score.wav"}, "Under Score.txt", "plain", true},
		{LegacyTrack{Path: "Music/none.wav", Title: "none"}, "", "", false},
	}
	for _, c := range cases {
		name, format, ok := MatchLyrics(c.track, files)
		if name != c.wantName || format != c.wantFormat || ok != c.wantOK {
			t.Errorf("MatchLyrics(%+v) = (%q,%q,%t), want (%q,%q,%t)", c.track, name, format, ok, c.wantName, c.wantFormat, c.wantOK)
		}
	}
}

func TestHasTimedCues(t *testing.T) {
	if !HasTimedCues("[00:01.20]line") {
		t.Errorf("timed LRC not detected")
	}
	if HasTimedCues("plain words only\n[ar:artist]") {
		t.Errorf("untimed LRC header reported as timed")
	}
}

func TestSettingsExpectations(t *testing.T) {
	legacy := map[string]any{
		"volume":          1.7,
		"analysedQueue":   map[string]any{"enabled": true},
		"hiddenDeviceIds": []any{"dev-1"},
	}
	contract := map[string]any{
		"playback": map[string]any{"defaultVolume": 1.0, "selectionPolicy": "analysed"},
		"platform": map[string]any{"hiddenOutputIds": []any{}},
	}
	checks := SettingsParity(legacy, contract)
	for _, c := range checks {
		if !c.Pass {
			t.Errorf("setting %s should pass: %s", c.Name, c.Message)
		}
	}
	if len(checks) != 3 {
		t.Errorf("want 3 setting checks, got %d", len(checks))
	}

	contract["playback"].(map[string]any)["selectionPolicy"] = "normal"
	failing := SettingsParity(legacy, contract)
	if failing[1].Pass {
		t.Errorf("selectionPolicy mismatch not reported: %+v", failing[1])
	}
}

func TestArtworkLinkedWhenLegacyHasArtwork(t *testing.T) {
	withArt := LegacyTrack{ID: "t1", ArtworkFull: "cover.png"}
	if !ArtworkUnlinked(withArt, "") {
		t.Errorf("legacy artwork with no contract artworkId must be reported as unlinked")
	}
	if ArtworkUnlinked(withArt, "artwork_abc") {
		t.Errorf("linked artwork reported as unlinked")
	}
	if ArtworkUnlinked(LegacyTrack{ID: "t2"}, "") {
		t.Errorf("track without legacy artwork must not be reported")
	}
}

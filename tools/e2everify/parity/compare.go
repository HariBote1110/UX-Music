package parity

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

// listCap bounds every list the parity report writes out.
const listCap = 20

// durationToleranceSeconds is the allowed difference between legacy and contract durations.
const durationToleranceSeconds = 1.0

// ContractTrack is the subset of a contract Track the parity checks read.
type ContractTrack struct {
	ID              string
	Title           string
	ArtistText      string
	AlbumTitle      string
	DurationSeconds float64
	LocalAudio      bool
	PlayCount       uint64
}

// IDDiff compares two id sets in order.
type IDDiff struct {
	LegacyCount            int
	ContractCount          int
	MissingFromContract    []string // legacy ids absent from the contract, capped
	MissingFromLegacy      []string // contract ids absent from the legacy library, capped
	MissingFromContractAll int
	MissingFromLegacyAll   int
}

// CompareIDs reports the ids present on one side only, first in input order.
func CompareIDs(legacy, contract []string) IDDiff {
	inContract := toSet(contract)
	inLegacy := toSet(legacy)
	d := IDDiff{LegacyCount: len(legacy), ContractCount: len(contract)}
	for _, id := range legacy {
		if !inContract[id] {
			d.MissingFromContractAll++
			d.MissingFromContract = appendCapped(d.MissingFromContract, id)
		}
	}
	for _, id := range contract {
		if !inLegacy[id] {
			d.MissingFromLegacyAll++
			d.MissingFromLegacy = appendCapped(d.MissingFromLegacy, id)
		}
	}
	return d
}

// TrackFieldMismatches compares the per-track fields the parity check covers and returns
// one message per mismatch. diskExists is whether the legacy audio path exists on disk.
// The legacy album is compared only when it is not empty.
func TrackFieldMismatches(legacy LegacyTrack, c ContractTrack, diskExists bool) []string {
	var out []string
	if legacy.Title != c.Title {
		out = append(out, fmt.Sprintf("title: legacy %q, contract %q", legacy.Title, c.Title))
	}
	if legacy.Artist != c.ArtistText {
		out = append(out, fmt.Sprintf("artist: legacy %q, contract %q", legacy.Artist, c.ArtistText))
	}
	if legacy.Album != "" && legacy.Album != c.AlbumTitle {
		out = append(out, fmt.Sprintf("album: legacy %q, contract %q", legacy.Album, c.AlbumTitle))
	}
	if legacy.HasDuration && math.Abs(legacy.Duration-c.DurationSeconds) > durationToleranceSeconds {
		out = append(out, fmt.Sprintf("duration: legacy %.3f, contract %.3f", legacy.Duration, c.DurationSeconds))
	}
	if legacy.Kind != "youtube" && c.LocalAudio != diskExists {
		out = append(out, fmt.Sprintf("availability: file on disk %t, contract localAudio %t", diskExists, c.LocalAudio))
	}
	return out
}

// ResolvePlaylistEntries maps m3u8 entries to track ids with the given path index,
// keeping order. Entries that do not resolve are counted, not dropped silently.
func ResolvePlaylistEntries(entries []string, idByPath map[string]string) ([]string, int) {
	var ids []string
	unresolved := 0
	for _, e := range entries {
		if id, ok := idByPath[e]; ok {
			ids = append(ids, id)
			continue
		}
		unresolved++
	}
	return ids, unresolved
}

// ComparePlaylistOrder returns "" when the two id sequences are identical, else a message.
func ComparePlaylistOrder(legacy, contract []string) string {
	if len(legacy) != len(contract) {
		return fmt.Sprintf("legacy %d resolvable entries, contract %d", len(legacy), len(contract))
	}
	for i := range legacy {
		if legacy[i] != contract[i] {
			return fmt.Sprintf("entry %d: legacy %s, contract %s", i, legacy[i], contract[i])
		}
	}
	return ""
}

// PlayCountMismatches counts track ids whose play counts differ and returns the first
// listCap descriptions in key order. A key present on one side only is a mismatch too.
func PlayCountMismatches(legacy, contract map[string]uint64) (int, []string) {
	keys := map[string]bool{}
	for k := range legacy {
		keys[k] = true
	}
	for k := range contract {
		keys[k] = true
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	n := 0
	var first []string
	for _, k := range sorted {
		l, lok := legacy[k]
		c, cok := contract[k]
		if lok && cok && l == c {
			continue
		}
		n++
		if len(first) < listCap {
			first = append(first, fmt.Sprintf("%s: legacy %d, contract %d", k, l, c))
		}
	}
	return n, first
}

var invalidLyricsName = regexp.MustCompile(`[<>:"/\\|?*]`)

var timedCue = regexp.MustCompile(`\[\d{1,3}:\d{2}(?:[.:]\d{1,3})?\]`)

// HasTimedCues reports whether an LRC body has at least one timestamped line.
func HasTimedCues(text string) bool { return timedCue.MatchString(text) }

// MatchLyrics applies the legacy lyrics rule (internal/migration/lyrics.go): the
// audio path stem is tried first, then the title; underscores become spaces and
// invalid characters become "_"; ".lrc" is preferred over ".txt"; a candidate whose
// file is blank is skipped. files maps base file names (extension included) to text.
func MatchLyrics(t LegacyTrack, files map[string]string) (name, format string, ok bool) {
	for _, candidate := range lyricsCandidates(t) {
		base := invalidLyricsName.ReplaceAllString(strings.ReplaceAll(candidate, "_", " "), "_")
		main, f := "", ""
		if _, has := files[base+".lrc"]; has {
			main, f = base+".lrc", "lrc"
		} else if _, has := files[base+".txt"]; has {
			main, f = base+".txt", "plain"
		}
		if main == "" {
			continue
		}
		if strings.TrimSpace(files[main]) == "" {
			continue
		}
		return main, f, true
	}
	return "", "", false
}

func lyricsCandidates(t LegacyTrack) []string {
	var out []string
	if path := strings.TrimSpace(t.Path); path != "" {
		name := path[strings.LastIndexAny(path, `/\`)+1:]
		if dot := strings.LastIndex(name, "."); dot > 0 {
			name = name[:dot]
		}
		if stem := strings.TrimSpace(name); stem != "" {
			out = append(out, stem)
		}
	}
	title := strings.TrimSpace(t.Title)
	if title != "" && (len(out) == 0 || out[0] != title) {
		out = append(out, title)
	}
	return out
}

// SettingCheck is one legacy setting compared with its contract field.
type SettingCheck struct {
	Name    string
	Pass    bool
	Message string
}

// SettingsParity compares the legacy settings that the migration maps to contract fields
// (internal/migration/settings.go): volume to playback.defaultVolume (clamped to [0,1]),
// analysedQueue.enabled to playback.selectionPolicy, and hiddenDeviceIds to
// platform.hiddenOutputIds. Headless runs have no verified OutputId mapping, so the
// migration archives hidden device ids and the contract list must stay empty.
// A check is produced only for a legacy key that is present.
func SettingsParity(legacy, contract map[string]any) []SettingCheck {
	playback, _ := contract["playback"].(map[string]any)
	platform, _ := contract["platform"].(map[string]any)
	var out []SettingCheck
	if v, ok := number(legacy["volume"]); ok {
		want := math.Max(0, math.Min(1, v))
		got, gok := number(playback["defaultVolume"])
		out = append(out, SettingCheck{Name: "settings.volume", Pass: gok && math.Abs(got-want) < 1e-9,
			Message: fmt.Sprintf("legacy volume %.4f clamped to %.4f; contract defaultVolume %v", v, want, playback["defaultVolume"])})
	}
	if raw, ok := legacy["analysedQueue"]; ok {
		enabled, _ := raw.(map[string]any)["enabled"].(bool)
		policy, _ := playback["selectionPolicy"].(string)
		pass := (policy == "analysed") == enabled
		out = append(out, SettingCheck{Name: "settings.analysedQueue", Pass: pass,
			Message: fmt.Sprintf("legacy analysedQueue.enabled %t; contract selectionPolicy %q", enabled, policy)})
	}
	if raw, ok := legacy["hiddenDeviceIds"].([]any); ok {
		hidden, _ := platform["hiddenOutputIds"].([]any)
		out = append(out, SettingCheck{Name: "settings.hiddenDeviceIds", Pass: len(hidden) == 0,
			Message: fmt.Sprintf("legacy hiddenDeviceIds %d (no OutputId mapping in headless runs); contract hiddenOutputIds %d", len(raw), len(hidden))})
	}
	return out
}

func toSet(ids []string) map[string]bool {
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

func appendCapped(list []string, id string) []string {
	if len(list) < listCap {
		return append(list, id)
	}
	return list
}

// ArtworkUnlinked reports a legacy track that has artwork whose contract track has no artworkId.
func ArtworkUnlinked(t LegacyTrack, contractArtworkID string) bool {
	return t.ArtworkFull != "" && contractArtworkID == ""
}

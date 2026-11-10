package main

// G4 gui.drop-import and G5 gui.outputs. G5 runs while the play phase's session exists
// and sets the output it already has. G4 runs after the script drops one extra WAV on the
// app; the harness reads the contract over IPC and the app's own dump line afterwards.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"ux-music-sidecar/tools/e2everify/gui"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
	"ux-music-sidecar/tools/e2everify/scenarios"
)

const (
	guiDropTrackCount = guiTrackCount + 1
	guiDropWait       = 15 * time.Second
	guiDropPoll       = 250 * time.Millisecond
	guiDropHold       = 16.0 // seconds the script keeps the app alive after the drop, for the harness reads
	guiDropTone       = 880  // Hz of the extra tone; the fixture tracks use 220..770 Hz
)

// addedIDs returns the ids of after that are not in before, in their order in after.
func addedIDs(before, after []string) []string {
	seen := make(map[string]bool, len(before))
	for _, id := range before {
		seen[id] = true
	}
	var out []string
	for _, id := range after {
		if !seen[id] {
			out = append(out, id)
		}
	}
	return out
}

// sha256Hex returns the lower-case hex SHA-256 of data.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// filesWithDigest returns the regular files under root whose contents hash to digest, sorted by path.
func filesWithDigest(root, digest string) []string {
	var out []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err == nil && sha256Hex(raw) == digest {
			out = append(out, path)
		}
		return nil
	})
	return out
}

// itemIDsOf returns the id of every item of a successful list response.
func itemIDsOf(res invoke.Result) ([]string, bool) {
	if res.Outcome != invoke.OutcomePass {
		return nil, false
	}
	items, ok := resultObject(res.Decoded)["items"].([]any)
	if !ok {
		return nil, false
	}
	var ids []string
	for _, raw := range items {
		obj, _ := raw.(map[string]any)
		if id, _ := obj["id"].(string); id != "" {
			ids = append(ids, id)
		}
	}
	return ids, true
}

// listTrackIDs reads every track id of the first page of listTracks.
func listTrackIDs(ctx context.Context, inv *invoke.Invoker) ([]string, bool) {
	return itemIDsOf(inv.Invoke(ctx, "listTracks", invoke.Input{Query: map[string][]string{"limit": {"200"}}}))
}

// dropImportAssertions runs G4 after the script's dropped marker. baseline holds the track ids
// before the drop; dropPath is the file the script dropped, digest its SHA-256.
func dropImportAssertions(ctx context.Context, inv *invoke.Invoker, sock, tmp, dropPath, digest string, baseline []string) []matrix.Assertion {
	var out []matrix.Assertion

	// Poll listTracks until the extra track is in the library.
	deadline := time.Now().Add(guiDropWait)
	started := time.Now()
	var ids []string
	for {
		if got, ok := listTrackIDs(ctx, inv); ok {
			ids = got
			if len(ids) == guiDropTrackCount {
				break
			}
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(guiDropPoll)
	}
	tracksOK := len(ids) == guiDropTrackCount
	out = append(out, matrix.Assertion{Name: "gui.drop-import.tracks", Pass: tracksOK,
		Message: fmt.Sprintf("listTracks returns %d tracks after the drop (want %d, polled up to %s, reached in %.1f s)",
			len(ids), guiDropTrackCount, guiDropWait, time.Since(started).Seconds())})

	added := addedIDs(baseline, ids)
	newID := ""
	if len(added) == 1 {
		newID = added[0]
	}
	out = append(out, matrix.Assertion{Name: "gui.drop-import.new-track", Pass: newID != "",
		Message: fmt.Sprintf("tracks added by the drop: %d (%v), want 1", len(added), added)})
	if newID == "" {
		out = append(out, matrix.Assertion{Name: "gui.drop-import.bytes", Message: "not run: no single new track id"})
		return out
	}

	res := inv.Invoke(ctx, "resolveMedia", invoke.Input{Body: map[string]any{
		"resource":         map[string]any{"kind": "track", "trackId": newID},
		"acceptedProfiles": []string{"original"},
		"purpose":          "playback",
	}})
	resolved := resultObject(res.Decoded)
	leaseURL := ""
	if lease, ok := resolved["lease"].(map[string]any); ok {
		leaseURL, _ = lease["url"].(string)
	}
	bytesOK, status, got, readErr := false, 0, "", error(nil)
	if kind, _ := resolved["kind"].(string); kind == "ready" && leaseURL != "" {
		var body []byte
		status, body, readErr = scenarios.ReadLease(ctx, sock, leaseURL)
		got = sha256Hex(body)
		bytesOK = readErr == nil && (status == 200 || status == 206) && got == digest
	}
	where := "not located"
	if found := filesWithDigest(tmp, digest); len(found) > 0 {
		var rel []string
		for _, f := range found {
			if f == dropPath {
				rel = append(rel, "the dropped file itself")
				continue
			}
			r, _ := filepath.Rel(tmp, f)
			rel = append(rel, r)
		}
		where = strings.Join(rel, ", ")
	}
	out = append(out, matrix.Assertion{Name: "gui.drop-import.bytes", Pass: bytesOK,
		Message: fmt.Sprintf("resolveMedia for %s: lease read status %d, sha256 %s, want %s (err %v). Files with the same bytes under the temp folder: %s",
			newID, status, got, digest, readErr, where)})
	return out
}

var uiSongsPattern = regexp.MustCompile(`uiSongs=(\d+)`)

// dropDumpAssertion reads the app's own dump line labelled after-drop and checks songs=7.
func dropDumpAssertion(lines []gui.InputLine) matrix.Assertion {
	a := matrix.Assertion{Name: "gui.drop-import.dump"}
	for _, l := range lines {
		if l.Label == "dump" && strings.HasPrefix(l.Body, "after-drop:") {
			songs, _, ok := gui.ParseDumpCounts("dump " + l.Body)
			a.Pass = ok && songs == guiDropTrackCount
			// songs is GetLibrarySongs (the legacy store); uiSongs is the app's own library index.
			uiSongs := -1
			if m := uiSongsPattern.FindStringSubmatch(l.Body); m != nil {
				uiSongs, _ = strconv.Atoi(m[1])
			}
			a.Message = fmt.Sprintf("app dump after the drop: songs=%d (want %d); uiSongs=%d", songs, guiDropTrackCount, uiSongs)
			return a
		}
	}
	a.Message = "no [input] dump after-drop line"
	return a
}

// outputsAssertions runs G5 while the playback session exists. It only sets the output the
// session already reports, so no other device is selected and the system default stays put.
func outputsAssertions(ctx context.Context, inv *invoke.Invoker) []matrix.Assertion {
	var out []matrix.Assertion
	list := inv.Invoke(ctx, "listOutputs", invoke.Input{})
	hostIDs := []string{}
	count := 0
	if list.Outcome == invoke.OutcomePass {
		items, _ := resultObject(list.Decoded)["items"].([]any)
		count = len(items)
		for _, raw := range items {
			obj, _ := raw.(map[string]any)
			if kind, _ := obj["kind"].(string); kind == "hostAudio" {
				if id, _ := obj["outputId"].(string); id != "" {
					hostIDs = append(hostIDs, id)
				}
			}
		}
	}
	out = append(out, matrix.Assertion{Name: "gui.outputs.list", Pass: len(hostIDs) >= 1,
		Message: fmt.Sprintf("listOutputs returns %d outputs; host audio output ids %v (want at least one)", count, hostIDs)})

	sess, ok := firstSession(ctx, inv)
	if !ok {
		out = append(out,
			matrix.Assertion{Name: "gui.outputs.current", Message: "no playback session at the play phase"},
			matrix.Assertion{Name: "gui.outputs.set-same", Message: "not run: no playback session"},
			matrix.Assertion{Name: "gui.outputs.readback", Message: "not run: no playback session"})
		return out
	}
	sessionID, _ := sess["sessionId"].(string)
	revision, _ := sess["revision"].(string)
	current, _ := sess["outputId"].(string)
	known := false
	for _, id := range hostIDs {
		known = known || id == current
	}
	out = append(out, matrix.Assertion{Name: "gui.outputs.current", Pass: current != "" && known,
		Message: fmt.Sprintf("session %s reports output %q (listed as host audio: %t)", sessionID, current, known)})
	if current == "" {
		out = append(out,
			matrix.Assertion{Name: "gui.outputs.set-same", Message: "not run: the session reports no output"},
			matrix.Assertion{Name: "gui.outputs.readback", Message: "not run: the session reports no output"})
		return out
	}

	set := inv.Invoke(ctx, "setPlaybackOutput", invoke.Input{
		PathParams: map[string]string{"id": sessionID},
		Body:       map[string]any{"expectedRevision": revision, "outputId": current},
	})
	out = append(out, matrix.Assertion{Name: "gui.outputs.set-same", Pass: set.Outcome == invoke.OutcomePass && set.Status == 200,
		Message: fmt.Sprintf("setPlaybackOutput with the current output %q: status %d, outcome %s %s", current, set.Status, set.Outcome, set.Message)})

	after, ok := firstSession(ctx, inv)
	got, _ := after["outputId"].(string)
	out = append(out, matrix.Assertion{Name: "gui.outputs.readback", Pass: ok && got == current,
		Message: fmt.Sprintf("session reports output %q after the set (want %q)", got, current)})
	return out
}

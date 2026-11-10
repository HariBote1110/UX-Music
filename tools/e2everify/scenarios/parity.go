package scenarios

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
	"ux-music-sidecar/tools/e2everify/parity"
	"ux-music-sidecar/tools/e2everify/runner"
)

func init() { register(Scenario{Name: "05-parity", ReadOnly: true, Run: runParity}) }

const (
	parityMediaSample = 20
	parityPlayback    = "playback"
	parityProfile     = "original"
	parityHead        = 64 * 1024
)

// runParity compares the pre-start legacy snapshot with what the contract returns for
// the same library. It only sends GET requests and resolveMedia (copy-mode allow-list).
func runParity(ctx context.Context, s *Session, _ fixture.Manifest) []matrix.Assertion {
	started := time.Now()
	snap, dataDir := s.ParityInput()
	if snap == nil {
		return []matrix.Assertion{{Name: "parity.input", Pass: false, Message: "no legacy snapshot was loaded before start"}}
	}
	mode := "synthetic"
	if s.ReadOnly() {
		mode = "copy"
	}
	rep := parity.Report{Mode: mode, LegacyDir: snap.Dir}
	// The start-up scan runs after the servers are up; the contract is only complete once it has finished.
	scanAssertion := waitStartupScan(ctx, s)

	tracks, err := pageAll(ctx, s, "listTracks", nil)
	if err != nil {
		return []matrix.Assertion{{Name: "parity.tracks", Pass: false, Message: err.Error()}}
	}
	albums, err := pageAll(ctx, s, "listAlbums", nil)
	if err != nil {
		return []matrix.Assertion{{Name: "parity.tracks", Pass: false, Message: err.Error()}}
	}
	playlists, err := pageAll(ctx, s, "listPlaylists", nil)
	if err != nil {
		return []matrix.Assertion{{Name: "parity.playlists", Pass: false, Message: err.Error()}}
	}

	albumTitles := map[string]string{}
	for _, a := range albums {
		albumTitles[str(a, "id")] = str(a, "title")
	}
	byID := map[string]map[string]any{}
	contractIDs := make([]string, 0, len(tracks))
	contract := map[string]parity.ContractTrack{}
	for _, t := range tracks {
		id := str(t, "id")
		byID[id] = t
		contractIDs = append(contractIDs, id)
		contract[id] = contractTrack(t, albumTitles)
	}
	legacyIDs := make([]string, 0, len(snap.Library))
	idByPath := map[string]string{}
	for _, t := range snap.Library {
		legacyIDs = append(legacyIDs, t.ID)
		if t.Path != "" {
			idByPath[t.Path] = t.ID
		}
	}

	// 1. Track count and ids.
	ids := parity.CompareIDs(legacyIDs, contractIDs)
	rep.Tracks = parity.TrackSection{
		Legacy:              ids.LegacyCount,
		Contract:            ids.ContractCount,
		MissingFromContract: ids.MissingFromContract,
		MissingFromLegacy:   ids.MissingFromLegacy,
		// Contract tracks the legacy library never had (added after migration) are not a parity failure
		// when the disk-files check accounts for them; see parityAssertions.
		MissingFromLegacyCount: ids.MissingFromLegacyAll,
	}

	// 2. Per-track fields and availability.
	for _, t := range snap.Library {
		c, ok := contract[t.ID]
		if !ok {
			continue
		}
		exists := t.Kind != "youtube" && t.Path != "" && fileExists(snap.DiskPath(t))
		for _, msg := range parity.TrackFieldMismatches(t, c, exists) {
			rep.Tracks.FieldMismatchCount++
			rep.Tracks.FieldMismatches = append(rep.Tracks.FieldMismatches, t.ID+": "+msg)
		}
	}

	// 3. Playlists by name, with resolvable entries in order.
	contractPlaylist := map[string]string{}
	for _, p := range playlists {
		if _, dup := contractPlaylist[str(p, "title")]; !dup {
			contractPlaylist[str(p, "title")] = str(p, "id")
		}
	}
	for _, lp := range snap.Playlists {
		row := parity.PlaylistRow{Name: lp.Name}
		pid, found := contractPlaylist[lp.Name]
		if !found {
			row.Order = "playlist not found in listPlaylists"
			rep.Playlists = append(rep.Playlists, row)
			continue
		}
		entries, err := pageAll(ctx, s, "listPlaylistEntries", map[string]string{"id": pid})
		if err != nil {
			row.Order = err.Error()
			rep.Playlists = append(rep.Playlists, row)
			continue
		}
		contractOrder := make([]string, 0, len(entries))
		for _, e := range entries {
			contractOrder = append(contractOrder, str(e, "trackId"))
		}
		legacyOrder, _ := parity.ResolvePlaylistEntries(lp.Entries, idByPath)
		row.Found = true
		row.Legacy = len(legacyOrder)
		row.Contract = len(contractOrder)
		row.Order = parity.ComparePlaylistOrder(legacyOrder, contractOrder)
		rep.Playlists = append(rep.Playlists, row)
	}

	// 4. Play counts for every legacy track (a track without a legacy count is 0).
	legacyCounts := map[string]uint64{}
	contractCounts := map[string]uint64{}
	for _, t := range snap.Library {
		n, _ := snap.LegacyCount(t)
		legacyCounts[t.ID] = n
		if c, ok := contract[t.ID]; ok {
			contractCounts[t.ID] = c.PlayCount
		}
	}
	rep.PlayCount.Mismatches, rep.PlayCount.First = parity.PlayCountMismatches(legacyCounts, contractCounts)

	// 5. Lyrics assigned by the migration rule.
	for _, t := range snap.Library {
		_, format, ok := parity.MatchLyrics(t, snap.Lyrics)
		if !ok {
			continue
		}
		rep.Lyrics.Assigned++
		res := s.Call(ctx, "getLyrics", invoke.Input{PathParams: map[string]string{"id": t.ID}})
		doc := resultOf(res)
		text := str(doc, "text")
		if doc == nil || strings.TrimSpace(text) == "" {
			rep.Lyrics.FirstFailures = append(rep.Lyrics.FirstFailures, fmt.Sprintf("%s: getLyrics returned no text (%s)", t.ID, res.Message))
			continue
		}
		rep.Lyrics.Fetched++
		if format == "lrc" && len(objectsOf(doc["cues"])) == 0 {
			rep.Lyrics.Untimed++
		}
	}

	// 6. Artwork references of tracks and albums.
	refs := map[string]bool{}
	for _, t := range tracks {
		if id := str(t, "artworkId"); id != "" {
			refs[id] = true
		}
	}
	for _, a := range albums {
		if id := str(a, "artworkId"); id != "" {
			refs[id] = true
		}
	}
	rep.Artwork.LegacyFiles = snap.ArtworkCount
	rep.Artwork.Referenced = len(refs)
	artworkOf := map[string]string{}
	for _, t := range tracks {
		artworkOf[str(t, "id")] = str(t, "artworkId")
	}
	for _, lt := range snap.Library {
		if lt.ArtworkFull == "" {
			continue
		}
		rep.Artwork.LegacyLinked++
		if parity.ArtworkUnlinked(lt, artworkOf[lt.ID]) {
			rep.Artwork.Unlinked++
			rep.Artwork.FirstFailures = append(rep.Artwork.FirstFailures, fmt.Sprintf("%s: legacy artwork %s has no artworkId in the contract", lt.ID, lt.ArtworkFull))
		}
	}
	sock := runner.SocketPath(dataDir)
	artIDs := make([]string, 0, len(refs))
	for id := range refs {
		artIDs = append(artIDs, id)
	}
	sort.Strings(artIDs)
	for _, id := range artIDs {
		if ok, msg := resolveArtwork(ctx, s, sock, id); ok {
			rep.Artwork.Resolved++
		} else {
			rep.Artwork.FirstFailures = append(rep.Artwork.FirstFailures, msg)
		}
	}

	// 7. Media: every N-th legacy track, first 64 KiB by range, size equal to the file on disk.
	step := len(snap.Library) / parityMediaSample
	if step < 1 {
		step = 1
	}
	for i := 0; i < len(snap.Library); i += step {
		t := snap.Library[i]
		disk := snap.DiskPath(t)
		info, statErr := os.Stat(disk)
		if t.Kind == "youtube" || t.Path == "" || statErr != nil {
			rep.Media.Skipped++
			continue
		}
		rep.Media.Sampled++
		if msg := checkMedia(ctx, s, sock, t.ID, info.Size()); msg != "" {
			rep.Media.FirstFailures = append(rep.Media.FirstFailures, fmt.Sprintf("%s: %s", t.ID, msg))
		} else {
			rep.Media.Passed++
		}
	}

	// 8. Settings the migration maps to contract fields.
	settings := resultOf(s.Call(ctx, "getSettings", invoke.Input{}))
	if settings == nil {
		rep.Settings = []parity.SettingCheck{{Name: "settings.read", Pass: false, Message: "getSettings did not pass"}}
	} else {
		rep.Settings = parity.SettingsParity(snap.Settings, settings)
	}
	// 9. Audio files under the configured library roots against the contract's local tracks.
	rep.DiskFiles = diskFilesParity(snap, contract)
	rep.ElapsedMs = time.Since(started).Milliseconds()
	s.SetParityReport(rep)
	return append([]matrix.Assertion{scanAssertion}, parityAssertions(rep, len(byID))...)
}

// Bounds for waiting on the start-up library scan job before the parity phase reads the contract.
const (
	startupScanAppearWait = 30 * time.Second
	startupScanWait       = 300 * time.Second
	startupScanPoll       = 2 * time.Second
)

// waitStartupScan polls listJobs until the scanLibrary job reaches a terminal state, bounded by
// startupScanWait (and startupScanAppearWait for the job to be listed at all). It returns the
// parity.startup-scan assertion, which passes only when the scan succeeded.
func waitStartupScan(ctx context.Context, s *Session) matrix.Assertion {
	started := time.Now()
	a := matrix.Assertion{Name: "parity.startup-scan"}
	for {
		if err := ctx.Err(); err != nil {
			a.Message = "interrupted while waiting for the start-up scan: " + err.Error()
			return a
		}
		res := s.Call(ctx, "listJobs", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
		if r := resultOf(res); r != nil {
			id, status, found := startupScanJob(objectsOf(r["items"]))
			elapsed := time.Since(started).Round(time.Second)
			if found && scanJobTerminal(status) {
				a.Pass = status == "succeeded"
				a.Message = fmt.Sprintf("start-up scan job %s reached %s after %s before the parity phase", id, status, elapsed)
				return a
			}
			if !found && time.Since(started) >= startupScanAppearWait {
				a.Message = fmt.Sprintf("no scanLibrary job was listed within %s", startupScanAppearWait)
				return a
			}
			if found && time.Since(started) >= startupScanWait {
				a.Message = fmt.Sprintf("start-up scan job %s still %s after %s; parity ran against a partial contract", id, status, elapsed)
				return a
			}
		} else if time.Since(started) >= startupScanWait {
			a.Message = "listJobs did not answer: " + res.Message
			return a
		}
		select {
		case <-ctx.Done():
		case <-time.After(startupScanPoll):
		}
	}
}

// startupScanJob picks the scanLibrary job from a listJobs page: an active job is preferred over a
// terminal one, otherwise the first one listed. found is false when the page has no scanLibrary job.
func startupScanJob(items []map[string]any) (id, status string, found bool) {
	for _, j := range items {
		if str(j, "operationId") != "scanLibrary" {
			continue
		}
		st := str(j, "status")
		if !found || (scanJobTerminal(status) && !scanJobTerminal(st)) {
			id, status, found = str(j, "jobId"), st, true
		}
	}
	return id, status, found
}

// scanJobTerminal reports whether a job status is final (the job-status values of api/openapi.yaml).
func scanJobTerminal(status string) bool {
	switch status {
	case "succeeded", "partiallySucceeded", "failed", "cancelled":
		return true
	}
	return false
}

// parityAssertions turns the report into the named assertions, each with its counts.
func parityAssertions(r parity.Report, contractTracks int) []matrix.Assertion {
	missing := r.Tracks.MissingFromContract
	var out []matrix.Assertion
	add := func(name string, pass bool, msg string) {
		out = append(out, matrix.Assertion{Name: name, Pass: pass, Message: msg})
	}
	// Every legacy track must be in the contract. Contract tracks without a legacy id must each be a local
	// audio file that the disk-files check counts as not in the legacy library (ContractWithoutLegacyID).
	add("parity.tracks", len(missing) == 0 && r.Tracks.MissingFromLegacyCount == r.DiskFiles.ContractWithoutLegacyID,
		fmt.Sprintf("legacy library %d, listTracks %d (contract items %d); missing from contract %d; contract tracks without a legacy id %d, of which local audio %d (counted by the disk-files check)",
			r.Tracks.Legacy, r.Tracks.Contract, contractTracks, len(missing), r.Tracks.MissingFromLegacyCount, r.DiskFiles.ContractWithoutLegacyID))
	add("parity.track-fields", r.Tracks.FieldMismatchCount == 0,
		fmt.Sprintf("%d field mismatches over %d legacy tracks (title, artist, album, duration, availability)", r.Tracks.FieldMismatchCount, r.Tracks.Legacy))
	matched := 0
	for _, p := range r.Playlists {
		if p.Found && p.Order == "" {
			matched++
		}
	}
	add("parity.playlists", matched == len(r.Playlists),
		fmt.Sprintf("%d of %d legacy playlists match by name, resolvable entries and order", matched, len(r.Playlists)))
	add("parity.play-counts", r.PlayCount.Mismatches == 0,
		fmt.Sprintf("%d play count mismatches over %d legacy tracks", r.PlayCount.Mismatches, r.Tracks.Legacy))
	add("parity.lyrics", r.Lyrics.Fetched == r.Lyrics.Assigned,
		fmt.Sprintf("%d of %d assigned lyrics return non-empty text", r.Lyrics.Fetched, r.Lyrics.Assigned))
	add("parity.lyrics-timed", r.Lyrics.Untimed == 0,
		fmt.Sprintf("%d .lrc lyrics come back without timed cues", r.Lyrics.Untimed))
	add("parity.artwork", r.Artwork.Resolved == r.Artwork.Referenced && r.Artwork.Unlinked == 0,
		fmt.Sprintf("%d of %d referenced artwork ids resolve; %d of %d legacy tracks with artwork are unlinked (legacy Artworks files %d)", r.Artwork.Resolved, r.Artwork.Referenced, r.Artwork.Unlinked, r.Artwork.LegacyLinked, r.Artwork.LegacyFiles))
	add("parity.media", r.Media.Passed == r.Media.Sampled,
		fmt.Sprintf("%d of %d sampled tracks: resolve, 64 KiB range and size equal to disk (%d skipped, no file)", r.Media.Passed, r.Media.Sampled, r.Media.Skipped))
	settingsOK := true
	for _, c := range r.Settings {
		settingsOK = settingsOK && c.Pass
	}
	add("parity.settings", settingsOK, fmt.Sprintf("%d setting checks; all equal: %t", len(r.Settings), settingsOK))
	d := r.DiskFiles
	// Files with a legacy track must all be in the contract; files without a legacy track must correspond
	// one to one, by count, to contract tracks with local audio that have no legacy id.
	add("parity.disk-files", d.Roots > 0 && d.MissingFromContract == 0 && d.NotInLegacy == d.ContractWithoutLegacyID,
		fmt.Sprintf("%d audio files on disk under %d existing library root(s); %d tracks with local files; %d matched; %d missing from the contract (first %d in parity.json); %d files not in the legacy library, %d contract tracks with local audio and no legacy id (counts only); %d local tracks without a disk file",
			d.OnDisk, d.Roots, d.TracksWithLocalFile, d.Matched, d.MissingFromContract, len(d.MissingFirst), d.NotInLegacy, d.ContractWithoutLegacyID, d.ContractWithoutDiskFile))
	return out
}

// diskFilesParity walks the library roots from the legacy libraryPath setting (a string or an
// array of strings, as the migration reads it) and compares the audio files with the contract.
func diskFilesParity(snap *parity.Snapshot, contract map[string]parity.ContractTrack) parity.DiskFilesSection {
	var raw []string
	switch v := snap.Settings["libraryPath"].(type) {
	case string:
		raw = append(raw, v)
	case []any:
		for _, item := range v {
			if p, ok := item.(string); ok {
				raw = append(raw, p)
			}
		}
	}
	var roots []string
	for _, p := range raw {
		if strings.TrimSpace(p) == "" {
			continue
		}
		roots = append(roots, snap.DiskPath(parity.LegacyTrack{Path: p}))
	}
	existing := 0
	for _, root := range roots {
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			existing++
		}
	}
	files, _ := parity.ScanDisk(roots)
	idByPath := map[string]string{}
	for _, t := range snap.Library {
		if t.Kind != "youtube" && t.Path != "" {
			idByPath[snap.DiskPath(t)] = t.ID
		}
	}
	localByID := map[string]bool{}
	for id, c := range contract {
		localByID[id] = c.LocalAudio
	}
	sec := parity.CompareDiskFiles(files, idByPath, localByID)
	sec.Roots = existing
	return sec
}

// contractTrack reads the fields the parity checks need from one listTracks item.
func contractTrack(t map[string]any, albumTitles map[string]string) parity.ContractTrack {
	meta := mapOf(t["metadata"])
	avail := mapOf(t["availability"])
	stats := mapOf(t["statistics"])
	var count uint64
	switch v := stats["playCount"].(type) {
	case string:
		count, _ = strconv.ParseUint(v, 10, 64)
	case float64:
		count = uint64(v)
	}
	return parity.ContractTrack{
		ID:              str(t, "id"),
		Title:           str(t, "title"),
		ArtistText:      str(meta, "artistText"),
		AlbumTitle:      albumTitles[str(t, "albumId")],
		DurationSeconds: numOf(t["durationSeconds"]),
		LocalAudio:      boolOf(avail["localAudio"]),
		PlayCount:       count,
	}
}

// resolveArtwork resolves one artwork id and reads its first byte. It returns a failure message when it does not.
func resolveArtwork(ctx context.Context, s *Session, sock, artworkID string) (bool, string) {
	res := s.Call(ctx, "resolveMedia", invoke.Input{Body: map[string]any{
		"resource":         map[string]any{"kind": "artwork", "artworkId": artworkID},
		"acceptedProfiles": []string{parityProfile},
		"purpose":          "artwork",
	}})
	ready := resultOf(res)
	if str(ready, "kind") != "ready" {
		return false, fmt.Sprintf("artwork %s: resolveMedia not ready (%s)", artworkID, res.Message)
	}
	lease := str(mapOf(ready["lease"]), "url")
	if lease == "" {
		return false, fmt.Sprintf("artwork %s: no lease url", artworkID)
	}
	started := time.Now()
	resp, body, err := rawSocketRequest(ctx, sock, "GET", lease, map[string]string{"Range": firstBytesRange(1)})
	ok := err == nil && statusOf(resp) == 206 && len(body) == 1
	s.recordRawCall("readMedia", statusOf(resp), ok, started, fmt.Sprintf("artwork first byte: status %d, %d bytes", statusOf(resp), len(body)))
	if !ok {
		return false, fmt.Sprintf("artwork %s: first-byte read status %d, %d bytes, err %v", artworkID, statusOf(resp), len(body), err)
	}
	return true, ""
}

// checkMedia returns "" when the resolution is ready, the 64 KiB range is answered and its
// size matches the file on disk; otherwise it returns the reason.
func checkMedia(ctx context.Context, s *Session, sock, trackID string, diskSize int64) string {
	res := s.Call(ctx, "resolveMedia", invoke.Input{Body: map[string]any{
		"resource":         map[string]any{"kind": "track", "trackId": trackID},
		"acceptedProfiles": []string{parityProfile},
		"purpose":          parityPlayback,
	}})
	ready := resultOf(res)
	if str(ready, "kind") != "ready" {
		return fmt.Sprintf("resolveMedia not ready (%s)", res.Message)
	}
	if str(ready, "byteSize") != strconv.FormatInt(diskSize, 10) {
		return fmt.Sprintf("byteSize %q, disk %d", str(ready, "byteSize"), diskSize)
	}
	lease := str(mapOf(ready["lease"]), "url")
	if lease == "" {
		return "no lease url"
	}
	started := time.Now()
	resp, body, err := rawSocketRequest(ctx, sock, "GET", lease, map[string]string{"Range": firstBytesRange(parityHead)})
	want := int64(parityHead)
	if diskSize < want {
		want = diskSize
	}
	ok := err == nil && statusOf(resp) == 206 && int64(len(body)) == want
	s.recordRawCall("readMedia", statusOf(resp), ok, started, fmt.Sprintf("range read: status %d, %d bytes", statusOf(resp), len(body)))
	if !ok {
		return fmt.Sprintf("range read status %d, %d bytes (want %d), err %v", statusOf(resp), len(body), want, err)
	}
	return ""
}

// pageAll follows nextCursor until the end and returns every item of a list operation.
func pageAll(ctx context.Context, s *Session, opID string, path map[string]string) ([]map[string]any, error) {
	var out []map[string]any
	cursor := ""
	for page := 0; page < 10000; page++ {
		q := map[string][]string{"limit": {maxPageLimit}}
		if cursor != "" {
			q["cursor"] = []string{cursor}
		}
		res := s.Call(ctx, opID, invoke.Input{Query: q, PathParams: path})
		r := resultOf(res)
		if r == nil {
			return out, fmt.Errorf("%s: %s", opID, res.Message)
		}
		out = append(out, objectsOf(r["items"])...)
		cursor = str(r, "nextCursor")
		if cursor == "" {
			return out, nil
		}
	}
	return out, fmt.Errorf("%s: cursor did not end", opID)
}

func mapOf(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func numOf(v any) float64 {
	f, _ := v.(float64)
	return f
}

func boolOf(v any) bool {
	b, _ := v.(bool)
	return b
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

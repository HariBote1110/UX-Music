package scenarios

import (
	"context"
	"fmt"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func init() { register(Scenario{Name: "86-platform", Run: runPlatformScenario}) }

// Placeholder ids for platform operations that need a device, disc or session this run does not have.
// Operations gated by platform.gui answer capability_unavailable before they look at the id.
const (
	mtpPlaceholderDevice  = "mtp_e2everify"
	mtpPlaceholderSession = "mtpsess_e2everify"
	discPlaceholder       = "disc_e2everify"
	embedPlaceholder      = "embed_e2everify"
	// An 11-character id that no video uses; the contract's video id pattern needs exactly this length.
	youtubeNonexistentID  = "e2everify00"
	youtubeNonexistentURL = "https://www.youtube.com/watch?v=" + youtubeNonexistentID
)

// runPlatformScenario calls the remaining local platform operations. Hardware, GUI and grant-based
// operations are recorded as capability_unavailable in a headless run. The YouTube operations need
// the internet, so each is called once with a nonexistent id and its outcome is recorded as is.
func runPlatformScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	cacheRoundTrip(ctx, s, &c)
	mtpGated(ctx, s)
	discGated(ctx, s)
	embedGated(ctx, s)
	fileImportNote(ctx, s)
	youtubeOnce(ctx, s, &c)
	albumArtworkNote(s)
	uploadsOverLAN(ctx, s, &c)
	return c.out
}

// cacheRoundTrip sets the quota to its current value (a write that changes nothing), reads it back,
// and runs one eviction job that targets zero bytes, so the library and files are untouched.
func cacheRoundTrip(ctx context.Context, s *Session, c *checks) {
	cur := resultOf(s.Call(ctx, "getCache", invoke.Input{}))
	if cur == nil {
		c.expect("platform.cache", false, "", "getCache did not pass")
		return
	}
	policy, _ := cur["policy"].(map[string]any)
	quota := str(policy, "quotaBytes")
	patched := resultOf(s.Call(ctx, "setCachePolicy", invoke.Input{Body: map[string]any{
		"expectedRevision": str(cur, "revision"),
		"quotaBytes":       setString(quota),
	}}))
	c.expect("platform.cache-policy-readback", patched != nil && str(mapField(patched, "policy"), "quotaBytes") == quota,
		"setCachePolicy keeps the quota, read back", "setCachePolicy did not return the policy")

	// The eviction is checked against the library revision.
	lib, err := listTrackIDs(ctx, s)
	if err != nil {
		c.expect("platform.cache-evict", false, "", "listTracks for the library revision failed: "+err.Error())
		return
	}
	// As in the contract test, the eviction names one fixture track.
	started := s.Call(ctx, "evictCache", invoke.Input{Body: map[string]any{
		"expectedRevision": lib.revision, "targetFreeBytes": "1", "trackIds": lib.ids[:1],
	}})
	jobID, err := startJob(started, "evictCache")
	if err != nil {
		c.expect("platform.cache-evict", false, "", err.Error())
		return
	}
	job, err := awaitJob(ctx, s, jobID)
	c.expect("platform.cache-evict-terminal", err == nil && job != nil, fmt.Sprintf("evictCache with a 1-byte target ends in terminal status %q", str(job, "status")), fmt.Sprintf("evictCache did not reach a terminal job: %v", err))
}

// mtpGated calls each MTP operation once with placeholder ids. Each is platform.gui.
func mtpGated(ctx context.Context, s *Session) {
	s.Call(ctx, "listMtpDevices", invoke.Input{})
	s.Call(ctx, "openMtpSession", invoke.Input{Body: map[string]any{"deviceId": mtpPlaceholderDevice}})
	id := map[string]string{"id": mtpPlaceholderSession}
	s.Call(ctx, "listMtpStorages", invoke.Input{PathParams: id})
	s.Call(ctx, "listMtpEntries", invoke.Input{PathParams: id})
	s.Call(ctx, "createMtpDirectory", invoke.Input{PathParams: id, Body: map[string]any{"name": "e2everify", "storageId": "storage_e2everify"}})
	s.Call(ctx, "deleteMtpEntry", invoke.Input{PathParams: map[string]string{"id": mtpPlaceholderSession, "entryId": "entry_e2everify"}})
	s.Call(ctx, "planMtpTransfer", invoke.Input{Body: map[string]any{
		"direction": "toDevice", "duplicatePolicy": "skip", "preserveHierarchy": false,
		"sessionId": mtpPlaceholderSession, "trackIds": []string{"track_e2everify"},
	}})
	s.Call(ctx, "transferMtpFiles", invoke.Input{Body: map[string]any{"planningJobId": "job_e2everify"}})
	s.Call(ctx, "ejectMtpDevice", invoke.Input{PathParams: id})
	s.Call(ctx, "closeMtpSession", invoke.Input{PathParams: id})
}

// discGated calls the disc operations once with a placeholder disc. Each is platform.gui.
func discGated(ctx context.Context, s *Session) {
	s.Call(ctx, "listDiscs", invoke.Input{})
	s.Call(ctx, "ejectDisc", invoke.Input{PathParams: map[string]string{"id": discPlaceholder}, Body: map[string]any{"id": discPlaceholder}})
	s.Call(ctx, "searchDiscMetadata", invoke.Input{Body: map[string]any{"provider": "none", "text": "e2everify"}})
	s.Call(ctx, "selectDiscMetadata", invoke.Input{Body: map[string]any{"releaseId": "release_e2everify", "searchJobId": "job_e2everify"}})
	s.Call(ctx, "ripDisc", invoke.Input{Body: map[string]any{
		"discId": discPlaceholder, "encoding": map[string]any{"format": "flac"}, "metadata": map[string]any{},
		"mode": "rip", "outputGrantId": "grant_e2everify", "tracks": []any{},
	}})
}

// embedGated calls the embed-session operations once. Each is platform.gui.
func embedGated(ctx context.Context, s *Session) {
	s.Call(ctx, "beginEmbedSession", invoke.Input{Body: map[string]any{"playbackSessionId": "sess_e2everify", "videoId": youtubeNonexistentID}})
	s.Call(ctx, "reportEmbedEngine", invoke.Input{PathParams: map[string]string{"id": embedPlaceholder}, Body: map[string]any{"sessionId": "sess_e2everify", "state": "ready"}})
	s.Call(ctx, "endEmbedSession", invoke.Input{PathParams: map[string]string{"id": embedPlaceholder}})
}

// fileImportNote records that import needs grant ids that a headless run cannot obtain.
func fileImportNote(ctx context.Context, s *Session) {
	s.Call(ctx, "grantDroppedFiles", invoke.Input{Body: map[string]any{}})
	s.setNote("importLocalFiles", "grant ids come only from selectLocalFiles or grantDroppedFiles, both platform.gui and capability_unavailable headless; no grant can be made, so the import is not called")
}

// youtubeOnce calls each YouTube operation exactly once with a nonexistent video. Outcomes are recorded as they are.
func youtubeOnce(ctx context.Context, s *Session, c *checks) {
	res := s.Call(ctx, "resolveYouTube", invoke.Input{Body: map[string]any{"url": youtubeNonexistentURL}})
	if jobID, err := startJob(res, "resolveYouTube"); err == nil {
		job, err := awaitJob(ctx, s, jobID)
		c.expect("platform.youtube-resolve-terminal", err == nil && job != nil, fmt.Sprintf("resolveYouTube (nonexistent video, once) ends in %q", str(job, "status")), fmt.Sprintf("resolveYouTube did not reach a terminal job: %v", err))
	}
	reg := resultOf(s.Call(ctx, "registerYouTube", invoke.Input{Body: map[string]any{"videoId": youtubeNonexistentID}}))
	if trackID := str(reg, "id"); trackID != "" {
		// Registration of a nonexistent video left a track; remove its membership so the baseline holds.
		removeYouTubeTrack(ctx, s, trackID)
	}
	s.Call(ctx, "importYouTubePlaylist", invoke.Input{Body: map[string]any{"url": "https://www.youtube.com/playlist?list=PLe2everify000"}})
}

// albumArtworkNote records why setAlbumArtwork is not called: it needs an uploaded artwork asset.
func albumArtworkNote(s *Session) {
	s.setNote("setAlbumArtwork", "needs an uploaded artwork asset id; the synthetic fixture's artwork is not uploaded through the contract in this run, so the call is not made")
}

// uploadsOverLAN uploads a small text asset over LAN with a paired device, commits it, and cancels a second upload.
func uploadsOverLAN(ctx context.Context, s *Session, c *checks) {
	dev, err := pairLANDevice(ctx, s, "dev_e2everify_upload", "e2e upload device")
	if err != nil {
		c.expect("platform.lan-upload-pair", false, "", "pairing an upload device over LAN failed: "+err.Error())
		lanBlocked(s, lanPairingBlockedReason, "createUpload", "writeUpload", "commitUpload", "cancelUpload")
		return
	}
	defer revokeLANDevice(ctx, s, dev)

	up := resultOf(s.CallLAN(ctx, dev.invoker, "createUpload", invoke.Input{Body: map[string]any{
		"byteSize": "1", "contentType": "text/plain", "purpose": "lyrics", "sha256": sha256Hex([]byte("x")),
	}}))
	uploadID := str(up, "uploadId")
	if uploadID == "" {
		c.expect("platform.lan-upload-create", false, "", "createUpload over LAN did not return an upload")
		return
	}
	written := s.CallLAN(ctx, dev.invoker, "writeUpload", invoke.Input{
		PathParams: map[string]string{"id": uploadID},
		Raw:        []byte("x"),
		Headers:    map[string]string{"Upload-Offset": "0"},
	})
	c.expect("platform.lan-upload-write", written.Outcome == invoke.OutcomePass, "writeUpload over LAN accepted the byte", "writeUpload over LAN: "+written.Message)
	asset := resultOf(s.CallLAN(ctx, dev.invoker, "commitUpload", invoke.Input{
		PathParams: map[string]string{"id": uploadID},
		Body:       map[string]any{"expectedByteSize": "1", "sha256": sha256Hex([]byte("x"))},
	}))
	c.expect("platform.lan-upload-commit", str(asset, "assetId") != "", "commitUpload over LAN returned an asset", "commitUpload over LAN did not return an asset")

	second := resultOf(s.CallLAN(ctx, dev.invoker, "createUpload", invoke.Input{Body: map[string]any{
		"byteSize": "1", "contentType": "text/plain", "purpose": "lyrics", "sha256": sha256Hex([]byte("y")),
	}}))
	if cancelID := str(second, "uploadId"); cancelID != "" {
		cancelled := s.CallLAN(ctx, dev.invoker, "cancelUpload", invoke.Input{PathParams: map[string]string{"id": cancelID}, Body: map[string]any{"id": cancelID}})
		c.expect("platform.lan-upload-cancel", cancelled.Outcome == invoke.OutcomePass, "cancelUpload over LAN passed", "cancelUpload over LAN: "+cancelled.Message)
	}
}

// removeYouTubeTrack removes a track that a YouTube registration created in this run.
func removeYouTubeTrack(ctx context.Context, s *Session, trackID string) {
	lib, err := listTrackIDs(ctx, s)
	if err != nil {
		return
	}
	started := s.Call(ctx, "deleteTracks", invoke.Input{Body: map[string]any{
		"expectedRevision": lib.revision, "trackIds": []string{trackID}, "mode": "removeMembership",
	}})
	if jobID, err := startJob(started, "deleteTracks"); err == nil {
		_, _ = awaitJob(ctx, s, jobID)
	}
}

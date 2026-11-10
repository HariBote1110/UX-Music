package scenarios

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func init() { register(Scenario{Name: "70-playback", Run: runPlaybackScenario}) }

const (
	playbackEngineInstance = "eng_e2e_70"
	playbackBootEpoch      = "boot_e2e_70"
	playbackKeyPrefix      = "e2e-70"
	playbackAlbumTitle     = "Album Alpha"
	playbackEntryLimit     = "200"
)

// playbackEngineActions are the directive kinds the fake engine declares it supports.
var playbackEngineActions = []string{"prepare", "play", "pause", "stop", "seek", "setVolume", "setProcessing", "activateOfflinePlan"}

// playbackEngine plays the executor role through contract operations only. It reads
// the pending directives of its session, applies them, acks each one, and reports
// observations. The Go core decides next, shuffle and repeat; the engine never does.
type playbackEngine struct {
	s          *Session
	session    string
	instance   string
	device     string
	seq        uint64
	acked      uint64
	prepared   map[string]string
	entry      string
	occurrence int
	position   float64
	volume     float64
	processing map[string]any
	applied    []string
}

func (g *playbackEngine) nextSeq() string {
	g.seq++
	return strconv.FormatUint(g.seq, 10)
}

// sessionOf reads getPlaybackSession. It returns nil when the call did not pass.
func sessionOf(ctx context.Context, s *Session, id string) map[string]any {
	return resultOf(s.Call(ctx, "getPlaybackSession", invoke.Input{PathParams: map[string]string{"id": id}}))
}

// report posts one online batch and returns the ReportAck result, or nil when it did not pass.
func (g *playbackEngine) report(ctx context.Context, reports ...map[string]any) map[string]any {
	return resultOf(g.s.Call(ctx, "reportPlaybackEngine", invoke.Input{
		PathParams: map[string]string{"id": g.session},
		Body:       map[string]any{"kind": "online", "reports": reports},
	}))
}

// sync applies every pending directive addressed to this engine, in sequence order.
// Each directive is acked with outcome applied and its receipt is checked.
func (g *playbackEngine) sync(ctx context.Context) error {
	res := g.s.Call(ctx, "listPlaybackDirectives", invoke.Input{PathParams: map[string]string{"id": g.session}})
	page := resultOf(res)
	if page == nil {
		return fmt.Errorf("listPlaybackDirectives did not pass: %s", res.Message)
	}
	for _, d := range pendingFor(objectsOf(page["items"]), g.instance, g.acked) {
		if err := g.apply(d); err != nil {
			return err
		}
		ack := g.report(ctx, map[string]any{
			"kind":             "directiveAck",
			"engineInstanceId": g.instance,
			"authorityEpoch":   str(d, "authorityEpoch"),
			"deviceSequence":   g.nextSeq(),
			"directiveAck": map[string]any{
				"directiveId":       str(d, "directiveId"),
				"directiveSequence": str(d, "directiveSequence"),
				"outcome":           "applied",
			},
		})
		if ack == nil || !receiptsApplied(ack) {
			return fmt.Errorf("directiveAck for %s was not applied: %v", str(d, "directiveId"), ack)
		}
		seq, _ := strconv.ParseUint(str(d, "directiveSequence"), 10, 64)
		g.acked = seq
		g.applied = append(g.applied, directiveKind(d))
	}
	return nil
}

// apply changes the fake engine's own state for one directive.
func (g *playbackEngine) apply(d map[string]any) error {
	action, _ := d["action"].(map[string]any)
	switch kind := directiveKind(d); kind {
	case "prepare":
		g.prepared[str(d, "directiveSequence")] = str(action, "entryId")
	case "play":
		entry, ok := g.prepared[str(d, "dependsOnSequence")]
		if !ok {
			return fmt.Errorf("play directive %s has no prepared entry", str(d, "directiveId"))
		}
		g.entry, g.position, g.occurrence = entry, 0, intField(action, "entryOccurrence")
	case "seek":
		g.position = floatField(action, "positionSeconds")
	case "stop":
		g.position = 0
	case "setVolume":
		g.volume = floatField(action, "volume")
	case "setProcessing":
		g.processing = action
	case "pause", "activateOfflinePlan":
	default:
		return fmt.Errorf("unsupported directive kind %q", kind)
	}
	return nil
}

// receiptsApplied reports whether every receipt of a ReportAck is applied.
func receiptsApplied(ack map[string]any) bool {
	receipts := objectsOf(ack["reportReceipts"])
	if len(receipts) == 0 {
		return false
	}
	for _, r := range receipts {
		if str(r, "status") != "applied" {
			return false
		}
	}
	return true
}

// finishTrack reports that the current entry ended, with a PlayObservation.
func (g *playbackEngine) finishTrack(ctx context.Context, epoch string) map[string]any {
	trackID := ""
	for _, it := range queueItemsOf(objectsOf(queuePage(ctx, g.s, g.session)["items"])) {
		if it.entryID == g.entry {
			trackID = it.trackID
		}
	}
	seq := g.nextSeq()
	return g.report(ctx, map[string]any{
		"kind":             "ended",
		"engineInstanceId": g.instance,
		"authorityEpoch":   epoch,
		"deviceSequence":   seq,
		"positionSeconds":  g.position,
		"observation": map[string]any{
			"observationId":       fmt.Sprintf("obs_%s_%s", g.instance, seq),
			"originDeviceId":      g.device,
			"deviceSequence":      seq,
			"playbackSessionId":   g.session,
			"executionEpoch":      epoch,
			"entryId":             g.entry,
			"entryOccurrence":     g.occurrence,
			"trackId":             trackID,
			"occurredAt":          time.Now().UTC().Format(time.RFC3339),
			"elapsedMilliseconds": int(g.position * 1000),
			"finishReason":        "ended",
		},
	})
}

// queuePage reads getQueue with the largest page, or nil when the call did not pass.
func queuePage(ctx context.Context, s *Session, id string) map[string]any {
	return resultOf(s.Call(ctx, "getQueue", invoke.Input{
		PathParams: map[string]string{"id": id},
		Query:      map[string][]string{"limit": {playbackEntryLimit}},
	}))
}

// objectsOf returns the JSON objects of an array value.
func objectsOf(v any) []map[string]any {
	raw, _ := v.([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if obj, ok := item.(map[string]any); ok {
			out = append(out, obj)
		}
	}
	return out
}

// floatField reads a JSON number field, or 0 when absent.
func floatField(m map[string]any, key string) float64 {
	v, _ := m[key].(float64)
	return v
}

// trackSequence returns the track ids of the queue entries in play order.
func trackSequence(items []queueItem, order []string) []string {
	byEntry := map[string]string{}
	for _, it := range items {
		byEntry[it.entryID] = it.trackID
	}
	out := make([]string, 0, len(order))
	for _, id := range order {
		out = append(out, byEntry[id])
	}
	return out
}

// runPlaybackScenario drives one session from create to close: queue sources, transport
// commands with the executor role, policy and queue edits, processing and volume, and cleanup.
func runPlaybackScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	ident := resultOf(s.Call(ctx, "getIdentity", invoke.Input{}))
	hostID := str(ident, "deviceId")
	if hostID == "" {
		c.expect("playback.identity", false, "", "getIdentity returned no deviceId")
		return c.out
	}
	fixtureTracks := fixture.Definition().Tracks
	inline := []string{fixtureTracks[0].ID, fixtureTracks[1].ID, fixtureTracks[2].ID, fixtureTracks[3].ID}

	created := resultOf(s.Call(ctx, "createPlaybackSession", invoke.Input{Body: map[string]any{"targetDeviceId": hostID}}))
	if created == nil {
		c.expect("playback.create", false, "", "createPlaybackSession did not pass")
		return c.out
	}
	id := str(created, "sessionId")
	c.expect("playback.create", str(created, "state") == "open" && str(created, "phase") == "idle",
		"createPlaybackSession opens an idle session for the host target",
		fmt.Sprintf("created session state=%q phase=%q", str(created, "state"), str(created, "phase")))

	eng := &playbackEngine{s: s, session: id, instance: playbackEngineInstance, device: hostID, prepared: map[string]string{}, volume: 1}
	attachmentID, detached := "", false
	closed := false
	defer func() {
		bg := context.Background()
		if attachmentID != "" && !detached {
			s.Call(bg, "detachPlaybackEngine", invoke.Input{PathParams: map[string]string{"id": attachmentID}, Body: map[string]any{
				"attachmentId": attachmentID, "lastReportSequence": eng.nextSeq(), "reason": "e2e cleanup",
			}})
		}
		if !closed && id != "" {
			if sess := sessionOf(bg, s, id); sess != nil {
				s.Call(bg, "closePlaybackSession", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{"expectedRevision": str(sess, "revision")}})
			}
		}
	}()

	att := resultOf(s.Call(ctx, "attachPlaybackEngine", invoke.Input{Body: map[string]any{
		"targetDeviceId":   hostID,
		"engineInstanceId": playbackEngineInstance,
		"bootEpoch":        playbackBootEpoch,
		"profile":          map[string]any{"kind": "host", "acceptedProfiles": []string{"original"}, "supportedActions": playbackEngineActions},
		"supportedActions": playbackEngineActions,
	}}))
	if att == nil {
		c.expect("playback.attach", false, "", "attachPlaybackEngine did not pass")
		return c.out
	}
	attachmentID = str(att, "attachmentId")
	attachState := str(att, "state")
	c.expect("playback.attach", (attachState == "attachedIdle" || attachState == "claimed") && attachmentID != "",
		"attachPlaybackEngine returns an attachment that is idle or already claimed",
		fmt.Sprintf("attachment state=%q id=%q", attachState, attachmentID))

	sess := sessionOf(ctx, s, id)
	claimed := resultOf(s.Call(ctx, "claimPlaybackTarget", invoke.Input{
		PathParams: map[string]string{"id": id},
		Body: map[string]any{
			"targetDeviceId":         hostID,
			"engineInstanceId":       playbackEngineInstance,
			"expectedRevision":       str(sess, "revision"),
			"expectedAuthorityEpoch": str(sess, "authorityEpoch"),
			"releasePrevious":        false,
		},
	}))
	c.expect("playback.claim", claimed != nil && str(claimed, "engineInstanceId") == playbackEngineInstance,
		"claimPlaybackTarget makes the engine the target",
		fmt.Sprintf("claim result engineInstanceId=%q", str(claimed, "engineInstanceId")))
	if claimed == nil {
		return c.out
	}

	// Queue sources: inline ids, the fixture album, and the fixture playlist.
	replace := func(source map[string]any) map[string]any {
		sess := sessionOf(ctx, s, id)
		return resultOf(s.Call(ctx, "replaceQueue", invoke.Input{
			PathParams: map[string]string{"id": id},
			Body:       map[string]any{"expectedRevision": str(sess, "revision"), "source": source},
		}))
	}
	if snap := replace(map[string]any{"kind": "inlineTrackIds", "trackIds": inline}); snap == nil {
		c.expect("playback.replace-inline", false, "", "replaceQueue (inline) did not pass")
		return c.out
	}
	items := queueItemsOf(objectsOf(queuePage(ctx, s, id)["items"]))
	order := playOrder(items)
	c.expect("playback.replace-inline-readback", equalStrings(trackSequence(items, order), inline),
		"replaceQueue (inline) yields the given tracks in play order",
		fmt.Sprintf("play order tracks %v, want %v", trackSequence(items, order), inline))

	albumID, albumRev, albumTracks := "", "", []string{}
	for _, a := range objectsOf(resultOf(s.Call(ctx, "listAlbums", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}}))["items"]) {
		if str(a, "title") == playbackAlbumTitle {
			albumID = str(a, "id")
			albumRev = str(resultOf(s.Call(ctx, "getAlbum", invoke.Input{PathParams: map[string]string{"id": albumID}})), "revision")
		}
	}
	for _, t := range fixtureTracks {
		if t.Album == playbackAlbumTitle {
			albumTracks = append(albumTracks, t.ID)
		}
	}
	if albumID != "" && albumRev != "" {
		if snap := replace(map[string]any{"kind": "album", "id": albumID, "revision": albumRev}); snap != nil {
			items = queueItemsOf(objectsOf(queuePage(ctx, s, id)["items"]))
			got := trackSequence(items, playOrder(items))
			c.expect("playback.replace-album-readback", sameMembers(got, albumTracks) && len(got) == len(albumTracks),
				"replaceQueue (album) queues the album tracks",
				fmt.Sprintf("album queue tracks %v, want the members of %v", got, albumTracks))
		} else {
			c.expect("playback.replace-album", false, "", "replaceQueue (album) did not pass")
		}
	} else {
		c.expect("playback.replace-album", false, "", "listAlbums has no album titled "+playbackAlbumTitle)
	}

	playlistID, playlistRev := "", ""
	for _, p := range objectsOf(resultOf(s.Call(ctx, "listPlaylists", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}}))["items"]) {
		playlistID = str(p, "id")
	}
	if playlistID != "" {
		playlistRev = str(resultOf(s.Call(ctx, "getPlaylist", invoke.Input{PathParams: map[string]string{"id": playlistID}})), "revision")
	}
	if playlistID != "" {
		sess = sessionOf(ctx, s, id)
		plRes := s.Call(ctx, "replaceQueue", invoke.Input{
			PathParams: map[string]string{"id": id},
			Body: map[string]any{"expectedRevision": str(sess, "revision"), "source": map[string]any{
				"kind": "playlist", "id": playlistID, "revision": playlistRev,
			}},
		})
		if plRes.Outcome != invoke.OutcomePass {
			c.expect("playback.replace-playlist", false, "",
				fmt.Sprintf("replaceQueue (playlist %s at revision %s) answered %d %q: body %s", playlistID, playlistRev, plRes.Status, plRes.ErrorCode, string(plRes.Body)))
		}
		if snap := resultOf(plRes); snap != nil {
			entries, ok := playlistEntries(ctx, s, playlistID)
			items = queueItemsOf(objectsOf(queuePage(ctx, s, id)["items"]))
			var want []string
			for _, e := range entries {
				want = append(want, e.trackID)
			}
			got := trackSequence(items, playOrder(items))
			c.expect("playback.replace-playlist-readback", ok && equalStrings(got, want),
				"replaceQueue (playlist) queues the playlist entries in playlist order",
				fmt.Sprintf("playlist queue tracks %v, playlist order %v", got, want))
		}
	}

	// Known policy before transport: no shuffle, no repeat.
	sess = sessionOf(ctx, s, id)
	s.Call(ctx, "setQueuePolicy", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{
		"expectedRevision": str(sess, "revision"), "shuffle": setBool(false), "repeat": setRepeat("off"),
	}})
	replace(map[string]any{"kind": "inlineTrackIds", "trackIds": inline})
	items = queueItemsOf(objectsOf(queuePage(ctx, s, id)["items"]))
	order = playOrder(items)

	transport := func(name string, extra map[string]any) bool {
		sess := sessionOf(ctx, s, id)
		body := map[string]any{"kind": name, "idempotencyKey": fmt.Sprintf("%s-%s-%s", playbackKeyPrefix, name, str(sess, "revision")), "expectedRevision": str(sess, "revision")}
		for k, v := range extra {
			body[k] = v
		}
		res := s.Call(ctx, "commandPlayback", invoke.Input{PathParams: map[string]string{"id": id}, Body: body})
		if res.Outcome != invoke.OutcomePass {
			c.expect("playback.command-"+name, false, "", fmt.Sprintf("commandPlayback %s: %s (code %q)", name, res.Message, res.ErrorCode))
			return false
		}
		if err := eng.sync(ctx); err != nil {
			c.expect("playback.command-"+name+"-sync", false, "", err.Error())
			return false
		}
		return true
	}
	current := func() string { return str(sessionOf(ctx, s, id), "currentEntryId") }

	if transport("play", nil) {
		eng.report(ctx, map[string]any{"kind": "started", "engineInstanceId": eng.instance, "authorityEpoch": str(sessionOf(ctx, s, id), "authorityEpoch"), "deviceSequence": eng.nextSeq(), "positionSeconds": 0.0})
		sess = sessionOf(ctx, s, id)
		c.expect("playback.play-readback", str(sess, "phase") == "playing" && current() == order[0] && eng.entry == order[0],
			"play starts the first entry of the play order",
			fmt.Sprintf("phase=%q current=%q engine entry=%q want %q", str(sess, "phase"), current(), eng.entry, order[0]))
	}
	if transport("seek", map[string]any{"positionSeconds": 2.5}) {
		c.expect("playback.seek-readback", eng.position == 2.5, "seek moves the engine to 2.5 s", fmt.Sprintf("engine position %v", eng.position))
	}
	if transport("pause", nil) {
		c.expect("playback.pause-readback", str(sessionOf(ctx, s, id), "phase") == "paused", "pause moves the session to paused", "pause did not set phase paused")
	}
	if transport("next", nil) {
		want, _ := neighbour(order, order[0], 1, false)
		c.expect("playback.next-readback", current() == want && eng.entry == want,
			"next advances to the second entry of the play order",
			fmt.Sprintf("current=%q engine=%q want %q", current(), eng.entry, want))
	}
	if transport("previous", nil) {
		c.expect("playback.previous-readback", current() == order[0] && eng.entry == order[0],
			"previous returns to the first entry", fmt.Sprintf("current=%q want %q", current(), order[0]))
	}
	if transport("jump", map[string]any{"entryId": order[2]}) {
		c.expect("playback.jump-readback", current() == order[2] && eng.entry == order[2],
			"jump selects the given entry", fmt.Sprintf("current=%q want %q", current(), order[2]))
	}
	if transport("setVolume", map[string]any{"volume": 0.0}) {
		c.expect("playback.set-volume-readback", floatField(sessionOf(ctx, s, id), "volume") == 0 && eng.volume == 0,
			"setVolume sets the session and engine volume to 0", "volume did not read back as 0")
	}

	// Track ended with repeat off advances; with repeat one it stays.
	sess = sessionOf(ctx, s, id)
	s.Call(ctx, "setQueuePolicy", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{"expectedRevision": str(sess, "revision"), "repeat": setRepeat("one")}})
	if transport("play", nil) {
		here := eng.entry
		eng.finishTrack(ctx, str(sessionOf(ctx, s, id), "authorityEpoch"))
		_ = eng.sync(ctx)
		c.expect("playback.repeat-one-stays", current() == here && eng.entry == here,
			"with repeat one a finished track stays on the same entry",
			fmt.Sprintf("after end current=%q engine=%q, want %q", current(), eng.entry, here))
	}
	sess = sessionOf(ctx, s, id)
	s.Call(ctx, "setQueuePolicy", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{"expectedRevision": str(sess, "revision"), "repeat": setRepeat("off")}})
	if transport("play", nil) {
		here := eng.entry
		eng.finishTrack(ctx, str(sessionOf(ctx, s, id), "authorityEpoch"))
		_ = eng.sync(ctx)
		want, _ := neighbour(playOrder(queueItemsOf(objectsOf(queuePage(ctx, s, id)["items"]))), here, 1, false)
		c.expect("playback.ended-advances", want != "" && current() == want && eng.entry == want,
			"with repeat off a finished track advances to the next entry",
			fmt.Sprintf("after end current=%q engine=%q, want %q", current(), eng.entry, want))
	}

	// Shuffle keeps the same entries, read back through the queue policy.
	sess = sessionOf(ctx, s, id)
	shuffled := s.Call(ctx, "setQueuePolicy", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{"expectedRevision": str(sess, "revision"), "shuffle": setBool(true)}})
	shuffledItems := queueItemsOf(objectsOf(queuePage(ctx, s, id)["items"]))
	if shuffled.Outcome == invoke.OutcomePass {
		policy, _ := sessionOf(ctx, s, id)["resolvedPolicy"].(map[string]any)
		c.expect("playback.shuffle-readback", policy != nil && policy["shuffle"] == true && sameMembers(playOrder(shuffledItems), order),
			"setQueuePolicy shuffle on keeps the same entries in a new play order",
			fmt.Sprintf("policy=%v entries=%v", policy, playOrder(shuffledItems)))
	}
	s.Call(ctx, "setQueuePolicy", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{"expectedRevision": str(sessionOf(ctx, s, id), "revision"), "shuffle": setBool(false)}})

	// Queue edits in original order: insert at the end, move, remove.
	before := queueItemsOf(objectsOf(queuePage(ctx, s, id)["items"]))
	extra := fixtureTracks[4].ID
	sess = sessionOf(ctx, s, id)
	edited := s.Call(ctx, "editQueue", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{
		"expectedRevision": str(sess, "revision"),
		"edits":            []any{map[string]any{"kind": "insert", "trackIds": []string{extra}}},
	}})
	after := queueItemsOf(objectsOf(queuePage(ctx, s, id)["items"]))
	newEntry := ""
	for _, it := range after {
		if it.trackID == extra {
			newEntry = it.entryID
		}
	}
	c.expect("playback.edit-insert-readback", edited.Outcome == invoke.OutcomePass && len(after) == len(before)+1 && newEntry != "",
		"editQueue insert adds the track to the queue",
		fmt.Sprintf("queue size %d -> %d, inserted entry %q", len(before), len(after), newEntry))
	if newEntry != "" && len(before) > 0 {
		sess = sessionOf(ctx, s, id)
		s.Call(ctx, "editQueue", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{
			"expectedRevision": str(sess, "revision"),
			"edits":            []any{map[string]any{"kind": "move", "entryId": newEntry, "beforeEntryId": before[0].entryID}},
		}})
		moved := queueItemsOf(objectsOf(queuePage(ctx, s, id)["items"]))
		pos := map[string]int{}
		for _, it := range moved {
			pos[it.entryID] = it.position
		}
		c.expect("playback.edit-move-readback", pos[newEntry] == 0,
			"editQueue move places the entry before the given entry",
			fmt.Sprintf("moved entry position %d, want 0", pos[newEntry]))
		sess = sessionOf(ctx, s, id)
		s.Call(ctx, "editQueue", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{
			"expectedRevision": str(sess, "revision"),
			"edits":            []any{map[string]any{"kind": "remove", "entryId": newEntry}},
		}})
		left := queueItemsOf(objectsOf(queuePage(ctx, s, id)["items"]))
		c.expect("playback.edit-remove-readback", len(left) == len(before) && !containsEntry(toPlaylistEntries(left), newEntry),
			"editQueue remove takes the entry out again",
			fmt.Sprintf("queue size after remove %d, want %d", len(left), len(before)))
	}

	// Processing: equaliser and preamp read back through the directive the engine receives.
	sess = sessionOf(ctx, s, id)
	proc := s.Call(ctx, "setPlaybackProcessing", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{
		"expectedRevision": str(sess, "revision"),
		"processing": map[string]any{
			"equaliser":      map[string]any{"preampDb": -3.0, "enabled": true, "bands": []any{map[string]any{"frequencyHz": 1000.0, "gainDb": 2.0, "q": 1.0}}},
			"liveCorrection": false,
			"normalisation":  false,
			"targetLufs":     -14.0,
		},
	}})
	if proc.Outcome == invoke.OutcomePass {
		if err := eng.sync(ctx); err != nil {
			c.expect("playback.processing-sync", false, "", err.Error())
		}
		eq, _ := eng.processing["equaliser"].(map[string]any)
		if eq == nil {
			inner, _ := eng.processing["processing"].(map[string]any)
			eq, _ = inner["equaliser"].(map[string]any)
		}
		c.expect("playback.processing-readback", floatField(eq, "preampDb") == -3,
			"setPlaybackProcessing reaches the engine with the preamp",
			fmt.Sprintf("engine received processing %v", eng.processing))
	}

	// Output: pick the first listed output, set it, read back.
	outs := objectsOf(resultOf(s.Call(ctx, "listOutputs", invoke.Input{}))["items"])
	if len(outs) == 0 {
		s.setNote("setPlaybackOutput", "no output listed in this headless run, so no outputId to set")
	} else {
		outID := str(outs[0], "outputId")
		sess = sessionOf(ctx, s, id)
		setRes := s.Call(ctx, "setPlaybackOutput", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{"expectedRevision": str(sess, "revision"), "outputId": outID}})
		setOut := resultOf(setRes)
		if setRes.Outcome == invoke.OutcomeUnavailable {
			s.setNote("setPlaybackOutput", "headless run lists output "+outID+" but the server answers capability_unavailable")
		}
		if setRes.Outcome != invoke.OutcomeUnavailable {
			c.expect("playback.output-readback", setOut != nil && str(setOut, "outputId") == outID,
				"setPlaybackOutput sets the listed output on the session",
				fmt.Sprintf("session output after set: %q, want %q", str(setOut, "outputId"), outID))
		}
	}

	listed := objectsOf(resultOf(s.Call(ctx, "listPlaybackSessions", invoke.Input{}))["items"])
	found := false
	for _, it := range listed {
		found = found || str(it, "sessionId") == id
	}
	c.expect("playback.list-readback", found, "listPlaybackSessions lists the scenario session", "scenario session missing from listPlaybackSessions")

	// A stale revision is refused with precondition_failed, and the refusal is not recorded.
	stale := s.Probe(ctx, "commandPlayback", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{
		"kind": "pause", "idempotencyKey": playbackKeyPrefix + "-stale", "expectedRevision": "0",
	}})
	c.expect("playback.stale-revision-refused", stale.ErrorCode == "precondition_failed",
		"commandPlayback with a stale revision is refused with precondition_failed",
		fmt.Sprintf("stale command: status %d code %q", stale.Status, stale.ErrorCode))

	// Release: detach the engine, then close the session.
	if attachmentID != "" {
		det := s.Call(ctx, "detachPlaybackEngine", invoke.Input{PathParams: map[string]string{"id": attachmentID}, Body: map[string]any{
			"attachmentId": attachmentID, "lastReportSequence": eng.nextSeq(), "reason": "e2e release",
		}})
		detached = det.Outcome == invoke.OutcomePass
	}
	sess = sessionOf(ctx, s, id)
	cl := s.Call(ctx, "closePlaybackSession", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{"expectedRevision": str(sess, "revision")}})
	closed = cl.Outcome == invoke.OutcomePass
	c.expect("playback.close-readback", closed && str(resultOf(cl), "state") == "closed",
		"closePlaybackSession closes the scenario session",
		fmt.Sprintf("close outcome %s, message %s", cl.Outcome, cl.Message))
	return c.out
}

// setRepeat builds a SetPlaybackSettingsDefaultRepeat "set" action.
func setRepeat(v string) map[string]any { return map[string]any{"kind": "set", "value": v} }

// sameMembers reports whether two slices hold the same values, ignoring order and duplicates count.
func sameMembers(a, b []string) bool {
	seen := map[string]int{}
	for _, v := range a {
		seen[v]++
	}
	for _, v := range b {
		seen[v]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}

// toPlaylistEntries adapts queue items to the entry shape used by containsEntry.
func toPlaylistEntries(items []queueItem) []playlistEntry {
	out := make([]playlistEntry, 0, len(items))
	for _, it := range items {
		out = append(out, playlistEntry{entryID: it.entryID, trackID: it.trackID})
	}
	return out
}

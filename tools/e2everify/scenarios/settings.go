package scenarios

import (
	"context"
	"fmt"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func init() { register(Scenario{Name: "50-settings", Run: runSettingsScenario}) }

// setValue builds a generic "set" action for object-valued patches.
func setValue(v any) map[string]any { return map[string]any{"kind": "set", "value": v} }

// readSettings returns the revision and the playback section of getSettings.
func readSettings(ctx context.Context, s *Session) (string, map[string]any, bool) {
	r := resultOf(s.Call(ctx, "getSettings", invoke.Input{}))
	if r == nil {
		return "", nil, false
	}
	playback, _ := r["playback"].(map[string]any)
	return str(r, "revision"), playback, playback != nil
}

// runSettingsScenario toggles the default shuffle and the equaliser, reads each back, and
// restores the original values. It also sets and restores a collection shuffle preference
// and, when a playback session exists, the playback processing.
func runSettingsScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	rev, playback, ok := readSettings(ctx, s)
	if !ok {
		c.expect("settings.read", false, "", "getSettings did not pass")
		return c.out
	}
	origShuffle, _ := playback["defaultShuffle"].(bool)
	origEq, _ := playback["equaliser"].(map[string]any)
	origEnabled, _ := origEq["enabled"].(bool)

	// Restore both values in one write at the end, even when an earlier check fails.
	defer func() {
		rev2, _, ok := readSettings(context.Background(), s)
		if ok {
			s.Call(context.Background(), "updateSettings", invoke.Input{Body: map[string]any{
				"expectedRevision": rev2,
				"playback": map[string]any{
					"defaultShuffle": setBool(origShuffle),
					"equaliser":      setValue(origEq),
				},
			}})
		}
	}()

	if upd := resultOf(s.Call(ctx, "updateSettings", invoke.Input{Body: map[string]any{
		"expectedRevision": rev,
		"playback":         map[string]any{"defaultShuffle": setBool(!origShuffle)},
	}})); upd != nil {
		rev = revisionOf(upd)
	}
	_, playback, ok = readSettings(ctx, s)
	gotShuffle, _ := playback["defaultShuffle"].(bool)
	c.expect("settings.shuffle-readback", ok && gotShuffle == !origShuffle,
		"updateSettings flips the default shuffle, read back by getSettings",
		fmt.Sprintf("defaultShuffle after update: %v, want %v", gotShuffle, !origShuffle))

	toggled := make(map[string]any, len(origEq))
	for k, v := range origEq {
		toggled[k] = v
	}
	toggled["enabled"] = !origEnabled
	if upd := resultOf(s.Call(ctx, "updateSettings", invoke.Input{Body: map[string]any{
		"expectedRevision": rev,
		"playback":         map[string]any{"equaliser": setValue(toggled)},
	}})); upd != nil {
		rev = revisionOf(upd)
	}
	_, playback, ok = readSettings(ctx, s)
	eq, _ := playback["equaliser"].(map[string]any)
	gotEnabled, _ := eq["enabled"].(bool)
	c.expect("settings.equaliser-readback", ok && gotEnabled == !origEnabled,
		"updateSettings toggles the equaliser, read back by getSettings",
		fmt.Sprintf("equaliser enabled after update: %v, want %v", gotEnabled, !origEnabled))

	restored := map[string]any{"expectedRevision": rev, "playback": map[string]any{
		"defaultShuffle": setBool(origShuffle),
		"equaliser":      setValue(origEq),
	}}
	if upd := resultOf(s.Call(ctx, "updateSettings", invoke.Input{Body: restored})); upd != nil {
		rev = revisionOf(upd)
	}
	_, playback, _ = readSettings(ctx, s)
	backShuffle, _ := playback["defaultShuffle"].(bool)
	c.expect("settings.restore-readback", backShuffle == origShuffle,
		"the original default shuffle is restored",
		fmt.Sprintf("defaultShuffle after restore: %v, want %v", backShuffle, origShuffle))

	collectionShuffle(ctx, s, &c)
	processingFromSession(ctx, s, playback, &c)
	return c.out
}

// collectionShuffle sets a shuffle preference on a baseline playlist, reads it back, and
// returns it to inherit.
func collectionShuffle(ctx context.Context, s *Session, c *checks) {
	pls, err := listPlaylistIDs(ctx, s)
	if err != nil || len(pls) == 0 {
		s.setNote("setCollectionPreferences", "no playlist to attach a collection preference to in this run")
		return
	}
	collectionID := "playlist:" + pls[0]
	page := resultOf(s.Call(ctx, "getCollectionPreferences", invoke.Input{}))
	if page == nil {
		c.expect("collection.read", false, "", "getCollectionPreferences did not pass")
		return
	}
	set := resultOf(s.Call(ctx, "setCollectionPreferences", invoke.Input{Body: map[string]any{
		"collectionId":     collectionID,
		"shuffle":          "on",
		"expectedRevision": collectionRevision(page, collectionID),
	}}))
	if set == nil {
		c.expect("collection.set", false, "", "setCollectionPreferences did not pass")
		return
	}
	after := resultOf(s.Call(ctx, "getCollectionPreferences", invoke.Input{}))
	c.expect("collection.set-readback", hasCollectionShuffle(after, collectionID, "on"),
		"setCollectionPreferences sets shuffle on for the playlist",
		"collection preference did not read back as on")
	s.Call(ctx, "setCollectionPreferences", invoke.Input{Body: map[string]any{
		"collectionId":     collectionID,
		"shuffle":          "inherit",
		"expectedRevision": revisionOf(set),
	}})
}

// collectionRevision returns the stored revision of one collection preference, or "0"
// when none is stored yet (the contract's revision for a new preference).
func collectionRevision(page map[string]any, collectionID string) string {
	items, _ := page["items"].([]any)
	for _, item := range items {
		obj, _ := item.(map[string]any)
		if str(obj, "collectionId") == collectionID {
			return str(obj, "revision")
		}
	}
	return "0"
}

// hasCollectionShuffle reports whether a collection page holds collectionID with the given shuffle.
func hasCollectionShuffle(page map[string]any, collectionID, shuffle string) bool {
	items, _ := page["items"].([]any)
	for _, item := range items {
		obj, _ := item.(map[string]any)
		if str(obj, "collectionId") == collectionID && str(obj, "shuffle") == shuffle {
			return true
		}
	}
	return false
}

// processingFromSession sets the playback processing of an open session to its current
// values (no net change). Without a session it records why it was not called.
func processingFromSession(ctx context.Context, s *Session, playback map[string]any, c *checks) {
	list := s.Call(ctx, "listPlaybackSessions", invoke.Input{})
	page := resultOf(list)
	items, _ := page["items"].([]any)
	if page == nil || len(items) == 0 {
		s.setNote("setPlaybackProcessing", "no playback session exists in this run; creating one is outside this unit")
		return
	}
	session, _ := items[0].(map[string]any)
	eq, _ := playback["equaliser"].(map[string]any)
	normalisation, _ := playback["normalisation"].(bool)
	liveCorrection, _ := playback["liveCorrection"].(bool)
	targetLufs, _ := playback["targetLufs"].(float64)
	set := s.Call(ctx, "setPlaybackProcessing", invoke.Input{
		PathParams: map[string]string{"id": str(session, "sessionId")},
		Body: map[string]any{
			"expectedRevision": str(session, "revision"),
			"processing": map[string]any{
				"equaliser":      eq,
				"normalisation":  normalisation,
				"liveCorrection": liveCorrection,
				"targetLufs":     targetLufs,
			},
		},
	})
	c.expect("processing.set", set.Outcome == invoke.OutcomePass,
		"setPlaybackProcessing accepted the current processing values",
		"setPlaybackProcessing did not pass: "+set.Message)
}

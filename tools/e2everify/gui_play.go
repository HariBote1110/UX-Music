package main

// G3 gui.play: playback is started and paused with the Space key of the app (a real
// key event through the app's responder chain, the same handler the keyboard uses),
// and checked from outside over IPC. Go is the authority: the harness only reads.

import (
	"context"
	"fmt"
	"sort"
	"time"

	"ux-music-sidecar/tools/e2everify/gui"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

const (
	guiPlayWindow      = 4.5 // seconds the script lets playback run before the pause key
	guiSampleFor       = 4 * time.Second
	guiSampleEvery     = 250 * time.Millisecond
	guiAdvanceMin      = 0.2 // seconds the position must move forward between two playing samples
	guiPauseWait       = 3 * time.Second
	guiPlayCountMin    = 1
	guiPlayCountWindow = 5 * time.Second
)

// playSample is one read of the session while the app plays.
type playSample struct {
	phase      string
	entryID    string
	positionMs float64
	at         time.Time
}

// firstSession returns the first session of listPlaybackSessions.
func firstSession(ctx context.Context, inv *invoke.Invoker) (map[string]any, bool) {
	res := inv.Invoke(ctx, "listPlaybackSessions", invoke.Input{})
	if res.Outcome != invoke.OutcomePass {
		return nil, false
	}
	items, _ := resultObject(res.Decoded)["items"].([]any)
	if len(items) == 0 {
		return nil, false
	}
	sess, ok := items[0].(map[string]any)
	return sess, ok
}

// readSample reads the first session's phase, current entry and position.
func readSample(ctx context.Context, inv *invoke.Invoker) (playSample, bool) {
	sess, ok := firstSession(ctx, inv)
	if !ok {
		return playSample{}, false
	}
	s := playSample{at: time.Now()}
	s.phase, _ = sess["phase"].(string)
	s.entryID, _ = sess["currentEntryId"].(string)
	if anchor, ok := sess["positionAnchor"].(map[string]any); ok {
		s.positionMs, _ = anchor["positionMs"].(float64)
	}
	return s, true
}

// queueOrder returns the entry ids and track ids of the session's queue, in queue position order.
func queueOrder(ctx context.Context, inv *invoke.Invoker, sessionID string) (entries []string, tracks map[string]string) {
	res := inv.Invoke(ctx, "getQueue", invoke.Input{
		PathParams: map[string]string{"id": sessionID},
		Query:      map[string][]string{"limit": {"200"}},
	})
	tracks = map[string]string{}
	if res.Outcome != invoke.OutcomePass {
		return nil, tracks
	}
	items, _ := resultObject(res.Decoded)["items"].([]any)
	type row struct {
		pos     float64
		entryID string
	}
	var rows []row
	for _, raw := range items {
		obj, _ := raw.(map[string]any)
		id, _ := obj["entryId"].(string)
		track, _ := obj["trackId"].(string)
		pos, _ := obj["position"].(float64)
		if id == "" {
			continue
		}
		rows = append(rows, row{pos: pos, entryID: id})
		tracks[id] = track
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].pos < rows[j].pos })
	for _, r := range rows {
		entries = append(entries, r.entryID)
	}
	return entries, tracks
}

// sampleWhilePlaying reads the session every guiSampleEvery for guiSampleFor.
func sampleWhilePlaying(ctx context.Context, inv *invoke.Invoker) []playSample {
	var out []playSample
	deadline := time.Now().Add(guiSampleFor)
	for time.Now().Before(deadline) {
		if s, ok := readSample(ctx, inv); ok {
			out = append(out, s)
		}
		time.Sleep(guiSampleEvery)
	}
	return out
}

// playingAssertion passes when some sample reports phase playing.
func playingAssertion(samples []playSample) matrix.Assertion {
	a := matrix.Assertion{Name: "gui.play.playing"}
	for _, s := range samples {
		if s.phase == "playing" {
			a.Pass = true
			break
		}
	}
	a.Message = fmt.Sprintf("%d session reads during the play window; playing observed: %t", len(samples), a.Pass)
	return a
}

// positionAssertion passes when two playing samples at least guiSampleEvery apart show the position moving forward.
func positionAssertion(samples []playSample) matrix.Assertion {
	a := matrix.Assertion{Name: "gui.play.position-advances"}
	var first *playSample
	for i := range samples {
		s := samples[i]
		if s.phase != "playing" {
			continue
		}
		if first == nil {
			first = &samples[i]
			continue
		}
		if gui.PositionAdvanced(first.positionMs/1000, s.positionMs/1000, guiAdvanceMin) {
			a.Pass = true
			a.Message = fmt.Sprintf("position moved %.2f s -> %.2f s between two playing reads", first.positionMs/1000, s.positionMs/1000)
			return a
		}
	}
	a.Message = "no two playing reads showed the position moving forward by at least 0.2 s"
	return a
}

// queueOrderAssertion passes when the observed current entries follow the queue order and
// the session advanced to a second entry by itself.
func queueOrderAssertion(samples []playSample, queue []string) matrix.Assertion {
	a := matrix.Assertion{Name: "gui.play.queue-order"}
	var observed []string
	for _, s := range samples {
		if s.entryID != "" && s.phase == "playing" {
			observed = append(observed, s.entryID)
		}
	}
	run := gui.CollapseRuns(observed)
	a.Pass = len(run) >= 2 && gui.FollowsQueueOrder(observed, queue)
	a.Message = fmt.Sprintf("observed entries %d (distinct run %d) against queue of %d; follows queue order: %t",
		len(observed), len(run), len(queue), gui.FollowsQueueOrder(observed, queue))
	return a
}

// pausedAssertion waits until the session phase reads paused after the pause key.
func pausedAssertion(ctx context.Context, inv *invoke.Invoker) matrix.Assertion {
	a := matrix.Assertion{Name: "gui.play.paused"}
	deadline := time.Now().Add(guiPauseWait)
	last := ""
	for {
		if s, ok := readSample(ctx, inv); ok {
			last = s.phase
			if s.phase == "paused" {
				a.Pass = true
				break
			}
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(guiSampleEvery)
	}
	a.Message = fmt.Sprintf("session phase after the pause call (toggle-play): %q (want paused)", last)
	return a
}

// playCountAssertion passes when one queued track reports statistics.playCount >= guiPlayCountMin.
// The statistics projection may update after the observation, so it polls for guiPlayCountWindow.
func playCountAssertion(ctx context.Context, inv *invoke.Invoker, tracks map[string]string, queue []string) matrix.Assertion {
	a := matrix.Assertion{Name: "gui.play.play-count"}
	deadline := time.Now().Add(guiPlayCountWindow)
	best := -1.0
	for {
		for _, entry := range queue {
			trackID := tracks[entry]
			if trackID == "" {
				continue
			}
			res := inv.Invoke(ctx, "getTrack", invoke.Input{PathParams: map[string]string{"id": trackID}})
			if res.Outcome != invoke.OutcomePass {
				continue
			}
			stats, _ := resultObject(res.Decoded)["statistics"].(map[string]any)
			if count, _ := stats["playCount"].(float64); count > best {
				best = count
			}
		}
		if best >= guiPlayCountMin || time.Now().After(deadline) {
			break
		}
		time.Sleep(guiSampleEvery)
	}
	a.Pass = best >= guiPlayCountMin
	a.Message = fmt.Sprintf("highest statistics.playCount among queued tracks: %.0f (want >= %d, polled up to %s)", best, guiPlayCountMin, guiPlayCountWindow)
	return a
}

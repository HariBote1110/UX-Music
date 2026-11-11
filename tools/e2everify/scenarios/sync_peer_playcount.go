package scenarios

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func init() { register(Scenario{Name: "87-sync-peer-playcount", Run: runSyncPeerPlaycountScenario}) }

// The three check ids of the play-count convergence scenario.
const (
	playcountRecordedCheck  = "sync.peer-playcount-recorded"
	playcountConvergedCheck = "sync.peer-playcount-converged"
	playcountNoDoubleCheck  = "sync.peer-playcount-no-double"
)

// runSyncPeerPlaycountScenario proves that a play recorded on A reaches B through contract sync, once.
// A and B are two real product processes on loopback (UXM_LAN_LOOPBACK_ONLY=1), as in 85-sync-peer-run.
// B pairs with A and pulls, so B holds A's tracks. B's play count for one track T is read as the baseline.
// A then records one counted play for T with appendPlayObservations. A's count must rise by one. B pulls:
// its count must rise by one from the baseline. A second pull must not add the same play again.
func runSyncPeerPlaycountScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	if s.binary == "" {
		c.expect(playcountRecordedCheck, false, "", "the product binary is not known to the session")
		return c.out
	}
	peer, err := startPeerInstance(ctx, s)
	if err != nil {
		c.expect(playcountRecordedCheck, false, "", "instance B did not start: "+err.Error())
		return c.out
	}
	defer peer.close()

	aID := str(resultOf(s.Call(ctx, "getIdentity", invoke.Input{})), "deviceId")
	addr, addrErr := lanAddr(s)
	if aID == "" || addrErr != nil {
		c.expect(playcountRecordedCheck, false, "", fmt.Sprintf("A's identity or LAN address is missing (%q, %v)", aID, addrErr))
		return c.out
	}
	id, secret, pin, err := newInvitation(ctx, s)
	if err != nil {
		c.expect(playcountRecordedCheck, false, "", err.Error())
		return c.out
	}
	paired, perr := pairPeerVia(ctx, s, peer.inv, addr, id, secret, pin)
	if perr != nil || str(paired, "status") != "succeeded" {
		c.expect(playcountRecordedCheck, false, "", fmt.Sprintf("pairing B with A failed: %v, status %q", perr, str(paired, "status")))
		return c.out
	}

	track := fixture.Definition().Tracks[0]

	// B takes A's tracks once, so that B's play count for T exists before the baseline is read.
	firstJob, firstImported, ferr := runPullVia(ctx, s, peer.inv, aID)
	if ferr != nil || str(firstJob, "status") != "succeeded" {
		c.expect(playcountConvergedCheck, false, "",
			fmt.Sprintf("the first pull from A failed: error %v, status %q, imported %d, items %s",
				ferr, str(firstJob, "status"), firstImported, transferSummaryVia(ctx, s, peer.inv, str(firstJob, "jobId"))))
		return c.out
	}
	baseB := listedPlayCountVia(ctx, s, peer.inv, track.ID)
	baseA := listedPlayCountVia(ctx, s, s.inv, track.ID)

	// A records one counted play for T. The observation shape follows 74-media.
	obsID := fmt.Sprintf("e2e87-obs-%d", time.Now().UnixNano())
	seq := strconv.FormatInt(time.Now().UnixNano(), 10)
	ack := resultOf(s.Call(ctx, "appendPlayObservations", invoke.Input{Body: map[string]any{"observations": []any{map[string]any{
		"observationId":       obsID,
		"originDeviceId":      aID,
		"deviceSequence":      seq,
		"occurredAt":          time.Now().UTC().Format(time.RFC3339),
		"trackId":             track.ID,
		"elapsedMilliseconds": 1000,
		"finishReason":        "ended",
	}}}}))
	applied := receiptApplied(ack, obsID)
	afterA := awaitPlayCountVia(ctx, s, s.inv, track.ID, baseA+1)
	c.expect(playcountRecordedCheck, applied && baseA >= 0 && afterA == baseA+1,
		fmt.Sprintf("appendPlayObservations applies one counted play, and A's playCount for %s rises from %d to %d", track.ID, baseA, afterA),
		fmt.Sprintf("A recording: observation %s applied %v, receipts %v, A's playCount for %s was %d and is %d (want %d)",
			obsID, applied, ack["receipts"], track.ID, baseA, afterA, baseA+1))

	// B pulls: its count must rise by exactly one from the baseline.
	secondJob, secondImported, serr := runPullVia(ctx, s, peer.inv, aID)
	afterB := listedPlayCountVia(ctx, s, peer.inv, track.ID)
	converged := serr == nil && str(secondJob, "status") == "succeeded" && baseB >= 0 && afterB == baseB+1
	c.expect(playcountConvergedCheck, converged,
		fmt.Sprintf("after B pulls, B's playCount for %s rises from %d to %d", track.ID, baseB, afterB),
		fmt.Sprintf("B pull after the play: error %v, status %q, imported %d, B's playCount for %s was %d and is %d (want %d), items %s",
			serr, str(secondJob, "status"), secondImported, track.ID, baseB, afterB, baseB+1,
			transferSummaryVia(ctx, s, peer.inv, str(secondJob, "jobId"))))

	// B pulls again: the same observation must not be counted a second time.
	thirdJob, thirdImported, terr := runPullVia(ctx, s, peer.inv, aID)
	afterB2 := listedPlayCountVia(ctx, s, peer.inv, track.ID)
	noDouble := terr == nil && str(thirdJob, "status") == "succeeded" && baseB >= 0 && afterB2 == baseB+1
	c.expect(playcountNoDoubleCheck, noDouble,
		fmt.Sprintf("a second pull leaves B's playCount for %s at %d", track.ID, afterB2),
		fmt.Sprintf("B second pull after the play: error %v, status %q, imported %d, B's playCount for %s is %d (want %d), items %s",
			terr, str(thirdJob, "status"), thirdImported, track.ID, afterB2, baseB+1,
			transferSummaryVia(ctx, s, peer.inv, str(thirdJob, "jobId"))))
	return c.out
}

// receiptApplied reports whether the acknowledgement of appendPlayObservations carries an applied receipt for obsID.
func receiptApplied(ack map[string]any, obsID string) bool {
	for _, r := range objectsOf(ack["receipts"]) {
		if str(r, "observationId") == obsID && str(r, "status") == "applied" {
			return true
		}
	}
	return false
}

// listedPlayCountVia reads statistics.playCount of one track from listTracks on the instance behind inv, or -1.
func listedPlayCountVia(ctx context.Context, s *Session, inv *invoke.Invoker, trackID string) int {
	res := s.CallVia(ctx, inv, "listTracks", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	return playCountIn(resultOf(res), trackID)
}

// awaitPlayCountVia polls listTracks on the instance behind inv until the track's play count equals want,
// within the projection window. It returns the last value read, which is -1 when the track was never read.
func awaitPlayCountVia(ctx context.Context, s *Session, inv *invoke.Invoker, trackID string, want int) int {
	last := -1
	_ = pollUntil(ctx, realClock{}, playCountWindow, jobInterval, func(ctx context.Context) (bool, error) {
		last = listedPlayCountVia(ctx, s, inv, trackID)
		return last == want, nil
	})
	return last
}

// playCountIn returns statistics.playCount of trackID in a listTracks page, or -1 when the track or its count is absent.
func playCountIn(page map[string]any, trackID string) int {
	for _, item := range objectsOf(page["items"]) {
		if str(item, "id") != trackID {
			continue
		}
		stats, _ := item["statistics"].(map[string]any)
		n, err := strconv.Atoi(str(stats, "playCount"))
		if err != nil {
			return -1
		}
		return n
	}
	return -1
}

// transferSummaryVia renders the transfer items of one job for a failure message: imported, deferred and
// rejected counts, the pauseReason when set, and each rejection as entityId:code.
func transferSummaryVia(ctx context.Context, s *Session, inv *invoke.Invoker, jobID string) string {
	items, err := transferItemsVia(ctx, s, inv, jobID)
	if err != nil {
		return "unavailable (" + err.Error() + ")"
	}
	if len(items) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(items))
	for _, it := range items {
		var rej []string
		for _, r := range objectsOf(it["rejections"]) {
			rej = append(rej, str(r, "entityId")+":"+str(r, "code"))
		}
		parts = append(parts, fmt.Sprintf("{imported %v, deferred %v, rejected %v, pauseReason %q, rejections [%s]}",
			it["imported"], it["deferred"], it["rejected"], str(it, "pauseReason"), strings.Join(rej, " ")))
	}
	return strings.Join(parts, " ")
}

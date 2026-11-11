package scenarios

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func init() {
	register(Scenario{Name: "86-sync-peer-unservable-track", Run: runSyncPeerUnservableScenario})
}

// runSyncPeerUnservableScenario pulls from A while A cannot serve the audio of one track: its file is
// removed for the duration of the pull and restored afterwards. The track's metadata still arrives, so the
// run must not report a peer pause: the track must appear in the item's rejections instead.
func runSyncPeerUnservableScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	const name = "sync.peer-unservable-track"
	if s.binary == "" {
		c.expect(name, false, "", "the product binary is not known to the session")
		return c.out
	}
	peer, err := startPeerInstance(ctx, s)
	if err != nil {
		c.expect(name, false, "", "instance B did not start: "+err.Error())
		return c.out
	}
	defer peer.close()
	aID := str(resultOf(s.Call(ctx, "getIdentity", invoke.Input{})), "deviceId")
	addr, addrErr := lanAddr(s)
	if aID == "" || addrErr != nil {
		c.expect(name, false, "", fmt.Sprintf("A's identity or LAN address is missing (%q, %v)", aID, addrErr))
		return c.out
	}
	id, secret, pin, err := newInvitation(ctx, s)
	if err != nil {
		c.expect(name, false, "", err.Error())
		return c.out
	}
	paired, perr := pairPeerVia(ctx, s, peer.inv, addr, id, secret, pin)
	if perr != nil || str(paired, "status") != "succeeded" {
		c.expect(name, false, "", fmt.Sprintf("pairing B with A failed: %v, status %q", perr, str(paired, "status")))
		return c.out
	}

	track := fixture.Definition().Tracks[0]
	path := filepath.Join(m.MusicDir, track.Stem+".wav")
	raw, rerr := os.ReadFile(path)
	if rerr != nil {
		c.expect(name, false, "", "read the sender's audio file: "+rerr.Error())
		return c.out
	}
	if rerr = os.Remove(path); rerr != nil {
		c.expect(name, false, "", "remove the sender's audio file: "+rerr.Error())
		return c.out
	}
	defer func() { _ = os.WriteFile(path, raw, 0o644) }()

	job, imported, err := runPullVia(ctx, s, peer.inv, aID)
	items, ierr := transferItemsVia(ctx, s, peer.inv, str(job, "jobId"))
	lib, lerr := libraryVia(ctx, s, peer.inv)
	aLib, aerr := libraryVia(ctx, s, s.inv)
	jobPause := str(mapField(job, "result"), "pauseReason")
	itemPauses := 0
	rejected := []string{}
	for _, it := range items {
		if str(it, "pauseReason") != "" {
			itemPauses++
		}
		for _, r := range rejectionEntities(it) {
			rejected = append(rejected, r)
		}
	}
	ok := err == nil && ierr == nil && lerr == nil && aerr == nil && jobPause == "" && itemPauses == 0 &&
		(str(job, "status") == "succeeded" || str(job, "status") == "partiallySucceeded") &&
		lib.count == aLib.count && hasString(rejected, track.ID) && imported >= lib.count
	c.expect(name, ok,
		fmt.Sprintf("a pull whose sender cannot serve one track's audio reports no pauseReason, and lists %s in rejections", track.ID),
		fmt.Sprintf("pull with unservable audio: error %v, items error %v, status %q, job pauseReason %q, item pauses %d, rejected %v, B tracks %d (A holds %d), A library error %v, B library error %v, imported %d",
			err, ierr, str(job, "status"), jobPause, itemPauses, rejected, lib.count, aLib.count, aerr, lerr, imported))
	return c.out
}

// transferItemsVia returns the syncTransferItemResult of every item of one job, as the product reports them.
func transferItemsVia(ctx context.Context, s *Session, inv *invoke.Invoker, jobID string) ([]map[string]any, error) {
	res := s.CallVia(ctx, inv, "listJobItems", invoke.Input{PathParams: map[string]string{"id": jobID}})
	page := resultOf(res)
	if page == nil {
		return nil, fmt.Errorf("listJobItems did not pass: %s", res.Message)
	}
	raws, _ := page["items"].([]any)
	var out []map[string]any
	for _, raw := range raws {
		item, _ := raw.(map[string]any)
		if result := mapField(item, "result"); str(result, "kind") == "syncTransferItemResult" {
			out = append(out, result)
		}
	}
	return out, nil
}

// rejectionEntities returns the entity ids named in one transfer item's rejections.
func rejectionEntities(item map[string]any) []string {
	raws, _ := item["rejections"].([]any)
	var out []string
	for _, raw := range raws {
		r, _ := raw.(map[string]any)
		if id := str(r, "entityId"); id != "" {
			out = append(out, id)
		}
	}
	return out
}

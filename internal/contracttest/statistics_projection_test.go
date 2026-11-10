package contracttest

import (
	"strconv"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/server"
)

// A counted play must be visible in the Track DTOs returned by listTracks.
// The phase-2 harness has no product library adapter, so getTrack is not served
// here; the catalogue tests cover it.
func TestPlayCountLive(t *testing.T) {
	eachPhase2Transport(t, func(t *testing.T, tr transport) {
		f := phase2Fixture(t, server.APIRuntimeOptions{})
		e := newEndpoint(t, f, tr)
		tracks := invoke[api.TrackPage](t, e, "listTracks", map[string]any{})
		if len(tracks.Items) != 3 {
			t.Fatal(tracks)
		}
		id := newSession(t, e, "dev_contract", []string{tracks.Items[0].Id, tracks.Items[1].Id, tracks.Items[2].Id})
		g := attachFake(t, f, id, "eng_stats", e)
		claim(t, e, id, "dev_contract", g.instance)
		entries := queue(t, e, id)
		trackID := entries[0].TrackId
		before := ""
		for _, item := range tracks.Items {
			if item.Id == trackID {
				before = item.Statistics.PlayCount
			}
		}
		command(t, e, id, "play", "start")
		g.applyPending(t)
		if g.entry != entries[0].EntryId {
			t.Fatal("wrong initial entry")
		}
		g.observation(t, "started")
		g.observation(t, "ended")
		g.applyPending(t)
		h := history(t, e)
		if len(h) != 1 || h[0].Observation.TrackId != trackID {
			t.Fatal(h)
		}
		start, err := strconv.Atoi(before)
		if err != nil {
			t.Fatal(err)
		}
		want := strconv.Itoa(start + 1)
		page := invoke[api.TrackPage](t, e, "listTracks", map[string]any{})
		found := false
		for _, item := range page.Items {
			if item.Id == trackID {
				found = true
				if item.Statistics.PlayCount != want {
					t.Fatalf("listTracks playCount %q, want %s after one counted play", item.Statistics.PlayCount, want)
				}
			}
		}
		if !found {
			t.Fatal("played track missing from listTracks")
		}
	})
}

package scenarios

import (
	"fmt"
	"testing"
)

func TestChooseLyricsTrackPicksFirstAvailable(t *testing.T) {
	ids := []string{"t1", "t2", "t3"}
	probed := []string{}
	probe := func(id string) bool {
		probed = append(probed, id)
		return id == "t2"
	}
	got, ok := chooseLyricsTrack(ids, probe)
	if !ok || got != "t2" {
		t.Fatalf("chooseLyricsTrack = %q, %v; want t2, true", got, ok)
	}
	if fmt.Sprint(probed) != "[t1 t2]" {
		t.Fatalf("probed = %v; want [t1 t2] (stop at the first available track)", probed)
	}
}

func TestChooseLyricsTrackReportsNoneWithinWindow(t *testing.T) {
	ids := make([]string, 250)
	for i := range ids {
		ids[i] = fmt.Sprintf("t%03d", i)
	}
	probes := 0
	probe := func(id string) bool {
		probes++
		return id == "t220" // beyond the 200-track window
	}
	if got, ok := chooseLyricsTrack(ids, probe); ok {
		t.Fatalf("chooseLyricsTrack = %q, true; want none within the first 200", got)
	}
	if probes != 200 {
		t.Fatalf("probes = %d; want exactly 200", probes)
	}
}

func TestChooseLyricsTrackNoIDs(t *testing.T) {
	if _, ok := chooseLyricsTrack(nil, func(string) bool { return true }); ok {
		t.Fatal("chooseLyricsTrack over no ids reported a track")
	}
}

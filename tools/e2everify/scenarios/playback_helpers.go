package scenarios

import (
	"sort"
	"strconv"
)

// queueItem is the part of one QueueEntry that the playback scenario reads.
type queueItem struct {
	entryID, trackID       string
	position, playPosition int
}

// queueItemsOf converts the decoded items of a QueueEntryPage.
func queueItemsOf(raw []map[string]any) []queueItem {
	out := make([]queueItem, 0, len(raw))
	for _, obj := range raw {
		out = append(out, queueItem{
			entryID:      str(obj, "entryId"),
			trackID:      str(obj, "trackId"),
			position:     intField(obj, "position"),
			playPosition: intField(obj, "playPosition"),
		})
	}
	return out
}

// playOrder returns the entry ids in the Go-resolved play order (ascending playPosition).
func playOrder(items []queueItem) []string {
	sorted := append([]queueItem(nil), items...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].playPosition < sorted[j].playPosition })
	ids := make([]string, 0, len(sorted))
	for _, it := range sorted {
		ids = append(ids, it.entryID)
	}
	return ids
}

// neighbour returns the entry one step away from current in order. step is +1 or -1.
// At an edge it wraps only when wrap is true; an unknown current entry never resolves.
func neighbour(order []string, current string, step int, wrap bool) (string, bool) {
	idx := -1
	for i, id := range order {
		if id == current {
			idx = i
			break
		}
	}
	if idx < 0 || len(order) == 0 {
		return "", false
	}
	next := idx + step
	if next < 0 || next >= len(order) {
		if !wrap {
			return "", false
		}
		next = (next%len(order) + len(order)) % len(order)
	}
	return order[next], true
}

// directiveKind returns action.kind of a PlaybackDirective, or "" when absent.
func directiveKind(d map[string]any) string {
	action, _ := d["action"].(map[string]any)
	return str(action, "kind")
}

// pendingFor returns the directives addressed to one engine instance whose
// directiveSequence is greater than after, in ascending directiveSequence order.
func pendingFor(directives []map[string]any, engine string, after uint64) []map[string]any {
	var out []map[string]any
	for _, d := range directives {
		if str(d, "engineInstanceId") != engine {
			continue
		}
		seq, err := strconv.ParseUint(str(d, "directiveSequence"), 10, 64)
		if err != nil || seq <= after {
			continue
		}
		out = append(out, d)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := strconv.ParseUint(str(out[i], "directiveSequence"), 10, 64)
		b, _ := strconv.ParseUint(str(out[j], "directiveSequence"), 10, 64)
		return a < b
	})
	return out
}

// intField reads a JSON number field as an int, or 0 when absent.
func intField(m map[string]any, key string) int {
	v, _ := m[key].(float64)
	return int(v)
}

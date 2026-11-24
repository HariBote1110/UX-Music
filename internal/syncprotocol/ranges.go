package syncprotocol

import (
	"sort"

	api "ux-music-sidecar/api/generated/go"
)

func mergeRanges(v ...[]api.SequenceRange) []api.SequenceRange {
	all := []api.SequenceRange{}
	for _, r := range v {
		all = append(all, r...)
	}
	sort.Slice(all, func(i, j int) bool { return numeric(all[i].First) < numeric(all[j].First) })
	out := []api.SequenceRange{}
	for _, r := range all {
		if len(out) == 0 {
			out = append(out, r)
			continue
		}
		last := &out[len(out)-1]
		n := numeric(last.Last)
		if numeric(r.First) <= n || n != ^uint64(0) && numeric(r.First) == n+1 {
			last.Last = decimal(max(n, numeric(r.Last)))
		} else {
			out = append(out, r)
		}
	}
	return out
}
func rangePrefix(v []api.SequenceRange) uint64 {
	if len(v) > 0 && v[0].First == "1" {
		return numeric(v[0].Last)
	}
	return 0
}
func missingRanges(v []api.SequenceRange) []api.SequenceRange {
	out := []api.SequenceRange{}
	next := uint64(1)
	for _, r := range v {
		first, last := numeric(r.First), numeric(r.Last)
		if first > next {
			out = append(out, api.SequenceRange{First: decimal(next), Last: decimal(first - 1)})
		}
		if last == ^uint64(0) {
			break
		}
		next = last + 1
	}
	return out
}
func rangesValid(v []api.SequenceRange) bool {
	for _, r := range v {
		if !validNumber(r.First) || !validNumber(r.Last) || numeric(r.First) == 0 || numeric(r.First) > numeric(r.Last) {
			return false
		}
	}
	return true
}
func rangeContains(v []api.SequenceRange, seq uint64) bool {
	for _, r := range v {
		if numeric(r.First) <= seq && seq <= numeric(r.Last) {
			return true
		}
	}
	return false
}
func overlap(a, b []api.SequenceRange) bool {
	for _, x := range a {
		for _, y := range b {
			if numeric(x.First) <= numeric(y.Last) && numeric(y.First) <= numeric(x.Last) {
				return true
			}
		}
	}
	return false
}

type receiveState struct {
	Received, Applied, Rejected []api.SequenceRange
	SnapshotThrough             string `json:",omitempty"`
}

func emptyState() receiveState {
	return receiveState{Received: []api.SequenceRange{}, Applied: []api.SequenceRange{}, Rejected: []api.SequenceRange{}}
}
func (s *Service) ack(origin string, state receiveState, checkpoint string) api.SyncAck {
	// rangePrefix and missingRanges assume sorted, non-overlapping input; stored
	// receive state is not guaranteed merged, so normalise before deriving the ack.
	received := mergeRanges(state.Received)
	applied := mergeRanges(state.Applied)
	return api.SyncAck{StreamId: "sync", OriginDeviceId: origin, ReceivedThrough: decimal(rangePrefix(received)), AppliedThrough: decimal(rangePrefix(applied)), RejectedRanges: mergeRanges(state.Rejected), MissingRanges: missingRanges(received), Checkpoint: checkpoint}
}

package syncprotocol

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func sendKey(id string) string { return "syncprotocol:sent-ack:" + digest(id) }
func (s *Service) AckSyncChanges(ctx context.Context, c application.Caller, r api.AckSyncChangesRequest) (api.MutationReceipt, error) {
	if e := access(c, true); e != nil {
		return api.MutationReceipt{}, e
	}
	return mutate(ctx, s, c, "ackSyncChanges", r, func(snap repository.Snapshot, next string, q *repository.CommitRequest) (api.MutationReceipt, error) {
		a := r.Body
		if a.OriginDeviceId != s.options.HostDeviceID() || a.StreamId != "sync" || !validNumber(a.ReceivedThrough) || !validNumber(a.AppliedThrough) || numeric(a.AppliedThrough) > numeric(a.ReceivedThrough) || !rangesValid(a.RejectedRanges) || !rangesValid(a.MissingRanges) || overlap(a.RejectedRanges, a.MissingRanges) {
			return api.MutationReceipt{}, apicore.InvalidRequest()
		}
		s.mu.Lock()
		bound, served := s.delivered[subject(c)]
		s.mu.Unlock()
		if !served {
			head, e := changeHead(snap)
			if e != nil {
				return api.MutationReceipt{}, e
			}
			bound = numeric(head)
		}
		if a.Checkpoint != "" {
			if _, e := s.parseCursor(c, a.Checkpoint, "changes", ""); e != nil {
				return api.MutationReceipt{}, e
			}
		}
		maximum := numeric(a.ReceivedThrough)
		for _, v := range [][]api.SequenceRange{a.RejectedRanges, a.MissingRanges} {
			for _, rng := range v {
				maximum = max(maximum, numeric(rng.Last))
			}
		}
		if maximum > bound {
			return api.MutationReceipt{}, apicore.InvalidRequest()
		}
		prefix := []api.SequenceRange{}
		if numeric(a.ReceivedThrough) > 0 {
			prefix = append(prefix, api.SequenceRange{First: "1", Last: a.ReceivedThrough})
		}
		if overlap(prefix, a.MissingRanges) {
			return api.MutationReceipt{}, apicore.InvalidRequest()
		}
		applied := []api.SequenceRange{}
		if numeric(a.AppliedThrough) > 0 {
			applied = append(applied, api.SequenceRange{First: "1", Last: a.AppliedThrough})
		}
		if overlap(applied, a.RejectedRanges) {
			return api.MutationReceipt{}, apicore.InvalidRequest()
		}
		state, ok, e := receiptValue[receiveState](snap, q, sendKey(c.Principal.DeviceID))
		if e != nil {
			return api.MutationReceipt{}, e
		}
		if !ok {
			state = emptyState()
		}
		state.Received = mergeRanges(state.Received, prefix, a.RejectedRanges)
		state.Applied = mergeRanges(state.Applied, applied)
		state.Rejected = mergeRanges(state.Rejected, a.RejectedRanges)
		if overlap(state.Applied, state.Rejected) {
			return api.MutationReceipt{}, apicore.InvalidRequest()
		}
		storeReceipt(q, sendKey(c.Principal.DeviceID), state)
		put(q, storage.SyncAcks, c.Principal.DeviceID, api.SyncAckRecord{PeerDeviceId: c.Principal.DeviceID, AckedThroughSequence: decimal(rangePrefix(state.Received)), ReceivedRanges: state.Received, UpdatedAt: s.options.Clock()})
		return api.MutationReceipt{AcceptedRevision: next, CommitId: "sync_" + next, RequestId: c.RequestID}, nil
	})
}

// CompactTombstones removes eligible deletion records, retaining provenance and
// sequence receipts permanently as the graveyard and origin deduplication barrier.
func (s *Service) CompactTombstones(ctx context.Context) (int, error) {
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return 0, failure(e)
		}
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		count := 0
		e = func() error {
			peers := []string{}
			if e := walk(snap, storage.SyncAcks, func(v repository.Entity) error { peers = append(peers, v.ID); return nil }); e != nil {
				return e
			}
			sort.Strings(peers)
			acks := []uint64{}
			for _, p := range peers {
				state, ok, e := receiptValue[receiveState](snap, &q, sendKey(p))
				if e != nil {
					return e
				}
				if !ok {
					acks = append(acks, 0)
				} else {
					acks = append(acks, rangePrefix(state.Received))
				}
			}
			sequences := map[string]uint64{}
			after := "0"
			for {
				entries, next := snap.ChangeLog(after, 1000)
				for _, v := range entries {
					if v.Collection == storage.Tombstones && !v.Delete {
						sequences[v.ID] = numeric(v.Sequence)
					}
					after = v.Sequence
				}
				if next == "" {
					break
				}
			}
			return walk(snap, storage.Tombstones, func(v repository.Entity) error {
				var t api.TombstoneRecord
				if json.Unmarshal(v.Value, &t) != nil {
					return apicore.InternalError()
				}
				if s.options.Clock().Before(t.DeletedAt.Add(90 * 24 * time.Hour)) {
					return nil
				}
				seq, ok := sequences[v.ID]
				if !ok {
					return nil
				}
				for _, ack := range acks {
					if ack < seq {
						return nil
					}
				}
				kind := collectionKinds[t.Collection]
				ch, has, e := replica(snap, &q, kind, t.EntityId)
				if e != nil {
					return e
				}
				if !has {
					ch = api.SyncChange{ChangeId: "grave_" + digest(v.ID), EntityId: t.EntityId, Kind: "tombstone", OwnerDeviceId: s.options.HostDeviceID(), OwnerRevision: t.Revision, OriginDeviceId: s.options.HostDeviceID(), OriginSequence: decimal(seq)}
					if t.OwnerDeviceId != nil {
						ch.OwnerDeviceId = *t.OwnerDeviceId
					}
					ch.PayloadHash, _ = PayloadHash(nil)
					ch.Provenance = api.Provenance{OwnerDeviceId: ch.OwnerDeviceId, OwnerRevision: ch.OwnerRevision, OriginDeviceId: ch.OriginDeviceId, OriginSequence: ch.OriginSequence}
					storeProvenance(&q, kind, ch)
				}
				remove(&q, storage.Tombstones, v.ID)
				count++
				return nil
			})
		}()
		if e == nil {
			e = failure(snap.Err())
		}
		snap.Close()
		if e != nil {
			return 0, e
		}
		if count == 0 {
			return 0, nil
		}
		_, e = s.options.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return count, failure(e)
	}
	return 0, apicore.ResourceBusy()
}

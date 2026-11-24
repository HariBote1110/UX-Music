package syncprotocol

import (
	"context"
	"encoding/json"
	"sort"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// snapshotOrigins reads the same fixed repository view as the entity spool.
func (s *Service) snapshotOrigins(snap repository.Snapshot, head string) ([]api.OriginWatermark, error) {
	marks := map[string]uint64{s.options.HostDeviceID(): numeric(head)}
	err := walk(snap, storage.ReplicaProvenance, func(row repository.Entity) error {
		var p api.ReplicaProvenance
		if json.Unmarshal(row.Value, &p) != nil {
			return apicore.InternalError()
		}
		var env replicaEnvelope
		if p.OriginalValue != nil && json.Unmarshal(encoded(p.OriginalValue), &env) != nil {
			return apicore.InternalError()
		}
		// An observation device sequence is outside the origin change-log sequence space, so it must not
		// raise the origin watermark: a prefix mark would claim unseen changes as received.
		if env.Change.ChangeId != "" && env.Change.Kind != "observation" {
			marks[env.Change.OriginDeviceId] = max(marks[env.Change.OriginDeviceId], numeric(env.Change.OriginSequence))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = walk(snap, storage.SyncAcks, func(row repository.Entity) error {
		var ack api.SyncAckRecord
		if json.Unmarshal(row.Value, &ack) != nil {
			return apicore.InternalError()
		}
		state, ok, e := receiptValue[receiveState](snap, &repository.CommitRequest{}, receiveKey(ack.PeerDeviceId))
		if e != nil {
			return e
		}
		if ok {
			marks[ack.PeerDeviceId] = max(marks[ack.PeerDeviceId], numeric(state.SnapshotThrough))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	origins := make([]string, 0, len(marks))
	for origin := range marks {
		origins = append(origins, origin)
	}
	sort.Strings(origins)
	out := make([]api.OriginWatermark, 0, len(origins))
	for _, origin := range origins {
		out = append(out, api.OriginWatermark{OriginDeviceId: origin, Sequence: decimal(marks[origin])})
	}
	return out, nil
}

// ImportSyncSnapshot is a local composition method, not a public Sync operation.
// Pages may be replayed after interruption; only the final commit advances marks.
func (s *Service) ImportSyncSnapshot(ctx context.Context, c application.Caller, pages []api.SyncSnapshotPage, marks []api.OriginWatermark) (int, error) {
	if err := access(c, true); err != nil {
		return 0, err
	}
	if c.RequestID == "" {
		return 0, apicore.InvalidRequest()
	}
	if marks == nil {
		return 0, apicore.ResyncRequired()
	}
	if len(pages) == 0 {
		return 0, apicore.InvalidRequest()
	}
	seen := map[string]bool{}
	for _, mark := range marks {
		if !safePart(mark.OriginDeviceId) || !validNumber(mark.Sequence) || seen[mark.OriginDeviceId] {
			return 0, apicore.InvalidRequest()
		}
		seen[mark.OriginDeviceId] = true
	}
	// Process dependencies before observations even when a peer sorts entity types alphabetically.
	entities := []api.SyncEntity{}
	identities := map[string]bool{}
	for i, page := range pages {
		if page.OriginWatermarks == nil {
			return 0, apicore.ResyncRequired()
		}
		if len(page.Items) > 200 || page.SnapshotId != pages[0].SnapshotId || page.Checkpoint != pages[0].Checkpoint || page.Revision != pages[0].Revision || digest(*page.OriginWatermarks) != digest(marks) || (page.NextCursor == nil) != (i == len(pages)-1) {
			return 0, apicore.InvalidRequest()
		}
		for _, v := range page.Items {
			kind := string(v.EntityType)
			if entityCollections[kind] == "" || v.EntityId == "" || !safePart(v.OwnerDeviceId) || !validNumber(v.OwnerRevision) {
				return 0, apicore.InvalidRequest()
			}
			key := kind + "/" + v.EntityId
			if identities[key] {
				return 0, apicore.InvalidRequest()
			}
			identities[key] = true
			if !v.Deleted {
				k, b, e := payloadValue(v.Payload)
				if e != nil || k != kind || entityID(k, b) != v.EntityId {
					return 0, apicore.InvalidRequest()
				}
			}
			entities = append(entities, v)
		}
	}
	// Tracks come first, then playlists (which need their tracks), then observations (which need tracks too).
	sort.SliceStable(entities, func(i, j int) bool {
		return snapshotRank(entities[i]) < snapshotRank(entities[j])
	})
	imported, offset := 0, 0
	for index, page := range pages {
		batch := entities[offset : offset+len(page.Items)]
		offset += len(page.Items)
		command := c
		command.RequestID = c.RequestID + ":" + decimal(uint64(index))
		count, err := mutate(ctx, s, command, "importSyncSnapshot", struct {
			Page     api.SyncSnapshotPage
			Entities []api.SyncEntity
			Marks    []api.OriginWatermark
		}{page, batch, marks}, func(snap repository.Snapshot, _ string, q *repository.CommitRequest) (int, error) {
			count := 0
			for _, v := range batch {
				status, err := s.applySnapshotEntity(ctx, snap, q, c, v)
				if err != nil {
					return 0, err
				}
				// A deferred playlist is left out; only a deferred observation needs a resync.
				if status == "deferred" && v.EntityType != "playlist" {
					return 0, apicore.ResyncRequired()
				}
				if status == "applied" {
					count++
				}
			}
			if index == len(pages)-1 {
				for _, mark := range marks {
					if mark.OriginDeviceId == s.options.HostDeviceID() {
						continue
					}
					if err := s.authoriseSnapshotOrigin(snap, c, mark.OriginDeviceId); err != nil {
						return 0, err
					}
					state, ok, err := receiptValue[receiveState](snap, q, receiveKey(mark.OriginDeviceId))
					if err != nil {
						return 0, err
					}
					if !ok {
						state = emptyState()
					}
					state.SnapshotThrough = decimal(max(numeric(state.SnapshotThrough), numeric(mark.Sequence)))
					if numeric(mark.Sequence) > 0 {
						prefix := []api.SequenceRange{{First: "1", Last: mark.Sequence}}
						state.Received = mergeRanges(state.Received, prefix)
						state.Applied = mergeRanges(state.Applied, withoutRejected(prefix, state.Rejected))
					}
					storeReceipt(q, receiveKey(mark.OriginDeviceId), state)
					put(q, storage.SyncAcks, mark.OriginDeviceId, api.SyncAckRecord{PeerDeviceId: mark.OriginDeviceId, AckedThroughSequence: decimal(rangePrefix(state.Received)), ReceivedRanges: mergeRanges(state.Received), UpdatedAt: s.options.Clock()})
				}
			}
			return count, nil
		})
		if err != nil {
			return imported, err
		}
		imported += count
	}
	return imported, nil
}

func withoutRejected(ranges, rejected []api.SequenceRange) []api.SequenceRange {
	out := []api.SequenceRange{}
	for _, r := range ranges {
		first, last := numeric(r.First), numeric(r.Last)
		for _, bad := range rejected {
			a, b := numeric(bad.First), numeric(bad.Last)
			if b < first || a > last {
				continue
			}
			if a > first {
				out = append(out, api.SequenceRange{First: decimal(first), Last: decimal(a - 1)})
			}
			if b >= last {
				first = 0
				break
			}
			first = b + 1
		}
		if first > 0 && first <= last {
			out = append(out, api.SequenceRange{First: decimal(first), Last: decimal(last)})
		}
	}
	return out
}
func (s *Service) authoriseSnapshotOrigin(snap repository.Snapshot, c application.Caller, origin string) error {
	if origin == c.Principal.DeviceID {
		return nil
	}
	p, ok, err := read[api.PeerAuthorisationRecord](snap, storage.PeerAuthorisations, c.Principal.DeviceID)
	if err != nil {
		return err
	}
	if !ok || p.DeviceId != c.Principal.DeviceID || !p.RelayAllowed || p.Authorisation == nil || !p.Authorisation.MayRelay || p.Authorisation.PeerDeviceId != p.DeviceId || (!contains(p.Authorisation.AllowedOwnerIds, origin) && !contains(p.Authorisation.AllowedOriginIds, origin)) {
		return apicore.PermissionDenied()
	}
	return nil
}
func (s *Service) authoriseSnapshotOwner(snap repository.Snapshot, c application.Caller, owner string) error {
	if owner == c.Principal.DeviceID {
		return nil
	}
	p, ok, err := read[api.PeerAuthorisationRecord](snap, storage.PeerAuthorisations, c.Principal.DeviceID)
	if err != nil {
		return err
	}
	if !ok || p.DeviceId != c.Principal.DeviceID || !p.RelayAllowed || p.Authorisation == nil || !p.Authorisation.MayRelay || p.Authorisation.PeerDeviceId != p.DeviceId || !contains(p.Authorisation.AllowedOwnerIds, owner) {
		return apicore.PermissionDenied()
	}
	return nil
}

func (s *Service) applySnapshotEntity(ctx context.Context, snap repository.Snapshot, q *repository.CommitRequest, c application.Caller, v api.SyncEntity) (string, error) {
	if v.OwnerDeviceId == s.options.HostDeviceID() {
		return "duplicate", nil
	}
	kind := string(v.EntityType)
	ch := api.SyncChange{EntityId: v.EntityId, OwnerDeviceId: v.OwnerDeviceId, OwnerRevision: v.OwnerRevision, OriginDeviceId: v.OwnerDeviceId, Payload: v.Payload, Kind: "upsert"}
	var err error
	ch.PayloadHash, err = PayloadHash(v.Payload)
	if err != nil {
		return "", failure(err)
	}
	if err = s.authoriseSnapshotOwner(snap, c, v.OwnerDeviceId); err != nil {
		return "", err
	}
	if kind == "observation" {
		if v.Deleted {
			return "", apicore.InvalidRequest()
		}
		var o api.PlayObservation
		_, b, e := payloadValue(v.Payload)
		if e != nil || json.Unmarshal(b, &o) != nil {
			return "", apicore.InvalidRequest()
		}
		ch.OriginDeviceId, ch.OriginSequence, ch.Kind = o.OriginDeviceId, o.DeviceSequence, "observation"
		if !c.Principal.Scopes.Has("history.append") {
			return "", apicore.PermissionDenied()
		}
		if o.OriginDeviceId != c.Principal.DeviceID {
			p, ok, e := read[api.PeerAuthorisationRecord](snap, storage.PeerAuthorisations, c.Principal.DeviceID)
			if e != nil {
				return "", e
			}
			if !ok || !p.RelayAllowed || p.Authorisation == nil || !p.Authorisation.MayRelay || !contains(p.Authorisation.AllowedOriginIds, o.OriginDeviceId) {
				return "", apicore.PermissionDenied()
			}
		}
	} else {
		previous, exists, e := replica(snap, q, kind, v.EntityId)
		if e != nil {
			return "", e
		}
		if exists && previous.OwnerDeviceId != v.OwnerDeviceId {
			return "", apicore.PermissionDenied()
		}
		if exists && numeric(v.OwnerRevision) <= numeric(previous.OwnerRevision) {
			return "duplicate", nil
		}
		col := entityCollections[kind]
		if kind != "track" {
			if _, collision := pendingGet(snap, q, storage.Tracks, provenanceKey(kind, v.EntityId)); collision {
				return "", apicore.PermissionDenied()
			}
		}
		if data, ok := pendingGet(snap, q, storage.Tombstones, col+"/"+v.EntityId); ok {
			var tomb api.TombstoneRecord
			if json.Unmarshal(data, &tomb) != nil {
				return "", apicore.InternalError()
			}
			owner := s.options.HostDeviceID()
			if tomb.OwnerDeviceId != nil {
				owner = *tomb.OwnerDeviceId
			}
			if owner != v.OwnerDeviceId {
				return "", apicore.PermissionDenied()
			}
			if numeric(v.OwnerRevision) <= numeric(tomb.Revision) {
				return "duplicate", nil
			}
		}
		if !exists {
			if _, local := pendingGet(snap, q, col, v.EntityId); local {
				return "", apicore.PermissionDenied()
			}
		}
		if v.Deleted {
			put(q, storage.Tombstones, col+"/"+v.EntityId, api.TombstoneRecord{Collection: col, EntityId: v.EntityId, Revision: v.OwnerRevision, OwnerDeviceId: &v.OwnerDeviceId, DeletedAt: s.options.Clock()})
			remove(q, col, v.EntityId)
			s.storeSnapshotProvenance(q, v, ch.OriginDeviceId)
			return "applied", nil
		}
		if kind == "track" {
			_, b, e := payloadValue(v.Payload)
			var tr api.Track
			if e != nil || json.Unmarshal(b, &tr) != nil {
				return "", apicore.InvalidRequest()
			}
			// Playback statistics are derived locally from durable observation identities.
			tr.Statistics = api.TrackStatistics{PlayCount: "0"}
			if data, ok := pendingGet(snap, q, storage.TrackStatistics, tr.Id); ok {
				if json.Unmarshal(data, &tr.Statistics) != nil {
					return "", apicore.InternalError()
				}
			}
			ch.Payload, e = payload("track", encoded(tr))
			if e != nil {
				return "", e
			}
			// The payload was just rewritten with local statistics, so the hash
			// computed from the received payload no longer describes it.
			ch.PayloadHash, e = PayloadHash(ch.Payload)
			if e != nil {
				return "", failure(e)
			}
		}
	}
	status, err := s.apply(ctx, snap, q, c, ch)
	if err == nil && status == "applied" {
		s.storeSnapshotProvenance(q, v, ch.OriginDeviceId)
	}
	return status, err
}
func (s *Service) storeSnapshotProvenance(q *repository.CommitRequest, v api.SyncEntity, origin string) {
	put(q, storage.ReplicaProvenance, provenanceKey(string(v.EntityType), v.EntityId), api.ReplicaProvenance{OriginDeviceId: origin, OriginTrackId: v.EntityId, LastKnownDisplayName: v.EntityId, OriginalValue: map[string]any{"snapshotEntity": v}})
}

func snapshotRank(v api.SyncEntity) int {
	switch v.EntityType {
	case "observation":
		return 2
	case "playlist":
		return 1
	}
	return 0
}

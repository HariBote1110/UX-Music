package syncprotocol

import (
	"context"
	"encoding/json"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func (s *Service) ListSyncChanges(ctx context.Context, c application.Caller, r api.ListSyncChangesRequest) (api.SyncChangePage, error) {
	out := api.SyncChangePage{Items: []api.SyncChange{}}
	if e := access(c, false); e != nil {
		return out, e
	}
	q := query(r.Query)
	limit, e := pageLimit(q)
	if e != nil {
		return out, e
	}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return out, failure(e)
	}
	defer snap.Close()
	after := "0"
	revision := snap.Revision()
	through := ""
	snapshotCursor := false
	if q.Cursor != nil {
		cur, e := s.parseCursor(c, *q.Cursor, "changes", "")
		if e != nil {
			return out, e
		}
		after = cur.After
		revision = cur.Revision
		through = cur.Through
		snapshotCursor = cur.Snapshot
		if !validNumber(after) || through != "" && !validNumber(through) {
			return out, apicore.CursorExpired()
		}
	}
	if q.SnapshotRevision != nil && *q.SnapshotRevision != revision {
		return out, apicore.CursorExpired()
	}
	// The repository exposes no compaction floor. A missing predecessor is detectable
	// by scanning for its exact sequence; zero is the beginning and needs sequence one.
	first, _ := snap.ChangeLog("0", 1)
	if !snapshotCursor && len(first) > 0 && numeric(first[0].Sequence) > numeric(after)+1 {
		return out, apicore.CursorExpired()
	}
	if !snapshotCursor && numeric(after) > 0 {
		before := decimal(numeric(after) - 1)
		entry, _ := snap.ChangeLog(before, 1)
		if len(entry) == 0 || entry[0].Sequence != after {
			return out, apicore.CursorExpired()
		}
	}
	head, e := changeHead(snap)
	if e != nil {
		return out, e
	}
	if snapshotCursor && head == "0" {
		head = after
	}
	if numeric(after) > numeric(head) {
		return out, apicore.CursorExpired()
	}
	if through == "" {
		through = head
		revision = snap.Revision()
	} else if numeric(through) > numeric(head) || numeric(after) > numeric(through) {
		return out, apicore.CursorExpired()
	}
	last := after
	hasMore := false
	done := false
	for {
		entries, next := snap.ChangeLog(last, 200)
		for _, entry := range entries {
			if numeric(entry.Sequence) > numeric(through) {
				done = true
				break
			}
			if e := ctx.Err(); e != nil {
				return out, failure(e)
			}
			ch, ok, e := s.logChange(snap, entry)
			if e != nil {
				return out, e
			}
			if ok && ch.OriginDeviceId != c.Principal.DeviceID {
				if len(out.Items) == limit {
					hasMore = true
					break
				}
				out.Items = append(out.Items, ch)
			}
			last = entry.Sequence
		}
		if hasMore || done || next == "" {
			break
		}
	}
	if e = snap.Err(); e != nil {
		return out, failure(e)
	}
	out.Revision = revision
	out.EventWatermark = last
	out.SnapshotCursor = s.cursor(c, "changes", "", revision, last)
	if hasMore {
		out.NextCursor = pointer(s.signCursor(cursorState{Kind: "changes", Subject: subject(c), Revision: revision, After: last, Through: through, Issued: s.options.Clock().Unix()}))
	}
	s.markDelivered(c, numeric(last))
	return out, nil
}
func (s *Service) logChange(snap repository.Snapshot, entry repository.ChangeLogEntry) (api.SyncChange, bool, error) {
	if entry.Collection == storage.ReplicaProvenance && !entry.Delete {
		var p api.ReplicaProvenance
		if json.Unmarshal(entry.Value, &p) != nil {
			return api.SyncChange{}, false, apicore.InternalError()
		}
		var env replicaEnvelope
		if p.OriginalValue == nil || json.Unmarshal(encoded(p.OriginalValue), &env) != nil || env.Change.ChangeId == "" {
			return api.SyncChange{}, false, nil
		}
		ch := env.Change
		ch.Provenance.RelayDeviceId = pointer(s.options.HostDeviceID())
		return ch, true, nil
	}
	kind := collectionKinds[entry.Collection]
	id := entry.ID
	if entry.Collection == storage.Tombstones && !entry.Delete {
		var t api.TombstoneRecord
		if json.Unmarshal(entry.Value, &t) != nil {
			return api.SyncChange{}, false, apicore.InternalError()
		}
		kind = collectionKinds[t.Collection]
		id = t.EntityId
	}
	if kind != "" {
		ch, ok, e := replica(snap, nil, kind, id)
		if e != nil {
			return ch, false, e
		}
		if ok && ch.OwnerDeviceId != s.options.HostDeviceID() {
			return ch, false, nil
		}
	}
	if entry.Delete && kind != "" {
		if _, ok := snap.Get(storage.Tombstones, entry.Collection+"/"+id); ok {
			return api.SyncChange{}, false, nil
		}
	}
	return s.changeFromLog(snap, entry)
}

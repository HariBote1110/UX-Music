package syncprotocol

import (
	"context"
	"encoding/json"
	"os"
	"sort"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func changeHead(snap repository.Snapshot) (string, error) {
	after := "0"
	for {
		entries, next := snap.ChangeLog(after, 1000)
		if len(entries) > 0 {
			after = entries[len(entries)-1].Sequence
		}
		if e := snap.Err(); e != nil {
			return "", failure(e)
		}
		if next == "" {
			return after, nil
		}
	}
}
func (s *Service) CreateSyncSnapshot(ctx context.Context, c application.Caller, r api.CreateSyncSnapshotRequest) (api.SyncSnapshot, error) {
	if e := access(c, false); e != nil {
		return api.SyncSnapshot{}, e
	}
	kinds := []string{"album", "observation", "playlist", "track"}
	if r.Body.EntityTypes != nil {
		kinds = []string{}
		for _, k := range *r.Body.EntityTypes {
			v := string(k)
			if entityCollections[v] == "" || contains(kinds, v) {
				return api.SyncSnapshot{}, apicore.InvalidRequest()
			}
			kinds = append(kinds, v)
		}
		if len(kinds) == 0 {
			return api.SyncSnapshot{}, apicore.InvalidRequest()
		}
		sort.Strings(kinds)
	}
	s.spoolMu.Lock()
	defer s.spoolMu.Unlock()
	created := []string{}
	out, e := mutate(ctx, s, c, "createSyncSnapshot", r, func(snap repository.Snapshot, next string, q *repository.CommitRequest) (api.SyncSnapshot, error) {
		id, e := s.id()
		if e != nil {
			return api.SyncSnapshot{}, e
		}
		writer, e := s.options.Spool.Begin(ctx, id)
		if e != nil {
			return api.SyncSnapshot{}, failure(e)
		}
		created = append(created, id)
		failed := true
		defer func() {
			if failed {
				_ = s.options.Spool.Delete(context.WithoutCancel(ctx), id)
			}
		}()
		size, e := s.options.Spool.Bytes(ctx)
		if e != nil {
			return api.SyncSnapshot{}, failure(e)
		}
		seq, e := changeHead(snap)
		if e != nil {
			return api.SyncSnapshot{}, e
		}
		view := api.SyncSnapshot{SnapshotId: id, Checkpoint: s.signCursor(cursorState{Kind: "changes", Subject: subject(c), Revision: snap.Revision(), After: seq, Snapshot: seq == "0" && snap.Revision() != "0", Issued: s.options.Clock().Unix()}), ExpiresAt: s.options.Clock().Add(s.options.SnapshotTTL), OwnerWatermarks: []api.OwnerWatermark{}}
		origins, err := s.snapshotOrigins(snap, seq)
		if err != nil {
			return api.SyncSnapshot{}, err
		}
		view.OriginWatermarks = &origins
		page := []api.SyncEntity{}
		pages := 0
		watermarks := map[string]uint64{}
		flush := func() error {
			n, e := writer.WritePage(ctx, page)
			if e != nil {
				return failure(e)
			}
			size += n
			if size > s.options.MaxSpoolBytes {
				return apicore.InsufficientStorage()
			}
			pages++
			page = []api.SyncEntity{}
			return nil
		}
		for _, kind := range kinds {
			e = s.walkSyncEntities(snap, kind, func(v api.SyncEntity) error {
				if e := ctx.Err(); e != nil {
					return failure(e)
				}
				watermarks[v.OwnerDeviceId] = max(watermarks[v.OwnerDeviceId], numeric(v.OwnerRevision))
				page = append(page, v)
				if len(page) == 200 {
					return flush()
				}
				return nil
			})
			if e != nil {
				return api.SyncSnapshot{}, e
			}
		}
		if len(page) > 0 || pages == 0 {
			if e = flush(); e != nil {
				return api.SyncSnapshot{}, e
			}
		}
		owners := []string{}
		for owner := range watermarks {
			owners = append(owners, owner)
		}
		sort.Strings(owners)
		for _, owner := range owners {
			view.OwnerWatermarks = append(view.OwnerWatermarks, api.OwnerWatermark{OwnerDeviceId: owner, OwnerRevision: decimal(watermarks[owner])})
		}
		m := SnapshotMetadata{Snapshot: view, Subject: subject(c), Revision: snap.Revision(), Sequence: seq, PageCount: pages}
		if e = writer.Seal(ctx, m); e != nil {
			return api.SyncSnapshot{}, failure(e)
		}
		size, e = s.options.Spool.Bytes(ctx)
		if e != nil {
			return api.SyncSnapshot{}, failure(e)
		}
		if size > s.options.MaxSpoolBytes {
			return api.SyncSnapshot{}, apicore.InsufficientStorage()
		}
		put(q, storage.SyncCheckpoints, peer(c)+"/"+id, api.SyncCheckpointRecord{Kind: api.SyncCheckpointSnapshot, CheckpointId: id, PeerDeviceId: peer(c), Revision: snap.Revision(), CreatedAt: s.options.Clock(), ExpiresAt: view.ExpiresAt, PageCount: pages})
		failed = false
		return view, nil
	})
	// Failed commits can be uncertain. Leave their durable spool for boot-time reconciliation.
	if e == nil {
		for _, id := range created {
			if id != out.SnapshotId {
				_ = s.options.Spool.Delete(context.WithoutCancel(ctx), id)
			}
		}
	}
	return out, e
}
func (s *Service) ReadSyncSnapshot(ctx context.Context, c application.Caller, r api.ReadSyncSnapshotRequest) (api.SyncSnapshotPage, error) {
	var out api.SyncSnapshotPage
	if e := access(c, false); e != nil {
		return out, e
	}
	s.spoolMu.RLock()
	defer s.spoolMu.RUnlock()
	q := query(r.Query)
	limit, e := pageLimit(q)
	if e != nil {
		return out, e
	}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return out, failure(e)
	}
	record, ok, e := read[api.SyncCheckpointRecord](snap, storage.SyncCheckpoints, peer(c)+"/"+r.Path.Id)
	snap.Close()
	if e != nil {
		return out, e
	}
	if !ok {
		return out, apicore.NotFound()
	}
	if !s.options.Clock().Before(record.ExpiresAt) {
		return out, apicore.CursorExpired()
	}
	m, e := s.options.Spool.Metadata(ctx, r.Path.Id)
	if os.IsNotExist(e) {
		return out, apicore.CursorExpired()
	}
	if e != nil {
		return out, failure(e)
	}
	if m.Subject != subject(c) {
		return out, apicore.NotFound()
	}
	if q.SnapshotRevision != nil && *q.SnapshotRevision != m.Revision {
		return out, apicore.CursorExpired()
	}
	offset := uint64(0)
	if q.Cursor != nil {
		cur, e := s.parseCursor(c, *q.Cursor, "snapshot", r.Path.Id)
		if e != nil {
			return out, e
		}
		if cur.Revision != m.Revision || !validNumber(cur.After) {
			return out, apicore.CursorExpired()
		}
		offset = numeric(cur.After)
	}
	pageIndex := offset / 200
	within := int(offset % 200)
	if pageIndex >= uint64(m.PageCount) {
		return out, apicore.CursorExpired()
	}
	file, e := s.options.Spool.OpenPage(ctx, r.Path.Id, int(pageIndex))
	if e != nil {
		return out, failure(e)
	}
	var items []api.SyncEntity
	e = json.NewDecoder(file).Decode(&items)
	closeErr := file.Close()
	if e != nil {
		return out, failure(e)
	}
	if closeErr != nil {
		return out, failure(closeErr)
	}
	if within > len(items) {
		return out, apicore.CursorExpired()
	}
	end := min(within+limit, len(items))
	out = api.SyncSnapshotPage{SnapshotId: r.Path.Id, Checkpoint: m.Snapshot.Checkpoint, OwnerWatermarks: m.Snapshot.OwnerWatermarks, OriginWatermarks: m.Snapshot.OriginWatermarks, Items: append([]api.SyncEntity{}, items[within:end]...), Revision: m.Revision, EventWatermark: m.Sequence, SnapshotCursor: s.cursor(c, "snapshot", r.Path.Id, m.Revision, decimal(offset))}
	next := pageIndex*200 + uint64(end)
	if end < len(items) || pageIndex+1 < uint64(m.PageCount) {
		out.NextCursor = pointer(s.cursor(c, "snapshot", r.Path.Id, m.Revision, decimal(next)))
	}
	if out.NextCursor == nil {
		// Only a completed read counts as delivered: the delivered watermark bounds
		// what the peer may ack, and an intermediate page must not let it ack
		// snapshot content it has not read yet.
		s.markDelivered(c, numeric(m.Sequence))
	}
	return out, nil
}
func (s *Service) cleanSpools(ctx context.Context) error {
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return failure(e)
	}
	live := map[string]bool{}
	e = walk(snap, storage.SyncCheckpoints, func(v repository.Entity) error {
		var cp api.SyncCheckpointRecord
		if json.Unmarshal(v.Value, &cp) != nil {
			return apicore.InternalError()
		}
		if cp.Kind == api.SyncCheckpointSnapshot && s.options.Clock().Before(cp.ExpiresAt) {
			live[cp.CheckpointId] = true
		}
		return nil
	})
	snap.Close()
	if e != nil {
		return e
	}
	ids, e := s.options.Spool.IDs(ctx)
	if e != nil {
		return failure(e)
	}
	for _, id := range ids {
		if !live[id] {
			if e = s.options.Spool.Delete(ctx, id); e != nil {
				return failure(e)
			}
		}
	}
	return nil
}

// ExpireSnapshots removes expired and orphaned spools. Expired checkpoint records
// remain as expiry evidence, so a late reader gets cursor_expired rather than not_found.
func (s *Service) ExpireSnapshots(ctx context.Context) error {
	s.spoolMu.Lock()
	defer s.spoolMu.Unlock()
	return s.cleanSpools(ctx)
}
func (s *Service) markDelivered(c application.Caller, seq uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := subject(c)
	s.delivered[key] = max(s.delivered[key], seq)
}

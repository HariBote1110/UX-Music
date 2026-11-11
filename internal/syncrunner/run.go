package syncrunner

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func (s *Service) RunSync(ctx context.Context, c application.Caller, r api.RunSyncRequest) (api.Job, error) {
	if e := localOnly(c); e != nil {
		return api.Job{}, e
	}
	if e := s.validate("SyncRunCreate", r.Body); e != nil {
		return api.Job{}, e
	}
	var owned api.RunSyncRequest
	if json.Unmarshal(raw(r), &owned) != nil {
		return api.Job{}, apicore.InvalidRequest()
	}
	r = owned
	if s.options.Protocol == nil || s.options.Peers == nil {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	return s.accept(ctx, c, "runSync", r, r.Body.PeerIds, func(snap repository.Snapshot, q *repository.CommitRequest) error {
		active, e := activePeers(snap)
		if e != nil {
			return e
		}
		for _, id := range r.Body.PeerIds {
			if active[id] {
				return apicore.ResourceBusy()
			}
			_, peer, e := s.peer(snap, id)
			if e != nil {
				return e
			}
			if !peer.Principal.Scopes.Has("sync.read") || !peer.Principal.Scopes.Has("sync.write") {
				return apicore.PermissionDenied()
			}
		}
		rec, e := s.policy(snap)
		if e != nil {
			return e
		}
		revision, e := next(snap.Revision())
		if e != nil {
			return e
		}
		rec.Policy.Encoding = r.Body.Encoding
		rec.Policy.Revision = revision
		rec.Encoding = r.Body.Encoding
		rec.Mode = mode(*rec.Policy)
		put(q, storage.SyncPolicy, storage.SingletonID, rec)
		return nil
	}, func(id string) jobs.Runner {
		return runnerFunc(func(ctx context.Context, h jobs.JobHandle) error { return s.run(ctx, h, id, r.Body) })
	})
}
func (s *Service) RunAuto(ctx context.Context) error {
	p, e := s.GetSyncPolicy(ctx, application.Caller{Principal: apicore.LocalPrincipal()}, api.GetSyncPolicyRequest{})
	if e != nil || !p.Enabled {
		return e
	}
	for _, peer := range p.PeerIds {
		request, e := s.id()
		if e != nil {
			return e
		}
		_, e = s.RunSync(ctx, application.Caller{Principal: apicore.LocalPrincipal(), RequestID: request}, api.RunSyncRequest{Body: api.SyncRunCreate{PeerIds: []string{peer}, Direction: api.SyncRunCreateDirection(p.Direction), CatalogueOnly: p.CatalogueOnly, Encoding: p.Encoding}})
		var a *apicore.APIError
		if errors.As(e, &a) && a.Code == "resource_busy" {
			continue
		}
		if e != nil {
			return e
		}
	}
	return nil
}
func (s *Service) run(ctx context.Context, h jobs.JobHandle, id string, r api.SyncRunCreate) error {
	defer func() {
		if ctx.Err() != nil {
			finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_, _ = s.RecordCancelledRun(finalCtx, application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "sync_cancelled_" + digest(id)}, id)
		}
	}()
	directions := []string{string(r.Direction)}
	if r.Direction == "both" {
		directions = []string{"pull", "push"}
	}
	resumable := false
	rejected := false
	reason := ""
	progress := uint64(0)
	for _, peerID := range r.PeerIds {
		for _, direction := range directions {
			archive := TransferArchive{PeerID: peerID, Direction: direction, Rejected: []api.SyncImportItemResult{}, RejectedEntities: map[string]string{}}
			for _, stage := range []string{"preparing", "transferring", "verifying", "committing"} {
				progress++
				var payload api.JobProgressPayload
				_ = payload.FromSyncTransferProgress(api.SyncTransferProgress{Kind: "syncTransferProgress", JobId: id, Stage: api.SyncTransferProgressStage(stage), PeerId: peerID, TransferId: id + ":" + peerID + ":" + direction, RenditionId: "original", ItemsDone: archive.Applied + archive.Duplicates})
				if e := h.ReportProgress(ctx, number(progress), payload); e != nil {
					return failure(e)
				}
				if stage == "transferring" {
					e := s.transfer(ctx, id, peerID, direction, r.CatalogueOnly, &archive)
					if e != nil {
						var a *apicore.APIError
						if errors.As(e, &a) {
							switch a.Code {
							case "dependency_unavailable", "deadline_exceeded":
								archive.PauseReason = "peerUnreachable"
							case "insufficient_storage":
								archive.PauseReason = "insufficientStorage"
							case "cancelled":
								archive.PauseReason = "cancelled"
							default:
								return e
							}
						} else {
							return failure(e)
						}
					}
				}
			}
			if archive.PauseReason != "" {
				if reason == "" {
					reason = archive.PauseReason
				}
				resumable = true
			}
			if archive.Deferred > 0 {
				resumable = true
			}
			itemResult := transferResult(archive)
			item := api.JobItem{ItemId: peerID + ":" + direction, Status: "succeeded", Result: &itemResult}
			if archive.PauseReason != "" || archive.Deferred > 0 {
				item.Status = "skipped"
			}
			if len(archive.Rejected) > 0 {
				rejected = true
				item.Status = "failed"
				item.Error = archive.Rejected[0].Error
			}
			if e := s.jobCommit(ctx, id, item.ItemId, func(_ repository.Snapshot, revision string, q *repository.CommitRequest, j *api.Job, d *api.JobDefinition) error {
				return appendItem(q, j, d, revision, item, &archive)
			}); e != nil {
				return e
			}
		}
	}
	return s.jobCommit(ctx, id, "finished", func(_ repository.Snapshot, _ string, _ *repository.CommitRequest, j *api.Job, _ *api.JobDefinition) error {
		j.Status = "succeeded"
		if resumable || rejected {
			j.Status = "partiallySucceeded"
		}
		result := resultFor(*j, resumable, reason)
		j.Result = &result
		return nil
	})
}
func (s *Service) prepare(ctx context.Context, peerID string) (application.Caller, error) {
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return application.Caller{}, failure(e)
	}
	_, c, e := s.peer(snap, peerID)
	settings, ok, e2 := read[api.Settings](snap, storage.Settings, storage.SingletonID)
	snap.Close()
	if e != nil {
		return c, e
	}
	if e2 != nil {
		return c, e2
	}
	if !c.Principal.Scopes.Has("sync.read") || !c.Principal.Scopes.Has("sync.write") {
		return c, apicore.PermissionDenied()
	}
	if s.options.FreeSpace != nil {
		free, e := s.options.FreeSpace(ctx)
		if e != nil {
			return c, failure(e)
		}
		minimum := uint64(0)
		if ok {
			minimum, e = strconv.ParseUint(settings.Cache.MinimumFreeBytes, 10, 64)
			if e != nil {
				return c, apicore.InternalError()
			}
		}
		if free <= 0 || uint64(free) < minimum {
			return c, apicore.InsufficientStorage()
		}
	}
	return c, nil
}

type savedCursor struct{ Cursor, Revision string }

func (s *Service) loadCursor(ctx context.Context, peer, direction string) (savedCursor, error) {
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return savedCursor{}, failure(e)
	}
	defer snap.Close()
	cp, ok, err := read[api.SyncCheckpointRecord](snap, storage.SyncCheckpoints, cursorKey(peer, direction))
	if err != nil {
		return savedCursor{}, err
	}
	if !ok {
		return savedCursor{}, nil
	}
	if cp.PeerDeviceId != peer || cp.Direction == nil || string(*cp.Direction) != direction || string(cp.Kind) != direction+"Cursor" || cp.Cursor == nil {
		return savedCursor{}, apicore.InternalError()
	}
	return savedCursor{Cursor: *cp.Cursor, Revision: cp.Revision}, nil
}
func cursorKey(peer, direction string) string { return peer + "/" + digest([]string{peer, direction}) }

func (s *Service) saveCursor(ctx context.Context, _ string, peer, direction string, c savedCursor) error {
	for attempt := 0; attempt < 8; attempt++ {
		snap, err := s.options.Repository.Snapshot(ctx)
		if err != nil {
			return failure(err)
		}
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		err = failure(snap.Err())
		snap.Close()
		if err != nil {
			return err
		}
		key := cursorKey(peer, direction)
		put(&q, storage.SyncCheckpoints, key, api.SyncCheckpointRecord{
			Kind: api.SyncCheckpointRecordKind(direction + "Cursor"), CheckpointId: digest([]string{peer, direction}), PeerDeviceId: peer,
			Cursor: &c.Cursor, Direction: ptr(api.SyncCheckpointRecordDirection(direction)), Revision: c.Revision,
			CreatedAt: s.options.Clock(), ExpiresAt: s.options.Clock().Add(15 * time.Minute), PageCount: 0,
		})
		_, err = s.options.Repository.Commit(ctx, q)
		if errors.Is(err, repository.ErrRevisionConflict) {
			continue
		}
		return failure(err)
	}
	return apicore.ResourceBusy()
}
func (s *Service) command(c application.Caller) (application.Caller, error) {
	id, e := s.id()
	c.RequestID = id
	return c, e
}

type snapshotImporter interface {
	ImportSyncSnapshot(context.Context, application.Caller, []api.SyncSnapshotPage, []api.OriginWatermark) (int, error)
}

func (s *Service) bootstrap(ctx context.Context, id, peer string, c application.Caller, catalogue bool, archive *TransferArchive) (savedCursor, error) {
	command, err := s.command(c)
	if err != nil {
		return savedCursor{}, err
	}
	view, err := s.options.Peers.CreateSyncSnapshot(ctx, peer, command, api.CreateSyncSnapshotRequest{Body: api.SyncSnapshotCreate{}})
	if err != nil {
		return savedCursor{}, err
	}
	if s.validate("SyncSnapshot", view) != nil {
		return savedCursor{}, apicore.DependencyUnavailable()
	}
	if view.OriginWatermarks == nil {
		return savedCursor{}, apicore.ResyncRequired()
	}
	importer, ok := s.options.Protocol.(snapshotImporter)
	if !ok {
		return savedCursor{}, apicore.ResyncRequired()
	}
	pages := []api.SyncSnapshotPage{}
	var cursor *string
	seen := map[string]bool{}
	for {
		page, err := s.options.Peers.ReadSyncSnapshot(ctx, peer, c, api.ReadSyncSnapshotRequest{Path: api.ReadSyncSnapshotPath{Id: view.SnapshotId}, Query: &api.ReadSyncSnapshotQuery{Cursor: cursor}})
		if err != nil {
			return savedCursor{}, err
		}
		if s.validate("SyncSnapshotPage", page) != nil || page.SnapshotId != view.SnapshotId || page.Checkpoint != view.Checkpoint {
			return savedCursor{}, apicore.DependencyUnavailable()
		}
		if page.OriginWatermarks == nil {
			return savedCursor{}, apicore.ResyncRequired()
		}
		pages = append(pages, page)
		if page.NextCursor == nil {
			break
		}
		if seen[*page.NextCursor] {
			return savedCursor{}, apicore.DependencyUnavailable()
		}
		seen[*page.NextCursor] = true
		cursor = page.NextCursor
	}
	count, err := importer.ImportSyncSnapshot(ctx, command, pages, *view.OriginWatermarks)
	archive.Applied += count
	if err != nil {
		return savedCursor{}, err
	}
	if !catalogue {
		ids := []string{}
		for _, page := range pages {
			for _, v := range page.Items {
				if v.EntityType == "track" && !v.Deleted && v.OwnerDeviceId != s.options.HostDeviceID() {
					ids = append(ids, v.EntityId)
				}
			}
		}
		if err = s.downloadReplicas(ctx, ids, archive); err != nil {
			return savedCursor{}, err
		}
	}
	return savedCursor{Cursor: view.Checkpoint, Revision: pages[0].Revision}, nil
}
func (s *Service) transfer(ctx context.Context, id, peer, direction string, catalogue bool, archive *TransferArchive) error {
	c, e := s.prepare(ctx, peer)
	if e != nil {
		return e
	}
	saved, e := s.loadCursor(ctx, peer, direction)
	if e != nil {
		return e
	}
	if direction == "pull" && saved.Cursor == "" {
		if saved, e = s.bootstrap(ctx, id, peer, c, catalogue, archive); e != nil {
			return e
		}
	}
	var cursor *string
	if saved.Cursor != "" {
		cursor = &saved.Cursor
	}
	fallback := false
	incomplete := false
	for {
		if c, e = s.prepare(ctx, peer); e != nil {
			return e
		}
		query := api.ListSyncChangesRequest{Query: &api.ListSyncChangesQuery{Cursor: cursor}}
		var page api.SyncChangePage
		if direction == "pull" {
			page, e = s.options.Peers.ListSyncChanges(ctx, peer, c, query)
		} else {
			page, e = s.options.Protocol.ListSyncChanges(ctx, c, query)
		}
		if e != nil {
			var a *apicore.APIError
			if direction == "pull" && !fallback && errors.As(e, &a) && a.Code == "cursor_expired" {
				fallback = true
				if saved, e = s.bootstrap(ctx, id, peer, c, catalogue, archive); e != nil {
					return e
				}
				cursor = &saved.Cursor
				continue
			}
			if fallback && errors.As(e, &a) && a.Code == "cursor_expired" {
				return apicore.ResyncRequired()
			}
			return e
		}
		if e = s.validate("SyncChangePage", page); e != nil {
			return apicore.DependencyUnavailable()
		}
		for _, batch := range splitChanges(page.Items) {
			result, e := s.processBatch(ctx, id, peer, direction, c, catalogue, batch, archive)
			for _, item := range result.Items {
				switch item.Status {
				case "applied":
					archive.Applied++
				case "duplicate":
					archive.Duplicates++
				case "deferred":
					archive.Deferred++
					incomplete = true
				case "rejected":
					archive.Rejected = append(archive.Rejected, item)
					if archive.RejectedEntities == nil {
						archive.RejectedEntities = map[string]string{}
					}
					for _, ch := range batch {
						if ch.ChangeId == item.ChangeId {
							archive.RejectedEntities[item.ChangeId] = ch.EntityId
							break
						}
					}
				}
			}
			if e != nil {
				return e
			}
			origin := s.options.HostDeviceID()
			if direction == "pull" {
				origin = peer
			}
			if result.Ack.OriginDeviceId == origin {
				ack := result.Ack
				ack.Checkpoint = page.SnapshotCursor
				command, e := s.command(c)
				if e != nil {
					return e
				}
				if direction == "pull" {
					_, e = s.options.Peers.AckSyncChanges(ctx, peer, command, api.AckSyncChangesRequest{Body: ack})
				} else {
					_, e = s.options.Protocol.AckSyncChanges(ctx, command, api.AckSyncChangesRequest{Body: ack})
				}
				if e != nil {
					return e
				}
			}
		}
		if !incomplete {
			if e = s.saveCursor(ctx, id, peer, direction, savedCursor{page.SnapshotCursor, page.Revision}); e != nil {
				return e
			}
		}
		if page.NextCursor == nil {
			return nil
		}
		if cursor != nil && *cursor == *page.NextCursor {
			return apicore.DependencyUnavailable()
		}
		cursor = page.NextCursor
	}
}
func splitChanges(changes []api.SyncChange) [][]api.SyncChange {
	var out [][]api.SyncChange
	indices := map[string]int{}
	for _, ch := range changes {
		index, ok := indices[ch.OriginDeviceId]
		if !ok || len(out[index]) == 200 {
			index = len(out)
			indices[ch.OriginDeviceId] = index
			out = append(out, []api.SyncChange{})
		}
		out[index] = append(out[index], ch)
	}
	return out
}
func (s *Service) importBatch(ctx context.Context, peer, direction string, c application.Caller, changes []api.SyncChange) (api.SyncImportResult, error) {
	command, e := s.command(c)
	if e != nil {
		return api.SyncImportResult{}, e
	}
	q := api.ImportSyncChangesRequest{Body: api.SyncImportBatch{Changes: changes}}
	if direction == "pull" {
		return s.options.Protocol.ImportSyncChanges(ctx, command, q)
	}
	return s.options.Peers.ImportSyncChanges(ctx, peer, command, q)
}
func selectChanges(changes []api.SyncChange, result api.SyncImportResult, status string) []api.SyncChange {
	selected := map[string]bool{}
	for _, item := range result.Items {
		if string(item.Status) == status {
			selected[item.ChangeId] = true
		}
	}
	out := []api.SyncChange{}
	for _, ch := range changes {
		if selected[ch.ChangeId] {
			out = append(out, ch)
		}
	}
	return out
}
func mergeResults(first, second api.SyncImportResult) api.SyncImportResult {
	byID := map[string]api.SyncImportItemResult{}
	for _, item := range second.Items {
		byID[item.ChangeId] = item
	}
	for i, item := range first.Items {
		if replacement, ok := byID[item.ChangeId]; ok {
			first.Items[i] = replacement
		}
	}
	first.Ack = second.Ack
	return first
}

// RecordCancelledRun attaches the resumable result after jobs.Cancel has made
// cancellation durable. P3-16 calls it with the original cancellation request.
func (s *Service) RecordCancelledRun(ctx context.Context, c application.Caller, id string) (api.Job, error) {
	if e := localOnly(c); e != nil {
		return api.Job{}, e
	}
	return mutate(ctx, s, c, "recordCancelledRun", id, func(snap repository.Snapshot, _ string, q *repository.CommitRequest) (api.Job, error) {
		j, d, e := loadJob(snap, id)
		if e != nil {
			return j, e
		}
		if j.OperationId != "runSync" {
			return api.Job{}, apicore.NotFound()
		}
		if j.Status != "cancelled" {
			return api.Job{}, apicore.PreconditionFailed()
		}
		j.Revision, e = next(j.Revision)
		if e != nil {
			return api.Job{}, e
		}
		if j.ItemsPageRef != nil {
			j.ItemsPageRef.SnapshotRevision = j.Revision
		}
		result := resultFor(j, true, "cancelled")
		j.Result = &result
		put(q, storage.JobDefinitions, id, d)
		q.Jobs = append(q.Jobs, repository.JobRecord{ID: id, Value: raw(j)})
		return j, nil
	})
}

func (s *Service) processBatch(ctx context.Context, id, peer, direction string, c application.Caller, catalogue bool, batch []api.SyncChange, archive *TransferArchive) (api.SyncImportResult, error) {
	result, e := s.importBatch(ctx, peer, direction, c, batch)
	if e != nil {
		return api.SyncImportResult{}, e
	}
	if s.validate("SyncImportResult", result) != nil {
		return api.SyncImportResult{}, apicore.DependencyUnavailable()
	}
	deferred := selectChanges(batch, result, "deferred")
	if !catalogue {
		if e = s.assets(ctx, id, peer, direction, c, batch, result, archive); e != nil {
			return result, e
		}
	}
	if len(deferred) > 0 {
		retry, e := s.importBatch(ctx, peer, direction, c, deferred)
		if e != nil {
			return result, e
		}
		if s.validate("SyncImportResult", retry) != nil {
			return result, apicore.DependencyUnavailable()
		}
		result = mergeResults(result, retry)
	}
	return result, nil
}

package librarymetadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type runner struct {
	service     *Service
	work        work
	id          string
	lastArtwork string
}

func (r *runner) Run(ctx context.Context, h jobs.JobHandle) error {
	if r.work.Import != nil {
		return r.runImport(ctx, h)
	}
	bad := 0
	only := false
	var lastFailure *api.ApiError
	for i, id := range r.work.IDs {
		if e := ctx.Err(); e != nil {
			return failure(e)
		}
		item, err := r.process(ctx, i, id)
		if err != nil {
			return err
		}
		if item.Status == "failed" {
			bad++
			lastFailure = item.Error
		}
		if item.Result != nil {
			v, _ := item.Result.AsMetadataUpdateItemResult()
			only = only || v.LibraryOnly
		}
	}
	ref, err := r.resultPageRef(ctx)
	if err != nil {
		return err
	}
	var result api.JobResult
	switch r.work.Operation {
	case "updateTrackMetadata":
		_ = result.FromMetadataUpdateResult(api.MetadataUpdateResult{Kind: "metadataUpdateResult", LibraryOnly: only, FailedItemsRef: ref, UpdatedTracksRef: ref})
	case "reloadTrackTags":
		_ = result.FromTagReloadResult(api.TagReloadResult{Kind: "tagReloadResult", UpdatedTracksRef: ref})
	case "setAlbumArtwork":
		if bad == 0 {
			_ = result.FromArtworkAssignmentResult(api.ArtworkAssignmentResult{Kind: "artworkAssignmentResult", AlbumId: r.work.Album.Path.Id, ArtworkId: r.lastArtwork})
		}
	}
	if string(raw(result)) != "null" {
		if e := h.SetResult(ctx, result); e != nil {
			return failure(e)
		}
	}
	status := api.JobStatus("succeeded")
	if bad > 0 {
		status = "partiallySucceeded"
	}
	if bad > 0 && bad == len(r.work.IDs) {
		status = "failed"
	}
	return failure(h.Finish(ctx, status, lastFailureForStatus(status, lastFailure)))
}
func failItem(item *api.JobItem, err error) {
	item.Status = "failed"
	var a *apicore.APIError
	_ = errors.As(failure(err), &a)
	v := a.ErrorDTO()
	item.Error = &v
	item.Result = nil
}
func (r *runner) process(ctx context.Context, index int, id string) (api.JobItem, error) {
	s := r.service
	item := api.JobItem{ItemId: fmt.Sprintf("metadata_%020d", index), Status: "succeeded"}
	var unlock func()
	lockedPath := ""
	if r.work.Album == nil {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return item, failure(e)
		}
		loc, err := load[api.FileLocator](snap, storage.FileLocators, id)
		readErr := snap.Err()
		snap.Close()
		if readErr != nil {
			return item, failure(readErr)
		}
		if err == nil {
			lockedPath = canonical(loc.Path)
			unlock, e = s.lock(ctx, lockedPath)
			if e != nil {
				return item, e
			}
			defer unlock()
		}
	}
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return item, failure(e)
		}
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		rev, e := next(snap.Revision())
		if e != nil {
			snap.Close()
			return item, e
		}
		var transaction *fileTransaction
		item.Result = nil
		item.Error = nil
		item.Status = "succeeded"
		if r.work.Album != nil {
			e = r.prepareAlbum(snap, &q, rev)
		} else {
			transaction, e = r.prepareTrack(ctx, snap, &q, rev, id, lockedPath, &item)
		}
		if e != nil {
			q.Entities = nil
			q.ChangeLog = nil
			failItem(&item, e)
		}
		readErr := snap.Err()
		if readErr == nil {
			readErr = r.addJob(snap, &q, index, []api.JobItem{item})
		}
		snap.Close()
		if readErr != nil {
			if transaction != nil {
				transaction.cleanup()
			}
			return item, failure(readErr)
		}
		if ctx.Err() != nil {
			if transaction != nil {
				transaction.cleanup()
			}
			return item, failure(ctx.Err())
		}
		_, e = s.options.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			if transaction != nil {
				transaction.cleanup()
			}
			continue
		}
		if e != nil {
			if transaction != nil {
				transaction.cleanup()
			}
			failItem(&item, e)
			return item, r.persistFailure(ctx, index, item)
		}
		if transaction != nil {
			if e = transaction.install(); e != nil {
				failItem(&item, e)
				return item, r.replaceFailedItem(ctx, index, item)
			}
		}
		return item, nil
	}
	failItem(&item, apicore.ResourceBusy())
	return item, r.persistFailure(ctx, index, item)
}
func (r *runner) addJob(snap repository.Snapshot, q *repository.CommitRequest, index int, items []api.JobItem) error {
	record, ok := snap.Job(r.id)
	if !ok {
		return apicore.NotFound()
	}
	var j api.Job
	if json.Unmarshal(record.Value, &j) != nil {
		return apicore.InternalError()
	}
	if j.Status != "running" {
		return apicore.Cancelled()
	}
	def, e := load[api.JobDefinition](snap, storage.JobDefinitions, r.id)
	if e != nil {
		return e
	}
	j.Revision, e = next(j.Revision)
	if e != nil {
		return e
	}
	revision, e := next(snap.Revision())
	if e != nil {
		return e
	}
	key := fmt.Sprintf("metadata:%s:%020d", r.id, index)
	if _, ok := snap.Receipt(key); ok {
		return apicore.PreconditionFailed()
	}
	pageID := fmt.Sprintf("%s/%020d", r.id, def.ItemPages)
	put(q, storage.JobItems, pageID, api.JobItemPage{Items: items, Revision: j.Revision, EventWatermark: revision, SnapshotCursor: pageID})
	def.ItemPages++
	put(q, storage.JobDefinitions, r.id, def)
	j.ItemsPageRef = &api.PageRef{Resource: "/jobs/" + r.id + "/items", Cursor: r.id, SnapshotRevision: j.Revision}
	j.Progress = api.JobProgress{Stage: "writing", ItemsDone: index + len(items)}
	for _, entity := range q.Entities {
		if !entity.Delete {
			var value any
			if json.Unmarshal(entity.Value, &value) != nil {
				return apicore.InternalError()
			}
			if e = r.service.validate(storage.Schemas[entity.Collection], value); e != nil {
				return e
			}
		}
	}
	if e = r.service.validate("Job", j); e != nil {
		return e
	}
	q.Jobs = []repository.JobRecord{{ID: r.id, Value: raw(j)}}
	q.Receipts = []repository.Receipt{{Key: key, Response: raw(items)}}
	return nil
}
func (r *runner) persistFailure(ctx context.Context, index int, item api.JobItem) error {
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := r.service.options.Repository.Snapshot(ctx)
		if e != nil {
			return failure(e)
		}
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		e = r.addJob(snap, &q, index, []api.JobItem{item})
		readErr := snap.Err()
		snap.Close()
		if e != nil {
			return e
		}
		if readErr != nil {
			return failure(readErr)
		}
		_, e = r.service.options.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return failure(e)
	}
	return apicore.ResourceBusy()
}
func (r *runner) prepareTrack(ctx context.Context, snap repository.Snapshot, q *repository.CommitRequest, rev, id, lockedPath string, item *api.JobItem) (*fileTransaction, error) {
	s := r.service
	tr, e := load[api.Track](snap, storage.Tracks, id)
	if e != nil {
		return nil, e
	}
	owner := r.work.Caller.Principal.DeviceID
	if r.work.Caller.Principal.Kind == apicore.Local && owner == "" {
		identity, err := load[api.LocalIdentity](snap, storage.LocalIdentity, storage.SingletonID)
		if err != nil {
			return nil, err
		}
		owner = identity.DeviceId
	}
	if e = checkOwner(snap, id, owner); e != nil {
		return nil, e
	}
	beforeAlbum := tr.AlbumId
	loc, locErr := load[api.FileLocator](snap, storage.FileLocators, id)
	var data TagData
	var readErr error
	if locErr == nil {
		if canonical(loc.Path) != lockedPath {
			return nil, apicore.PreconditionFailed()
		}
		data, readErr = s.options.Tags.Read(ctx, loc.Path)
	} else {
		readErr = locErr
	}
	only := false
	reason := ""
	var tx *fileTransaction
	if r.work.Operation == "reloadTrackTags" {
		if readErr != nil {
			return nil, readErr
		}
		tr.Metadata = data.Metadata
		tr.Title = data.Title
		tr.DurationSeconds = &data.DurationSeconds
		if e = refreshCredits(snap, q, &tr, rev); e != nil {
			return nil, e
		}
		if e = reloadAlbum(snap, q, &tr, data.Album, rev); e != nil {
			return nil, e
		}
	} else {
		if e = applyPatch(&tr, r.work.Update.Patch); e != nil {
			return nil, e
		}
		if r.work.Update.Patch.ArtistText != nil {
			if e = refreshCredits(snap, q, &tr, rev); e != nil {
				return nil, e
			}
		}
		if r.work.Update.Patch.AlbumTitle != nil {
			title, e := albumTitleValue(r.work.Update.Patch.AlbumTitle)
			if e != nil {
				return nil, e
			}
			if e = reloadAlbum(snap, q, &tr, title, rev); e != nil {
				return nil, e
			}
		}
		tr.ArtworkId, e = idPatch(r.work.Update.ArtworkId, tr.ArtworkId)
		if e != nil {
			return nil, e
		}
		if r.work.Update.ArtworkId != nil {
			if e = s.associate(snap, q, id, tr.ArtworkId); e != nil {
				return nil, e
			}
		}
		only = !r.work.Update.WriteTags || readErr != nil || !data.Writable
		if !r.work.Update.WriteTags {
			reason = "writeTagsDisabled"
		} else if readErr != nil {
			reason = "file tags could not be read"
		} else if !data.Writable {
			reason = normaliseLibraryOnlyReason(data.UnwritableReason)
		}
		if !only {
			write := TagWrite{Patch: r.work.Update.Patch}
			if r.work.Update.Patch.AlbumId != nil || r.work.Update.Patch.AlbumTitle != nil {
				album := ""
				if tr.AlbumId != nil {
					// planned sees an album created earlier in this commit by albumTitle.
					a, e := planned[api.Album](snap, q, storage.Albums, *tr.AlbumId)
					if e != nil {
						return nil, e
					}
					album = a.Title
				}
				write.Album = &album
			}
			if r.work.Update.ArtworkId != nil {
				b := []byte{}
				if tr.ArtworkId != nil {
					if s.options.Artwork == nil {
						return nil, apicore.DependencyUnavailable()
					}
					b, e = s.options.Artwork.Get(ctx, *tr.ArtworkId)
					if e != nil {
						return nil, e
					}
				}
				write.Artwork = &b
			}
			tx, e = s.prepareFile(ctx, loc.Path, write)
			if e != nil {
				return nil, e
			}
		}
	}
	if e = updateAlbumMembership(snap, q, beforeAlbum, tr.AlbumId, id, rev); e != nil {
		if tx != nil {
			tx.cleanup()
		}
		return nil, e
	}
	tr.Revision = rev
	if e = s.validate("Track", tr); e != nil {
		if tx != nil {
			tx.cleanup()
		}
		return nil, e
	}
	put(q, storage.Tracks, id, tr)
	var result api.JobItemResult
	value := api.MetadataUpdateItemResult{Kind: "metadataUpdateItemResult", TrackId: id, LibraryOnly: only}
	if only {
		reason = normaliseLibraryOnlyReason(reason)
		value.LibraryOnlyReason = &reason
	}
	_ = result.FromMetadataUpdateItemResult(value)
	item.Result = &result
	if only {
		a := apicore.MediaFormatUnavailable()
		a.Message = reason
		v := a.ErrorDTO()
		item.Error = &v
	}
	return tx, nil
}
func (s *Service) associate(snap repository.Snapshot, q *repository.CommitRequest, id string, art *string) error {
	if art == nil {
		remove(q, storage.ArtworkAssociations, id)
		return nil
	}
	d, e := load[api.ArtworkDescriptor](snap, storage.ArtworkDescriptors, *art)
	if e != nil {
		return e
	}
	put(q, storage.ArtworkAssociations, id, api.ArtworkAssociation{ArtworkId: *art, Renditions: d.Renditions})
	return nil
}
func (r *runner) prepareAlbum(snap repository.Snapshot, q *repository.CommitRequest, rev string) error {
	req := r.work.Album
	a, e := load[api.Album](snap, storage.Albums, req.Path.Id)
	if e != nil {
		return e
	}
	if a.Revision != req.Body.ExpectedRevision {
		e := apicore.RevisionConflict()
		e.CurrentRevision = a.Revision
		return e
	}
	r.lastArtwork = ""
	a.ArtworkId, e = idPatch(&req.Body.ArtworkId, a.ArtworkId)
	if e != nil {
		return e
	}
	if a.ArtworkId != nil {
		if _, e = load[api.ArtworkDescriptor](snap, storage.ArtworkDescriptors, *a.ArtworkId); e != nil {
			return e
		}
		r.lastArtwork = *a.ArtworkId
	}
	a.Revision = rev
	put(q, storage.Albums, a.Id, a)
	return nil
}

func checkOwner(snap repository.Snapshot, id, device string) error {
	raw, exists := snap.Get(storage.ReplicaProvenance, id)
	if snap.Err() != nil {
		return failure(snap.Err())
	}
	if !exists {
		return nil
	}
	var provenance api.ReplicaProvenance
	if json.Unmarshal(raw, &provenance) != nil {
		return apicore.InternalError()
	}
	if provenance.OriginDeviceId != device {
		return apicore.PermissionDenied()
	}
	return nil
}
func (r *runner) resultPageRef(ctx context.Context) (api.PageRef, error) {
	snap, e := r.service.options.Repository.Snapshot(ctx)
	if e != nil {
		return api.PageRef{}, failure(e)
	}
	defer snap.Close()
	record, exists := snap.Job(r.id)
	if !exists {
		return api.PageRef{}, apicore.NotFound()
	}
	var job api.Job
	if json.Unmarshal(record.Value, &job) != nil {
		return api.PageRef{}, apicore.InternalError()
	}
	revision, e := next(job.Revision)
	if e != nil {
		return api.PageRef{}, e
	}
	revision, e = next(revision)
	if e != nil {
		return api.PageRef{}, e
	}
	return api.PageRef{Resource: "/jobs/" + r.id + "/items", Cursor: r.id, SnapshotRevision: revision}, failure(snap.Err())
}

func lastFailureForStatus(status api.JobStatus, e *api.ApiError) *api.ApiError {
	if status == "failed" {
		return e
	}
	return nil
}

// A filesystem replacement can fail after durability. Amend the existing item
// rather than leaving a succeeded item in a failed Job. The library commit is
// already durable; callers can retry or reload after resolving the file error.
func (r *runner) replaceFailedItem(ctx context.Context, index int, item api.JobItem) error {
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := r.service.options.Repository.Snapshot(ctx)
		if e != nil {
			return failure(e)
		}
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		record, exists := snap.Job(r.id)
		var job api.Job
		if !exists || json.Unmarshal(record.Value, &job) != nil {
			snap.Close()
			return apicore.InternalError()
		}
		if job.Status != "running" {
			snap.Close()
			return apicore.Cancelled()
		}
		pageID := fmt.Sprintf("%s/%020d", r.id, index)
		page, e := load[api.JobItemPage](snap, storage.JobItems, pageID)
		if e != nil {
			snap.Close()
			return e
		}
		job.Revision, e = next(job.Revision)
		if e != nil {
			snap.Close()
			return e
		}
		page.Items = []api.JobItem{item}
		page.Revision = job.Revision
		page.EventWatermark, e = next(snap.Revision())
		if e != nil {
			snap.Close()
			return e
		}
		put(&q, storage.JobItems, pageID, page)
		if job.ItemsPageRef != nil {
			job.ItemsPageRef.SnapshotRevision = job.Revision
		}
		q.Jobs = []repository.JobRecord{{ID: r.id, Value: raw(job)}}
		q.Receipts = []repository.Receipt{{Key: fmt.Sprintf("metadata:%s:%020d", r.id, index), Response: raw(page.Items)}}
		readErr := snap.Err()
		snap.Close()
		if readErr != nil {
			return failure(readErr)
		}
		_, e = r.service.options.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return failure(e)
	}
	return apicore.ResourceBusy()
}

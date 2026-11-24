package libraryjobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/scanner"
	"ux-music-sidecar/internal/storage"
)

type runner struct {
	service                     *Service
	id, kind                    string
	paths, ids                  []string
	scan, deleting, removeFiles bool
	staged                      map[string]stagedCover
}
type work struct {
	song     scanner.Song
	id, path string
	missing  bool
	err      error
}

func ignored(path string) bool {
	return strings.HasPrefix(filepath.Base(path), ".ux-metadata-working.") || strings.HasPrefix(filepath.Base(path), ".ux-metadata-backup-")
}
func within(path, root string) bool {
	rel, e := filepath.Rel(root, path)
	return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
func (r *runner) Run(ctx context.Context, h jobs.JobHandle) error {
	tasks := []work{}
	if r.deleting {
		for _, id := range r.ids {
			tasks = append(tasks, work{id: id})
		}
	} else {
		songs, e := r.service.options.Scanner.Scan(ctx, r.paths)
		if e != nil {
			return failure(e)
		}
		seen := map[string]bool{}
		for _, song := range songs {
			if ignored(song.Path) {
				continue
			}
			if !filepath.IsAbs(song.Path) {
				return apicore.InvalidRequest()
			}
			song.Path = filepath.Clean(song.Path)
			allowed := false
			for _, root := range r.paths {
				if r.scan && within(song.Path, root) || !r.scan && song.Path == root {
					allowed = true
					break
				}
			}
			if !allowed {
				return apicore.PermissionDenied()
			}
			if !seen[song.Path] {
				tasks = append(tasks, work{song: song, path: song.Path})
				seen[song.Path] = true
			}
		}
		if r.scan {
			snap, e := r.service.options.Repository.Snapshot(ctx)
			if e != nil {
				return failure(e)
			}
			locators, e := list[api.FileLocator](snap, storage.FileLocators)
			snap.Close()
			if e != nil {
				return e
			}
			for id, loc := range locators {
				if seen[filepath.Clean(loc.Path)] {
					continue
				}
				for _, root := range r.paths {
					if within(loc.Path, root) {
						tasks = append(tasks, work{id: id, path: loc.Path, missing: true})
						break
					}
				}
			}
		}
	}
	sort.Slice(tasks, func(i, j int) bool {
		if tasks[i].path == tasks[j].path {
			return tasks[i].id < tasks[j].id
		}
		return tasks[i].path < tasks[j].path
	})
	failed := 0
	for start := 0; start < len(tasks); start += 200 {
		if ctx.Err() != nil {
			return apicore.Cancelled()
		}
		end := min(start+200, len(tasks))
		batch := append([]work(nil), tasks[start:end]...)
		if r.deleting {
			if e := r.prepareDelete(ctx, batch); e != nil {
				return e
			}
		}
		if ctx.Err() != nil {
			return apicore.Cancelled()
		}
		bad, e := r.commitBatch(ctx, start, batch)
		if e != nil {
			return e
		}
		failed += bad
	}
	// Empty jobs also publish an empty page so every result PageRef is readable.
	if len(tasks) == 0 {
		if _, e := r.commitBatch(ctx, 0, nil); e != nil {
			return e
		}
	}
	snap, e := r.service.options.Repository.Snapshot(ctx)
	if e != nil {
		return failure(e)
	}
	record, ok := snap.Job(r.id)
	readErr := snap.Err()
	snap.Close()
	if readErr != nil {
		return failure(readErr)
	}
	var j api.Job
	if !ok || json.Unmarshal(record.Value, &j) != nil {
		return apicore.InternalError()
	}
	resultRevision, e := next(j.Revision)
	if e != nil {
		return e
	}
	// SetResult and Finish each advance the job revision.
	resultRevision, e = next(resultRevision)
	if e != nil {
		return e
	}
	ref := api.PageRef{Resource: "/jobs/" + r.id + "/items", Cursor: r.id, SnapshotRevision: resultRevision}
	var result api.JobResult
	switch r.kind {
	case "scanResult":
		e = result.FromScanResult(api.ScanResult{Kind: "scanResult", AddedTrackIdsRef: ref, FailedItemsRef: ref})
	case "localFileImportResult":
		e = result.FromLocalFileImportResult(api.LocalFileImportResult{Kind: "localFileImportResult", AddedTrackIdsRef: ref, FailedItemsRef: ref})
	case "deletionResult":
		e = result.FromDeletionResult(api.DeletionResult{Kind: "deletionResult", DeletedTrackIdsRef: ref, FailedItemsRef: ref})
	}
	if e != nil {
		return apicore.InternalError()
	}
	if e = h.SetResult(ctx, result); e != nil {
		return failure(e)
	}
	status := api.JobStatus("succeeded")
	if failed > 0 {
		status = "partiallySucceeded"
	}
	return failure(h.Finish(ctx, status, nil))
}
func (r *runner) prepareDelete(ctx context.Context, batch []work) error {
	snap, e := r.service.options.Repository.Snapshot(ctx)
	if e != nil {
		return failure(e)
	}
	for i := range batch {
		p := &batch[i]
		if _, ok := snap.Get(storage.Tracks, p.id); !ok {
			p.err = apicore.NotFound()
			continue
		}
		if b, ok := snap.Get(storage.FileLocators, p.id); ok {
			var loc api.FileLocator
			if json.Unmarshal(b, &loc) != nil {
				snap.Close()
				return apicore.InternalError()
			}
			p.path = loc.Path
		}
	}
	readErr := snap.Err()
	snap.Close()
	if readErr != nil {
		return failure(readErr)
	}
	if r.removeFiles {
		for i := range batch {
			p := &batch[i]
			if ctx.Err() != nil {
				return apicore.Cancelled()
			}
			if p.err == nil && p.path != "" {
				e := r.service.options.Files.Remove(p.path)
				if e != nil && !errors.Is(e, os.ErrNotExist) {
					p.err = failure(e)
				}
			}
		}
	}
	return nil
}
func put(q *repository.CommitRequest, col, id string, v any) {
	value := raw(v)
	q.Entities = append(q.Entities, repository.EntityChange{Collection: col, ID: id, Value: value})
	q.ChangeLog = append(q.ChangeLog, repository.ChangeLogEntry{Collection: col, ID: id, Value: value})
}
func remove(q *repository.CommitRequest, col, id string) {
	q.Entities = append(q.Entities, repository.EntityChange{Collection: col, ID: id, Delete: true})
	q.ChangeLog = append(q.ChangeLog, repository.ChangeLogEntry{Collection: col, ID: id, Delete: true})
}
func (r *runner) commitBatch(ctx context.Context, start int, batch []work) (int, error) {
	if e := r.stageCovers(ctx, batch); e != nil {
		return 0, e
	}
	for attempt := 0; attempt < 8; attempt++ {
		if ctx.Err() != nil {
			return 0, apicore.Cancelled()
		}
		snap, e := r.service.options.Repository.Snapshot(ctx)
		if e != nil {
			return 0, failure(e)
		}
		q, bad, e := r.build(snap, start, batch)
		readErr := snap.Err()
		snap.Close()
		if e != nil {
			return 0, e
		}
		if readErr != nil {
			return 0, failure(readErr)
		}
		if ctx.Err() != nil {
			return 0, apicore.Cancelled()
		}
		_, e = r.service.options.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return bad, failure(e)
	}
	return 0, apicore.ResourceBusy()
}

func itemFailure(item *api.JobItem, e error) {
	item.Status = "failed"
	var a *apicore.APIError
	if !errors.As(failure(e), &a) {
		a = apicore.InternalError()
	}
	dto := a.ErrorDTO()
	item.Error = &dto
}
func (r *runner) build(snap repository.Snapshot, start int, batch []work) (repository.CommitRequest, int, error) {
	q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
	record, ok := snap.Job(r.id)
	var j api.Job
	var d api.JobDefinition
	if !ok || json.Unmarshal(record.Value, &j) != nil {
		return q, 0, apicore.InternalError()
	}
	if j.Status != "running" {
		return q, 0, apicore.Cancelled()
	}
	b, ok := snap.Get(storage.JobDefinitions, r.id)
	if !ok || json.Unmarshal(b, &d) != nil {
		return q, 0, apicore.InternalError()
	}
	receiptID := fmt.Sprintf("libraryjobs:batch:%s:%020d", r.id, start)
	if _, ok := snap.Receipt(receiptID); ok {
		return q, 0, apicore.PreconditionFailed()
	}
	revision, e := next(snap.Revision())
	if e != nil {
		return q, 0, e
	}
	jobRevision, e := next(j.Revision)
	if e != nil {
		return q, 0, e
	}
	inv, e := loadInventory(snap)
	if e != nil {
		return q, 0, e
	}
	pathIDs := map[string]string{}
	if !r.deleting {
		// The duplicate-locator guard protects import/scan identity resolution.
		// Deletion addresses tracks by id and never consults pathIDs, so a
		// duplicate locator elsewhere in the library must not abort it.
		for id, loc := range inv.locators {
			path := filepath.Clean(loc.Path)
			if previous, ok := pathIDs[path]; ok && previous != id {
				return q, 0, apicore.PreconditionFailed()
			}
			pathIDs[path] = id
		}
	}
	items := make([]api.JobItem, 0, len(batch))
	wrote := map[string]bool{}
	bad := 0
	for i, p := range batch {
		item := api.JobItem{ItemId: fmt.Sprintf("library_%020d", start+i), Status: "succeeded"}
		id := p.id
		action := api.LibraryItemResultAction("unchanged")
		if p.err != nil {
			itemFailure(&item, p.err)
		} else if r.deleting {
			tr, exists := inv.tracks[id]
			if !exists {
				itemFailure(&item, apicore.NotFound())
			} else if loc := inv.locators[id]; r.removeFiles && loc.Path != p.path {
				itemFailure(&item, apicore.PreconditionFailed())
			} else {
				action = "removed"
				if r.removeFiles {
					action = "fileDeleted"
				}
				inv.touch(tr)
				delete(inv.tracks, id)
				delete(inv.locators, id)
				for _, col := range []string{storage.Tracks, storage.FileLocators, storage.FileProvenance, storage.ReplicaProvenance, storage.ArtworkAssociations, storage.TrackStatistics, storage.SelectionStatistics, storage.Lyrics, storage.LegacyCountBases, storage.LegacyOriginCountBases} {
					if _, exists := snap.Get(col, id); exists {
						remove(&q, col, id)
					}
				}
			}
		} else if p.missing {
			tr, exists := inv.tracks[id]
			loc, has := inv.locators[id]
			if !exists || !has || loc.Path != p.path {
				item.Status = "skipped"
			} else {
				// The scan's observation is rechecked without removing the track identity.
				action = "locatorRemoved"
				delete(inv.locators, id)
				remove(&q, storage.FileLocators, id)
				tr.Availability.LocalAudio = false
				tr.Availability.Playable = false
				tr.Availability.State = "unavailable"
				tr.Availability.Revision = revision
				tr.Revision = revision
				inv.tracks[id] = tr
				put(&q, storage.Tracks, id, tr)
			}
		} else {
			id = pathIDs[p.path]
			if id != "" {
				item.Status = "skipped"
			} else {
				id = r.service.options.IDs.ID("track", p.song.Path)
				tr, exists := inv.tracks[id]
				action = "added"
				if exists {
					action = "updated"
					kind, err := tr.Source.Discriminator()
					if _, located := inv.locators[id]; located || err != nil || kind != "file" {
						return q, 0, apicore.PreconditionFailed()
					}
					tr.Availability.LocalAudio = true
					tr.Availability.Playable = true
					tr.Availability.State = "local"
					tr.Availability.Revision = revision
					tr.Revision = revision
				} else {
					tr, e = r.newTrack(&inv, p.song, revision)
					if e != nil {
						return q, 0, e
					}
				}
				r.attachCover(&inv, &q, snap, wrote, &tr, p.song.ArtworkHash)
				inv.tracks[id] = tr
				inv.locators[id] = api.FileLocator{Path: p.path}
				pathIDs[p.path] = id
				inv.touch(tr)
				put(&q, storage.Tracks, id, tr)
				put(&q, storage.FileLocators, id, api.FileLocator{Path: p.path})
				if _, exists := snap.Get(storage.FileProvenance, id); !exists {
					put(&q, storage.FileProvenance, id, api.FileProvenance{SourceUrl: ""})
				}
			}
		}
		if item.Status == "failed" {
			bad++
		}
		if id != "" {
			item.ItemId = id
			if item.Status != "failed" {
				var result api.JobItemResult
				if e := result.FromLibraryItemResult(api.LibraryItemResult{Kind: "libraryItemResult", TrackId: id, Action: action}); e != nil {
					return q, 0, apicore.InternalError()
				}
				item.Result = &result
			}
		}
		if e := r.service.validate("JobItem", item); e != nil {
			return q, 0, apicore.InternalError()
		}
		items = append(items, item)
	}
	inv.rebuild(&q, revision)
	if r.deleting {
		var identity api.LocalIdentity
		b, ok := snap.Get(storage.LocalIdentity, storage.SingletonID)
		if !ok || json.Unmarshal(b, &identity) != nil || r.service.validate("LocalIdentity", identity) != nil {
			return q, 0, apicore.DependencyUnavailable()
		}
		for _, change := range q.Entities {
			if change.Delete && (change.Collection == storage.Tracks || change.Collection == storage.Albums || change.Collection == storage.Artists) {
				record := api.TombstoneRecord{Collection: change.Collection, EntityId: change.ID, DeletedAt: r.service.options.Clock().UTC(), Revision: revision, OwnerDeviceId: &identity.DeviceId}
				put(&q, storage.Tombstones, change.Collection+"/"+change.ID, record)
			}
		}
	}
	pageID := fmt.Sprintf("%s/%020d", r.id, d.ItemPages)
	page := api.JobItemPage{Items: items, Revision: jobRevision, SnapshotCursor: pageID, EventWatermark: revision}
	put(&q, storage.JobItems, pageID, page)
	d.ItemPages++
	put(&q, storage.JobDefinitions, r.id, d)
	j.Revision = jobRevision
	j.Progress = api.JobProgress{Stage: "writing", ItemsDone: start + len(batch)}
	j.ItemsPageRef = &api.PageRef{Resource: "/jobs/" + r.id + "/items", Cursor: r.id, SnapshotRevision: jobRevision}
	q.Jobs = []repository.JobRecord{{ID: r.id, Value: raw(j)}}
	q.Receipts = []repository.Receipt{{Key: receiptID, Response: raw(struct {
		Count int `json:"count"`
	}{len(batch)})}}
	for _, change := range q.Entities {
		if !change.Delete {
			if e := r.service.validate(storage.Schemas[change.Collection], json.RawMessage(change.Value)); e != nil {
				return q, 0, apicore.InternalError()
			}
		}
	}
	if e := r.service.validate("Job", j); e != nil {
		return q, 0, apicore.InternalError()
	}
	return q, bad, nil
}

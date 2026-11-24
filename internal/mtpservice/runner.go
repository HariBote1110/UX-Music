package mtpservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func (r *runner) Run(ctx context.Context, h jobs.JobHandle) error {
	defer r.s.release(r.input.Session)
	if r.kind == "mtpPlanningResult" {
		return r.plan(ctx, h)
	}
	return r.execute(ctx, h)
}
func (r *runner) ref() api.PageRef {
	return api.PageRef{Resource: "/jobs/" + r.id + "/items", Cursor: r.id, SnapshotRevision: "1"}
}
func (r *runner) plan(ctx context.Context, h jobs.JobHandle) error {
	total := uint64(0)
	for start := 0; start < len(r.input.Files); start += 200 {
		if e := ctx.Err(); e != nil {
			return failure(e)
		}
		end := start + 200
		if end > len(r.input.Files) {
			end = len(r.input.Files)
		}
		items := []api.JobItem{}
		for _, p := range r.input.Files[start:end] {
			items = append(items, p.Item)
			if p.Item.Status == "succeeded" {
				n, e := strconv.ParseUint(p.Size, 10, 64)
				if e != nil || ^uint64(0)-total < n {
					return apicore.InvalidRequest()
				}
				total += n
			}
		}
		if e := r.commitItems(ctx, start, items); e != nil {
			return e
		}
	}
	result := api.MtpPlanningResult{Kind: "mtpPlanningResult", Plan: api.MtpTransferPlan{PlanId: "mtpp_" + r.id, Direction: api.MtpTransferPlanDirection(r.input.Direction), ItemCount: len(r.input.Files), TotalBytes: strconv.FormatUint(total, 10), ItemsPageRef: r.ref()}}
	// Obtain the current item revision for the durable PageRef.
	if ref, e := r.currentRef(ctx); e != nil {
		return e
	} else {
		result.Plan.ItemsPageRef = ref
	}
	var out api.JobResult
	if e := out.FromMtpPlanningResult(result); e != nil {
		return failure(e)
	}
	return failure(h.SetResult(ctx, out))
}
func (r *runner) currentRef(ctx context.Context) (api.PageRef, error) {
	snap, e := r.s.snapshot(ctx)
	if e != nil {
		return api.PageRef{}, e
	}
	defer snap.Close()
	record, ok := snap.Job(r.id)
	var j api.Job
	if !ok || json.Unmarshal(record.Value, &j) != nil {
		return api.PageRef{}, apicore.InternalError()
	}
	ref := r.ref()
	// jobs.Service advances once for SetResult and once for Finish. Its item
	// reader binds PageRef.snapshotRevision to the terminal Job revision.
	ref.SnapshotRevision, e = next(j.Revision)
	if e != nil {
		return ref, e
	}
	ref.SnapshotRevision, e = next(ref.SnapshotRevision)
	if e != nil {
		return ref, e
	}
	return ref, failure(snap.Err())
}
func (r *runner) execute(ctx context.Context, h jobs.JobHandle) (runErr error) {
	total := uint64(0)
	written := []string{}
	imported := false
	importWritten := func() error {
		imported = true
		if len(written) == 0 {
			return nil
		}
		grant, e := r.s.options.Issuer.IssueFileGrant(context.WithoutCancel(ctx), r.input.Caller, written)
		if e != nil {
			return failure(e)
		}
		c := r.input.Caller
		c.RequestID = "mtp-import:" + r.id
		_, e = r.s.options.Importer.ImportLocalFiles(context.WithoutCancel(ctx), c, api.ImportLocalFilesRequest{Body: api.LocalFileImport{GrantIds: []string{grant}, Purpose: "track"}})
		return failure(e)
	}
	defer func() {
		if !imported {
			e := importWritten()
			if runErr == nil {
				runErr = e
			}
		}
	}()
	failed, good := 0, 0
	var disconnected error
	for i, p := range r.input.Files {
		if e := ctx.Err(); e != nil {
			return failure(e)
		}
		item := api.JobItem{ItemId: p.Item.ItemId, Status: "succeeded"}
		if r.kind == "mtpDeletionResult" {
			item.Result = p.Item.Result
		}
		var e error
		var output string
		if p.Item.Status != "succeeded" {
			item = p.Item
			if p.Item.Status == "failed" {
				// An item that already failed before execution still
				// counts as failed; otherwise a job whose items all
				// failed up front would report success.
				failed++
			}
		} else if disconnected != nil {
			e = disconnected
		} else {
			v, ge := r.s.get(r.input.Caller, r.input.Session)
			if ge != nil {
				e = ge
			} else if r.kind == "mtpDeletionResult" {
				e = r.s.options.Backend.Delete(ctx, v.dto.DeviceId, p.Entry, false)
				item.Result = union(api.MtpEntryItemResult{Kind: "mtpEntryItemResult", EntryId: p.Entry})
				r.s.bump(r.input.Session)
			} else if r.input.Direction == "upload" {
				asset, size, fe := fileAsset(p.Local)
				if fe != nil {
					e = apicore.NotFound()
				} else if asset != p.Asset || size != p.Size {
					e = reason(apicore.PreconditionFailed(), "sourceChanged")
				} else if e = r.ensureDirectory(ctx, v, p.Storage, path.Dir(p.Destination)); e == nil {
					if p.Overwrite != "" && p.Overwrite != "planned" {
						e = r.s.options.Backend.Delete(ctx, v.dto.DeviceId, p.Overwrite, false)
					}
					if e == nil {
						e = r.s.options.Backend.Upload(ctx, v.dto.DeviceId, p.Storage, p.Local, p.Destination)
					}
				}
				if e == nil {
					item.Result = union(api.TransferItemResult{Kind: "transferItemResult", AssetId: p.Asset, ByteSize: p.Size})
				}
				r.s.bump(r.input.Session)
			} else {
				output, item.Result, e = r.download(ctx, v, p)
				if e == nil {
					written = append(written, output)
				}
				r.s.bump(r.input.Session)
			}
		}
		if e != nil {
			if ctx.Err() != nil {
				return failure(ctx.Err())
			}
			if errors.Is(e, context.Canceled) {
				return failure(e)
			}
			if errors.Is(e, ErrDisconnected) {
				disconnected = r.s.backendError(r.input.Session, e)
				e = disconnected
			}
			var apiErr *apicore.APIError
			if errors.As(e, &apiErr) && r.input.Direction == "download" && r.input.Duplicate == "skip" && apiErr.Code == "precondition_failed" {
				itemError(&item, "skipped", e)
			} else {
				itemError(&item, "failed", e)
				failed++
			}
		} else if item.Status == "succeeded" {
			good++
			if r.kind != "mtpDeletionResult" {
				var tr api.TransferItemResult
				if item.Result != nil {
					tr, _ = item.Result.AsTransferItemResult()
				}
				n, _ := strconv.ParseUint(tr.ByteSize, 10, 64)
				if ^uint64(0)-total < n {
					return apicore.InvalidRequest()
				}
				total += n
			}
		}
		if e = r.commitItems(ctx, i, []api.JobItem{item}); e != nil {
			return e
		}
	}
	// Completed downloads are imported even when a later file is cancelled.
	if e := importWritten(); e != nil {
		return e
	}
	ref, e := r.currentRef(ctx)
	if e != nil {
		return e
	}
	var result api.JobResult
	if r.kind == "mtpDeletionResult" {
		e = result.FromMtpDeletionResult(api.MtpDeletionResult{Kind: "mtpDeletionResult", DeletedEntryIdsRef: ref})
	} else {
		e = result.FromMtpTransferResult(api.MtpTransferResult{Kind: "mtpTransferResult", Direction: api.MtpTransferResultDirection(r.input.Direction), TransferredBytes: strconv.FormatUint(total, 10), FailedItemsRef: ref})
	}
	if e != nil {
		return failure(e)
	}
	if e = h.SetResult(ctx, result); e != nil {
		return failure(e)
	}
	if disconnected != nil {
		return disconnected
	}
	if failed > 0 {
		if good > 0 {
			return failure(h.Finish(ctx, "partiallySucceeded", nil))
		}
		return reason(apicore.PreconditionFailed(), "allItemsFailed")
	}
	return nil
}
func (r *runner) ensureDirectory(ctx context.Context, v session, storage, folder string) error {
	parent := ""
	for _, component := range strings.Split(strings.Trim(folder, "/"), "/") {
		if !safeName(component) {
			return apicore.InvalidRequest()
		}
		entries, e := r.s.options.Backend.Entries(ctx, v.dto.DeviceId, storage, parent)
		if e != nil {
			return e
		}
		found := ""
		for _, x := range entries {
			if normalise(x.Name) == normalise(component) {
				if x.Kind != "directory" {
					return reason(apicore.PreconditionFailed(), "directoryNameConflict")
				}
				found = x.EntryId
				break
			}
		}
		if found == "" {
			entry, e := r.s.options.Backend.Mkdir(ctx, v.dto.DeviceId, storage, parent, component)
			if e != nil {
				return e
			}
			found = entry.EntryId
		}
		parent = found
	}
	return nil
}
func (r *runner) download(ctx context.Context, v session, p plannedFile) (string, *api.JobItemResult, error) {
	for _, component := range strings.Split(filepath.ToSlash(p.Destination), "/") {
		if !safeName(component) {
			return "", nil, apicore.InvalidRequest()
		}
	}
	root, e := os.OpenRoot(r.input.Output)
	if e != nil {
		return "", nil, failure(e)
	}
	defer root.Close()
	destination := filepath.FromSlash(p.Destination)
	folder := filepath.Dir(destination)
	if e = root.MkdirAll(folder, 0700); e != nil {
		return "", nil, apicore.PermissionDenied()
	}
	if info, statErr := root.Lstat(destination); statErr == nil {
		if !info.Mode().IsRegular() {
			return "", nil, apicore.PermissionDenied()
		}
		switch r.input.Duplicate {
		case "skip":
			return "", nil, reason(apicore.PreconditionFailed(), "nameConflict")
		case "rename":
			ext := filepath.Ext(destination)
			stem := strings.TrimSuffix(destination, ext)
			for n := 2; ; n++ {
				candidate := fmt.Sprintf("%s (%d)%s", stem, n, ext)
				if _, err := root.Lstat(candidate); errors.Is(err, os.ErrNotExist) {
					destination = candidate
					break
				} else if err != nil {
					return "", nil, failure(err)
				}
			}
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", nil, apicore.PermissionDenied()
	}
	// The backend receives a private staging path, never a path through a grant
	// symlink. Publishing the completed bytes uses the root's directory handle.
	staging, e := os.MkdirTemp("", "mtp-download-")
	if e != nil {
		return "", nil, failure(e)
	}
	defer os.RemoveAll(staging)
	source := filepath.Join(staging, "download")
	if e = r.s.options.Backend.Download(ctx, v.dto.DeviceId, p.Entry, source); e != nil {
		return "", nil, e
	}
	if e = ctx.Err(); e != nil {
		return "", nil, e
	}
	asset, size, e := fileAsset(source)
	if e != nil {
		return "", nil, failure(e)
	}
	name, e := r.s.token(".mtp-")
	if e != nil {
		return "", nil, e
	}
	temporary := filepath.Join(folder, name)
	out, e := root.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return "", nil, failure(e)
	}
	defer root.Remove(temporary)
	in, e := os.Open(source)
	if e != nil {
		out.Close()
		return "", nil, failure(e)
	}
	_, copyErr := io.Copy(out, in)
	in.Close()
	closeErr := out.Close()
	if copyErr != nil {
		return "", nil, failure(copyErr)
	}
	if closeErr != nil {
		return "", nil, failure(closeErr)
	}
	if e = ctx.Err(); e != nil {
		return "", nil, e
	}
	if r.input.Duplicate == "overwrite" {
		e = root.Rename(temporary, destination)
	} else {
		// Link is exclusive: a concurrently created destination is preserved.
		e = root.Link(temporary, destination)
	}
	if e != nil {
		return "", nil, failure(e)
	}
	return filepath.Join(r.input.Output, destination), union(api.TransferItemResult{Kind: "transferItemResult", AssetId: asset, ByteSize: size}), nil
}

// Each batch (at most 200 items) has one optimistic commit containing the page,
// definition, job, ChangeLog and receipt. Cancellation competes on the same
// revision and running-state check as jobs.Service.
func (r *runner) commitItems(ctx context.Context, start int, items []api.JobItem) error {
	if len(items) > 200 {
		return apicore.InvalidRequest()
	}
	for _, v := range items {
		if e := r.s.validate("JobItem", v); e != nil {
			return e
		}
	}
	key := fmt.Sprintf("mtp:batch:%s:%020d", r.id, start)
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := r.s.snapshot(ctx)
		if e != nil {
			return e
		}
		if _, ok := snap.Receipt(key); ok {
			e = snap.Err()
			snap.Close()
			return failure(e)
		}
		record, ok := snap.Job(r.id)
		var j api.Job
		var def api.JobDefinition
		b, has := snap.Get(storage.JobDefinitions, r.id)
		if !ok || !has || json.Unmarshal(record.Value, &j) != nil || json.Unmarshal(b, &def) != nil {
			snap.Close()
			return apicore.InternalError()
		}
		if j.Status != "running" {
			snap.Close()
			return apicore.Cancelled()
		}
		rev := snap.Revision()
		readErr := snap.Err()
		snap.Close()
		if readErr != nil {
			return failure(readErr)
		}
		revision, e := next(rev)
		if e != nil {
			return e
		}
		j.Revision, e = next(j.Revision)
		if e != nil {
			return e
		}
		pageID := fmt.Sprintf("%s/%020d", r.id, def.ItemPages)
		page := api.JobItemPage{Items: items, Revision: j.Revision, SnapshotCursor: pageID, EventWatermark: revision}
		def.ItemPages++
		if r.input.Direction != "" {
			total := len(r.input.Files)
			progress := api.MtpTransferProgress{Kind: "mtpTransferProgress", JobId: r.id, Stage: "transferring", Direction: api.MtpTransferProgressDirection(r.input.Direction), ItemsDone: start + len(items), ItemsTotal: &total}
			if r.kind == "mtpPlanningResult" {
				progress.Stage = "preparing"
			}
			var payload api.JobProgressPayload
			if e = payload.FromMtpTransferProgress(progress); e != nil {
				return failure(e)
			}
			def.Progress = &payload
			def.ProgressRevision, e = next(def.ProgressRevision)
			if e != nil {
				return e
			}
		}
		j.ItemsPageRef = &api.PageRef{Resource: "/jobs/" + r.id + "/items", Cursor: r.id, SnapshotRevision: j.Revision}
		j.Progress = api.JobProgress{Stage: "transferring", ItemsDone: start + len(items)}
		if e = r.s.validate("JobItemPage", page); e != nil {
			return e
		}
		if e = r.s.validate("Job", j); e != nil {
			return e
		}
		if e = r.s.validate("JobDefinition", def); e != nil {
			return e
		}
		q := repository.CommitRequest{ExpectedRevision: rev, Jobs: []repository.JobRecord{{ID: r.id, Value: raw(j)}}, Receipts: []repository.Receipt{{Key: key, Response: raw(map[string]int{"count": len(items)})}}}
		for _, v := range []repository.EntityChange{{Collection: storage.JobItems, ID: pageID, Value: raw(page)}, {Collection: storage.JobDefinitions, ID: r.id, Value: raw(def)}} {
			q.Entities = append(q.Entities, v)
			q.ChangeLog = append(q.ChangeLog, repository.ChangeLogEntry{Collection: v.Collection, ID: v.ID, Value: v.Value})
		}
		_, e = r.s.options.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return failure(e)
	}
	return apicore.ResourceBusy()
}

package loudnessjobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type runner struct {
	s       *Service
	id      string
	caller  application.Caller
	targets []target
	grants  []api.GrantId // expanded at the start of Run into targets
	metric  string
	normal  *api.NormalisationCreate
	output  string
	base    string
	preview bool // previewNormalisation: plan every item, write nothing
}

func (r *runner) Run(ctx context.Context, h jobs.JobHandle) error {
	r.s.filesMu.Lock()
	defer r.s.filesMu.Unlock()
	if len(r.grants) > 0 {
		grantTargets, e := r.expandGrants(ctx)
		if e != nil {
			return e
		}
		r.targets = append(r.targets, grantTargets...)
	}
	r.base = grantBase(r.targets)
	failed := 0
	var failure *api.ApiError
	for start := 0; start < len(r.targets); start += 200 {
		if ctx.Err() != nil {
			return apicore.Cancelled()
		}
		snap, e := r.s.options.Repository.Snapshot(ctx)
		if e != nil {
			return publicError(e)
		}
		batch := make([]prepared, 0, min(200, len(r.targets)-start))
		for _, t := range r.targets[start:min(start+200, len(r.targets))] {
			if ctx.Err() != nil {
				break
			}
			batch = append(batch, r.prepare(ctx, snap, t))
		}
		readErr := snap.Err()
		snap.Close()
		if readErr != nil {
			for i := range batch {
				batch[i].cleanup()
			}
			return publicError(readErr)
		}
		if ctx.Err() != nil {
			for i := range batch {
				batch[i].cleanup()
			}
			return apicore.Cancelled()
		}
		bad, e := r.commitBatch(ctx, start, batch)
		for i := range batch {
			batch[i].cleanup()
		}
		if e != nil {
			return publicError(e)
		}
		failed += bad
		for i := range batch {
			if failure == nil && batch[i].err != nil {
				var a *apicore.APIError
				if errors.As(batch[i].err, &a) {
					dto := a.ErrorDTO()
					failure = &dto
				}
			}
		}
	}
	snap, e := r.s.options.Repository.Snapshot(ctx)
	if e != nil {
		return publicError(e)
	}
	record, ok := snap.Job(r.id)
	var durable api.Job
	decodeErr := json.Unmarshal(record.Value, &durable)
	readErr := snap.Err()
	snap.Close()
	if !ok || decodeErr != nil || readErr != nil {
		return apicore.InternalError()
	}
	ref := api.PageRef{Resource: "/jobs/" + r.id + "/items", Cursor: r.id, SnapshotRevision: durable.Revision}
	if durable.ItemsPageRef != nil {
		ref = *durable.ItemsPageRef
	}
	// SetResult and Finish each advance the Job revision once. Result refs
	// address the terminal snapshot, rather than an already stale item page.
	finalRevision, e := next(durable.Revision)
	if e != nil {
		return e
	}
	finalRevision, e = next(finalRevision)
	if e != nil {
		return e
	}
	ref.SnapshotRevision = finalRevision
	var result api.JobResult
	if r.normal == nil {
		if e := result.FromLoudnessAnalysisResult(api.LoudnessAnalysisResult{Kind: "loudnessAnalysisResult", MeasurementsPageRef: ref}); e != nil {
			return apicore.InternalError()
		}
	} else if r.preview {
		if e := result.FromNormalisationPreviewResult(api.NormalisationPreviewResult{Kind: "normalisationPreviewResult", ItemsRef: ref}); e != nil {
			return apicore.InternalError()
		}
	} else {
		if e := result.FromNormalisationResult(api.NormalisationResult{Kind: "normalisationResult", UpdatedTracksRef: ref, FailedItemsRef: ref}); e != nil {
			return apicore.InternalError()
		}
	}
	if e := h.SetResult(ctx, result); e != nil {
		return publicError(e)
	}
	status := api.JobStatus("succeeded")
	if failed > 0 {
		status = "partiallySucceeded"
		if failed == len(r.targets) {
			status = "failed"
		}
	}
	if status != "failed" {
		failure = nil
	} else if failure == nil {
		dto := apicore.PreconditionFailed().ErrorDTO()
		failure = &dto
	}
	return publicError(h.Finish(ctx, status, failure))
}
func (r *runner) commitBatch(ctx context.Context, start int, batch []prepared) (int, error) {
	// Install only after checking the durable running state. Any unsuccessful
	// commit, including cancellation's revision conflict, restores original bytes.
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := r.s.options.Repository.Snapshot(ctx)
		if e != nil {
			return 0, e
		}
		commit, bad, e := r.prepareCommit(snap, start, batch)
		readErr := snap.Err()
		snap.Close()
		if e != nil {
			return 0, e
		}
		if readErr != nil {
			return 0, readErr
		}
		if ctx.Err() != nil {
			return 0, apicore.Cancelled()
		}
		installFailure := false
		for i := range batch {
			p := &batch[i]
			if p.err == nil && p.temp != "" {
				if e = p.install(); e != nil {
					p.err = publicError(e)
					installFailure = true
				}
			}
		}
		// Installation failures become failed items; reconstruct the same atomic page.
		if installFailure {
			for i := range batch {
				if e = batch[i].rollback(); e != nil {
					return 0, e
				}
			}
			for i := range batch {
				if batch[i].stash != "" && batch[i].err == nil {
					if e = restoreLink(batch[i].path, batch[i].stash); e != nil {
						return 0, e
					}
				}
			}
			attempt--
			continue
		}
		_, e = r.s.options.Repository.Commit(ctx, commit)
		if e == nil {
			return bad, nil
		}
		var rollbackErr error
		for i := len(batch) - 1; i >= 0; i-- {
			rollbackErr = errors.Join(rollbackErr, batch[i].rollback())
		}
		if rollbackErr != nil {
			return 0, rollbackErr
		}
		if !errors.Is(e, repository.ErrRevisionConflict) {
			return 0, e
		}
		// The stash was renamed back during rollback. Recreate its hard link for retry.
		for i := range batch {
			if batch[i].stash != "" && batch[i].err == nil {
				if e = restoreLink(batch[i].path, batch[i].stash); e != nil {
					return 0, e
				}
			}
		}
	}
	return 0, apicore.ResourceBusy()
}
func (r *runner) prepareCommit(snap repository.Snapshot, start int, batch []prepared) (repository.CommitRequest, int, error) {
	commit := repository.CommitRequest{ExpectedRevision: snap.Revision()}
	record, ok := snap.Job(r.id)
	var j api.Job
	if !ok || json.Unmarshal(record.Value, &j) != nil {
		return commit, 0, apicore.InternalError()
	}
	if j.Status != "running" {
		return commit, 0, apicore.Cancelled()
	}
	def, e := read[api.JobDefinition](snap, storage.JobDefinitions, r.id)
	if e != nil {
		return commit, 0, e
	}
	rev, e := next(snap.Revision())
	if e != nil {
		return commit, 0, e
	}
	jrev, e := next(j.Revision)
	if e != nil {
		return commit, 0, e
	}
	key := fmt.Sprintf("loudness:batch:%s:%020d", r.id, start)
	if _, ok := snap.Receipt(key); ok {
		return commit, 0, apicore.PreconditionFailed()
	}
	items := make([]api.JobItem, 0, len(batch))
	bad := 0
	tracks := map[string]api.Track{}
	assets := map[string]api.Asset{}
	locators := map[string]api.FileLocator{}
	for i := range batch {
		p := &batch[i]
		item := api.JobItem{ItemId: fmt.Sprintf("loudness_%020d", start+i), Status: "succeeded"}
		e = p.err
		var tr api.Track
		if e == nil && p.grantID == "" {
			tr, e = read[api.Track](snap, storage.Tracks, p.id)
			if e == nil {
				var loc api.FileLocator
				loc, e = read[api.FileLocator](snap, storage.FileLocators, p.id)
				if e == nil {
					resolved, err := resolvedPath(loc.Path)
					if err != nil || resolved != p.path {
						e = apicore.PreconditionFailed()
					}
				}
			}
		}
		if e == nil {
			current, _, err := fileHash(p.path)
			if err != nil || current != p.originalHash {
				e = apicore.PreconditionFailed()
			}
		}
		if e != nil {
			p.err = publicError(e)
			a := p.err.(*apicore.APIError).ErrorDTO()
			item.Status = "failed"
			item.Error = &a
			bad++
			if r.normal != nil {
				// Failed normalisation items keep their identity, so a client can name them.
				result, e := r.itemResultFor(p)
				if e != nil {
					return commit, 0, e
				}
				item.Result = &result
			}
			items = append(items, item)
			continue
		}
		if prior, ok := tracks[p.id]; ok {
			tr = prior
		}
		result := api.JobItemResult{}
		if r.normal == nil {
			values := []api.LoudnessMeasurement{}
			if tr.Loudness != nil {
				for _, m := range *tr.Loudness {
					if m.Metric != p.measurement.Metric && m.AssetHash == p.originalHash {
						values = append(values, m)
					}
				}
			}
			values = append(values, *p.measurement)
			tr.Loudness = &values
			tr.Revision = rev
			tracks[p.id] = tr
			if e = result.FromLoudnessAnalysisItemResult(api.LoudnessAnalysisItemResult{Kind: "loudnessAnalysisItemResult", Measurement: *p.measurement}); e != nil {
				return commit, 0, e
			}
		} else {
			// Grant items have no Track or Asset to update, and a preview writes nothing.
			if p.grantID == "" && !r.preview {
				assetID := "ast_" + p.newHash[:32]
				assets[assetID] = api.Asset{AssetId: assetID, ByteSize: strconv.FormatInt(p.size, 10), ContentType: contentType(p.extension), Sha256: p.newHash}
				if r.normal.OutputMode == "overwrite" {
					tr.Loudness = nil
					tr.Revision = rev
					tr.Availability.AssetId = &assetID
					tr.Availability.Revision = rev
					tracks[p.id] = tr
					locators[p.id] = api.FileLocator{Path: p.path}
				}
			}
			if result, e = r.itemResultFor(p); e != nil {
				return commit, 0, e
			}
		}
		item.Result = &result
		items = append(items, item)
	}
	for id, tr := range tracks {
		add(&commit, entity(storage.Tracks, id, tr))
	}
	for id, a := range assets {
		add(&commit, entity(storage.Assets, id, a))
	}
	for id, l := range locators {
		add(&commit, entity(storage.FileLocators, id, l))
	}
	// Each distinct measurement is cached once per commit, whatever the outcome of its item.
	cached := map[string]bool{}
	for i := range batch {
		for _, w := range batch[i].fresh {
			if !cached[w.key] {
				cached[w.key] = true
				add(&commit, entity(storage.LoudnessMeasurementCache, w.key, w.value))
			}
		}
	}
	pageID := fmt.Sprintf("%s/%020d", r.id, def.ItemPages)
	page := api.JobItemPage{Items: items, Revision: jrev, SnapshotCursor: pageID, EventWatermark: rev}
	add(&commit, entity(storage.JobItems, pageID, page))
	def.ItemPages++
	add(&commit, entity(storage.JobDefinitions, r.id, def))
	j.Revision = jrev
	j.ItemsPageRef = &api.PageRef{Resource: "/jobs/" + r.id + "/items", Cursor: r.id, SnapshotRevision: jrev}
	total := len(r.targets)
	j.Progress = api.JobProgress{Stage: "writing", ItemsDone: start + len(batch), ItemsTotal: &total}
	commit.Jobs = []repository.JobRecord{{ID: r.id, Value: jsonBytes(j)}}
	commit.ChangeLog = append(commit.ChangeLog, repository.ChangeLogEntry{Collection: "jobs", ID: r.id, Value: jsonBytes(j)})
	commit.Receipts = []repository.Receipt{{Key: key, Response: jsonBytes(map[string]int{"items": len(batch), "failed": bad})}}
	return commit, bad, nil
}

// itemResultFor builds the item result for the job kind: a preview item or a normalisation item.
func (r *runner) itemResultFor(p *prepared) (api.JobItemResult, error) {
	result := api.JobItemResult{}
	var e error
	if r.preview {
		e = result.FromNormalisationPreviewItemResult(r.previewResult(p))
	} else {
		e = result.FromNormalisationItemResult(r.itemResult(p))
	}
	return result, e
}

// outputPathOf is the path normaliseAudio writes, or the source path when none
// was planned (and for overwrite).
func (r *runner) outputPathOf(p *prepared) string {
	if p.dest == "" || r.normal.OutputMode == "overwrite" {
		return p.source
	}
	return p.dest
}

// identify sets the trackId or grantId of an item.
func identify(p *prepared) (*api.TrackId, *api.GrantId) {
	if p.grantID != "" {
		grant := api.GrantId(p.grantID)
		return nil, &grant
	}
	track := api.TrackId(p.id)
	return &track, nil
}

// itemResult describes a normalisation item.
func (r *runner) itemResult(p *prepared) api.NormalisationItemResult {
	out := api.NormalisationItemResult{Kind: "normalisationItemResult", GainDb: p.gain, SourcePath: p.source, OutputPath: r.outputPathOf(p)}
	out.TrackId, out.GrantId = identify(p)
	return out
}

// previewResult describes what normaliseAudio would do to an item. Gains are
// zero and clips is false for an item that failed before planning finished.
func (r *runner) previewResult(p *prepared) api.NormalisationPreviewItemResult {
	out := api.NormalisationPreviewItemResult{Kind: "normalisationPreviewItemResult", SourcePath: p.source, OutputPath: r.outputPathOf(p), PlannedGainDb: p.plannedGain, AppliedGainDb: p.gain, MeasuredValue: p.measured, TruePeakDbtp: p.truePeak}
	out.TrackId, out.GrantId = identify(p)
	out.Clips = p.truePeak != nil && lossless(r.normal.Profile, p.extension) && *p.truePeak+p.plannedGain > 0
	out.ReencodesLossy = r.normal.OutputMode == "overwrite" && lossyCodec(outputCodec(r.normal.Profile, p.extension))
	return out
}

// contentType describes an asset by its output extension.
func contentType(extension string) string {
	switch extension {
	case ".flac":
		return "audio/flac"
	case ".wav":
		return "audio/wav"
	case ".mp3":
		return "audio/mpeg"
	case ".ogg":
		return "audio/ogg"
	default:
		return "audio/mp4"
	}
}

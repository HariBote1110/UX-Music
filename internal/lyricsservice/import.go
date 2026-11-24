package lyricsservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/lyrics"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type importInput struct {
	RequestKey string                  `json:"requestKey"`
	InputHash  string                  `json:"inputHash"`
	Request    api.ImportLyricsRequest `json:"request"`
}

func (s *Service) ImportLyrics(ctx context.Context, c application.Caller, q api.ImportLyricsRequest) (api.Job, error) {
	if c.RequestID == "" {
		return api.Job{}, apicore.InvalidRequest()
	}
	if e := s.validate("ImportLyricsRequest", q); e != nil {
		return api.Job{}, e
	}
	if q.Body.GrantIds != nil && len(*q.Body.GrantIds) > 0 && c.Principal.Kind != apicore.Local {
		return api.Job{}, apicore.PermissionDenied()
	}
	if s.options.Jobs == nil || s.options.Files == nil {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	raw, _ := json.Marshal(q)
	key := receiptKey(c, "importLyrics")
	hash := digest(raw)
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return api.Job{}, publicError(e)
		}
		if receipt, ok := snap.Receipt(key); ok {
			var saved mutationReceipt
			if json.Unmarshal(receipt.Response, &saved) != nil {
				snap.Close()
				return api.Job{}, apicore.InternalError()
			}
			if saved.InputHash != hash {
				snap.Close()
				return api.Job{}, apicore.PreconditionFailed()
			}
			for after := ""; ; {
				rows, more := snap.List(storage.JobDefinitions, repository.ListOptions{After: after, Limit: 200})
				for _, row := range rows {
					var d api.JobDefinition
					if json.Unmarshal(row.Value, &d) != nil {
						snap.Close()
						return api.Job{}, apicore.InternalError()
					}
					var input importInput
					if json.Unmarshal(mustMarshal(d.Input), &input) == nil && input.RequestKey == key {
						record, ok := snap.Job(d.JobId)
						var j api.Job
						if !ok || json.Unmarshal(record.Value, &j) != nil || snap.Err() != nil {
							snap.Close()
							return api.Job{}, apicore.InternalError()
						}
						// The accept commit is durable before Start runs, so a Start
						// failure or a crash in between strands the job in queued and
						// this replay is the only path that ever sees it again. Start
						// refuses jobs that are not queued, so retrying it here cannot
						// double-run a live job. The runner caller is rebuilt the same
						// way the acceptance path builds it.
						restart := j.Status == "queued"
						runnerCaller := c
						if restart {
							if runnerCaller.Principal.Kind == apicore.Local {
								var identity api.LocalIdentity
								if b, ok := snap.Get(storage.LocalIdentity, storage.SingletonID); ok && json.Unmarshal(b, &identity) == nil {
									runnerCaller.Principal.DeviceID = identity.DeviceId
								}
							}
							scopes := apicore.ScopeSet{}
							for scope := range runnerCaller.Principal.Scopes {
								scopes[scope] = struct{}{}
							}
							runnerCaller.Principal.Scopes = scopes
						}
						snap.Close()
						if restart {
							_ = s.options.Jobs.Start(j.JobId, &importRunner{service: s, caller: runnerCaller, request: input.Request, id: j.JobId})
						}
						return api.Job{JobId: j.JobId, OperationId: j.OperationId, OwnerDeviceId: j.OwnerDeviceId, Status: "queued", Revision: "1", Progress: api.JobProgress{Stage: "queued"}, ResumeCapability: j.ResumeCapability, ResultKind: j.ResultKind}, nil
					}
				}
				if snap.Err() != nil || more == "" {
					snap.Close()
					return api.Job{}, apicore.InternalError()
				}
				after = more
			}
		}
		owner := c.Principal
		if owner.Kind == apicore.Local {
			var identity api.LocalIdentity
			b, ok := snap.Get(storage.LocalIdentity, storage.SingletonID)
			if !ok {
				snap.Close()
				return api.Job{}, apicore.DependencyUnavailable()
			}
			if json.Unmarshal(b, &identity) != nil || s.validate("LocalIdentity", identity) != nil {
				snap.Close()
				return api.Job{}, apicore.InternalError()
			}
			owner.DeviceID = identity.DeviceId
		}
		revision := snap.Revision()
		e = snap.Err()
		snap.Close()
		if e != nil {
			return api.Job{}, publicError(e)
		}
		var owned api.ImportLyricsRequest
		if json.Unmarshal(raw, &owned) != nil {
			return api.Job{}, apicore.InternalError()
		}
		j, e := s.options.Jobs.AcceptInCommit(ctx, jobs.AcceptRequest{OperationID: "importLyrics", Owner: owner, Input: mustMarshal(importInput{key, hash, owned}), ResultKind: "lyricsImportResult"}, jobs.CommitExtras{ExpectedRevision: &revision, Receipt: &repository.Receipt{Key: key, Response: mustMarshal(mutationReceipt{InputHash: hash})}})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			return j, publicError(e)
		}
		c.Principal = owner
		scopes := apicore.ScopeSet{}
		for scope := range owner.Scopes {
			scopes[scope] = struct{}{}
		}
		c.Principal.Scopes = scopes
		e = s.options.Jobs.Start(j.JobId, &importRunner{service: s, caller: c, request: owned, id: j.JobId})
		return j, publicError(e)
	}
	return api.Job{}, apicore.ResourceBusy()
}
func mustMarshal(v any) []byte { b, _ := json.Marshal(v); return b }

type importSource struct{ kind, id, track string }
type preparedFile struct {
	source importSource
	file   ImportFile
	cues   []api.LyricsCue
	format string
	err    error
}
type importRunner struct {
	service *Service
	caller  application.Caller
	request api.ImportLyricsRequest
	id      string
}

func (r *importRunner) Run(ctx context.Context, h jobs.JobHandle) error {
	sources := make([]importSource, 0, len(r.request.Body.Mappings))
	for _, m := range r.request.Body.Mappings {
		sources = append(sources, importSource{kind: "upload", id: m.UploadId, track: m.TrackId})
	}
	if ids := r.request.Body.GrantIds; ids != nil {
		for _, id := range *ids {
			sources = append(sources, importSource{kind: "grant", id: id})
		}
	}
	imported, failed := 0, 0
	for start := 0; start < len(sources); start += 200 {
		if ctx.Err() != nil {
			return apicore.Cancelled()
		}
		end := min(start+200, len(sources))
		batch := make([]preparedFile, 0, end-start)
		for _, source := range sources[start:end] {
			file, e := r.service.options.Files.Read(ctx, r.caller, source.kind, source.id)
			format := ""
			var cues []api.LyricsCue
			if e == nil {
				format = strings.TrimPrefix(strings.ToLower(filepath.Ext(file.Name)), ".")
				if format == "txt" {
					format = "plain"
				}
				cues, e = parse(format, string(file.Text))
			}
			batch = append(batch, preparedFile{source: source, file: file, format: format, cues: cues, err: publicError(e)})
		}
		if ctx.Err() != nil {
			return apicore.Cancelled()
		}
		good, bad, e := r.commitBatch(ctx, start, batch)
		if e != nil {
			return e
		}
		imported += good
		failed += bad
	}
	var result api.JobResult
	if e := result.FromLyricsImportResult(api.LyricsImportResult{Kind: "lyricsImportResult", ImportedCount: imported, FailedCount: failed}); e != nil {
		return apicore.InternalError()
	}
	if e := h.SetResult(ctx, result); e != nil {
		return publicError(e)
	}
	status := api.JobStatus("succeeded")
	if failed > 0 {
		status = "partiallySucceeded"
	}
	return publicError(h.Finish(ctx, status, nil))
}
func itemError(item *api.JobItem, status api.JobItemStatus, e error) {
	item.Status = status
	var a *apicore.APIError
	if !errors.As(e, &a) {
		a = apicore.InternalError()
	}
	v := a.ErrorDTO()
	item.Error = &v
}
func nameStem(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	name = filepath.Base(name)
	return strings.TrimSuffix(name, filepath.Ext(name))
}
func legacyName(name string) string {
	return lyrics.SanitizeFileName(strings.ReplaceAll(strings.TrimSpace(name), "_", " "))
}
func (r *importRunner) match(snap repository.Snapshot, file ImportFile) (string, bool, error) {
	stem := nameStem(file.Name)
	translation := strings.HasSuffix(strings.ToLower(stem), ".ja")
	if translation {
		stem = stem[:len(stem)-3]
	}
	// The legacy resolver checks the file stem first, then the track title.
	// Ambiguous matches are skipped instead of selecting an arbitrary track.
	target := legacyName(stem)
	matches := map[string]bool{}
	after := ""
	for {
		entities, next := snap.List(storage.Tracks, repository.ListOptions{After: after, Limit: 200})
		for _, entity := range entities {
			var track api.Track
			if json.Unmarshal(entity.Value, &track) != nil {
				return "", translation, apicore.InternalError()
			}
			candidates := []string{strings.TrimSpace(track.Title)}
			if raw, ok := snap.Get(storage.FileLocators, track.Id); ok {
				var locator api.FileLocator
				if json.Unmarshal(raw, &locator) != nil {
					return "", translation, apicore.InternalError()
				}
				candidates = append([]string{nameStem(locator.Path)}, candidates...)
			}
			for _, candidate := range candidates {
				if candidate != "" && legacyName(candidate) == target {
					matches[track.Id] = true
					break
				}
			}
		}
		if snap.Err() != nil {
			return "", translation, apicore.InternalError()
		}
		if next == "" {
			break
		}
		after = next
	}
	if len(matches) != 1 {
		return "", translation, nil
	}
	for id := range matches {
		return id, translation, nil
	}
	return "", translation, nil
}

// Persist the document changes and corresponding JobItems atomically. Using
// JobHandle.AppendItems separately would race cancellation after the documents
// commit. The generated job records are updated with the same optimistic lock
// used by jobs.Service, while Accept and Start remain owned by that service.
func (r *importRunner) commitBatch(ctx context.Context, start int, batch []preparedFile) (int, int, error) {
	s := r.service
	for {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return 0, 0, publicError(e)
		}
		commit, good, bad, e := r.prepareBatch(snap, start, batch)
		readErr := snap.Err()
		snap.Close()
		if e != nil {
			return 0, 0, publicError(e)
		}
		if readErr != nil {
			return 0, 0, publicError(readErr)
		}
		_, e = s.options.Repository.Commit(ctx, commit)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return good, bad, publicError(e)
	}
}
func (r *importRunner) prepareBatch(snap repository.Snapshot, start int, batch []preparedFile) (repository.CommitRequest, int, int, error) {
	commit := repository.CommitRequest{ExpectedRevision: snap.Revision()}
	record, ok := snap.Job(r.id)
	if !ok {
		return commit, 0, 0, apicore.NotFound()
	}
	var job api.Job
	var def api.JobDefinition
	if json.Unmarshal(record.Value, &job) != nil {
		return commit, 0, 0, apicore.InternalError()
	}
	if job.Status != "running" {
		return commit, 0, 0, apicore.Cancelled()
	}
	raw, ok := snap.Get(storage.JobDefinitions, r.id)
	if !ok || json.Unmarshal(raw, &def) != nil {
		return commit, 0, 0, apicore.InternalError()
	}
	receiptID := fmt.Sprintf("lyrics:import:%s:%020d", r.id, start)
	if _, exists := snap.Receipt(receiptID); exists {
		return commit, 0, 0, apicore.PreconditionFailed()
	}
	revision, e := nextRevision(snap.Revision())
	if e != nil {
		return commit, 0, 0, e
	}
	jobRevision, e := nextRevision(job.Revision)
	if e != nil {
		return commit, 0, 0, e
	}
	items := make([]api.JobItem, 0, len(batch))
	documents := map[string]api.LyricsDocument{}
	order := []string{}
	good, bad := 0, 0
	for i, p := range batch {
		item := api.JobItem{ItemId: fmt.Sprintf("lyrics_%020d", start+i), Status: "succeeded"}
		if p.err != nil {
			itemError(&item, "failed", p.err)
			bad++
			items = append(items, item)
			continue
		}
		id := p.source.track
		translation := strings.HasSuffix(strings.ToLower(nameStem(p.file.Name)), ".ja")
		if id == "" {
			id, translation, e = r.match(snap, p.file)
			if e != nil {
				return commit, 0, 0, e
			}
			if id == "" {
				reason := apicore.NotFound()
				reason.Message = "no unique track matches the lyrics file"
				itemError(&item, "skipped", reason)
				items = append(items, item)
				continue
			}
		}
		if _, e = r.service.options.Tracks.Lookup(snap, id); e != nil {
			itemError(&item, "failed", e)
			bad++
			items = append(items, item)
			continue
		}
		d, exists := documents[id]
		if !exists {
			d, e = readDocument(snap, id)
			if e != nil {
				return commit, 0, 0, e
			}
		}
		text := string(p.file.Text)
		if translation {
			d.Translation = &text
			// Only .ja.lrc is timed; every other translation file is positional text.
			translationFormat := api.LyricsDocumentTranslationFormat("plain")
			if p.format == "lrc" {
				translationFormat = "lrc"
			}
			d.TranslationFormat = &translationFormat
		} else {
			format := api.LyricsDocumentFormat(p.format)
			d.Format = &format
			d.Text = &text
			d.Cues = p.cues
			d.Available = text != ""
		}
		d.Revision = revision
		if !exists {
			order = append(order, id)
		}
		documents[id] = d
		good++
		items = append(items, item)
	}
	changes := []repository.EntityChange{}
	for _, id := range order {
		value, e := json.Marshal(documents[id])
		if e != nil {
			return commit, 0, 0, e
		}
		changes = append(changes, repository.EntityChange{Collection: storage.Lyrics, ID: id, Value: value})
	}
	pageID := fmt.Sprintf("%s/%020d", r.id, def.ItemPages)
	page := api.JobItemPage{Items: items, Revision: jobRevision, SnapshotCursor: pageID, EventWatermark: revision}
	raw, e = json.Marshal(page)
	if e != nil {
		return commit, 0, 0, e
	}
	changes = append(changes, repository.EntityChange{Collection: storage.JobItems, ID: pageID, Value: raw})
	def.ItemPages++
	raw, e = json.Marshal(def)
	if e != nil {
		return commit, 0, 0, e
	}
	changes = append(changes, repository.EntityChange{Collection: storage.JobDefinitions, ID: r.id, Value: raw})
	job.Revision = jobRevision
	job.ItemsPageRef = &api.PageRef{Resource: "/jobs/" + r.id + "/items", Cursor: r.id, SnapshotRevision: jobRevision}
	job.Progress = api.JobProgress{Stage: "writing", ItemsDone: start + len(batch)}
	raw, e = json.Marshal(job)
	if e != nil {
		return commit, 0, 0, e
	}
	commit.Jobs = []repository.JobRecord{{ID: r.id, Value: raw}}
	response, _ := json.Marshal(map[string]int{"importedCount": good, "failedCount": bad, "itemCount": len(batch)})
	commit.Receipts = []repository.Receipt{{Key: receiptID, Response: response}}
	addChanges(&commit, changes)
	return commit, good, bad, nil
}

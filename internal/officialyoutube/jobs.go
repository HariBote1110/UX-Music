package officialyoutube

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
	s                   *Service
	c                   application.Caller
	id, video, playlist string
	request             api.ImportYouTubePlaylistRequest
	preference          []string
}

func (s *Service) ResolveYouTube(ctx context.Context, c application.Caller, q api.ResolveYouTubeRequest) (api.Job, error) {
	if e := s.validate("ResolveYouTubeRequest", q); e != nil {
		return api.Job{}, e
	}
	id, e := ParseVideoID(q.Body.Url)
	if e != nil {
		return api.Job{}, e
	}
	r := &runner{s: s, c: c, video: id}
	if q.Body.CaptionPreference != nil {
		r.preference = append([]string{}, (*q.Body.CaptionPreference)...)
	}
	return s.accept(ctx, c, "resolveYouTube", "youTubeResolutionResult", q, r)
}
func (s *Service) ImportYouTubePlaylist(ctx context.Context, c application.Caller, q api.ImportYouTubePlaylistRequest) (api.Job, error) {
	if e := s.validate("ImportYouTubePlaylistRequest", q); e != nil {
		return api.Job{}, e
	}
	id, e := ParsePlaylistID(q.Body.Url)
	if e != nil {
		return api.Job{}, e
	}
	owned := q
	if q.Body.PlaylistId != nil {
		owned.Body.PlaylistId = ptr(*q.Body.PlaylistId)
	}
	return s.accept(ctx, c, "importYouTubePlaylist", "youTubePlaylistImportResult", q, &runner{s: s, c: c, playlist: id, request: owned})
}
func (s *Service) accept(ctx context.Context, c application.Caller, op, kind string, input any, r *runner) (api.Job, error) {
	if c.RequestID == "" {
		return api.Job{}, apicore.InvalidRequest()
	}
	if s.options.Jobs == nil {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	key := "officialyoutube:" + digest([]string{subject(c), op, c.RequestID})
	hash := digest(input)
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return api.Job{}, failure(e)
		}
		if stored, ok := snap.Receipt(key); ok {
			var saved receipt
			if json.Unmarshal(stored.Response, &saved) != nil {
				snap.Close()
				return api.Job{}, apicore.InternalError()
			}
			if saved.Hash != hash {
				snap.Close()
				return api.Job{}, apicore.PreconditionFailed()
			}
			for after := ""; ; {
				rows, next := snap.List(storage.JobDefinitions, repository.ListOptions{After: after, Limit: 200})
				for _, row := range rows {
					var d api.JobDefinition
					if json.Unmarshal(row.Value, &d) != nil {
						snap.Close()
						return api.Job{}, apicore.InternalError()
					}
					var v struct {
						ReceiptKey string `json:"receiptKey"`
					}
					_ = json.Unmarshal(raw(d.Input), &v)
					if v.ReceiptKey == key {
						record, ok := snap.Job(d.JobId)
						var j api.Job
						if !ok || json.Unmarshal(record.Value, &j) != nil || snap.Err() != nil {
							snap.Close()
							return j, apicore.InternalError()
						}
						snap.Close()
						// The accept commit is durable before Start runs, so a Start
						// failure or a crash in between strands the job in queued and
						// this replay is the only path that ever sees it again. Start
						// refuses jobs that are not queued, so retrying it here cannot
						// double-run a live job. The stored input hash already proved
						// this caller's request is the accepted one.
						r.id = j.JobId
						r.c.Principal.Scopes = apicore.ScopeSet{}
						for scope := range c.Principal.Scopes {
							r.c.Principal.Scopes[scope] = struct{}{}
						}
						_ = s.options.Jobs.Start(j.JobId, r)
						return j, nil
					}
				}
				if next == "" {
					break
				}
				after = next
			}
			snap.Close()
			return api.Job{}, apicore.InternalError()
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
		rev := snap.Revision()
		e = snap.Err()
		snap.Close()
		if e != nil {
			return api.Job{}, failure(e)
		}
		payload := raw(map[string]any{"receiptKey": key, "request": input})
		j, e := s.options.Jobs.AcceptInCommit(ctx, jobs.AcceptRequest{OperationID: op, Owner: owner, Input: payload, ResultKind: kind}, jobs.CommitExtras{ExpectedRevision: &rev, Receipt: &repository.Receipt{Key: key, Response: raw(receipt{Hash: hash})}})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			return j, failure(e)
		}
		r.id = j.JobId
		r.c.Principal.Scopes = apicore.ScopeSet{}
		for k := range c.Principal.Scopes {
			r.c.Principal.Scopes[k] = struct{}{}
		}
		e = s.options.Jobs.Start(j.JobId, r)
		return j, failure(e)
	}
	return api.Job{}, apicore.ResourceBusy()
}
func (r *runner) Run(ctx context.Context, h jobs.JobHandle) error {
	if r.video != "" {
		m, e := r.s.options.Provider.Video(ctx, r.video)
		if e != nil {
			return failure(e)
		}
		m = normaliseResult(r.video, m)
		if len(r.preference) > 0 && m.CaptionTracks != nil {
			ordered := []api.YouTubeCaptionTrack{}
			used := map[string]bool{}
			for _, wanted := range r.preference {
				for _, caption := range *m.CaptionTracks {
					if (caption.CaptionId == wanted || caption.LanguageCode == wanted) && !used[caption.CaptionId] {
						ordered = append(ordered, caption)
						used[caption.CaptionId] = true
					}
				}
			}
			for _, caption := range *m.CaptionTracks {
				if !used[caption.CaptionId] {
					ordered = append(ordered, caption)
					used[caption.CaptionId] = true
				}
			}
			m.CaptionTracks = &ordered
		}
		if r.s.validate("YouTubeResolutionResult", m) != nil {
			return apicore.DependencyUnavailable()
		}
		item := api.JobItem{ItemId: "youtube_00000000000000000000", Status: "succeeded"}
		if _, e = r.commitBatch(ctx, 0, []api.JobItem{item}, nil); e != nil {
			return e
		}
		var result api.JobResult
		_ = result.FromYouTubeResolutionResult(m)
		return failure(h.SetResult(ctx, result))
	}
	return r.importPlaylist(ctx, h)
}
func (r *runner) importPlaylist(ctx context.Context, h jobs.JobHandle) error {
	p, e := r.s.options.Provider.Playlist(ctx, r.playlist)
	if e != nil {
		return failure(e)
	}
	if r.s.options.Playlists == nil {
		return apicore.DependencyUnavailable()
	}
	if len(p.Items) > 5000 {
		return apicore.PayloadTooLarge()
	}
	// Validate an existing destination before registering any tracks.
	var list api.Playlist
	if r.request.Body.PlaylistId != nil {
		snap, err := r.s.options.Repository.Snapshot(ctx)
		if err != nil {
			return failure(err)
		}
		b, ok := snap.Get(storage.Playlists, *r.request.Body.PlaylistId)
		err = snap.Err()
		snap.Close()
		if err != nil {
			return failure(err)
		}
		if !ok {
			return apicore.NotFound()
		}
		if json.Unmarshal(b, &list) != nil {
			return apicore.InternalError()
		}
	}
	ids := []string{}
	seen := map[string]bool{}
	skipped := 0
	updated := 0
	for start := 0; start < len(p.Items); start += 200 {
		end := min(start+200, len(p.Items))
		items := []api.JobItem{}
		prepared := []PlaylistVideo{}
		for i, v := range p.Items[start:end] {
			reason := v.SkipReason
			if !videoPattern.MatchString(v.VideoID) {
				reason = "unavailable"
			}
			if seen[v.VideoID] && reason == "" {
				reason = "duplicate"
			}
			seen[v.VideoID] = true
			status := api.JobItemStatus("succeeded")
			if reason != "" {
				status = "skipped"
			} else {
				prepared = append(prepared, v)
			}
			var result api.JobItemResult
			itemResult := api.YouTubeImportItemResult{Kind: "youTubeImportItemResult", VideoId: v.VideoID, SkipReason: reason}
			if v.Metadata != nil {
				title := v.Metadata.Title
				itemResult.Title = &title
			}
			_ = result.FromYouTubeImportItemResult(itemResult)
			items = append(items, api.JobItem{ItemId: fmt.Sprintf("youtube_%020d", start+i), Status: status, Result: &result})
		}
		batch, err := r.commitBatch(ctx, start, items, prepared)
		if err != nil {
			return err
		}
		ids = append(ids, batch.TrackIDs...)
		skipped += batch.Skipped
		updated += batch.Updated
	}
	if e = ctx.Err(); e != nil {
		return failure(e)
	}
	c := r.c
	c.RequestID = r.id + ":playlist:create"
	if r.request.Body.PlaylistId == nil {
		list, e = r.s.options.Playlists.CreatePlaylist(ctx, c, api.CreatePlaylistRequest{Body: api.PlaylistCreate{Title: p.Title}})
		if e != nil {
			return failure(e)
		}
	}

	for start := 0; start < len(ids); start += 200 {
		if ctx.Err() != nil {
			return failure(ctx.Err())
		}
		var source api.QueueSource
		_ = source.FromInlineTrackIds(api.InlineTrackIds{Kind: "inlineTrackIds", TrackIds: ids[start:min(start+200, len(ids))]})
		c.RequestID = fmt.Sprintf("%s:playlist:entries:%d", r.id, start)
		list, e = r.s.options.Playlists.AddPlaylistEntries(ctx, c, api.AddPlaylistEntriesRequest{Path: api.AddPlaylistEntriesPath{Id: list.Id}, Body: api.PlaylistEntriesAdd{ExpectedRevision: list.Revision, Source: source}})
		if e != nil {
			return failure(e)
		}
	}
	ref, e := r.resultPageRef(ctx)
	if e != nil {
		return e
	}
	var result api.JobResult
	_ = result.FromYouTubePlaylistImportResult(api.YouTubePlaylistImportResult{Kind: "youTubePlaylistImportResult", ImportedCount: len(ids) - updated, UpdatedCount: updated, SkippedCount: skipped, PlaylistId: list.Id, PlaylistTitle: list.Title, ItemsPageRef: ref})
	if e = h.SetResult(ctx, result); e != nil {
		return failure(e)
	}
	if skipped > 0 {
		return failure(h.Finish(ctx, "partiallySucceeded", nil))
	}
	return nil
}

type batchResult struct {
	TrackIDs []string
	Skipped  int
	// Updated counts videos already registered as tracks; they join the playlist.
	Updated int
}

func (r *runner) commitBatch(ctx context.Context, start int, items []api.JobItem, videos []PlaylistVideo) (batchResult, error) {
	var zero batchResult
	for attempt := 0; attempt < 8; attempt++ {
		if ctx.Err() != nil {
			return zero, failure(ctx.Err())
		}
		snap, e := r.s.options.Repository.Snapshot(ctx)
		if e != nil {
			return zero, failure(e)
		}
		q, out, e := r.prepareBatch(snap, start, items, videos)
		if e == nil {
			e = snap.Err()
		}
		snap.Close()
		if e != nil {
			return zero, failure(e)
		}
		_, e = r.s.options.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return out, failure(e)
	}
	return zero, apicore.ResourceBusy()
}
func (r *runner) prepareBatch(snap repository.Snapshot, start int, items []api.JobItem, videos []PlaylistVideo) (repository.CommitRequest, batchResult, error) {
	out := batchResult{TrackIDs: []string{}}
	items = append([]api.JobItem(nil), items...)
	q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
	record, ok := snap.Job(r.id)
	var j api.Job
	var d api.JobDefinition
	b, has := snap.Get(storage.JobDefinitions, r.id)
	if !ok || !has || json.Unmarshal(record.Value, &j) != nil || json.Unmarshal(b, &d) != nil {
		return q, out, apicore.InternalError()
	}
	if j.Status != "running" {
		return q, out, apicore.Cancelled()
	}
	n, _ := strconv.ParseUint(snap.Revision(), 10, 64)
	rev := strconv.FormatUint(n+1, 10)
	jn, _ := strconv.ParseUint(j.Revision, 10, 64)
	j.Revision = strconv.FormatUint(jn+1, 10)
	receiptKey := fmt.Sprintf("officialyoutube:batch:%s:%d", r.id, start)
	if stored, ok := snap.Receipt(receiptKey); ok {
		if json.Unmarshal(stored.Response, &out) != nil {
			return q, out, apicore.InternalError()
		}
		return q, out, apicore.PreconditionFailed()
	}
	videoIndex := 0
	for i := range items {
		if items[i].Status == "skipped" {
			out.Skipped++
			continue
		}
		if videoIndex >= len(videos) {
			continue
		}
		v := videos[videoIndex]
		videoIndex++
		before := len(q.Entities)
		t, e := r.s.register(snap, rev, &q, v.VideoID, v.Metadata)
		if e != nil {
			return q, out, e
		}
		// An existing track is added to the playlist in order and counted as updated.
		if len(q.Entities) == before {
			out.Updated++
		}
		out.TrackIDs = append(out.TrackIDs, t.Id)
	}

	pageID := fmt.Sprintf("%s/%020d", r.id, d.ItemPages)
	page := api.JobItemPage{Items: items, Revision: j.Revision, SnapshotCursor: pageID, EventWatermark: rev}
	if r.s.validate("JobItemPage", page) != nil {
		return q, out, apicore.InternalError()
	}
	put(&q, storage.JobItems, pageID, page)
	d.ItemPages++
	put(&q, storage.JobDefinitions, r.id, d)
	j.ItemsPageRef = &api.PageRef{Resource: "/jobs/" + r.id + "/items", Cursor: r.id, SnapshotRevision: j.Revision}
	j.Progress = api.JobProgress{Stage: "writing", ItemsDone: start + len(items)}
	q.Jobs = []repository.JobRecord{{ID: r.id, Value: raw(j)}}
	q.Receipts = []repository.Receipt{{Key: fmt.Sprintf("officialyoutube:batch:%s:%d", r.id, start), Response: raw(out)}}
	return q, out, nil
}

// The runner alone updates a running job: SetResult and Finish each advance its
// revision once. Cancellation makes either update fail, so no successful result
// can expose a reference to the cancelled revision.
func (r *runner) resultPageRef(ctx context.Context) (api.PageRef, error) {
	snap, e := r.s.options.Repository.Snapshot(ctx)
	if e != nil {
		return api.PageRef{}, failure(e)
	}
	record, ok := snap.Job(r.id)
	var j api.Job
	e = snap.Err()
	snap.Close()
	if e != nil {
		return api.PageRef{}, failure(e)
	}
	if !ok || json.Unmarshal(record.Value, &j) != nil {
		return api.PageRef{}, apicore.InternalError()
	}
	if j.Status != "running" {
		return api.PageRef{}, apicore.Cancelled()
	}
	n, e := strconv.ParseUint(j.Revision, 10, 64)
	if e != nil || n > ^uint64(0)-2 {
		return api.PageRef{}, apicore.ResourceBusy()
	}
	return api.PageRef{Resource: "/jobs/" + r.id + "/items", Cursor: r.id, SnapshotRevision: strconv.FormatUint(n+2, 10)}, nil
}

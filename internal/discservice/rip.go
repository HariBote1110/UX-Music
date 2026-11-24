package discservice

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/pkg/cdrip"
)

func safeName(v string) string {
	v = strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, v)
	v = strings.Trim(v, " .")
	if v == "" {
		return "Track"
	}
	r := []rune(v)
	if len(r) > 80 {
		v = string(r[:80])
	}
	return v
}
func (r *runner) runRip(ctx context.Context, h jobs.JobHandle) error {
	warning := r.artwork(ctx)
	cancelled := false
	failed := 0
	for index, requested := range r.rip.Tracks {
		if ctx.Err() != nil {
			cancelled = true
			break
		}
		drives, e := r.s.refresh(ctx)
		if e != nil {
			return e
		}
		present := false
		for _, d := range drives {
			present = present || d.ID == r.drive.ID && DiscID(d.TOC) == r.discID
		}
		if !present {
			cancelled = true
			break
		}
		var progress api.JobProgressPayload
		total := len(r.rip.Tracks)
		_ = progress.FromDiscRipProgress(api.DiscRipProgress{Kind: "discRipProgress", JobId: r.id, Stage: "reading", ItemsDone: index, ItemsTotal: &total, TrackNumber: requested.TrackNumber, SectorsDone: "0", SectorsTotal: strconv.Itoa(r.drive.TOC.LeadOutLBA)})
		if e = h.ReportProgress(ctx, strconv.Itoa(index*2+1), progress); e != nil {
			if ctx.Err() != nil {
				cancelled = true
				break
			}
			return failure(e)
		}
		title := trackName(r.selected, requested.TrackNumber)
		track := cdrip.Track{Number: requested.TrackNumber, Title: title, Album: r.selected.Metadata.Title}
		for _, t := range r.drive.TOC.Tracks {
			if t.Number == track.Number {
				track.Sectors = t.Length
			}
		}
		for _, t := range r.selected.Metadata.Tracks {
			if t.TrackNumber == track.Number {
				track.Artist = t.Metadata.ArtistText
				track.AlbumArtist = t.Metadata.AlbumArtistText
			}
		}
		temp, e := os.CreateTemp(r.directory, ".disc-*.partial."+string(r.rip.Encoding.Format))
		if e != nil {
			return failure(e)
		}
		partial := temp.Name()
		e = temp.Close()
		if e != nil {
			_ = os.Remove(partial)
			return failure(e)
		}
		final := filepath.Join(r.directory, fmt.Sprintf("%02d - %s - %s.%s", track.Number, safeName(title), r.id, r.rip.Encoding.Format))
		if r.rip.Encoding.Format == "alac" || r.rip.Encoding.Format == "aac" {
			final = strings.TrimSuffix(final, "."+string(r.rip.Encoding.Format)) + ".m4a"
		}
		e = r.s.options.Drives.RipTrack(ctx, r.drive.ID, track, r.rip.Mode, r.rip.Encoding, partial)
		if ctx.Err() != nil {
			_ = os.Remove(partial)
			cancelled = true
			break
		}
		published := false
		if e == nil {
			e = os.Link(partial, final)
			if e != nil && errors.Is(e, os.ErrExist) {
				// An earlier attempt of this same job already published
				// the file; the ripped bytes are durable, so keep them
				// instead of failing the track and discarding the copy.
				e = nil
			}
			if e != nil {
				// Other link failures (permissions, filesystem limits)
				// fall back to a rename before the partial — currently
				// the only copy of the ripped track — is removed.
				e = os.Rename(partial, final)
			}
			published = e == nil
		}
		importAccepted := false
		_ = os.Remove(partial)
		itemResult := api.DiscTrackItemResult{Kind: "discTrackItemResult", TrackNumber: track.Number, Title: &title}
		if e == nil {
			child := r.caller
			child.RequestID = r.id + ":track:" + strconv.Itoa(track.Number)
			var grant api.GrantId
			grant, e = r.s.options.Issuer.IssueFileGrant(ctx, child, []string{final})
			if e == nil {
				var accepted api.Job
				accepted, e = r.s.options.Importer.ImportLocalFiles(ctx, child, api.ImportLocalFilesRequest{Body: api.LocalFileImport{GrantIds: []api.GrantId{grant}, Purpose: "track"}})
				if e == nil {
					importAccepted = true
					// A child import has its own durable lifecycle. Drain it even if the parent
					// is cancelled, so imported files are never deleted as uncommitted output.
					childCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
					stopDrain := context.AfterFunc(ctx, func() {
						timer := time.NewTimer(2 * time.Second)
						defer timer.Stop()
						select {
						case <-childCtx.Done():
						case <-timer.C:
							cancel()
						}
					})
					var imported []api.JobItem
					imported, e = r.s.await(childCtx, accepted.JobId)
					stopDrain()
					cancel()
					if e == nil {
						for _, i := range imported {
							if i.Result == nil || i.Status != "succeeded" {
								continue
							}
							v, err := i.Result.AsLibraryItemResult()
							if err == nil && v.TrackId != "" {
								id := v.TrackId
								itemResult.TrackId = &id
								break
							}
						}
						if itemResult.TrackId == nil {
							e = apicore.PreconditionFailed()
						}
					}
				}
			}
		}
		item := api.JobItem{ItemId: fmt.Sprintf("track_%020d", track.Number), Status: "succeeded"}
		if e != nil {
			if published && !importAccepted {
				_ = os.Remove(final)
			}
			failed++
			item.Status = "failed"
			v := failure(e).(*apicore.APIError).ErrorDTO()
			item.Error = &v
			if errors.Is(e, cdrip.ErrNoDisc) {
				cancelled = true
				r.s.mu.Lock()
				r.s.clearLocked(r.discID)
				r.s.mu.Unlock()
			}
		}
		var result api.JobItemResult
		_ = result.FromDiscTrackItemResult(itemResult)
		item.Result = &result
		cancelled = cancelled || ctx.Err() != nil
		if e = r.commitItem(context.WithoutCancel(ctx), index, &item, cancelled, warning, ""); e != nil {
			return e
		}
		if cancelled {
			break
		}
	}
	status := api.JobStatus("succeeded")
	if failed > 0 || cancelled {
		status = "partiallySucceeded"
	}
	if ctx.Err() != nil {
		status = "cancelled"
	}
	return r.commitItem(context.WithoutCancel(ctx), len(r.rip.Tracks), nil, cancelled, warning, status)
}

// Each page contains one track. The parent result, item, definition, change log
// and receipt are committed together, using the same revision as cancellation.
// After cancellation only a completed child import (or the final result) may be
// reconciled; the terminal status is preserved.
func (r *runner) commitItem(ctx context.Context, index int, item *api.JobItem, cancelled bool, warning *string, terminal api.JobStatus) error {
	key := fmt.Sprintf("disc:item:%s:%020d", r.id, index)
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := r.s.options.Repository.Snapshot(ctx)
		if e != nil {
			return failure(e)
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
		if j.Status != "running" && j.Status != "cancelling" && j.Status != "cancelled" {
			snap.Close()
			return apicore.PreconditionFailed()
		}
		if j.Status != "running" {
			cancelled = true
			if item != nil {
				v, _ := item.Result.AsDiscTrackItemResult()
				if v.TrackId == nil {
					item = nil
				}
			}
		}
		next, e := increment(j.Revision)
		if e != nil {
			snap.Close()
			return e
		}
		watermark, e := increment(snap.Revision())
		if e != nil {
			snap.Close()
			return e
		}
		commit := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		if item != nil {
			if e = r.s.validate("JobItem", item); e != nil {
				snap.Close()
				return e
			}
			pageID := fmt.Sprintf("%s/%020d", r.id, def.ItemPages)
			page := api.JobItemPage{Items: []api.JobItem{*item}, Revision: next, SnapshotCursor: pageID, EventWatermark: watermark}
			addEntities(&commit, repository.EntityChange{Collection: storage.JobItems, ID: pageID, Value: raw(page)})
			def.ItemPages++
		}
		ref := api.PageRef{Resource: "/jobs/" + r.id + "/items", Cursor: r.id, SnapshotRevision: next}
		var result api.JobResult
		_ = result.FromDiscRipResult(api.DiscRipResult{Kind: "discRipResult", AddedTrackIdsRef: ref, FailedItemsRef: ref, Cancelled: cancelled, ArtworkWarning: warning})
		if terminal != "" && j.Status == "running" {
			j.Status = terminal
			if terminal == "cancelled" {
				outcome := api.JobCancelOutcome("cancelled")
				j.CancelOutcome = &outcome
			}
		}
		j.Result = &result
		j.Revision = next
		j.ItemsPageRef = &ref
		if item != nil {
			j.Progress = api.JobProgress{Stage: "writing", ItemsDone: index + 1}
		}
		if e = r.s.validate("Job", j); e != nil {
			snap.Close()
			return e
		}
		addEntities(&commit, repository.EntityChange{Collection: storage.JobDefinitions, ID: r.id, Value: raw(def)})
		commit.Jobs = []repository.JobRecord{{ID: r.id, Value: raw(j)}}
		commit.ChangeLog = append(commit.ChangeLog, repository.ChangeLogEntry{Collection: "jobs", ID: r.id, Value: raw(j)})
		commit.Receipts = []repository.Receipt{{Key: key, Response: raw(result)}}
		e = snap.Err()
		snap.Close()
		if e != nil {
			return failure(e)
		}
		_, e = r.s.options.Repository.Commit(ctx, commit)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return failure(e)
	}
	return apicore.ResourceBusy()
}
func (s *Service) await(ctx context.Context, id string) ([]api.JobItem, error) {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return nil, failure(e)
		}
		record, ok := snap.Job(id)
		var j api.Job
		if !ok || json.Unmarshal(record.Value, &j) != nil {
			snap.Close()
			return nil, apicore.InternalError()
		}
		var out []api.JobItem
		terminal := j.Status != "queued" && j.Status != "running" && j.Status != "cancelling"
		if terminal {
			b, ok := snap.Get(storage.JobDefinitions, id)
			var d api.JobDefinition
			if !ok || json.Unmarshal(b, &d) != nil {
				snap.Close()
				return nil, apicore.InternalError()
			}
			for i := 0; i < d.ItemPages; i++ {
				b, ok = snap.Get(storage.JobItems, fmt.Sprintf("%s/%020d", id, i))
				var p api.JobItemPage
				if !ok || json.Unmarshal(b, &p) != nil {
					snap.Close()
					return nil, apicore.InternalError()
				}
				out = append(out, p.Items...)
			}
		}
		e = snap.Err()
		snap.Close()
		if e != nil {
			return nil, failure(e)
		}
		if terminal {
			if j.Status != "succeeded" && j.Status != "partiallySucceeded" {
				if j.Error != nil {
					return nil, &apicore.APIError{Code: string(j.Error.Code), Message: j.Error.Message, Retryable: j.Error.Retryable}
				}
				return nil, apicore.PreconditionFailed()
			}
			return out, nil
		}
		select {
		case <-ctx.Done():
			return nil, failure(ctx.Err())
		case <-ticker.C:
		}
	}
}
func (r *runner) artwork(ctx context.Context) *string {
	if r.selected.ArtworkWarning != "" {
		v := r.selected.ArtworkWarning
		return &v
	}
	fail := func(e error) *string { v := failure(e).Error(); return &v }
	id := r.rip.ArtworkId
	if id == nil {
		id = r.selected.Metadata.ArtworkId
	}
	if id != nil {
		snap, e := r.s.options.Repository.Snapshot(ctx)
		if e != nil {
			return fail(e)
		}
		_, ok := snap.Get(storage.ArtworkDescriptors, *id)
		e = snap.Err()
		snap.Close()
		if e != nil {
			return fail(e)
		}
		if !ok {
			return fail(apicore.NotFound())
		}
		return nil
	}
	if r.selected.ArtworkURL == "" {
		return nil
	}
	if r.s.options.Artwork == nil {
		return fail(apicore.DependencyUnavailable())
	}
	file, e := os.CreateTemp(r.directory, ".disc-artwork-*")
	if e != nil {
		return fail(e)
	}
	path := file.Name()
	defer os.Remove(path)
	e = downloadArtwork(ctx, r.selected.ArtworkURL, file)
	closeErr := file.Close()
	if e != nil {
		return fail(e)
	}
	if closeErr != nil {
		return fail(closeErr)
	}
	child := r.caller
	child.RequestID = r.id + ":artwork"
	grant, e := r.s.options.Issuer.IssueFileGrant(ctx, child, []string{path})
	if e != nil {
		return fail(e)
	}
	j, e := r.s.options.Artwork.ImportArtwork(ctx, child, api.LocalFileImport{GrantIds: []api.GrantId{grant}, Purpose: "artwork"})
	if e != nil {
		return fail(e)
	}
	_, e = r.s.await(ctx, j.JobId)
	if e != nil {
		return fail(e)
	}
	return nil
}
func downloadArtwork(ctx context.Context, url string, w io.Writer) error {
	if strings.HasPrefix(url, "data:image/") {
		parts := strings.SplitN(url, ",", 2)
		if len(parts) != 2 || !strings.HasSuffix(parts[0], ";base64") {
			return apicore.InvalidRequest()
		}
		if len(parts[1]) > 28<<20 {
			return apicore.PayloadTooLarge()
		}
		decoded, err := base64.StdEncoding.DecodeString(parts[1])
		if err != nil {
			return apicore.InvalidRequest()
		}
		if len(decoded) > 20<<20 {
			return apicore.PayloadTooLarge()
		}
		_, err = w.Write(decoded)
		return err
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if e != nil {
		return apicore.InvalidRequest()
	}
	if req.URL.Scheme != "https" && req.URL.Scheme != "http" {
		return apicore.InvalidRequest()
	}
	client := http.Client{Timeout: 30 * time.Second}
	resp, e := client.Do(req)
	if e != nil {
		return apicore.DependencyUnavailable()
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return apicore.DependencyUnavailable()
	}
	const limit = 20 << 20
	n, e := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if e != nil {
		return e
	}
	if n > limit {
		return apicore.PayloadTooLarge()
	}
	return nil
}

var _ interface {
	RipDisc(context.Context, application.Caller, api.RipDiscRequest) (api.Job, error)
	SearchDiscMetadata(context.Context, application.Caller, api.SearchDiscMetadataRequest) (api.Job, error)
} = (*Service)(nil)

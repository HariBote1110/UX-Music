package discservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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

type acceptedInput struct {
	Key, Hash string
	Request   json.RawMessage
}
type runner struct {
	s         *Service
	caller    application.Caller
	id        string
	discID    string
	drive     Drive
	search    *api.DiscMetadataSearch
	rip       *api.DiscRipCreate
	selected  Candidate
	directory string
}

func (s *Service) accept(ctx context.Context, c application.Caller, op string, q any, kind string, prepare func() (*runner, error)) (api.Job, error) {
	if e := local(c, true); e != nil {
		return api.Job{}, e
	}
	if s.options.Jobs == nil {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	key, hash := binding(c, op, q)
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return api.Job{}, failure(e)
		}
		found, e := replay(snap, key, hash, nil)
		if e != nil {
			snap.Close()
			return api.Job{}, e
		}
		if found {
			j, status, e := acceptedJob(snap, key)
			snap.Close()
			if e != nil {
				return j, e
			}
			s.mu.Lock()
			heal := status == "queued" && s.startFailed[j.JobId]
			s.mu.Unlock()
			if heal {
				// An earlier attempt committed this acceptance but its
				// Start failed, leaving a job that would never run. Start
				// it now instead of serving that job to the retry.
				r, e := prepare()
				if e != nil {
					return api.Job{}, e
				}
				r.id = j.JobId
				if r.rip != nil {
					s.mu.Lock()
					s.busy[r.drive.ID] = j.JobId
					s.mu.Unlock()
				}
				if e := s.options.Jobs.Start(j.JobId, r); e != nil {
					if r.rip != nil {
						s.mu.Lock()
						delete(s.busy, r.drive.ID)
						s.mu.Unlock()
					}
					return api.Job{}, failure(e)
				}
				s.mu.Lock()
				delete(s.startFailed, j.JobId)
				s.mu.Unlock()
			}
			return j, nil
		}
		owner := c.Principal
		var identity api.LocalIdentity
		b, ok := snap.Get(storage.LocalIdentity, storage.SingletonID)
		if !ok || json.Unmarshal(b, &identity) != nil {
			snap.Close()
			return api.Job{}, apicore.DependencyUnavailable()
		}
		owner.DeviceID = identity.DeviceId
		rev := snap.Revision()
		e = snap.Err()
		snap.Close()
		if e != nil {
			return api.Job{}, failure(e)
		}
		r, e := prepare()
		if e != nil {
			return api.Job{}, e
		}
		saved := repository.Receipt{Key: key, Response: raw(receipt{Hash: hash})}
		j, e := s.options.Jobs.AcceptInCommit(ctx, jobs.AcceptRequest{OperationID: op, Owner: owner, Input: raw(acceptedInput{key, hash, raw(q)}), ResultKind: kind}, jobs.CommitExtras{ExpectedRevision: &rev, Receipt: &saved})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			return api.Job{}, failure(e)
		}
		r.id = j.JobId
		if r.rip != nil {
			s.mu.Lock()
			s.busy[r.drive.ID] = j.JobId
			s.mu.Unlock()
		}
		e = s.options.Jobs.Start(j.JobId, r)
		if e != nil {
			s.mu.Lock()
			if r.rip != nil {
				delete(s.busy, r.drive.ID)
			}
			// Remember the failure so a retry of this request starts
			// the job instead of replaying a queued job that never runs.
			s.startFailed[j.JobId] = true
			s.mu.Unlock()
		}
		return j, failure(e)
	}
	return api.Job{}, apicore.ResourceBusy()
}

// acceptedJob returns the acceptance response for an existing request key
// together with the job's real stored status, so the caller can tell a
// started job apart from one whose Start never happened.
func acceptedJob(snap repository.Snapshot, key string) (api.Job, string, error) {
	after := ""
	for {
		entries, next := snap.List(storage.JobDefinitions, repository.ListOptions{After: after, Limit: 200})
		for _, v := range entries {
			var d api.JobDefinition
			if json.Unmarshal(v.Value, &d) != nil {
				return api.Job{}, "", apicore.InternalError()
			}
			var saved acceptedInput
			if json.Unmarshal(raw(d.Input), &saved) != nil || saved.Key != key {
				continue
			}
			jr, ok := snap.Job(d.JobId)
			var j api.Job
			if !ok || json.Unmarshal(jr.Value, &j) != nil {
				return j, "", apicore.InternalError()
			}
			status := string(j.Status)
			j = api.Job{JobId: j.JobId, OperationId: j.OperationId, OwnerDeviceId: j.OwnerDeviceId, Status: "queued", Revision: "1", Progress: api.JobProgress{Stage: "queued"}, ResumeCapability: "none", ResultKind: j.ResultKind}
			return j, status, failure(snap.Err())
		}
		if e := snap.Err(); e != nil {
			return api.Job{}, "", failure(e)
		}
		if next == "" {
			break
		}
		after = next
	}
	return api.Job{}, "", apicore.InternalError()
}
func tocText(t cdrip.TOC) string {
	parts := []string{"1", strconv.Itoa(len(t.Tracks)), strconv.Itoa(t.LeadOutLBA + 150)}
	for _, v := range t.Tracks {
		parts = append(parts, strconv.Itoa(v.StartLBA+150))
	}
	return strings.Join(parts, " ")
}
func (s *Service) SearchDiscMetadata(ctx context.Context, c application.Caller, q api.SearchDiscMetadataRequest) (api.Job, error) {
	if e := s.validate("SearchDiscMetadataRequest", q); e != nil {
		return api.Job{}, e
	}
	q = clone(q)
	return s.accept(ctx, c, "searchDiscMetadata", q, "discMetadataSearchResult", func() (*runner, error) {
		drives, e := s.refresh(ctx)
		if e != nil {
			return nil, e
		}
		var matches []Drive
		for _, d := range drives {
			if q.Body.Toc == nil || *q.Body.Toc == DiscID(d.TOC) || strings.ReplaceAll(*q.Body.Toc, "+", " ") == tocText(d.TOC) {
				matches = append(matches, d)
			}
		}
		if len(matches) == 0 {
			return nil, apicore.NotFound()
		}
		if len(matches) != 1 {
			return nil, apicore.InvalidRequest()
		}
		known := q.Body.Provider == "all" || q.Body.Provider == "cdtext"
		for _, p := range s.options.Metadata {
			known = known || p.Name() == q.Body.Provider
		}
		if !known {
			return nil, apicore.InvalidRequest()
		}
		d := matches[0]
		return &runner{s: s, caller: clone(c), discID: DiscID(d.TOC), drive: d, search: &q.Body}, nil
	})
}
func (r *runner) Run(ctx context.Context, h jobs.JobHandle) error {
	if r.search != nil {
		return r.runSearch(ctx, h)
	}
	defer func() { r.s.mu.Lock(); delete(r.s.busy, r.drive.ID); r.s.mu.Unlock() }()
	return r.runRip(ctx, h)
}
func (r *runner) runSearch(ctx context.Context, h jobs.JobHandle) error {
	candidates := []Candidate{}
	providers := []string{}
	failures := []api.ApiError{}
	var cdtext MetadataSource = CDTextSource{}
	sources := []MetadataSource{}
	for _, p := range r.s.options.Metadata {
		if p.Name() == "cdtext" {
			cdtext = p
		} else {
			sources = append(sources, p)
		}
	}
	sources = append([]MetadataSource{cdtext}, sources...)
	for _, p := range sources {
		if p.Name() != "cdtext" && r.search.Provider != "all" && r.search.Provider != p.Name() {
			continue
		}
		if ctx.Err() != nil {
			return failure(ctx.Err())
		}
		providers = append(providers, p.Name())
		found, e := p.Search(ctx, clone(r.drive), clone(*r.search))
		if e != nil {
			a := failure(e).(*apicore.APIError)
			aCopy := *a
			aCopy.Message = p.Name() + ": " + a.Message
			failures = append(failures, aCopy.ErrorDTO())
			continue
		}
		sort.SliceStable(found, func(i, j int) bool {
			if found[i].Score != found[j].Score {
				return found[i].Score > found[j].Score
			}
			return found[i].Metadata.ReleaseId < found[j].Metadata.ReleaseId
		})
		for _, m := range found {
			m.Provider = p.Name()
			for i := range m.Metadata.Tracks {
				if i < len(m.Titles) && m.Titles[i] != "" {
					title := m.Titles[i]
					m.Metadata.Tracks[i].Title = &title
				}
			}
			if e = r.s.validate("DiscMetadata", m.Metadata); e != nil {
				failures = append(failures, e.(*apicore.APIError).ErrorDTO())
				continue
			}
			candidates = append(candidates, clone(m))
		}
	}
	if _, e := r.s.refresh(ctx); e != nil {
		return e
	}
	r.s.mu.Lock()
	state := r.s.discs[r.discID]
	if state == nil {
		r.s.mu.Unlock()
		return apicore.NotFound()
	}
	seen := map[string]bool{}
	unique := []Candidate{}
	for _, m := range candidates {
		if seen[m.Metadata.ReleaseId] {
			continue
		}
		seen[m.Metadata.ReleaseId] = true
		state.candidates[m.Metadata.ReleaseId] = clone(m)
		unique = append(unique, m)
	}
	r.s.searches[r.id] = searchState{discID: r.discID, candidates: clone(unique), expires: r.s.options.Clock().Add(15 * time.Minute)}
	r.s.mu.Unlock()
	releases := []api.DiscRelease{}
	for _, m := range unique {
		if len(releases) == 25 {
			break
		}
		releases = append(releases, releaseSummary(m))
	}
	var result api.JobResult
	_ = result.FromDiscMetadataSearchResult(api.DiscMetadataSearchResult{Kind: "discMetadataSearchResult", Providers: providers, Errors: failures, Releases: releases})
	return failure(h.SetResult(ctx, result))
}
func validMetadata(d Drive, m api.DiscMetadata) bool {
	numbers := map[int]bool{}
	for _, t := range d.TOC.Tracks {
		if t.Audio {
			numbers[t.Number] = true
		}
	}
	if len(numbers) != len(m.Tracks) {
		return false
	}
	for _, t := range m.Tracks {
		if !numbers[t.TrackNumber] {
			return false
		}
		delete(numbers, t.TrackNumber)
	}
	return len(numbers) == 0
}
func (s *Service) SelectDiscMetadata(ctx context.Context, c application.Caller, q api.SelectDiscMetadataRequest) (api.DiscMetadata, error) {
	var out api.DiscMetadata
	if e := local(c, true); e != nil {
		return out, e
	}
	if e := s.validate("SelectDiscMetadataRequest", q); e != nil {
		return out, e
	}
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	key, hash := binding(c, "selectDiscMetadata", q)
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return out, failure(e)
		}
		ok, e := replay(snap, key, hash, &out)
		rev := snap.Revision()
		readErr := snap.Err()
		snap.Close()
		if e != nil || ok {
			return out, e
		}
		if readErr != nil {
			return out, failure(readErr)
		}
		if _, e = s.refresh(ctx); e != nil {
			return out, e
		}
		s.mu.Lock()
		search, ok := s.searches[q.Body.SearchJobId]
		state := s.discs[search.discID]
		if !ok || state == nil || !s.options.Clock().Before(search.expires) {
			s.mu.Unlock()
			return out, apicore.NotFound()
		}
		if s.busy[state.drive.ID] != "" {
			s.mu.Unlock()
			return out, apicore.ResourceBusy()
		}
		var chosen Candidate
		found := false
		for _, m := range search.candidates {
			if m.Metadata.ReleaseId == q.Body.ReleaseId {
				chosen = clone(m)
				found = true
				break
			}
		}
		if !found {
			s.mu.Unlock()
			return out, apicore.NotFound()
		}
		if !validMetadata(state.drive, chosen.Metadata) {
			s.mu.Unlock()
			return out, apicore.InvalidRequest()
		}
		nextRevision := strconv.FormatUint(state.revision+1, 10)
		chosen.Metadata.Revision = &nextRevision
		s.mu.Unlock()
		out = clone(chosen.Metadata)
		_, e = s.options.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: rev, Receipts: []repository.Receipt{{Key: key, Response: raw(receipt{Hash: hash, Response: raw(out)})}}})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			return api.DiscMetadata{}, failure(e)
		}
		s.mu.Lock()
		if current := s.discs[search.discID]; current != nil {
			current.selected = &chosen
			current.revision++
		}
		s.mu.Unlock()
		return out, nil
	}
	return out, apicore.ResourceBusy()
}
func (s *Service) RipDisc(ctx context.Context, c application.Caller, q api.RipDiscRequest) (api.Job, error) {
	if e := s.validate("RipDiscRequest", q); e != nil {
		return api.Job{}, e
	}
	q = clone(q)
	return s.accept(ctx, c, "ripDisc", q, "discRipResult", func() (*runner, error) {
		if s.options.Grants == nil || s.options.Issuer == nil || s.options.Importer == nil {
			return nil, apicore.DependencyUnavailable()
		}
		if _, e := s.refresh(ctx); e != nil {
			return nil, e
		}
		s.mu.Lock()
		state := s.discs[q.Body.DiscId]
		if state == nil {
			s.mu.Unlock()
			return nil, apicore.NotFound()
		}
		d := clone(state.drive)
		selected := Candidate{Metadata: clone(q.Body.Metadata)}
		if state.selected != nil {
			selected = clone(*state.selected)
			if digest(selected.Metadata) != digest(q.Body.Metadata) {
				s.mu.Unlock()
				return nil, apicore.PreconditionFailed()
			}
		}
		busy := s.busy[d.ID] != ""
		s.mu.Unlock()
		if busy {
			return nil, apicore.ResourceBusy()
		}
		if !validMetadata(d, q.Body.Metadata) || len(q.Body.Tracks) == 0 {
			return nil, apicore.InvalidRequest()
		}
		seen := map[int]bool{}
		for _, t := range q.Body.Tracks {
			if seen[t.TrackNumber] {
				return nil, apicore.InvalidRequest()
			}
			seen[t.TrackNumber] = true
			valid := false
			for _, n := range d.TOC.Tracks {
				valid = valid || n.Audio && n.Number == t.TrackNumber
			}
			if !valid {
				return nil, apicore.InvalidRequest()
			}
		}
		paths, kind, e := s.options.Grants.ResolveGrant(ctx, c, q.Body.OutputGrantId)
		if e != nil {
			return nil, failure(e)
		}
		if kind != "directory" || len(paths) != 1 || !filepath.IsAbs(paths[0]) {
			return nil, apicore.InvalidRequest()
		}
		info, e := os.Stat(paths[0])
		if e != nil || !info.IsDir() {
			return nil, apicore.PreconditionFailed()
		}
		return &runner{s: s, caller: clone(c), discID: q.Body.DiscId, drive: d, rip: &q.Body, selected: selected, directory: paths[0]}, nil
	})
}
func (s *Service) EjectDisc(ctx context.Context, c application.Caller, q api.EjectDiscRequest) (api.MutationReceipt, error) {
	var out api.MutationReceipt
	if e := local(c, true); e != nil {
		return out, e
	}
	if e := s.validate("EjectDiscRequest", q); e != nil {
		return out, e
	}
	if q.Path.Id != q.Body.Id {
		return out, apicore.InvalidRequest()
	}
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	key, hash := binding(c, "ejectDisc", q)
	ejected := false
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return out, failure(e)
		}
		ok, e := replay(snap, key, hash, &out)
		rev := snap.Revision()
		readErr := snap.Err()
		snap.Close()
		if e != nil || ok {
			return out, e
		}
		if readErr != nil {
			return out, failure(readErr)
		}
		if !ejected {
			if _, e = s.refresh(ctx); e != nil {
				return out, e
			}
			s.mu.Lock()
			state := s.discs[q.Path.Id]
			if state == nil {
				s.mu.Unlock()
				return out, apicore.NotFound()
			}
			if s.busy[state.drive.ID] != "" {
				s.mu.Unlock()
				return out, apicore.ResourceBusy()
			}
			driveID := state.drive.ID
			s.mu.Unlock()
			if e = s.options.Drives.Eject(ctx, driveID); e != nil {
				return out, failure(e)
			}
			ejected = true
			s.mu.Lock()
			s.clearLocked(q.Path.Id)
			s.mu.Unlock()
		}
		accepted, e := increment(rev)
		if e != nil {
			return out, e
		}
		out = api.MutationReceipt{RequestId: c.RequestID, AcceptedRevision: accepted, CommitId: "disc_" + digest([]string{key, hash})}
		_, e = s.options.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: rev, Receipts: []repository.Receipt{{Key: key, Response: raw(receipt{Hash: hash, Response: raw(out)})}}})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return out, failure(e)
	}
	return out, apicore.ResourceBusy()
}

func trackName(c Candidate, number int) string {
	for i, t := range c.Metadata.Tracks {
		if t.TrackNumber == number && i < len(c.Titles) && c.Titles[i] != "" {
			return c.Titles[i]
		}
	}
	return fmt.Sprintf("Track %d", number)
}

func releaseSummary(m Candidate) api.DiscRelease {
	artist := m.Artist
	if artist == "" && len(m.Metadata.Tracks) > 0 {
		artist = m.Metadata.Tracks[0].Metadata.AlbumArtistText
		if artist == "" {
			artist = m.Metadata.Tracks[0].Metadata.ArtistText
		}
	}
	return api.DiscRelease{ReleaseId: m.Metadata.ReleaseId, Title: m.Metadata.Title, Artist: artist, Year: m.Year, TrackCount: len(m.Metadata.Tracks), Provider: m.Provider}
}

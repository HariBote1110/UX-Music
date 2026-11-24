package mtpservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
	"golang.org/x/text/width"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type plannedFile struct {
	Local       string      `json:"local,omitempty"`
	Entry       string      `json:"entry,omitempty"`
	Storage     string      `json:"storage,omitempty"`
	Destination string      `json:"destination,omitempty"`
	Overwrite   string      `json:"overwrite,omitempty"`
	Asset       string      `json:"asset,omitempty"`
	Size        string      `json:"size,omitempty"`
	Item        api.JobItem `json:"item"`
}
type acceptedInput struct {
	Generation uint64             `json:"generation"`
	Key        string             `json:"key"`
	Hash       string             `json:"hash"`
	Caller     application.Caller `json:"caller"`
	Session    string             `json:"session"`
	Direction  string             `json:"direction,omitempty"`
	Duplicate  string             `json:"duplicate,omitempty"`
	Output     string             `json:"output,omitempty"`
	Recursive  bool               `json:"recursive,omitempty"`
	Files      []plannedFile      `json:"files"`
}
type runner struct {
	s        *Service
	id, kind string
	input    acceptedInput
}

func itemError(item *api.JobItem, status api.JobItemStatus, e error) {
	item.Status = status
	v := failure(e).(*apicore.APIError).ErrorDTO()
	item.Error = &v
}
func union(v any) *api.JobItemResult {
	var out api.JobItemResult
	_ = json.Unmarshal(raw(v), &out)
	return &out
}
func normalise(v string) string { return strings.ToLower(width.Fold.String(norm.NFC.String(v))) }
func cleanComponent(v, otherwise string) string {
	v = strings.TrimSpace(v)
	v = strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune("/\\:*?\"<>|", r) {
			return '_'
		}
		return r
	}, v)
	v = strings.Trim(v, ". ")
	if !safeName(v) {
		return otherwise
	}
	return v
}
func fileAsset(p string) (string, string, error) {
	f, e := os.Open(p)
	if e != nil {
		return "", "", e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil {
		return "", "", e
	}
	if !info.Mode().IsRegular() {
		return "", "", apicore.InvalidRequest()
	}
	h := sha256.New()
	n, e := io.Copy(h, f)
	if e != nil {
		return "", "", e
	}
	return "ast_" + hex.EncodeToString(h.Sum(nil))[:32], strconv.FormatInt(n, 10), nil
}
func supported(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".flac", ".mp3", ".m4a", ".aac", ".ogg", ".opus", ".wav", ".aiff", ".aif", ".alac":
		return true
	}
	return false
}
func readAll[T any](snap repository.Snapshot, col string) ([]T, error) {
	out := []T{}
	after := ""
	for {
		entities, n := snap.List(col, repository.ListOptions{After: after, Limit: 200})
		for _, v := range entities {
			var x T
			if json.Unmarshal(v.Value, &x) != nil {
				return nil, apicore.InternalError()
			}
			out = append(out, x)
		}
		if n == "" {
			break
		}
		after = n
	}
	return out, failure(snap.Err())
}
func entryPath(tree map[string]api.MtpEntry, id string) string {
	v, ok := tree[id]
	if !ok {
		return "/"
	}
	parts := []string{v.Name}
	for v.ParentEntryId != nil {
		p, ok := tree[*v.ParentEntryId]
		if !ok {
			break
		}
		parts = append([]string{p.Name}, parts...)
		v = p
	}
	return path.Join(append([]string{"/"}, parts...)...)
}
func (s *Service) grantFiles(ctx context.Context, c application.Caller, ids *[]string) ([]string, error) {
	if ids == nil || len(*ids) == 0 {
		return nil, apicore.InvalidRequest()
	}
	if s.options.Grants == nil {
		return nil, apicore.DependencyUnavailable()
	}
	out := []string{}
	seen := map[string]bool{}
	for _, id := range *ids {
		paths, kind, e := s.options.Grants.ResolveGrant(ctx, c, id)
		if e != nil {
			return nil, e
		}
		for _, p := range paths {
			if !filepath.IsAbs(p) {
				return nil, apicore.InvalidRequest()
			}
			if kind == "directory" {
				e = filepath.WalkDir(p, func(p string, d os.DirEntry, e error) error {
					if e != nil {
						return e
					}
					if d.Type()&os.ModeSymlink != 0 {
						return nil
					}
					if !d.IsDir() && !seen[p] {
						out = append(out, p)
						seen[p] = true
					}
					return nil
				})
				if e != nil {
					return nil, failure(e)
				}
			} else if kind == "file" {
				if !seen[p] {
					out = append(out, p)
					seen[p] = true
				}
			} else {
				return nil, apicore.InvalidRequest()
			}
		}
	}
	return out, nil
}
func (s *Service) buildPlan(ctx context.Context, c application.Caller, q api.MtpTransferPlanCreate, snap repository.Snapshot) (acceptedInput, error) {
	in := acceptedInput{Caller: c, Session: q.SessionId, Direction: string(q.Direction), Duplicate: string(q.DuplicatePolicy)}
	v, e := s.get(c, q.SessionId)
	if e != nil {
		return in, e
	}
	if v.active > 0 {
		return in, apicore.ResourceBusy()
	}
	in.Generation = v.generation
	tree, e := s.tree(ctx, v)
	if e != nil {
		return in, e
	}
	if q.Direction == "download" {
		if q.EntryIds == nil || len(*q.EntryIds) == 0 || q.GrantIds != nil || q.TrackIds != nil || q.Target != nil {
			return in, apicore.InvalidRequest()
		}
		ids := []string{}
		seen := map[string]bool{}
		var add func(string) error
		add = func(id string) error {
			if seen[id] {
				return nil
			}
			seen[id] = true
			v, ok := tree[id]
			if !ok {
				return apicore.NotFound()
			}
			if v.Kind == "directory" {
				children := []string{}
				for child, x := range tree {
					if x.ParentEntryId != nil && *x.ParentEntryId == id {
						children = append(children, child)
					}
				}
				sort.Strings(children)
				for _, child := range children {
					if e := add(child); e != nil {
						return e
					}
				}
			} else {
				ids = append(ids, id)
			}
			return nil
		}
		for _, id := range *q.EntryIds {
			if e = add(id); e != nil {
				return in, e
			}
		}
		claimed := map[string]bool{}
		for i, id := range ids {
			v := tree[id]
			size := "0"
			if v.ByteSize != nil {
				size = *v.ByteSize
			}
			name := cleanComponent(v.Name, "file")
			if q.PreserveHierarchy {
				// Device-supplied names are untrusted: clean every
				// component, not just the leaf, so no component can
				// escape the output directory at transfer time.
				parts := []string{}
				for _, component := range strings.Split(strings.TrimPrefix(entryPath(tree, id), "/"), "/") {
					parts = append(parts, cleanComponent(component, "file"))
				}
				name = path.Join(parts...)
			}
			r := api.MtpPlanItemResult{Kind: "mtpPlanItemResult", EntryId: &id, ByteSize: &size}
			item := api.JobItem{ItemId: fmt.Sprintf("mtp_%020d", i), Status: "succeeded"}
			// Resolve collisions between entries of this plan here,
			// using the requested duplicate policy, instead of letting
			// two downloads race for the same destination path.
			if claimed[normalise(name)] {
				why := api.MtpPlanItemResultDuplicateReason("nameConflict")
				r.DuplicateReason = &why
				switch q.DuplicatePolicy {
				case "skip":
					itemError(&item, "skipped", reason(apicore.PreconditionFailed(), string(why)))
				case "rename":
					ext := path.Ext(name)
					stem := strings.TrimSuffix(name, ext)
					for suffix := 2; claimed[normalise(name)]; suffix++ {
						name = fmt.Sprintf("%s (%d)%s", stem, suffix, ext)
					}
				}
			}
			claimed[normalise(name)] = true
			item.Result = union(r)
			in.Files = append(in.Files, plannedFile{Entry: id, Storage: v.StorageId, Destination: name, Size: size, Item: item})
		}
		return in, nil
	}
	if q.EntryIds != nil {
		return in, apicore.InvalidRequest()
	}
	if (q.GrantIds == nil) == (q.TrackIds == nil) {
		return in, apicore.InvalidRequest()
	}
	var paths []string
	if q.GrantIds != nil {
		paths, e = s.grantFiles(ctx, c, q.GrantIds)
		if e != nil {
			return in, e
		}
	}
	if q.TrackIds != nil && len(*q.TrackIds) == 0 {
		return in, apicore.InvalidRequest()
	}
	tracks, e := readAll[api.Track](snap, storage.Tracks)
	if e != nil {
		return in, e
	}
	locators := map[string]string{}
	tracksByID := map[string]api.Track{}
	for _, t := range tracks {
		tracksByID[t.Id] = t
		b, ok := snap.Get(storage.FileLocators, t.Id)
		if ok {
			var l api.FileLocator
			if json.Unmarshal(b, &l) != nil {
				return in, apicore.InternalError()
			}
			locators[t.Id] = l.Path
		}
	}
	if q.TrackIds != nil {
		for _, id := range *q.TrackIds {
			paths = append(paths, locators[id])
		}
	}
	storages, e := s.options.Backend.Storages(ctx, v.dto.DeviceId)
	if e != nil {
		return in, s.backendError(q.SessionId, e)
	}
	if len(storages) == 0 {
		return in, apicore.NotFound()
	}
	storageID := storages[0].StorageId
	folderRoot := "/Music"
	if q.Target != nil {
		storageID = q.Target.StorageId
		found := false
		for _, st := range storages {
			if st.StorageId == storageID {
				found = true
			}
		}
		if !found {
			return in, apicore.NotFound()
		}
		folderRoot = "/"
		if q.Target.FolderEntryId != nil {
			folder, ok := tree[*q.Target.FolderEntryId]
			if !ok || folder.Kind != "directory" || folder.StorageId != storageID {
				return in, apicore.NotFound()
			}
			folderRoot = entryPath(tree, folder.EntryId)
		}
	}
	occupied := map[string]string{}
	for id, x := range tree {
		if x.StorageId == storageID {
			occupied[normalise(entryPath(tree, id))] = id
		}
	}
	// planned tracks destinations claimed by files of this plan, mapped to
	// their index in in.Files. It is kept separate from occupied so a plan
	// claim is never mistaken for a device entry ID.
	planned := map[string]int{}
	for i, p := range paths {
		item := api.JobItem{ItemId: fmt.Sprintf("mtp_%020d", i), Status: "succeeded"}
		r := api.MtpPlanItemResult{Kind: "mtpPlanItemResult"}
		pf := plannedFile{Local: p, Storage: storageID, Item: item}
		unmatched := ""
		asset, size, fe := fileAsset(p)
		var matches []api.Track
		if q.TrackIds != nil {
			if track, ok := tracksByID[(*q.TrackIds)[i]]; ok {
				matches = append(matches, track)
			}
		} else {
			for _, t := range tracks {
				if filepath.Clean(locators[t.Id]) == filepath.Clean(p) {
					matches = append(matches, t)
				}
			}
		}

		if len(matches) == 0 && q.TrackIds == nil {
			for _, t := range tracks {
				if locators[t.Id] != "" && normalise(filepath.Base(locators[t.Id])) == normalise(filepath.Base(p)) {
					matches = append(matches, t)
				}
			}
		}
		if q.TrackIds != nil && len(matches) == 0 {
			unmatched = "noLibraryMatch"
		} else if fe != nil {
			unmatched = "missingLocalFile"
		} else if !supported(p) {
			unmatched = "unsupportedFormat"
		} else if len(matches) == 0 {
			unmatched = "noLibraryMatch"
		} else if len(matches) > 1 {
			unmatched = "ambiguousLibraryMatch"
		}
		if q.TrackIds != nil {
			id := (*q.TrackIds)[i]
			r.TrackId = &id
		}
		if len(matches) == 1 {
			r.TrackId = &matches[0].Id
		}
		if unmatched != "" {
			why := api.MtpPlanItemResultUnmatchedReason(unmatched)
			r.UnmatchedReason = &why
			pf.Item.Status = "skipped"
		} else {
			t := matches[0]
			r.AssetId = &asset
			r.ByteSize = &size
			pf.Asset = asset
			pf.Size = size
			folder := folderRoot
			if q.PreserveHierarchy {
				artist := cleanComponent(t.Metadata.ArtistText, "Unknown Artist")
				album := "Unknown Album"
				if t.AlbumId != nil {
					b, ok := snap.Get(storage.Albums, *t.AlbumId)
					if ok {
						var a api.Album
						if json.Unmarshal(b, &a) != nil {
							return in, apicore.InternalError()
						}
						album = cleanComponent(a.Title, album)
					}
				}
				folder = path.Join(folder, artist, album)
			}
			destination := path.Join(folder, cleanComponent(filepath.Base(p), "track"))
			key := normalise(destination)
			existing := occupied[key]
			_, isPlanned := planned[key]
			if existing != "" || isPlanned {
				why := api.MtpPlanItemResultDuplicateReason("nameConflict")
				directory := false
				if entry, ok := tree[existing]; ok {
					if entry.ByteSize != nil && *entry.ByteSize == size {
						why = "alreadyOnDevice"
					}
					directory = entry.Kind == "directory"
				}
				r.DuplicateReason = &why
				switch q.DuplicatePolicy {
				case "skip":
					itemError(&pf.Item, "skipped", reason(apicore.PreconditionFailed(), string(why)))
				case "overwrite":
					if directory {
						// A directory cannot be replaced by a file.
						itemError(&pf.Item, "skipped", reason(apicore.PreconditionFailed(), string(why)))
					} else {
						if isPlanned {
							// Last one wins: an earlier file of this
							// plan claimed the destination first and is
							// skipped instead of also overwriting it.
							earlier := &in.Files[planned[key]]
							itemError(&earlier.Item, "skipped", reason(apicore.PreconditionFailed(), string(why)))
							if rr, e := earlier.Item.Result.AsMtpPlanItemResult(); e == nil {
								rr.DuplicateReason = &why
								earlier.Item.Result = union(rr)
							}
							delete(planned, key)
						}
						if existing != "" {
							pf.Overwrite = existing
						}
					}
				case "rename":
					ext := path.Ext(destination)
					stem := strings.TrimSuffix(destination, ext)
					for suffix := 2; ; suffix++ {
						candidate := fmt.Sprintf("%s (%d)%s", stem, suffix, ext)
						if occupied[normalise(candidate)] != "" {
							continue
						}
						if _, taken := planned[normalise(candidate)]; !taken {
							destination = candidate
							break
						}
					}
				}
			}
			pf.Destination = destination
			if pf.Item.Status == "succeeded" {
				planned[normalise(destination)] = len(in.Files)
			}
		}
		pf.Item.Result = union(r)
		in.Files = append(in.Files, pf)
	}
	return in, failure(snap.Err())
}
func (s *Service) PlanMtpTransfer(ctx context.Context, c application.Caller, q api.PlanMtpTransferRequest) (api.Job, error) {
	if e := s.check(ctx, c, "PlanMtpTransferRequest", q); e != nil {
		return api.Job{}, e
	}
	return s.accept(ctx, c, "planMtpTransfer", "mtpPlanningResult", q, func(snap repository.Snapshot) (acceptedInput, error) { return s.buildPlan(ctx, c, q.Body, snap) })
}
func (s *Service) TransferMtpFiles(ctx context.Context, c application.Caller, q api.TransferMtpFilesRequest) (api.Job, error) {
	if e := s.check(ctx, c, "TransferMtpFilesRequest", q); e != nil {
		return api.Job{}, e
	}
	return s.accept(ctx, c, "transferMtpFiles", "mtpTransferResult", q, func(snap repository.Snapshot) (acceptedInput, error) {
		var in acceptedInput
		record, ok := snap.Job(q.Body.PlanningJobId)
		if !ok {
			return in, apicore.NotFound()
		}
		var job api.Job
		if json.Unmarshal(record.Value, &job) != nil {
			return in, apicore.InternalError()
		}
		b, ok := snap.Get(storage.JobDefinitions, q.Body.PlanningJobId)
		var def api.JobDefinition
		if !ok || json.Unmarshal(b, &def) != nil || json.Unmarshal(raw(def.Input), &in) != nil {
			return in, apicore.InternalError()
		}
		if subject(in.Caller) != subject(c) || job.OperationId != "planMtpTransfer" {
			return in, apicore.NotFound()
		}
		if job.Status != "succeeded" {
			return in, apicore.PreconditionFailed()
		}
		v, e := s.get(c, in.Session)
		if e != nil {
			return in, e
		}
		if in.Generation != v.generation {
			return in, reason(apicore.PreconditionFailed(), "planStale")
		}
		in.Caller = c
		if in.Direction == "download" {
			if q.Body.OutputGrantId == nil {
				return in, apicore.InvalidRequest()
			}
			if s.options.Grants == nil || s.options.Issuer == nil || s.options.Importer == nil {
				return in, apicore.DependencyUnavailable()
			}
			paths, kind, e := s.options.Grants.ResolveGrant(ctx, c, *q.Body.OutputGrantId)
			if e != nil {
				return in, e
			}
			if kind != "directory" || len(paths) != 1 || !filepath.IsAbs(paths[0]) {
				return in, apicore.InvalidRequest()
			}
			info, e := os.Stat(paths[0])
			if e != nil || !info.IsDir() {
				return in, apicore.PreconditionFailed()
			}
			root, e := filepath.EvalSymlinks(paths[0])
			if e != nil {
				return in, failure(e)
			}
			in.Output = root
		} else if q.Body.OutputGrantId != nil {
			return in, apicore.InvalidRequest()
		}
		return in, nil
	})
}
func (s *Service) DeleteMtpEntry(ctx context.Context, c application.Caller, q api.DeleteMtpEntryRequest) (api.Job, error) {
	if e := s.check(ctx, c, "DeleteMtpEntryRequest", q); e != nil {
		return api.Job{}, e
	}
	return s.accept(ctx, c, "deleteMtpEntry", "mtpDeletionResult", q, func(snap repository.Snapshot) (acceptedInput, error) {
		in := acceptedInput{Caller: c, Session: q.Path.Id, Recursive: q.Body.Recursive}
		v, e := s.get(c, q.Path.Id)
		if e != nil {
			return in, e
		}
		if q.Body.ExpectedRevision != fmtRevision(v.generation) {
			return in, apicore.RevisionConflict()
		}
		tree, e := s.tree(ctx, v)
		if e != nil {
			return in, e
		}
		entry, ok := tree[q.Path.EntryId]
		if !ok {
			return in, apicore.NotFound()
		}
		if entry.Kind == "directory" && !q.Body.Recursive {
			for _, child := range tree {
				if child.ParentEntryId != nil && *child.ParentEntryId == entry.EntryId {
					return in, reason(apicore.PreconditionFailed(), "recursiveRequired")
				}
			}
		}
		ids := []string{entry.EntryId}
		if q.Body.Recursive {
			for id := range tree {
				if id == entry.EntryId {
					continue
				}
				p := tree[id]
				for p.ParentEntryId != nil {
					if *p.ParentEntryId == entry.EntryId {
						ids = append(ids, id)
						break
					}
					p = tree[*p.ParentEntryId]
				}
			}
		}
		sort.Slice(ids, func(i, j int) bool { return len(entryPath(tree, ids[i])) > len(entryPath(tree, ids[j])) })
		for i, id := range ids {
			in.Files = append(in.Files, plannedFile{Entry: id, Item: api.JobItem{ItemId: fmt.Sprintf("mtp_%020d", i), Status: "succeeded", Result: union(api.MtpEntryItemResult{Kind: "mtpEntryItemResult", EntryId: id})}})
		}
		return in, nil
	})
}
func (s *Service) accept(ctx context.Context, c application.Caller, op, kind string, q any, prepare func(repository.Snapshot) (acceptedInput, error)) (api.Job, error) {
	if c.RequestID == "" {
		return api.Job{}, apicore.InvalidRequest()
	}
	if s.options.Jobs == nil {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	s.command.Lock()
	defer s.command.Unlock()
	key, hash := requestKey(c, op), digest(q)
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.snapshot(ctx)
		if e != nil {
			return api.Job{}, e
		}
		saved, exists := snap.Receipt(key)
		if exists {
			var rec receipt
			if json.Unmarshal(saved.Response, &rec) != nil {
				snap.Close()
				return api.Job{}, apicore.InternalError()
			}
			if rec.Hash != hash {
				snap.Close()
				return api.Job{}, apicore.PreconditionFailed()
			}
			defs, e := readAll[api.JobDefinition](snap, storage.JobDefinitions)
			if e != nil {
				snap.Close()
				return api.Job{}, e
			}
			for _, d := range defs {
				var in acceptedInput
				if json.Unmarshal(raw(d.Input), &in) == nil && in.Key == key {
					record, ok := snap.Job(d.JobId)
					readErr := snap.Err()
					snap.Close()
					if readErr != nil {
						return api.Job{}, failure(readErr)
					}
					var j api.Job
					if !ok || json.Unmarshal(record.Value, &j) != nil {
						return j, apicore.InternalError()
					}
					s.mu.Lock()
					heal := j.Status == "queued" && s.startFailed[j.JobId]
					s.mu.Unlock()
					if heal {
						// An earlier attempt committed this acceptance
						// but its Start failed, leaving a job that would
						// never run. Start it now instead of serving
						// that job to the retry.
						s.mu.Lock()
						sess := s.sessions[in.Session]
						if sess != nil && sess.active > 0 {
							s.mu.Unlock()
							return api.Job{}, apicore.ResourceBusy()
						}
						if sess != nil {
							sess.active++
						}
						s.mu.Unlock()
						r := &runner{s: s, id: j.JobId, kind: kind, input: in}
						if e := s.options.Jobs.Start(j.JobId, r); e != nil {
							s.release(in.Session)
							return api.Job{}, failure(e)
						}
						s.mu.Lock()
						delete(s.startFailed, j.JobId)
						s.mu.Unlock()
					}
					return initialJob(j), nil
				}
			}
			snap.Close()
			return api.Job{}, apicore.InternalError()
		}
		in, e := prepare(snap)
		owner := c.Principal
		if e == nil && owner.DeviceID == "" {
			var identity api.LocalIdentity
			b, ok := snap.Get(storage.LocalIdentity, storage.SingletonID)
			if !ok {
				e = apicore.DependencyUnavailable()
			} else if json.Unmarshal(b, &identity) != nil || s.validate("LocalIdentity", identity) != nil {
				e = apicore.InternalError()
			} else {
				owner.DeviceID = identity.DeviceId
			}
		}
		revision := snap.Revision()
		readErr := snap.Err()
		snap.Close()
		if e != nil {
			return api.Job{}, e
		}
		if readErr != nil {
			return api.Job{}, failure(readErr)
		}
		in.Key = key
		in.Hash = hash
		// Reserve before Start, so close/eject cannot overtake an accepted transfer.
		v, e := s.get(c, in.Session)
		if e != nil {
			return api.Job{}, e
		}
		if op != "planMtpTransfer" && v.active > 0 {
			return api.Job{}, apicore.ResourceBusy()
		}
		rec := repository.Receipt{Key: key, Response: raw(receipt{Hash: hash}), ExpiresAt: s.options.Clock().Add(24 * time.Hour)}
		j, e := s.options.Jobs.AcceptInCommit(ctx, jobs.AcceptRequest{OperationID: op, Owner: owner, Input: raw(in), ResultKind: kind}, jobs.CommitExtras{ExpectedRevision: &revision, Receipt: &rec})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			return j, failure(e)
		}
		s.mu.Lock()
		s.sessions[in.Session].active++
		s.mu.Unlock()
		r := &runner{s: s, id: j.JobId, kind: kind, input: in}
		if e = s.options.Jobs.Start(j.JobId, r); e != nil {
			s.release(in.Session)
			// Remember the failure so a retry of this request starts
			// the job instead of replaying a queued job that never runs.
			s.mu.Lock()
			s.startFailed[j.JobId] = true
			s.mu.Unlock()
			return j, failure(e)
		}
		return j, nil
	}
	return api.Job{}, apicore.ResourceBusy()
}
func initialJob(j api.Job) api.Job {
	j.Status = "queued"
	j.Revision = "1"
	j.Progress = api.JobProgress{Stage: "queued"}
	j.ItemsPageRef = nil
	j.Result = nil
	j.Error = nil
	j.CancelOutcome = nil
	return j
}
func (s *Service) release(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.sessions[id]; v != nil {
		v.active--
	}
}

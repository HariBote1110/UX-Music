// Package libraryjobs implements library scan, import and deletion jobs.
package libraryjobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/scanner"
	"ux-music-sidecar/internal/storage"
)

type JobAcceptor interface {
	AcceptInCommit(context.Context, jobs.AcceptRequest, jobs.CommitExtras) (api.Job, error)
	Start(string, jobs.Runner) error
}
type GrantResolver interface {
	ResolveGrant(ctx context.Context, caller application.Caller, id api.GrantId) (paths []string, kind api.FileGrantKind, err error)
}
type TagScanner interface {
	Scan(context.Context, []string) ([]scanner.Song, error)
}
type FileRemover interface{ Remove(string) error }

// IDSource returns an ID for a kind and its canonical identity key.
// Implementations must be deterministic and safe for concurrent calls.
type IDSource interface{ ID(kind, key string) string }
type Options struct {
	Repository repository.Repository
	Clock      func() time.Time
	Jobs       JobAcceptor
	Grants     GrantResolver
	Scanner    TagScanner
	Files      FileRemover
	IDs        IDSource
	// Artwork receives the embedded covers that a scan stores. Nil keeps scans artwork-free.
	Artwork ArtworkStore
}
type Service struct {
	options     Options
	schemas     map[string]*openapi3.SchemaRef
	contractErr error
}

func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Scanner == nil {
		o.Scanner = ProductionScanner{}
	}
	if o.Files == nil {
		o.Files = diskRemover{}
	}
	if o.IDs == nil {
		o.IDs = stableIDs{}
	}
	d, e := openapi3.NewLoader().LoadFromData(registry.Spec)
	s := &Service{options: o, contractErr: e}
	if e == nil {
		s.schemas = d.Components.Schemas
	}
	return s
}

type stableIDs struct{}

func (stableIDs) ID(kind, key string) string { return kind + "_" + digest(raw(key))[:32] }

type diskRemover struct{}

func (diskRemover) Remove(path string) error { return os.Remove(path) }

// ProductionScanner uses the shared tag reader. It records each embedded cover by hash
// and does not decode audio. Context cancellation is checked around the legacy scan.
type ProductionScanner struct{}

func (ProductionScanner) Scan(ctx context.Context, paths []string) ([]scanner.Song, error) {
	for _, p := range paths {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		if e := filepath.WalkDir(p, func(_ string, _ os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			return ctx.Err()
		}); e != nil {
			return nil, e
		}
	}
	result := scanner.ScanLibrary(paths, "")
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	return result.Songs, nil
}
func raw(v any) []byte       { b, _ := json.Marshal(v); return b }
func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func failure(e error) error {
	if e == nil {
		return nil
	}
	var a *apicore.APIError
	if errors.As(e, &a) {
		return a
	}
	if errors.Is(e, context.Canceled) {
		return apicore.Cancelled()
	}
	if errors.Is(e, context.DeadlineExceeded) {
		return apicore.DeadlineExceeded()
	}
	if errors.Is(e, os.ErrPermission) {
		return apicore.PermissionDenied()
	}
	if errors.Is(e, os.ErrNotExist) {
		return apicore.NotFound()
	}
	return apicore.InternalError()
}
func (s *Service) validate(name string, v any) error {
	if s.contractErr != nil {
		return apicore.InternalError()
	}
	var x any
	if json.Unmarshal(raw(v), &x) != nil {
		return apicore.InvalidRequest()
	}
	schema := s.schemas[name]
	if schema == nil {
		return apicore.InternalError()
	}
	if schema.Value.VisitJSON(x) != nil {
		return apicore.InvalidRequest()
	}
	return nil
}
func next(rev string) (string, error) {
	n, e := strconv.ParseUint(rev, 10, 64)
	if e != nil || n == ^uint64(0) {
		return "", apicore.ResourceBusy()
	}
	return strconv.FormatUint(n+1, 10), nil
}
func list[T any](snap repository.Snapshot, col string) (map[string]T, error) {
	out := map[string]T{}
	after := ""
	for {
		rows, cursor := snap.List(col, repository.ListOptions{After: after, Limit: 200})
		for _, row := range rows {
			var v T
			if json.Unmarshal(row.Value, &v) != nil {
				return nil, apicore.InternalError()
			}
			out[row.ID] = v
		}
		if cursor == "" {
			break
		}
		after = cursor
	}
	return out, failure(snap.Err())
}

// Acceptance is serialised across instances sharing the process. JobDefinition
// input is the durable acceptance identity because Accept has no receipt hook.
var acceptanceMu sync.Mutex

type acceptedInput struct {
	Key     string          `json:"libraryjobsKey"`
	Hash    string          `json:"hash"`
	Request json.RawMessage `json:"request"`
}

func (s *Service) ScanLibrary(ctx context.Context, c application.Caller, q api.ScanLibraryRequest) (api.Job, error) {
	if e := s.validate("ScanLibraryRequest", q); e != nil {
		return api.Job{}, e
	}
	if c.Principal.Kind != apicore.Local {
		return api.Job{}, apicore.PermissionDenied()
	}
	return s.accept(ctx, c, "scanLibrary", "scanResult", q, func(snap repository.Snapshot, _ bool) (*runner, error) {
		roots, e := list[api.FileLocator](snap, storage.LibraryRootLocators)
		if e != nil {
			return nil, e
		}
		paths := []string{}
		ids := []string{}
		if q.Body.RootIds == nil && q.Body.GrantIds == nil {
			for id := range roots {
				ids = append(ids, id)
			}
		} else if q.Body.RootIds != nil {
			ids = append(ids, (*q.Body.RootIds)...)
		}
		for _, id := range ids {
			if _, ok := snap.Get(storage.LibraryRoots, id); !ok {
				return nil, apicore.NotFound()
			}
			loc, ok := roots[id]
			if !ok {
				return nil, apicore.NotFound()
			}
			paths = append(paths, loc.Path)
		}
		if q.Body.GrantIds != nil {
			p, e := s.resolve(ctx, c, *q.Body.GrantIds, "directory")
			if e != nil {
				return nil, e
			}
			paths = append(paths, p...)
		}
		return &runner{paths: unique(paths), scan: true}, nil
	})
}
func (s *Service) ImportLocalFiles(ctx context.Context, c application.Caller, q api.ImportLocalFilesRequest) (api.Job, error) {
	if e := s.validate("ImportLocalFilesRequest", q); e != nil {
		return api.Job{}, e
	}
	if q.Body.Purpose != "track" {
		unit := "P3-03"
		if q.Body.Purpose == "lyrics" {
			unit = "P3-05"
		}
		e := apicore.CapabilityUnavailable()
		e.Message = "purpose is handled by " + unit
		e.Details = api.CapabilityErrorDetails{Kind: "capability", Reason: unit}
		return api.Job{}, e
	}
	if c.Principal.Kind != apicore.Local {
		return api.Job{}, apicore.PermissionDenied()
	}
	return s.accept(ctx, c, "importLocalFiles", "localFileImportResult", q, func(_ repository.Snapshot, _ bool) (*runner, error) {
		paths, e := s.resolve(ctx, c, q.Body.GrantIds, "file")
		return &runner{paths: unique(paths)}, e
	})
}
func (s *Service) DeleteTracks(ctx context.Context, c application.Caller, q api.DeleteTracksRequest) (api.Job, error) {
	if e := s.validate("DeleteTracksRequest", q); e != nil {
		return api.Job{}, e
	}
	if q.Body.Mode == "trashLocalFile" && c.Principal.Kind != apicore.Local {
		return api.Job{}, apicore.PermissionDenied()
	}
	return s.accept(ctx, c, "deleteTracks", "deletionResult", q, func(snap repository.Snapshot, replay bool) (*runner, error) {
		// The expected revision guards acceptance only; a replay of an already
		// accepted delete rebuilds the runner after that revision has moved on.
		if !replay && snap.Revision() != q.Body.ExpectedRevision {
			e := apicore.RevisionConflict()
			e.CurrentRevision = snap.Revision()
			return nil, e
		}
		return &runner{deleting: true, removeFiles: q.Body.Mode == "trashLocalFile", ids: unique(q.Body.TrackIds)}, nil
	})
}
func (s *Service) resolve(ctx context.Context, c application.Caller, ids []string, want api.FileGrantKind) ([]string, error) {
	if s.options.Grants == nil && len(ids) > 0 {
		return nil, apicore.DependencyUnavailable()
	}
	out := []string{}
	for _, id := range ids {
		paths, kind, e := s.options.Grants.ResolveGrant(ctx, c, id)
		if e != nil {
			return nil, failure(e)
		}
		if kind != want || len(paths) == 0 || (want == "directory" && len(paths) != 1) {
			return nil, apicore.InvalidRequest()
		}
		for _, p := range paths {
			if !filepath.IsAbs(p) || strings.ContainsRune(p, 0) {
				return nil, apicore.InvalidRequest()
			}
			out = append(out, filepath.Clean(p))
		}
	}
	return out, nil
}
func unique(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, v := range in {
		if !seen[v] {
			out = append(out, v)
			seen[v] = true
		}
	}
	return out
}
func (s *Service) accept(ctx context.Context, c application.Caller, op, kind string, q any, prepare func(repository.Snapshot, bool) (*runner, error)) (api.Job, error) {
	if c.RequestID == "" {
		return api.Job{}, apicore.InvalidRequest()
	}
	if s.options.Repository == nil || s.options.Jobs == nil {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	acceptanceMu.Lock()
	defer acceptanceMu.Unlock()
	key := digest(raw([]string{string(c.Principal.Kind), c.Principal.DeviceID, c.Principal.CredentialGeneration, op, c.RequestID}))
	hash := digest(raw(q))
	for attempt := 0; attempt < 8; attempt++ {
		ownerCaller := c
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return api.Job{}, failure(e)
		}
		if receipt, exists := snap.Receipt("libraryjobs:request:" + key); exists {
			var saved struct {
				Hash     string  `json:"hash"`
				Response api.Job `json:"response"`
			}
			if json.Unmarshal(receipt.Response, &saved) != nil || snap.Err() != nil {
				snap.Close()
				return api.Job{}, apicore.InternalError()
			}
			if saved.Hash != hash {
				snap.Close()
				return api.Job{}, apicore.PreconditionFailed()
			}
			if saved.Response.JobId != "" {
				snap.Close()
				return saved.Response, nil
			}
		}
		defs, e := list[api.JobDefinition](snap, storage.JobDefinitions)
		if e != nil {
			snap.Close()
			return api.Job{}, e
		}
		for id, d := range defs {
			var saved acceptedInput
			if json.Unmarshal(raw(d.Input), &saved) != nil || saved.Key != key {
				continue
			}
			if saved.Hash != hash {
				snap.Close()
				return api.Job{}, apicore.PreconditionFailed()
			}
			record, ok := snap.Job(id)
			readErr := snap.Err()
			if readErr != nil {
				snap.Close()
				return api.Job{}, failure(readErr)
			}
			var j api.Job
			if !ok || json.Unmarshal(record.Value, &j) != nil {
				snap.Close()
				return j, apicore.InternalError()
			}
			if j.Status == "queued" {
				// The accept commit is durable before Start runs, so a Start failure
				// or a crash in between strands the job in queued and this replay is
				// the only path that ever sees it again. Start refuses jobs that are
				// not queued, so retrying it here cannot double-run a live job.
				if r, e := prepare(snap, true); e == nil {
					r.service = s
					r.id = j.JobId
					r.kind = kind
					_ = s.options.Jobs.Start(j.JobId, r)
				}
			}
			snap.Close()
			return initialJob(j), nil
		}
		var identity api.LocalIdentity
		if c.Principal.Kind == apicore.Local && c.Principal.DeviceID == "" {
			b, ok := snap.Get(storage.LocalIdentity, storage.SingletonID)
			if !ok {
				snap.Close()
				return api.Job{}, apicore.DependencyUnavailable()
			}
			if json.Unmarshal(b, &identity) != nil || s.validate("LocalIdentity", identity) != nil {
				snap.Close()
				return api.Job{}, apicore.InternalError()
			}
			ownerCaller.Principal.DeviceID = identity.DeviceId
		}
		revision := snap.Revision()
		r, e := prepare(snap, false)
		readErr := snap.Err()
		snap.Close()
		if e != nil {
			return api.Job{}, failure(e)
		}
		if readErr != nil {
			return api.Job{}, failure(readErr)
		}
		j, e := s.options.Jobs.AcceptInCommit(ctx, jobs.AcceptRequest{OperationID: op, Owner: ownerCaller.Principal, Input: raw(acceptedInput{key, hash, raw(q)}), ResultKind: kind}, jobs.CommitExtras{ExpectedRevision: &revision, Receipt: &repository.Receipt{Key: "libraryjobs:request:" + key, Response: raw(struct {
			Hash string `json:"hash"`
		}{hash})}})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			return j, failure(e)
		}
		r.service = s
		r.id = j.JobId
		r.kind = kind
		if e = s.options.Jobs.Start(j.JobId, r); e != nil {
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

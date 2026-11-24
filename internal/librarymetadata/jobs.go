package librarymetadata

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type acceptance struct {
	Hash string  `json:"hash"`
	Job  api.Job `json:"job"`
}
type work struct {
	RequestKey string
	InputHash  string
	Paths      []string
	Operation  string
	Caller     application.Caller
	Update     api.TrackMetadataUpdate
	Album      *api.SetAlbumArtworkRequest
	Import     *api.LocalFileImport
	IDs        []string
}

func (s *Service) UpdateTrackMetadata(ctx context.Context, c application.Caller, q api.UpdateTrackMetadataRequest) (api.Job, error) {
	if e := s.validate("UpdateTrackMetadataRequest", q); e != nil {
		return api.Job{}, e
	}
	if q.Body.Patch.AlbumId != nil && q.Body.Patch.AlbumTitle != nil {
		return api.Job{}, apicore.InvalidRequest()
	}
	return s.accept(ctx, c, "updateTrackMetadata", q, work{Update: q.Body, IDs: q.Body.TrackIds}, q.Body.ExpectedRevision)
}
func (s *Service) ReloadTrackTags(ctx context.Context, c application.Caller, q api.ReloadTrackTagsRequest) (api.Job, error) {
	if e := s.validate("ReloadTrackTagsRequest", q); e != nil {
		return api.Job{}, e
	}
	return s.accept(ctx, c, "reloadTrackTags", q, work{IDs: q.Body.TrackIds}, "")
}
func (s *Service) SetAlbumArtwork(ctx context.Context, c application.Caller, q api.SetAlbumArtworkRequest) (api.Job, error) {
	if e := s.validate("SetAlbumArtworkRequest", q); e != nil {
		return api.Job{}, e
	}
	return s.accept(ctx, c, "setAlbumArtwork", q, work{Album: &q, IDs: []string{q.Path.Id}}, q.Body.ExpectedRevision)
}
func (s *Service) ImportArtwork(ctx context.Context, c application.Caller, q api.LocalFileImport) (api.Job, error) {
	if c.Principal.Kind != apicore.Local {
		return api.Job{}, apicore.PermissionDenied()
	}
	if e := s.validate("LocalFileImport", q); e != nil {
		return api.Job{}, e
	}
	if q.Purpose != "artwork" {
		return api.Job{}, apicore.InvalidRequest()
	}
	if s.options.Grants == nil || s.options.Artwork == nil {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	return s.accept(ctx, c, "importLocalFiles", q, work{Import: &q}, "")
}
func (s *Service) accept(ctx context.Context, c application.Caller, op string, input any, w work, expected string) (api.Job, error) {
	if c.RequestID == "" {
		return api.Job{}, apicore.InvalidRequest()
	}
	if s.options.Jobs == nil {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	s.acceptMu.Lock()
	defer s.acceptMu.Unlock()
	key := "librarymetadata:" + digest(raw([]string{string(c.Principal.Kind), c.Principal.DeviceID, c.Principal.CredentialGeneration, op, c.RequestID}))
	hash := digest(raw(struct {
		Op    string
		Input any
	}{op, input}))
	for attempt := 0; attempt < 8; attempt++ {
		w.Paths = nil
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return api.Job{}, failure(e)
		}
		saved, exists := snap.Receipt(key)
		if snap.Err() != nil {
			err := snap.Err()
			snap.Close()
			return api.Job{}, failure(err)
		}
		if exists {
			var a acceptance
			if json.Unmarshal(saved.Response, &a) != nil {
				snap.Close()
				return api.Job{}, apicore.InternalError()
			}
			if a.Hash != hash {
				snap.Close()
				return api.Job{}, apicore.PreconditionFailed()
			}
			if a.Job.JobId != "" {
				snap.Close()
				return a.Job, nil
			}
		}
		if previous, restart, found, err := findAcceptance(snap, key, hash); err != nil || found {
			snap.Close()
			if restart != nil {
				// The accept commit is durable before Start runs, so a Start failure
				// or a crash in between strands the job in queued and this replay is
				// the only path that ever sees it again. Start refuses jobs that are
				// not queued, so retrying it here cannot double-run a live job.
				_ = s.options.Jobs.Start(previous.JobId, &runner{service: s, work: *restart, id: previous.JobId})
			}
			return previous, err
		}
		commitRevision := snap.Revision()
		revision := commitRevision
		if w.Album != nil {
			a, err := load[api.Album](snap, storage.Albums, w.Album.Path.Id)
			if err != nil {
				snap.Close()
				return api.Job{}, err
			}
			revision = a.Revision
		} else {
			for _, id := range w.IDs {
				if _, err := load[api.Track](snap, storage.Tracks, id); err != nil {
					snap.Close()
					return api.Job{}, err
				}
			}
		}
		if expected != "" && expected != revision {
			snap.Close()
			err := apicore.RevisionConflict()
			err.CurrentRevision = revision
			return api.Job{}, err
		}
		owner := c.Principal
		if owner.Kind == apicore.Local && owner.DeviceID == "" {
			v, err := load[api.LocalIdentity](snap, storage.LocalIdentity, storage.SingletonID)
			if err != nil {
				snap.Close()
				return api.Job{}, apicore.DependencyUnavailable()
			}
			owner.DeviceID = v.DeviceId
		}
		for _, id := range w.IDs {
			if w.Album == nil {
				if err := checkOwner(snap, id, owner.DeviceID); err != nil {
					snap.Close()
					return api.Job{}, err
				}
			}
		}
		readErr := snap.Err()
		snap.Close()
		if readErr != nil {
			return api.Job{}, failure(readErr)
		}
		if w.Import != nil {
			for _, grant := range w.Import.GrantIds {
				paths, kind, err := s.options.Grants.ResolveGrant(ctx, c, grant)
				if err != nil {
					return api.Job{}, failure(err)
				}
				if kind != "file" {
					return api.Job{}, apicore.InvalidRequest()
				}
				for _, path := range paths {
					if !filepath.IsAbs(path) {
						return api.Job{}, apicore.InvalidRequest()
					}
				}
				w.Paths = append(w.Paths, paths...)
			}
		}
		w.RequestKey = key
		w.InputHash = hash
		w.Operation = op
		w.Caller = c
		var owned work
		if json.Unmarshal(raw(w), &owned) != nil {
			return api.Job{}, apicore.InternalError()
		}
		w = owned
		seen := map[string]bool{}
		ids := []string{}
		for _, id := range w.IDs {
			if !seen[id] {
				ids = append(ids, id)
				seen[id] = true
			}
		}
		w.IDs = ids
		kind := map[string]string{"updateTrackMetadata": "metadataUpdateResult", "reloadTrackTags": "tagReloadResult", "setAlbumArtwork": "artworkAssignmentResult", "importLocalFiles": "localFileImportResult"}[op]
		job, e := s.options.Jobs.AcceptInCommit(ctx, jobs.AcceptRequest{OperationID: op, Owner: owner, Input: raw(w), ResultKind: kind}, jobs.CommitExtras{ExpectedRevision: &commitRevision, Receipt: &repository.Receipt{Key: key, Response: raw(acceptance{Hash: hash})}})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			return job, failure(e)
		}
		e = s.options.Jobs.Start(job.JobId, &runner{service: s, work: w, id: job.JobId})
		return job, failure(e)
	}
	return api.Job{}, apicore.ResourceBusy()
}

// The receipt and durable input bind the initial response to one accepted Job.
// A job still queued when its acceptance is replayed was stranded by a failed or
// interrupted Start; its stored work is returned so the caller can start it.
func findAcceptance(snap repository.Snapshot, key, hash string) (api.Job, *work, bool, error) {
	after := ""
	for {
		entities, cursor := snap.List(storage.JobDefinitions, repository.ListOptions{After: after, Limit: 200})
		for _, entity := range entities {
			var definition api.JobDefinition
			if json.Unmarshal(entity.Value, &definition) != nil {
				return api.Job{}, nil, false, apicore.InternalError()
			}
			var saved struct {
				RequestKey string
				InputHash  string
			}
			if json.Unmarshal(raw(definition.Input), &saved) != nil || saved.RequestKey != key {
				continue
			}
			if saved.InputHash != hash {
				return api.Job{}, nil, false, apicore.PreconditionFailed()
			}
			record, exists := snap.Job(definition.JobId)
			if !exists {
				return api.Job{}, nil, false, apicore.InternalError()
			}
			var current api.Job
			if json.Unmarshal(record.Value, &current) != nil {
				return api.Job{}, nil, false, apicore.InternalError()
			}
			initial := api.Job{JobId: current.JobId, OperationId: current.OperationId, OwnerDeviceId: current.OwnerDeviceId, Status: "queued", Revision: "1", Progress: api.JobProgress{Stage: "queued"}, ResumeCapability: "none", ResultKind: current.ResultKind}
			var restart *work
			if current.Status == "queued" {
				var stored work
				if json.Unmarshal(raw(definition.Input), &stored) != nil {
					return api.Job{}, nil, false, apicore.InternalError()
				}
				restart = &stored
			}
			return initial, restart, true, failure(snap.Err())
		}
		if snap.Err() != nil {
			return api.Job{}, nil, false, failure(snap.Err())
		}
		if cursor == "" {
			break
		}
		after = cursor
	}
	return api.Job{}, nil, false, nil
}

// Package loudnessjobs implements durable loudness and audio normalisation jobs.
package loudnessjobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type JobAcceptor interface {
	Accept(context.Context, jobs.AcceptRequest) (api.Job, error)
	Start(string, jobs.Runner) error
}
type Analyser interface {
	Measure(context.Context, string, api.LoudnessMeasurementMetric) (float64, error)
}
type Encoder interface {
	Encode(context.Context, string, string, float64, api.DiscEncoding) error
}
type GrantResolver interface {
	ResolveGrant(ctx context.Context, caller application.Caller, id api.GrantId) (paths []string, kind api.FileGrantKind, err error)
}
type PlaybackGainReader interface {
	CurrentGain(ctx context.Context) (sessionId string, gainDb *float64, measured *float64, ok bool, err error)
}

// PlaybackDiagnostics is assignment-compatible with DiagnosticSnapshot.Playback.
// A missing normalisationGainDb denotes unavailable measurement; the merger must
// also append "playback.normalisationGainDb" to unavailableSources.
type PlaybackDiagnostics = struct {
	LiveCorrectionGainLinear *float64       `json:"liveCorrectionGainLinear,omitempty"`
	NormalisationGainDb      *float64       `json:"normalisationGainDb,omitempty"`
	SessionId                *api.SessionId `json:"sessionId,omitempty"`
}
type Options struct {
	Repository repository.Repository
	Clock      func() time.Time
	Jobs       JobAcceptor
	Analyser   Analyser
	Encoder    Encoder
	Grants     GrantResolver
	Playback   PlaybackGainReader
}
type Service struct {
	options     Options
	schemas     map[string]*openapi3.SchemaRef
	contractErr error
	acceptMu    sync.Mutex
	filesMu     sync.Mutex
}

func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	doc, e := openapi3.NewLoader().LoadFromData(registry.Spec)
	s := &Service{options: o, contractErr: e}
	if e == nil {
		s.schemas = doc.Components.Schemas
	}
	return s
}
func (s *Service) validate(name string, v any) error {
	if s.contractErr != nil {
		return apicore.InternalError()
	}
	b, e := json.Marshal(v)
	if e != nil {
		return apicore.InvalidRequest()
	}
	var x any
	if json.Unmarshal(b, &x) != nil {
		return apicore.InvalidRequest()
	}
	if s.schemas[name] == nil {
		return apicore.InternalError()
	}
	if s.schemas[name].Value.VisitJSON(x) != nil {
		return apicore.InvalidRequest()
	}
	return nil
}
func publicError(e error) error {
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
	if errors.Is(e, repository.ErrRevisionConflict) {
		return apicore.ResourceBusy()
	}
	return apicore.InternalError()
}
func digest(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
func jsonBytes(v any) []byte { b, _ := json.Marshal(v); return b }
func next(rev string) (string, error) {
	n, e := strconv.ParseUint(rev, 10, 64)
	if e != nil || n == ^uint64(0) {
		return "", apicore.ResourceBusy()
	}
	return strconv.FormatUint(n+1, 10), nil
}
func entity(collection, id string, v any) repository.EntityChange {
	return repository.EntityChange{Collection: collection, ID: id, Value: jsonBytes(v)}
}
func add(commit *repository.CommitRequest, v repository.EntityChange) {
	commit.Entities = append(commit.Entities, v)
	commit.ChangeLog = append(commit.ChangeLog, repository.ChangeLogEntry{Collection: v.Collection, ID: v.ID, Value: v.Value, Delete: v.Delete})
}
func read[T any](snap repository.Snapshot, collection, id string) (T, error) {
	var v T
	b, ok := snap.Get(collection, id)
	if snap.Err() != nil {
		return v, apicore.InternalError()
	}
	if !ok {
		return v, apicore.NotFound()
	}
	if json.Unmarshal(b, &v) != nil {
		return v, apicore.InternalError()
	}
	return v, nil
}
func (s *Service) AnalyseLoudness(ctx context.Context, c application.Caller, q api.AnalyseLoudnessRequest) (api.Job, error) {
	if e := s.validate("AnalyseLoudnessRequest", q); e != nil {
		return api.Job{}, e
	}
	if s.options.Analyser == nil {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	return s.accept(ctx, c, "analyseLoudness", q, q.Body.TrackIds, string(q.Body.Metric), nil)
}
func (s *Service) NormaliseAudio(ctx context.Context, c application.Caller, q api.NormaliseAudioRequest) (api.Job, error) {
	if e := s.validate("NormaliseAudioRequest", q); e != nil {
		return api.Job{}, e
	}
	b := q.Body
	explicit := b.ExplicitGainDb != nil
	target := b.TargetMetric != nil && b.TargetValue != nil
	if explicit == target || (!target && (b.TargetMetric != nil || b.TargetValue != nil)) {
		return api.Job{}, apicore.InvalidRequest()
	}
	if b.OutputMode == "separate" && b.OutputGrantId == nil || b.OutputMode == "overwrite" && b.OutputGrantId != nil {
		return api.Job{}, apicore.InvalidRequest()
	}
	if c.Principal.Kind != apicore.Local {
		return api.Job{}, apicore.PermissionDenied()
	}
	if s.options.Encoder == nil || (!explicit && s.options.Analyser == nil) {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	return s.accept(ctx, c, "normaliseAudio", q, b.TrackIds, "", &b)
}

type acceptedInput struct {
	Key     string          `json:"key"`
	Hash    string          `json:"hash"`
	Request json.RawMessage `json:"request"`
}
type acceptedReceipt struct {
	Hash string  `json:"hash"`
	Job  api.Job `json:"job"`
}

func (s *Service) accept(ctx context.Context, c application.Caller, op string, q any, ids []string, metric string, n *api.NormalisationCreate) (api.Job, error) {
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			return api.Job{}, apicore.InvalidRequest()
		}
		seen[id] = true
	}
	if c.RequestID == "" {
		return api.Job{}, apicore.InvalidRequest()
	}
	if s.options.Repository == nil || s.options.Jobs == nil {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	s.acceptMu.Lock()
	defer s.acceptMu.Unlock()
	key := "loudness:accept:" + digest(jsonBytes([]string{string(c.Principal.Kind), c.Principal.DeviceID, c.Principal.CredentialGeneration, op, c.RequestID}))
	input := acceptedInput{Key: key, Hash: digest(jsonBytes(q)), Request: jsonBytes(q)}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return api.Job{}, publicError(e)
	}
	var replay *api.Job
	var existing *api.Job
	if rec, ok := snap.Receipt(key); ok {
		var stored acceptedReceipt
		e = json.Unmarshal(rec.Response, &stored)
		readErr := snap.Err()
		if e != nil || readErr != nil {
			snap.Close()
			return api.Job{}, apicore.InternalError()
		}
		if stored.Hash != input.Hash {
			snap.Close()
			return api.Job{}, apicore.PreconditionFailed()
		}
		record, ok := snap.Job(stored.Job.JobId)
		var current api.Job
		if !ok || json.Unmarshal(record.Value, &current) != nil || snap.Err() != nil {
			snap.Close()
			return api.Job{}, apicore.InternalError()
		}
		if current.Status != "queued" {
			snap.Close()
			return stored.Job, nil
		}
		replay = &stored.Job
		existing = &current
	}
	// The durable input also covers an interrupted receipt write after Accept.
	after := ""
	for replay == nil {
		entries, cursor := snap.List(storage.JobDefinitions, repository.ListOptions{After: after, Limit: 200})
		for _, entry := range entries {
			var def api.JobDefinition
			if json.Unmarshal(entry.Value, &def) != nil {
				snap.Close()
				return api.Job{}, apicore.InternalError()
			}
			var previous acceptedInput
			if json.Unmarshal(jsonBytes(def.Input), &previous) == nil && previous.Key == key {
				if previous.Hash != input.Hash {
					snap.Close()
					return api.Job{}, apicore.PreconditionFailed()
				}
				record, ok := snap.Job(def.JobId)
				var j api.Job
				if !ok || json.Unmarshal(record.Value, &j) != nil {
					snap.Close()
					return api.Job{}, apicore.InternalError()
				}
				existing = &j
			}
		}
		if cursor == "" {
			break
		}
		after = cursor
	}
	owner := c.Principal
	scopes := apicore.ScopeSet{}
	for scope := range owner.Scopes {
		scopes[scope] = struct{}{}
	}
	owner.Scopes = scopes
	if owner.Kind == apicore.Local {
		identity, err := read[api.LocalIdentity](snap, storage.LocalIdentity, storage.SingletonID)
		if err != nil {
			snap.Close()
			return api.Job{}, apicore.DependencyUnavailable()
		}
		owner.DeviceID = identity.DeviceId
	}
	readErr := snap.Err()
	snap.Close()
	if readErr != nil {
		return api.Job{}, publicError(readErr)
	}
	output := ""
	if n != nil && n.OutputMode == "separate" {
		if s.options.Grants == nil {
			return api.Job{}, apicore.DependencyUnavailable()
		}
		paths, kind, err := s.options.Grants.ResolveGrant(ctx, c, *n.OutputGrantId)
		if err != nil {
			return api.Job{}, publicError(err)
		}
		if kind != "directory" || len(paths) != 1 {
			return api.Job{}, apicore.InvalidRequest()
		}
		output = paths[0]
		if e = checkDirectory(output); e != nil {
			return api.Job{}, publicError(e)
		}
	}
	resultKind := "loudnessAnalysisResult"
	if n != nil {
		resultKind = "normalisationResult"
	}
	var j api.Job
	if existing != nil {
		j = *existing
	} else {
		j, e = s.options.Jobs.Accept(ctx, jobs.AcceptRequest{OperationID: op, Owner: owner, Input: jsonBytes(input), ResultKind: resultKind})
		if e != nil {
			return j, publicError(e)
		}
	}
	if replay == nil {
		for attempt := 0; attempt < 8; attempt++ {
			snap, e = s.options.Repository.Snapshot(ctx)
			if e != nil {
				return j, publicError(e)
			}
			rev := snap.Revision()
			readErr = snap.Err()
			snap.Close()
			if readErr != nil {
				return j, publicError(readErr)
			}
			_, e = s.options.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: rev, Receipts: []repository.Receipt{{Key: key, Response: jsonBytes(acceptedReceipt{input.Hash, j}), ExpiresAt: s.options.Clock().Add(24 * time.Hour)}}})
			if errors.Is(e, repository.ErrRevisionConflict) {
				continue
			}
			break
		}
		if e != nil {
			return j, publicError(e)
		}
	}
	if j.Status != "queued" {
		return j, nil
	}
	// Own all request memory before starting the background runner.
	ids = append([]string(nil), ids...)
	if n != nil {
		var owned api.NormalisationCreate
		json.Unmarshal(jsonBytes(n), &owned)
		n = &owned
	}
	e = s.options.Jobs.Start(j.JobId, &runner{s: s, id: j.JobId, ids: ids, metric: metric, normal: n, output: output})
	return j, publicError(e)
}
func (s *Service) PlaybackGainDiagnostics(ctx context.Context, _ application.Caller) (PlaybackDiagnostics, error) {
	var d PlaybackDiagnostics
	if s.options.Playback == nil {
		return d, nil
	}
	id, g, m, ok, e := s.options.Playback.CurrentGain(ctx)
	if e != nil {
		return d, publicError(e)
	}
	if id != "" {
		d.SessionId = &id
	}
	if ok && g != nil && m != nil && finite(*m) && finite(*g) && *g >= -24 && *g <= 12 {
		v := *g
		d.NormalisationGainDb = &v
	}
	return d, nil
}

// MergePlaybackGainDiagnostics preserves diagnostics supplied by other sources.
func (s *Service) MergePlaybackGainDiagnostics(ctx context.Context, c application.Caller, snapshot api.DiagnosticSnapshot) (api.DiagnosticSnapshot, error) {
	d, e := s.PlaybackGainDiagnostics(ctx, c)
	if e != nil {
		return snapshot, e
	}
	if snapshot.Playback != nil {
		d.LiveCorrectionGainLinear = snapshot.Playback.LiveCorrectionGainLinear
	}
	snapshot.Playback = &d
	sources := []string{}
	if snapshot.UnavailableSources != nil {
		for _, source := range *snapshot.UnavailableSources {
			if source != "playback.normalisationGainDb" && source != "playback.liveCorrectionGainLinear" {
				sources = append(sources, source)
			}
		}
	}
	if d.NormalisationGainDb == nil {
		sources = append(sources, "playback.normalisationGainDb")
	}
	if d.LiveCorrectionGainLinear == nil {
		sources = append(sources, "playback.liveCorrectionGainLinear")
	}
	snapshot.UnavailableSources = &sources
	return snapshot, nil
}

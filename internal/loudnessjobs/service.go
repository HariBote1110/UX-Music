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
	AcceptInCommit(context.Context, jobs.AcceptRequest, jobs.CommitExtras) (api.Job, error)
	Start(string, jobs.Runner) error
}
type Analyser interface {
	Measure(context.Context, string, api.LoudnessMeasurementMetric) (float64, error)
}
type Encoder interface {
	Encode(context.Context, string, string, float64, api.DiscEncoding) error
}

// KeptFormatEncoder encodes without a profile: the output keeps the format
// named by extension, using the legacy codec and picture rules.
type KeptFormatEncoder interface {
	EncodeKeptFormat(ctx context.Context, input, output string, gain float64, extension string) error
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
	return s.accept(ctx, c, "analyseLoudness", q, trackTargets(q.Body.TrackIds), string(q.Body.Metric), nil)
}
func (s *Service) NormaliseAudio(ctx context.Context, c application.Caller, q api.NormaliseAudioRequest) (api.Job, error) {
	if e := s.validate("NormaliseAudioRequest", q); e != nil {
		return api.Job{}, e
	}
	b := q.Body
	explicit := b.ExplicitGainDb != nil
	withTarget := b.TargetMetric != nil && b.TargetValue != nil
	if explicit == withTarget || (!withTarget && (b.TargetMetric != nil || b.TargetValue != nil)) {
		return api.Job{}, apicore.InvalidRequest()
	}
	if b.OutputMode == "separate" && b.OutputGrantId == nil || b.OutputMode == "overwrite" && b.OutputGrantId != nil {
		return api.Job{}, apicore.InvalidRequest()
	}
	if b.OutputMode == "overwrite" && b.Profile != nil {
		return api.Job{}, apicore.InvalidRequest()
	}
	tracks := b.TrackIds != nil && len(*b.TrackIds) > 0
	grantsGiven := b.GrantIds != nil && len(*b.GrantIds) > 0
	if tracks == grantsGiven {
		return api.Job{}, apicore.InvalidRequest()
	}
	preventClipping := b.PreventClipping != nil && *b.PreventClipping
	if c.Principal.Kind != apicore.Local {
		return api.Job{}, apicore.PermissionDenied()
	}
	if s.options.Encoder == nil || (!explicit && s.options.Analyser == nil) || (preventClipping && s.options.Analyser == nil) {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	if _, ok := s.options.Encoder.(KeptFormatEncoder); b.Profile == nil && !ok {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	var targets []target
	if tracks {
		targets = trackTargets(*b.TrackIds)
	} else {
		var e error
		if targets, e = s.grantTargets(ctx, c, *b.GrantIds); e != nil {
			return api.Job{}, e
		}
	}
	return s.accept(ctx, c, "normaliseAudio", q, targets, "", &b)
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

func (s *Service) accept(ctx context.Context, c application.Caller, op string, q any, targets []target, metric string, n *api.NormalisationCreate) (api.Job, error) {
	seen := map[string]bool{}
	for _, t := range targets {
		if seen[t.key()] {
			return api.Job{}, apicore.InvalidRequest()
		}
		seen[t.key()] = true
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
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return api.Job{}, publicError(e)
		}
		if rec, ok := snap.Receipt(key); ok {
			var stored acceptedReceipt
			if json.Unmarshal(rec.Response, &stored) != nil {
				snap.Close()
				return api.Job{}, apicore.InternalError()
			}
			if stored.Hash != input.Hash {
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
					var saved acceptedInput
					if json.Unmarshal(jsonBytes(d.Input), &saved) == nil && saved.Key == key {
						record, ok := snap.Job(d.JobId)
						var j api.Job
						if !ok || json.Unmarshal(record.Value, &j) != nil || snap.Err() != nil {
							snap.Close()
							return api.Job{}, apicore.InternalError()
						}
						snap.Close()
						initial := api.Job{JobId: j.JobId, OperationId: j.OperationId, OwnerDeviceId: j.OwnerDeviceId, Status: "queued", Revision: "1", Progress: api.JobProgress{Stage: "queued"}, ResumeCapability: j.ResumeCapability, ResultKind: j.ResultKind}
						if j.Status == "queued" {
							output, e := s.outputPath(ctx, c, n)
							if e != nil {
								return initial, e
							}
							return initial, s.startJob(initial, targets, metric, n, output)
						}
						return initial, nil
					}
				}
				if snap.Err() != nil || more == "" {
					snap.Close()
					return api.Job{}, apicore.InternalError()
				}
				after = more
			}
		}
		revision := snap.Revision()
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
		output, e := s.outputPath(ctx, c, n)
		if e != nil {
			return api.Job{}, e
		}
		resultKind := "loudnessAnalysisResult"
		if n != nil {
			resultKind = "normalisationResult"
		}
		j, e := s.options.Jobs.AcceptInCommit(ctx, jobs.AcceptRequest{OperationID: op, Owner: owner, Input: jsonBytes(input), ResultKind: resultKind}, jobs.CommitExtras{ExpectedRevision: &revision, Receipt: &repository.Receipt{Key: key, Response: jsonBytes(acceptedReceipt{Hash: input.Hash})}})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			return j, publicError(e)
		}
		return j, s.startJob(j, targets, metric, n, output)
	}
	return api.Job{}, apicore.ResourceBusy()
}
func (s *Service) outputPath(ctx context.Context, c application.Caller, n *api.NormalisationCreate) (string, error) {
	if n == nil || n.OutputMode != "separate" {
		return "", nil
	}
	if s.options.Grants == nil {
		return "", apicore.DependencyUnavailable()
	}
	paths, kind, e := s.options.Grants.ResolveGrant(ctx, c, *n.OutputGrantId)
	if e != nil {
		return "", publicError(e)
	}
	if kind != "directory" || len(paths) != 1 {
		return "", apicore.InvalidRequest()
	}
	if e = checkDirectory(paths[0]); e != nil {
		return "", publicError(e)
	}
	return paths[0], nil
}
func (s *Service) startJob(j api.Job, targets []target, metric string, n *api.NormalisationCreate, output string) error {
	targets = append([]target(nil), targets...)
	if n != nil {
		var owned api.NormalisationCreate
		if json.Unmarshal(jsonBytes(n), &owned) != nil {
			return apicore.InternalError()
		}
		n = &owned
	}
	return publicError(s.options.Jobs.Start(j.JobId, &runner{s: s, id: j.JobId, targets: targets, metric: metric, normal: n, output: output}))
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

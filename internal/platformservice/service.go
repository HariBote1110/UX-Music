// Package platformservice owns local platform operations and process-local grants.
package platformservice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
)

type DialogPresenter interface {
	// Select returns no paths on user cancellation and must honour ctx cancellation.
	// Presenters receive the originating request ID through DialogRequestID.
	Select(context.Context, api.FileSelectionRequest) ([]string, error)
}
type DependencyInfo struct {
	Problem       api.DependencyProblem
	Available     bool
	Path, Version string
}
type DependencyProbe interface {
	Probe(context.Context, string) (DependencyInfo, error)
}
type RuntimeSample struct {
	GoHeapAllocBytes, GoSysBytes uint64
	RSSBytes                     *uint64
	GoroutineCount               int
	CPUPercent                   *float64
}
type RuntimeStats interface {
	Sample(context.Context) (RuntimeSample, error)
}

// PlaybackSample matches the generated diagnostic section without importing its provider.
type PlaybackSample = struct {
	LiveCorrectionGainLinear *float64       `json:"liveCorrectionGainLinear,omitempty"`
	NormalisationGainDb      *float64       `json:"normalisationGainDb,omitempty"`
	SessionId                *api.SessionId `json:"sessionId,omitempty"`
}
type PlaybackDiagnostics interface {
	PlaybackGainDiagnostics(context.Context, application.Caller) (PlaybackSample, error)
}
type VisualisationSource interface {
	Frame(context.Context, application.Caller, api.GetVisualisationRequest) (api.VisualisationFrame, error)
}
type InstanceStatus interface {
	Status(context.Context) (api.LocalInstanceStatus, error)
}

// ShutdownController completes draining before returning, without exiting the process.
// The transport must deliver the receipt before bootstrap terminates the process.
type ShutdownController interface{ Drain(context.Context) error }
type Options struct {
	RootsProvider func(context.Context) ([]string, error)
	LibraryRoots  []string
	AppDataDirs   []string
	Repository    repository.Repository
	Clock         func() time.Time
	Random        io.Reader
	Headless      bool
	Dialogs       DialogPresenter
	Dependencies  DependencyProbe
	Runtime       RuntimeStats
	Playback      PlaybackDiagnostics
	Visualisation VisualisationSource
	Instance      InstanceStatus
	Shutdown      ShutdownController
}
type Service struct {
	options         Options
	mu              sync.Mutex
	dialogOpen      bool
	dialogCancel    context.CancelFunc
	grants          map[api.GrantId]grant
	selections      map[string]selectionReceipt
	shutdownInputs  map[string]string
	shutdownDone    chan struct{}
	shutdownReceipt api.MutationReceipt
	shutdownErr     error
}
type selectionReceipt struct {
	Hash   string
	Result api.FileSelection
}

func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Random == nil {
		o.Random = rand.Reader
	}
	if o.Runtime == nil {
		o.Runtime = GoRuntimeStats{}
	}
	if o.Dependencies == nil {
		o.Dependencies = ExecDependencyProbe{}
	}
	o.LibraryRoots = append([]string{}, o.LibraryRoots...)
	o.AppDataDirs = append([]string{}, o.AppDataDirs...)
	return &Service{options: o, grants: map[api.GrantId]grant{}, selections: map[string]selectionReceipt{}, shutdownInputs: map[string]string{}}
}
func local(c application.Caller) error {
	if c.Principal.Kind != apicore.Local {
		return apicore.PermissionDenied()
	}
	return nil
}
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
	return apicore.InternalError()
}
func digest(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func requestKey(c application.Caller, op string) string {
	return "platformservice:" + digest([]string{string(c.Principal.Kind), c.Principal.DeviceID, c.Principal.CredentialGeneration, op, c.RequestID})
}

// randomID is called with mu held, including when an injected reader is used.
func (s *Service) randomID(prefix string) (string, error) {
	b := make([]byte, 24)
	if _, e := io.ReadFull(s.options.Random, b); e != nil {
		return "", apicore.InternalError()
	}
	return prefix + hex.EncodeToString(b), nil
}

type dialogRequestIDKey struct{}

func withDialogRequestID(ctx context.Context, requestID string) context.Context {
	return context.WithValue(ctx, dialogRequestIDKey{}, requestID)
}

// DialogRequestID returns the request ID of the selection that opened the presenter.
func DialogRequestID(ctx context.Context) string {
	id, _ := ctx.Value(dialogRequestIDKey{}).(string)
	return id
}
func cloneSelection(v api.FileSelection) api.FileSelection {
	v.Grants = append([]api.FileGrant{}, v.Grants...)
	return v
}

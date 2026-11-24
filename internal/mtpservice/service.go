// Package mtpservice implements local MTP operations independently of transports.
package mtpservice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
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
)

// ErrDisconnected must be returned when a backend loses its device connection.
var ErrDisconnected = errors.New("MTP device disconnected")

type GrantResolver interface {
	ResolveGrant(ctx context.Context, caller application.Caller, id api.GrantId) (paths []string, kind api.FileGrantKind, err error)
}
type GrantIssuer interface {
	IssueFileGrant(ctx context.Context, caller application.Caller, paths []string) (api.GrantId, error)
}
type LibraryImporter interface {
	ImportLocalFiles(context.Context, application.Caller, api.ImportLocalFilesRequest) (api.Job, error)
}
type JobAcceptor interface {
	AcceptInCommit(context.Context, jobs.AcceptRequest, jobs.CommitExtras) (api.Job, error)
	Start(string, jobs.Runner) error
}

// MtpBackend returns opaque entry/storage IDs. Implementations serialise their
// device handles and honour cancellation between files. Download writes exactly
// the supplied temporary file; Upload uses the supplied full device path.
type MtpBackend interface {
	Devices(context.Context) ([]api.MtpDevice, error)
	Open(context.Context, string) error
	Close(context.Context, string) error
	Storages(context.Context, string) ([]api.MtpStorage, error)
	Entries(context.Context, string, string, string) ([]api.MtpEntry, error)
	Mkdir(context.Context, string, string, string, string) (api.MtpEntry, error)
	Delete(context.Context, string, string, bool) error
	Upload(context.Context, string, string, string, string) error
	Download(context.Context, string, string, string) error
	Eject(context.Context, string) error
}
type Options struct {
	Repository repository.Repository
	Clock      func() time.Time
	Random     io.Reader
	Jobs       JobAcceptor
	Backend    MtpBackend
	Grants     GrantResolver
	Issuer     GrantIssuer
	Importer   LibraryImporter
}
type session struct {
	dto        api.MtpSession
	owner      string
	generation uint64
	active     int
}
type Service struct {
	options Options
	// Commands and acceptance are serialised; reads only hold mu for memory.
	command     sync.Mutex
	mu          sync.Mutex
	sessions    map[string]*session
	devices     map[string]string
	pages       map[string]cachedPage
	schemas     map[string]*openapi3.SchemaRef
	contractErr error
	// startFailed holds jobs whose acceptance committed but whose Start
	// failed in this process, so a retry can start them (see accept).
	startFailed map[string]bool
}

func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Random == nil {
		o.Random = rand.Reader
	}
	d, e := openapi3.NewLoader().LoadFromData(registry.Spec)
	s := &Service{options: o, sessions: map[string]*session{}, devices: map[string]string{}, pages: map[string]cachedPage{}, contractErr: e, startFailed: map[string]bool{}}
	if e == nil {
		s.schemas = d.Components.Schemas
	}
	return s
}
func raw(v any) []byte    { b, _ := json.Marshal(v); return b }
func digest(v any) string { h := sha256.Sum256(raw(v)); return hex.EncodeToString(h[:]) }
func subject(c application.Caller) string {
	return digest([]string{string(c.Principal.Kind), c.Principal.DeviceID, c.Principal.CredentialGeneration})
}
func (s *Service) token(prefix string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := make([]byte, 24)
	if _, e := io.ReadFull(s.options.Random, b); e != nil {
		return "", apicore.InternalError()
	}
	return prefix + hex.EncodeToString(b), nil
}
func (s *Service) validate(name string, v any) error {
	if s.contractErr != nil || s.schemas[name] == nil {
		return apicore.InternalError()
	}
	var x any
	if json.Unmarshal(raw(v), &x) != nil || s.schemas[name].Value.VisitJSON(x) != nil {
		return apicore.InvalidRequest()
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
	if errors.Is(e, ErrDisconnected) {
		a := apicore.NotFound()
		a.Details = api.ConflictErrorDetails{Kind: "conflict", Reason: "deviceDisconnected"}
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
func reason(e *apicore.APIError, why string) *apicore.APIError {
	e.Details = api.ConflictErrorDetails{Kind: "conflict", Reason: why}
	return e
}
func next(v string) (string, error) {
	n, e := strconv.ParseUint(v, 10, 64)
	if e != nil || n == ^uint64(0) {
		return "", apicore.ResourceBusy()
	}
	return strconv.FormatUint(n+1, 10), nil
}
func (s *Service) check(ctx context.Context, c application.Caller, name string, q any) error {
	if c.Principal.Kind != apicore.Local {
		return apicore.PermissionDenied()
	}
	if e := ctx.Err(); e != nil {
		return failure(e)
	}
	if s.options.Repository == nil || s.options.Backend == nil {
		return apicore.DependencyUnavailable()
	}
	return s.validate(name, q)
}
func (s *Service) get(c application.Caller, id string) (session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.sessions[id]
	if v == nil || v.owner != subject(c) || v.dto.State != "open" {
		return session{}, reason(apicore.NotFound(), "sessionEnded")
	}
	return *v, nil
}
func (s *Service) backendError(id string, e error) error {
	if errors.Is(e, ErrDisconnected) {
		s.mu.Lock()
		if v := s.sessions[id]; v != nil {
			v.dto.State = "closed"
			v.generation++
			if s.devices[v.dto.DeviceId] == id {
				delete(s.devices, v.dto.DeviceId)
			}
		}
		s.mu.Unlock()
	}
	return failure(e)
}
func (s *Service) bump(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.sessions[id]; v != nil {
		v.generation++
		v.dto.Revision = strconv.FormatUint(v.generation, 10)
	}
}
func (s *Service) snapshot(ctx context.Context) (repository.Snapshot, error) {
	v, e := s.options.Repository.Snapshot(ctx)
	return v, failure(e)
}

package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/events"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/localipc"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/offline"
	"ux-music-sidecar/internal/playback"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/internal/wailsapi"
)

// APIRuntimeOptions fixes process capabilities at construction. Ports override
// individual adapters; RepositoryDecorator instruments the same store handle.
type APIRuntimeOptions struct {
	HostPlayer          HostPlayer
	hostTicks           <-chan time.Time
	Headless            bool
	DataDir             string
	Clock               func() time.Time
	Ports               application.Deps
	Verifier            apihttp.CredentialVerifier
	RepositoryDecorator func(repository.Repository) repository.Repository
}

// APIRuntime is the composition root. Transports are opt-in until Phase 5.
// The legacy store remains the owner of the single repository handle.
type APIRuntime struct {
	repo         repository.Repository
	Playback     *playback.Core
	Offline      *offline.Service
	Media        *runtimeMedia
	host         *hostEngine
	hostDeviceID string
	bootEpoch    string
	Jobs         *jobs.Service
	Broker       *events.Broker
	Facade       *application.Facade
	Dispatcher   *apicore.Dispatcher
	lan          http.Handler
	ipc          http.Handler
	ctx          context.Context
	cancel       context.CancelFunc
	detach       func()
	mu           sync.Mutex
	closed       bool
	core         *nativebridge.Core
	wails        *wailsapi.Facade
	closeOnce    sync.Once
	streams      sync.WaitGroup
}

var runtimeConstruction struct {
	sync.Mutex
	root   string
	active int
}

func NewAPIRuntime(ctx context.Context, o APIRuntimeOptions) (_ *APIRuntime, err error) {
	runtimeConstruction.Lock()
	defer runtimeConstruction.Unlock()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	dir := o.DataDir
	if dir == "" {
		dir = config.GetUserDataPath()
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if runtimeConstruction.active > 0 && runtimeConstruction.root != root {
		return nil, errors.New("API runtime data directory is already fixed")
	}
	previousDir := config.GetUserDataPath()
	config.SetUserDataPath(root)
	defer func() {
		if err != nil {
			config.SetUserDataPath(previousDir)
		}
	}()
	repo, err := store.Instance.Repository()
	if err != nil {
		return nil, err
	}
	if o.RepositoryDecorator != nil {
		repo = o.RepositoryDecorator(repo)
	}
	if repo == nil {
		return nil, errors.New("repository decorator returned nil")
	}
	if o.Clock == nil {
		o.Clock = time.Now
	}
	lifetime, cancel := context.WithCancel(ctx)
	r := &APIRuntime{repo: repo, ctx: lifetime, cancel: cancel}
	defer func() {
		if err != nil {
			cancel()
			if r.host != nil {
				r.host.close()
			}
			if r.Media != nil {
				r.Media.close()
			}
			if r.Jobs != nil {
				r.Jobs.Close()
			}
			if r.detach != nil {
				r.detach()
			}
			if r.Broker != nil {
				r.Broker.Close()
			}
		}
	}()
	r.Broker, err = events.NewBroker(events.Options{AckStore: committedDirectiveAck{}})
	if err != nil {
		return nil, err
	}
	if err = r.Broker.AttachRepository(repo); err != nil {
		return nil, err
	}
	if r.detach, err = r.watchRepository(o.Clock); err != nil {
		return nil, err
	}
	r.Jobs, err = jobs.New(repo, &jobNotifier{broker: r.Broker, repo: repo, clock: o.Clock, revisions: map[string]uint64{}})
	if err != nil {
		return nil, err
	}
	if err = r.Jobs.Recover(lifetime); err != nil {
		return nil, err
	}
	if err = r.wirePlayback(lifetime, o); err != nil {
		return nil, err
	}
	deps := o.Ports
	if deps.Offline == nil {
		deps.Offline = r.Offline
	}
	limits := application.New(application.Deps{}).Limits()
	if deps.Limits != nil {
		limits = *deps.Limits
	}
	limits.MaxOfflineBytes = "10737418240"
	deps.Limits = &limits
	if deps.Playback == nil {
		deps.Playback = runtimePlaybackView{r.Playback}
	}
	if deps.Media == nil {
		deps.Media = r.Media
	}
	// Only this read view adds a virtual, unpersisted contract default. All
	// commits and subscriptions still use the one store repository.
	deps.Repository = settingsDefaultRepository{Repository: repo}
	if deps.Settings == nil {
		deps.Settings = &runtimeSettings{repo: repo}
	}
	if deps.Device == nil {
		deps.Device = &runtimeDevice{repo: repo}
	}
	if deps.Jobs == nil {
		deps.Jobs = runtimeJobs{service: r.Jobs}
	}
	if deps.Events == nil {
		deps.Events = runtimeEvents{broker: r.Broker}
	}
	r.Facade = application.New(deps)
	r.Dispatcher, err = r.newDispatcher(o)
	if err != nil {
		return nil, err
	}
	routerOptions := apihttp.RouterOptions{Dispatcher: r.Dispatcher, Events: apihttp.BrokerSource{Broker: r.Broker}, Clock: o.Clock, Verifier: o.Verifier, Bytes: r.Media.ByteSource(), Leases: r.Media.LeaseVerifier()}
	r.lan, err = apihttp.NewRouter(routerOptions)
	if err != nil {
		return nil, err
	}
	r.ipc, err = apihttp.NewBridgeRouter(routerOptions)
	if err != nil {
		return nil, err
	}
	r.ipc = runtimeIPCHandler(r.ipc)
	if o.HostPlayer != nil {
		r.host, err = newHostEngine(r, o.HostPlayer, o.hostTicks, o.Clock)
		if err != nil {
			return nil, err
		}
	}
	runtimeConstruction.root = root
	runtimeConstruction.active++
	return r, nil
}

func (r *APIRuntime) LANHandler() http.Handler { return r.lan }
func (r *APIRuntime) ServeLocalIPC(ctx context.Context, listener net.Listener) error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return repository.ErrClosed
	}
	r.streams.Add(1)
	r.mu.Unlock()
	defer r.streams.Done()
	lifetime, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()
	return localipc.Serve(lifetime, listener, r.ipc)
}
func (r *APIRuntime) NativeBridge() *nativebridge.Core {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	if r.core == nil {
		r.core = nativebridge.NewCore(r.Dispatcher, nativebridge.BrokerSource{Broker: r.Broker}, nativebridge.Options{})
	}
	return r.core
}
func (r *APIRuntime) Wails(emitter wailsapi.Emitter) *wailsapi.Facade {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	if r.wails == nil {
		r.wails = wailsapi.New(r.Dispatcher, runtimeEventSource{r}, emitter)
	}
	return r.wails
}
func (r *APIRuntime) Close() {
	r.closeOnce.Do(func() {
		r.mu.Lock()
		r.closed = true
		core := r.core
		r.mu.Unlock()
		if r.host != nil {
			r.host.close()
		}
		r.Media.close()
		r.cancel()
		if core != nil {
			core.Shutdown(0)
		}
		r.Jobs.Close()
		r.detach()
		r.Broker.Close()
		r.streams.Wait()
		runtimeConstruction.Lock()
		runtimeConstruction.active--
		runtimeConstruction.Unlock()
	})
}

// This is deliberately unexported: App's Wails method surface cannot grow.
func (a *App) startAPIRuntime(ctx context.Context) {
	if a.apiRuntime != nil {
		return
	}
	// Phase 2 keeps HostPlayer nil: the legacy renderer owns SetOnFinished.
	// See progress/api-redesign/phase2-plan.md for the Phase 4/5 cutover.
	runtime, err := NewAPIRuntime(ctx, APIRuntimeOptions{Headless: CurrentServerMode() == ModeHeadless})
	if err != nil {
		fmt.Printf("[API] runtime construction failed: %v\n", err)
		return
	}
	a.apiRuntime = runtime
}

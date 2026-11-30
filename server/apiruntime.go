package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"crypto/tls"
	"net/netip"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/events"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/localipc"
	"ux-music-sidecar/internal/media"
	"ux-music-sidecar/internal/mtpservice"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/offline"
	"ux-music-sidecar/internal/pairingservice"
	"ux-music-sidecar/internal/phase3adapters"
	"ux-music-sidecar/internal/platformservice"
	"ux-music-sidecar/internal/playback"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/internal/transcode"
	"ux-music-sidecar/internal/wailsapi"
)

// APIRuntimeOptions fixes process capabilities at construction. Ports override
// individual adapters; RepositoryDecorator instruments the same store handle.
type APIRuntimeOptions struct {
	TranscodeEncode     transcode.EncodeFunc
	TranscodeFFmpegPath string
	HostPlayer          HostPlayer
	hostTicks           <-chan time.Time
	Headless            bool
	DataDir             string
	Clock               func() time.Time
	Ports               application.Deps
	Phase3              phase3adapters.Options
	// FileDialog answers selectLocalFiles for the runtime's single platform service,
	// so its grants resolve in every operation that consumes grants.
	FileDialog          platformservice.DialogPresenter
	Verifier            apihttp.CredentialVerifier
	RepositoryDecorator func(repository.Repository) repository.Repository
}

// APIRuntime is the composition root. Transports are opt-in until Phase 5.
// The legacy store remains the owner of the single repository handle.
type APIRuntime struct {
	transcoder   *transcode.Service
	repo         repository.Repository
	uploadPort   application.UploadService
	relayPort    application.RelayService
	composition  *phase3adapters.Composition
	Playback     *playback.Core
	Offline      *offline.Service
	Media        *runtimeMedia
	embed        *runtimeEmbed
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
	usesStore    bool
	ownerStore   *store.Store
	core         *nativebridge.Core
	wails        *wailsapi.Facade
	closeOnce    sync.Once
	streams      sync.WaitGroup
	// hostOutputAvailable reports whether the host audio output can play; it
	// feeds both listOutputs and host output observations.
	hostOutputAvailable func() bool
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
	applyNetworkIsolation(&o.Phase3)
	dir := o.DataDir
	if dir == "" {
		dir = config.GetUserDataPath()
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if o.Phase3.Repository == nil && runtimeConstruction.active > 0 && runtimeConstruction.root != root {
		return nil, errors.New("API runtime data directory is already fixed")
	}
	previousDir := config.GetUserDataPath()
	if o.Phase3.Repository == nil {
		config.SetUserDataPath(root)
	}
	defer func() {
		if err != nil {
			config.SetUserDataPath(previousDir)
		}
	}()
	repo := o.Phase3.Repository
	if repo == nil {
		repo, err = store.Instance.Repository()
		if err != nil {
			return nil, err
		}
	}
	if o.RepositoryDecorator != nil {
		repo = o.RepositoryDecorator(repo)
	}
	if repo == nil {
		return nil, errors.New("repository decorator returned nil")
	}
	clock := o.Clock
	if clock == nil {
		clock = time.Now
	}
	if err = migrateLegacyLibrary(ctx, repo, root, clock); err != nil {
		return nil, err
	}
	if err = migrateEqualiserPreamp(ctx, repo); err != nil {
		return nil, err
	}
	if err = migrateLegacyEqualiser(ctx, repo); err != nil {
		return nil, err
	}
	if o.Clock == nil {
		o.Clock = time.Now
	}
	lifetime, cancel := context.WithCancel(ctx)
	r := &APIRuntime{repo: repo, ctx: lifetime, cancel: cancel}
	if o.Phase3.Repository == nil {
		r.ownerStore = store.Instance
	}
	defer func() {
		if err != nil {
			cancel()
			r.closeTranscode()
			if r.embed != nil {
				r.embed.close()
			}
			if r.host != nil {
				r.host.close()
			}
			if r.composition != nil {
				_ = r.composition.Close()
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
	r.Broker, err = events.NewBroker(events.Options{AckStore: committedDirectiveAck{}, ChangeLogWatermark: true})
	if err != nil {
		return nil, err
	}
	if err = r.Broker.AttachRepository(repo); err != nil {
		return nil, err
	}
	if r.detach, err = r.watchRepository(o.Clock); err != nil {
		return nil, err
	}
	notifier := &transcodeNotifications{base: &jobNotifier{broker: r.Broker, repo: repo, clock: o.Clock, revisions: map[string]uint64{}}, peers: map[string]*jobNotifier{}}
	r.Jobs, err = jobs.New(repo, notifier)
	if err != nil {
		return nil, err
	}
	if err = r.Jobs.Recover(lifetime); err != nil {
		return nil, err
	}
	sharedRepository := r.wireTranscode(root, o, notifier)
	phase3 := o.Phase3
	phase3.Repository, phase3.Jobs, phase3.Clock, phase3.DataDir, phase3.Headless = sharedRepository, r.Jobs, o.Clock, root, o.Headless
	if o.FileDialog != nil {
		phase3.FileDialog = o.FileDialog
	}
	r.composition, err = phase3adapters.New(lifetime, phase3)
	if err != nil {
		return nil, err
	}
	r.transcoder.SetGuard(r.composition.MediaOptions(media.Options{}).LeaseGuard)
	if err = r.wirePlayback(lifetime, o); err != nil {
		return nil, err
	}
	r.embed = &runtimeEmbed{runtime: r, clock: o.Clock, sessions: map[string]runtimeEmbedSession{}}
	if err = r.composition.Attach(phase3adapters.Runtime{Media: r.Media.Service, MediaPort: r.Media, Playback: r.Playback, EmbedPlayback: r.embed, PlaybackGain: runtimeGain{r}, Events: notifier, OnSessionClosed: r.Playback.OnSessionClosed, OnSourceChanged: r.Playback.OnSourceChanged}); err != nil {
		return nil, err
	}
	deps := overrideRuntimePorts(r.composition.Ports(), o.Ports)
	r.uploadPort, r.relayPort = r.composition.Uploads(), deps.Relay
	if o.Ports.Upload != nil {
		r.uploadPort = o.Ports.Upload
	}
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
		deps.Playback = r.Playback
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

	if deps.Jobs == nil {
		deps.Jobs = transcodeJobs{runtimeJobs: runtimeJobs{service: r.Jobs, cancel: r.composition.CancelJob}, shared: r.transcoder}
	}
	if deps.Events == nil {
		deps.Events = runtimeEvents{broker: r.Broker}
	}
	r.Facade = application.New(deps)
	r.Dispatcher, err = r.newDispatcher(o)
	if err != nil {
		return nil, err
	}
	if o.Verifier == nil {
		o.Verifier = r.composition.Pairing()
	}
	routerOptions := apihttp.RouterOptions{Lifetime: r.ctx, Context: func(ctx context.Context, request *http.Request) context.Context {
		host, _, err := net.SplitHostPort(request.RemoteAddr)
		if err == nil {
			if address, err := netip.ParseAddr(host); err == nil {
				return pairingservice.WithSourceAddress(ctx, address)
			}
		}
		return ctx
	}, Dispatcher: r.Dispatcher, Events: apihttp.BrokerSource{Broker: r.Broker}, Clock: o.Clock, Verifier: o.Verifier, Bytes: r.Media.ByteSource(), Leases: runtimeLeases{media: r.Media.LeaseVerifier(), relay: r.composition.Relays()}, Relay: r.composition.Relays(), Uploads: runtimeUploads{r}}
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
	if err = r.composition.Start(lifetime); err != nil {
		return nil, err
	}
	if o.Phase3.Repository == nil {
		runtimeConstruction.root = root
		runtimeConstruction.active++
		r.usesStore = true
	}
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
		r.core = nativebridge.NewCore(r.Dispatcher, nativebridge.BrokerSource{Broker: r.Broker}, nativebridge.Options{Uploads: runtimeUploads{r}})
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
		r.wails = wailsapi.NewWithLifetime(r.ctx, r.Dispatcher, runtimeEventSource{r}, emitter, runtimeUploads{r})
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
		r.cancel()
		// In-flight IPC streams must finish before the services they call
		// are torn down; cancelling the lifetime above ends their serve
		// contexts, so this wait is bounded by handler completion.
		r.streams.Wait()
		r.closeTranscode()
		if r.embed != nil {
			r.embed.close()
		}
		if core != nil {
			core.Shutdown(0)
		}
		if r.composition != nil {
			_ = r.composition.Close()
		}
		r.Media.close()
		r.Jobs.Close()
		r.detach()
		r.Broker.Close()
		runtimeConstruction.Lock()
		if r.usesStore {
			runtimeConstruction.active--
			if runtimeConstruction.active == 0 {
				if err := r.ownerStore.Close(); err != nil {
					slog.Error("API repository close failed")
				}
			}
		} else if err := r.repo.Close(); err != nil {
			slog.Error("API repository close failed")
		}
		runtimeConstruction.Unlock()
	})
}

// This is deliberately unexported: App's Wails method surface cannot grow.
func (a *App) startAPIRuntime(ctx context.Context) {
	if a.apiRuntime != nil {
		return
	}
	o := APIRuntimeOptions{Headless: CurrentServerMode() == ModeHeadless, FileDialog: a.apiDialogs}
	// One MTP session per process: the contract backend borrows this App's
	// manager instead of opening a second one against the same single-session
	// device (see mtpservice.NewProductionBackend). The backend never disposes
	// a borrowed manager; the App's hotplug monitor keeps session ownership.
	if a.mtpManager != nil {
		o.Phase3.MTPBackend = mtpservice.NewProductionBackend(a.mtpManager)
	}
	withLiveNetwork(&o.Phase3)
	if o.Headless {
		o.Phase3.Shutdown = headlessShutdownController{}
	}
	// Read the opt-in once, after GUI preparation has created the App's player and
	// installed the legacy callback. Headless mode never owns host audio.
	if hostExecutorOptedIn() && !o.Headless && a.audioPlayer != nil {
		player, err := a.acquireHostPlayback()
		if err != nil {
			fmt.Printf("[API] host playback ownership failed: %v\n", err)
			return
		}
		o.HostPlayer = player
	}
	runtime, err := NewAPIRuntime(ctx, o)
	if err != nil {
		if player, ok := o.HostPlayer.(*appHostPlayer); ok {
			player.releasePlayback()
		}
		fmt.Printf("[API] runtime construction failed: %v\n", err)
		return
	}
	if o.HostPlayer != nil {
		if err := applyPreferredHostOutput(ctx, runtime.repo, o.HostPlayer); err != nil {
			fmt.Printf("[API] preferred host output could not be applied: %v\n", err)
		}
	}
	a.apiRuntime = runtime
	a.setHostOutputsObserver(runtime.observeHostOutputs)
}

func (r *APIRuntime) TLSConfig(ctx context.Context) (*tls.Config, error) {
	return r.composition.Pairing().TLSConfig(ctx)
}

func (r *APIRuntime) CredentialVerifier() apihttp.CredentialVerifier { return r.composition.Pairing() }

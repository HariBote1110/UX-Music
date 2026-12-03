package server

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/platformservice"
	"ux-music-sidecar/internal/playlist"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/pkg/audio"
	"ux-music-sidecar/pkg/cdrip"
	"ux-music-sidecar/pkg/mtp"
	"ux-music-sidecar/pkg/normalize"
	"ux-music-sidecar/pkg/playqueue"
)

// eventsEmitFunc is the process-wide event emission hook shared by every App
// instance and by package-level helpers that do not carry an *App. It
// defaults to a no-op so the server package
// stays headless-safe; app_wails_adapter.go's wireWailsRuntime rewires it to
// wailsRuntime.EventsEmit when running under the GUI.
var eventsEmitFunc = func(context.Context, string, interface{}) {}

// App struct
type App struct {
	apiRuntime         *APIRuntime
	apiDialogs         platformservice.DialogPresenter
	guiAudioOnce       sync.Once
	apiServingFallback sync.Once
	ctx                context.Context
	// playCountsEmitter is the injectable event emitter backing emit below.
	// The name predates its generalisation to all events (Phase 0-1); it is
	// kept so existing tests can inject a spy without depending on internals.
	playCountsEmitter func(context.Context, string, interface{})
	// legacyPlay is the queue play the legacy Go player is sounding, recorded
	// as one contract observation when it closes (play_observations.go).
	legacyPlay     legacyPlayState
	dialogs        DialogProvider
	ripper         *cdrip.Ripper
	mtpManager     *mtp.Manager
	normalizer     *normalize.Normalizer
	loudnessMu     sync.Mutex
	audioPlayer    *audio.Player
	mtpConnected   bool
	mtpHotplugStop func()
	mtpMu          sync.Mutex
	mediaStateMu   sync.Mutex
	mediaTitle     string
	mediaArtist    string
	mediaAlbum     string
	mediaArtwork   string
	// mediaSongID/mediaArtworkID mirror the currently playing song's library
	// ID and artwork hash (see artworkIDForRemoteSong), when the caller of
	// AudioSetNowPlayingMetadata supplies them. Surfaced as top-level
	// "songId"/"artworkId" in GET /v1/remote/state so mobile clients can
	// resolve lyrics/artwork by ID instead of fuzzy title matching.
	mediaSongID       string
	mediaArtworkID    string
	deviceWatcherStop chan struct{}
	// hostOutputsObserver receives device-list and default-output observations
	// once the API runtime exists; nil means nothing is observed. It is read
	// from the device watcher goroutine, so it is stored atomically.
	hostOutputsObserver atomic.Pointer[hostOutputsObserverFunc]
	// hostOutputsFingerprint is the device-list fingerprint from the latest
	// watcher poll. Only the watcher goroutine writes it.
	hostOutputsFingerprint string
	// bootedOutResidentAgent records whether lock acquisition or Startup booted out a resident
	// `--serve` LaunchAgent to take over port 8765 (see performGUIHandoff in
	// app_handoff.go). When set, Shutdown re-bootstraps the agent so it
	// resumes its KeepAlive-managed run.
	bootedOutResidentAgent bool
	// remoteInitiatedNext marks that the *next* AudioPlay/AudioStartWebViewTap
	// call originates from a remote-play-song command (POST
	// /v1/remote/command {"action":"play-song"}) rather than a local click,
	// so the desktop should stay silent for that session while its LAN relay
	// keeps working unchanged. Set via MarkNextPlaybackRemoteInitiated
	// (called by the renderer's handleRemotePlaySongEvent before playSong),
	// consumed exactly once by consumeRemoteInitiatedNext. See
	// progress/remote-play-song.md.
	remoteInitiatedNext atomic.Bool
	// sidecarMu guards sidecarTargetDeviceID, the paired iOS device (if any)
	// currently receiving the fullscreen sidecar now-playing directive via
	// GET /v1/remote/state (see app_sidecar.go).
	sidecarMu             sync.Mutex
	sidecarTargetDeviceID string
	// queue is the native (Go-owned) playback queue — see app_queue.go and
	// pkg/playqueue. It is opt-in: nil/zero-value until something calls
	// QueueSet, at which point ensureQueue() lazily creates it and it
	// becomes Active(). Left nil here (rather than initialised in NewApp)
	// so struct-literal-constructed Apps (as many existing tests do) still
	// work — every access goes through ensureQueue().
	queue *playqueue.Queue
	// queueItemStarter, when non-nil, replaces startQueueItem as the
	// function used to start a queue item (see app_queue.go's
	// playQueueItem). Test-only seam so auto-advance's skip-on-failure
	// behaviour can be exercised deterministically without a real
	// audioPlayer or network calls (see server/app_queue_test.go).
	queueItemStarter func(playqueue.Item) error
	// park holds the WebView park/restore state (Phase 2 of
	// markdown/background-native-queue-plan.md) — see app_park.go. Zero
	// value is "not parked, no pending intent", so this needs no
	// initialisation in NewApp.
	park appParkState
}

// NewApp creates a new App struct
func NewApp() *App {
	playlist.SetSettingsProvider(store.Instance)

	return &App{
		dialogs:    headlessDialogProvider{},
		ripper:     cdrip.NewRipper("", config.FFmpegPath, config.GetUserDataPath()),
		mtpManager: mtp.NewManager(),
		normalizer: normalize.NewNormalizer(config.FFmpegPath, config.FFprobePath),
	}
}

// NewAppWithResidentHandoff carries a pre-startup takeover into Shutdown.
func NewAppWithResidentHandoff(bootedOut bool) *App {
	a := NewApp()
	a.bootedOutResidentAgent = bootedOut
	return a
}

// emit forwards an event to the frontend via the injected emitter. In GUI
// mode this reaches wailsRuntime.EventsEmit (wired by wireWailsRuntime);
// headless it is a safe no-op. data may be nil for events that carry no
// payload.
func (a *App) emit(name string, data interface{}) {
	if a == nil || a.ctx == nil {
		return
	}
	emitter := a.playCountsEmitter
	if emitter == nil {
		emitter = eventsEmitFunc
	}
	emitter(a.ctx, name, data)
}

// Startup is called when the app starts. The context is saved
// so we can call the runtime methods
func (a *App) Startup(ctx context.Context) {
	a.startup(ctx, func() { wireWailsGUI(a) })
}

// Startup seams keep orchestration tests independent of devices and GUI frameworks.
var (
	newGUIAudioPlayer     = audio.NewPlayer
	setGUIAudioOnFinished = (*audio.Player).SetOnFinished
	setGUIAudioVolume     = (*audio.Player).SetVolume
	wireWailsGUI          = (*App).wireWailsRuntime
	startGUIAppServices   = (*App).startGUIServices
)

func (a *App) startup(ctx context.Context, wire func()) {
	a.ctx = ctx
	a.initialiseGUIAudio()
	a.startAPIRuntime(ctx)
	wire()
	startGUIAppServices(a, ctx)
}

func (a *App) startGUIServices(ctx context.Context) {
	// Before binding the LAN server, check whether a resident `--serve` LaunchAgent
	// is already holding it and hand off if so (Phase 0-3; see
	// app_handoff.go). If another GUI instance holds it instead, this
	// deliberately does not take over — StartLANServer's bind failure is
	// logged but non-fatal.
	// Isolated runs never touch a resident host, so the handoff probe (which
	// contacts the LAN port) is skipped as well.
	if !networkIsolated() {
		a.performGUIHandoff()
	}
	a.startLocalIPC(ctx)
	if networkIsolated() {
		fmt.Println("[LAN] network isolated: LAN, mDNS and sync are disabled")
	}

	// Start the LAN HTTP server for Apple Watch / iPhone / Mobile companion.
	// Binding is synchronous, so the renderer receives the actual port (or a
	// surfaced failure) in the first status event.
	StartLANServer(ctx, a)
	a.emit("lan-server-status", GetLANServerStatus())
	fmt.Printf("[LAN] Server address: %s\n", GetLANServerAddress())

	a.initOSMediaControls()
	a.initAppVisibilityObserver()
	a.initTray()

	// Start MTP device monitor
	a.startMTPMonitor()

	// Start audio device watcher (polls for Bluetooth/USB device changes)
	a.StartDeviceWatcher()

}

// Ping returns a pong message
func (a *App) Ping() string {
	return "pong"
}

// pushDiscordPresence updates Discord Rich Presence state.
func (a *App) pushDiscordPresence(_ bool) {}

func (a *App) initialiseGUIAudio() {
	if CurrentServerMode() == ModeHeadless {
		return
	}
	a.guiAudioOnce.Do(func() {
		// Initialise the player before any runtime can acquire playback ownership.
		audio.SetFFmpegPaths(config.FFmpegPath, config.FFprobePath)
		player, err := newGUIAudioPlayer()
		if err != nil {
			println("Error initialising audio player:", err.Error())
		}
		a.audioPlayer = player

		if a.audioPlayer != nil {
			// handlePlaybackFinished (app_queue.go) preserves the exact previous
			// behaviour (update OS state, push Discord presence, emit
			// "audio-playback-finished") while the Go queue is inactive, and
			// takes over auto-advance entirely in Go once something has called
			// QueueSet — see its doc comment for the double-count rationale.
			setGUIAudioOnFinished(a.audioPlayer, a.handlePlaybackFinished)
			a.audioPlayer.SetOnWaveform(a.handleWaveformLevels)

			// Apply the saved master volume up front (see resolveInitialVolume's
			// doc comment). The player otherwise boots at volume 1.0, and since
			// the native queue cutover Go's startQueueItem can start playback
			// directly without the renderer ever pushing its saved volume — this
			// used to only be masked because the renderer's legacy playLocal()
			// pushed AudioSetVolume on every playback start. Applying it here
			// makes the saved volume take effect regardless of whether the
			// renderer's UI (playLocal) or the Go queue (startQueueItem) starts
			// playback first.
			if settings, err := store.Instance.LoadMap("settings"); err == nil {
				if volume, ok := resolveInitialVolume(settings); ok {
					setGUIAudioVolume(a.audioPlayer, volume)
				}
			}
		}
	})
}

package server

import (
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"ux-music-sidecar/pkg/audio"
)

func hostExecutorOptedIn() bool { return os.Getenv("UXM_HOST_EXECUTOR") == "1" }

var errHostExecutorOwnsPlayback = errors.New("host executor owns playback")

// Direct legacy player calls hold a read lock until they return. Taking
// ownership waits for those calls before stopping the old playback source.
var appPlaybackOwnership = struct {
	sync.RWMutex
	owners map[*App]bool
}{owners: make(map[*App]bool)}

func (a *App) lockLegacyPlayback() (func(), error) {
	appPlaybackOwnership.RLock()
	if appPlaybackOwnership.owners[a] {
		appPlaybackOwnership.RUnlock()
		return nil, errHostExecutorOwnsPlayback
	}
	return appPlaybackOwnership.RUnlock, nil
}

func (a *App) legacyPlaybackError() error {
	unlock, err := a.lockLegacyPlayback()
	if err == nil {
		unlock()
	}
	return err
}

// Player-call seams keep transport and capture tests independent of devices.
var (
	audioPausePlayer               = (*audio.Player).Pause
	audioResumePlayer              = (*audio.Player).Resume
	audioSeekPlayer                = (*audio.Player).Seek
	audioStopPlayer                = (*audio.Player).Stop
	audioListDevicesPlayer         = (*audio.Player).ListDevices
	audioFollowSystemDefaultPlayer = (*audio.Player).FollowSystemDefault
	webViewHelperPIDs              = audio.WebKitHelperPIDs
	webViewPlayProcessTap          = (*audio.Player).PlayProcessTap
)

// Output-device seams for the watcher. systemOutputDeviceNames returns nil when
// CoreAudio gives no reading.
var (
	audioRefreshOutputDevicesPlayer = (*audio.Player).RefreshOutputDevices
	audioCurrentDevicePlayer        = (*audio.Player).GetCurrentDevice
	systemOutputDeviceNames         = audio.SystemOutputDeviceNames
)

// waveformEventName is the Wails event carrying six waveform bar levels (0..1).
const waveformEventName = "audio:waveform"

type AudioEqualizerSettings struct {
	Active bool      `json:"active"`
	Preamp float64   `json:"preamp"`
	Bands  []float64 `json:"bands"`
}

func sanitizeFiniteFloat64(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	return value
}

// AudioListDevices returns available audio output devices
func (a *App) AudioListDevices() ([]audio.Device, error) {
	if a.audioPlayer == nil {
		return nil, fmt.Errorf("audio player not initialized")
	}
	return audioListDevicesPlayer(a.audioPlayer)
}

// AudioSetDevice sets the audio output device
func (a *App) AudioSetDevice(deviceID string) error {
	unlock, err := a.lockLegacyPlayback()
	if err != nil {
		return err
	}
	defer unlock()
	if a.audioPlayer == nil {
		return fmt.Errorf("audio player not initialized")
	}
	return a.audioPlayer.SetDevice(deviceID)
}

// AudioGetCurrentDevice returns the current device name
func (a *App) AudioGetCurrentDevice() string {
	if a.audioPlayer == nil {
		return ""
	}
	return a.audioPlayer.GetCurrentDevice()
}

// MarkNextPlaybackRemoteInitiated marks that the next AudioPlay or
// AudioStartWebViewTap call starts a remote-initiated session (triggered by
// POST /v1/remote/command {"action":"play-song"}, not a local click). That
// call will silence the desktop's own speaker output for the session while
// leaving the LAN relay untouched (see pkg/audio.Player.SetLocalMuted).
// The renderer calls this from handleRemotePlaySongEvent, right before
// invoking playSong for the remotely-requested song.
func (a *App) MarkNextPlaybackRemoteInitiated() {
	a.remoteInitiatedNext.Store(true)
}

// consumeRemoteInitiatedNext reports whether the next playback start was
// marked remote-initiated, resetting the marker so it only ever applies to
// one call. A local play (AudioPlay/AudioStartWebViewTap invoked without a
// prior MarkNextPlaybackRemoteInitiated) reads false here and so unmutes.
func (a *App) consumeRemoteInitiatedNext() bool {
	return a.remoteInitiatedNext.Swap(false)
}

// AudioIsLocalMuted reports whether local speaker output is currently
// silenced (remote-initiated playback session). Surfaced additively in
// GET /v1/remote/state as "localMuted".
func (a *App) AudioIsLocalMuted() bool {
	if a.audioPlayer == nil {
		return false
	}
	return a.audioPlayer.IsLocalMuted()
}

// AudioPlay starts playback of an audio file
func (a *App) AudioPlay(filePath string, gainLinear float64) error {
	unlock, err := a.lockLegacyPlayback()
	if err != nil {
		return err
	}
	defer unlock()
	if a.audioPlayer == nil {
		return fmt.Errorf("audio player not initialized")
	}
	// A play that is sounding is replaced here and is not counted.
	a.discardLegacyPlay()
	remoteInitiated := a.consumeRemoteInitiatedNext()
	if err := a.audioPlayer.Play(filePath, gainLinear); err != nil {
		fmt.Printf("[Audio] Play failed (%s): %v\n", filePath, err)
		return err
	}
	// Local files via play-song stay silent for a remote-initiated session;
	// any ordinary local play (remoteInitiated == false) unmutes, ending a
	// previous remote-initiated session's mute.
	a.audioPlayer.SetLocalMuted(remoteInitiated)
	a.updateOSNowPlayingByPath(filePath, true)
	a.pushDiscordPresence(true)
	return nil
}

// AudioPause pauses playback
func (a *App) AudioPause() error {
	if err := a.legacyPlaybackError(); err != nil {
		return err
	}
	if a.routeNativeEmbed("pause", 0) {
		return nil
	}
	unlock, err := a.lockLegacyPlayback()
	if err != nil {
		return err
	}
	defer unlock()
	if a.audioPlayer == nil {
		return nil
	}
	if err := audioPausePlayer(a.audioPlayer); err != nil {
		return err
	}
	a.updateOSPlaybackState(false)
	a.pushDiscordPresence(false)
	return nil
}

// AudioResume resumes playback
func (a *App) AudioResume() error {
	if err := a.legacyPlaybackError(); err != nil {
		return err
	}
	if a.routeNativeEmbed("play", 0) {
		return nil
	}
	unlock, err := a.lockLegacyPlayback()
	if err != nil {
		return err
	}
	defer unlock()
	if a.audioPlayer == nil {
		return nil
	}
	if err := audioResumePlayer(a.audioPlayer); err != nil {
		return err
	}
	a.updateOSPlaybackState(true)
	a.pushDiscordPresence(true)
	return nil
}

// AudioStop stops playback
func (a *App) AudioStop() error {
	if err := a.legacyPlaybackError(); err != nil {
		return err
	}
	if a.routeNativeEmbed("stop", 0) {
		return nil
	}
	// A stopped play is not counted.
	a.discardLegacyPlay()
	unlock, err := a.lockLegacyPlayback()
	if err != nil {
		return err
	}
	defer unlock()
	if a.audioPlayer == nil {
		return nil
	}
	if err := audioStopPlayer(a.audioPlayer); err != nil {
		return err
	}
	a.clearOSNowPlayingState()
	a.pushDiscordPresence(false)
	return nil
}

// AudioStartWebViewTap starts capturing the WKWebView helper processes'
// audio via a Core Audio process tap and plays it through the normal
// playback pipeline (EQ, gain, FFT, volume). The tapped helpers are muted at
// source, so only the processed output is audible.
//
// Targeting is limited to the WebKit helper processes this application owns
// (its own descendants / responsible children). Targeting by bundle ID would
// tap the *shared*, system-wide WebKit processes and thereby capture and mute
// other apps' audio too (e.g. Safari's YouTube playback) — the very bug this
// resolves. Helper PIDs are resolved at each start so that a freshly spawned
// helper (embed just mounted, or a video switch that respawned it) is picked
// up. When no helper is owned yet the call returns an error so the frontend
// can surface it.
func (a *App) AudioStartWebViewTap() error {
	unlock, err := a.lockLegacyPlayback()
	if err != nil {
		return err
	}
	defer unlock()
	if a.audioPlayer == nil {
		return fmt.Errorf("audio player not initialized")
	}
	pids, err := webViewHelperPIDs()
	if err != nil {
		fmt.Printf("[Audio] WebView tap: WebKit helper enumeration failed: %v\n", err)
		return err
	}
	if len(pids) == 0 {
		err := fmt.Errorf("no WebKit helper process owned by this app was found to tap")
		fmt.Printf("[Audio] WebView tap: %v\n", err)
		return err
	}
	fmt.Printf("[Audio] WebView tap: targeting own WebKit helper PIDs %v\n", pids)
	targets := audio.ProcessTapTargets{PIDs: pids}
	remoteInitiated := a.consumeRemoteInitiatedNext()
	if err := webViewPlayProcessTap(a.audioPlayer, targets, 1.0); err != nil {
		fmt.Printf("[Audio] WebView tap start failed: %v\n", err)
		return err
	}
	// The tapped WebKit helper is muted at source either way (see the doc
	// comment above); this additionally gates the *local* re-render so a
	// remote-initiated embed session stays silent on the desktop while the
	// separate relay tap (server/app_remote_relay_notify.go) keeps working.
	a.audioPlayer.SetLocalMuted(remoteInitiated)
	return nil
}

// AudioStopWebViewTap stops the WebView tap and returns the player to
// normal file playback use.
func (a *App) AudioStopWebViewTap() error {
	unlock, err := a.lockLegacyPlayback()
	if err != nil {
		return err
	}
	defer unlock()
	if a.audioPlayer == nil {
		return nil
	}
	return a.audioPlayer.Stop()
}

// AudioSeek seeks to a position in seconds
func (a *App) AudioSeek(seconds float64) error {
	if err := a.legacyPlaybackError(); err != nil {
		return err
	}
	if a.routeNativeEmbed("seek", seconds) {
		return nil
	}
	unlock, err := a.lockLegacyPlayback()
	if err != nil {
		return err
	}
	defer unlock()
	if a.audioPlayer == nil {
		return nil
	}
	return audioSeekPlayer(a.audioPlayer, seconds)
}

// AudioSetVolume sets the volume (0.0 to 1.0)
func (a *App) AudioSetVolume(volume float64) {
	unlock, err := a.lockLegacyPlayback()
	if err != nil {
		return
	}
	defer unlock()
	if a.audioPlayer == nil {
		return
	}
	a.audioPlayer.SetVolume(volume)
}

// resolveInitialVolume reads the saved master volume out of a loaded
// "settings" map (as returned by store.Instance.LoadMap) and clamps it to
// the valid 0.0-1.0 range. ok is false when the map is nil/empty or the
// "volume" entry is missing or not a number, in which case the caller
// should leave the audio player's default volume untouched.
//
// This exists so Startup can apply the saved master volume deterministically
// when the audio player is created (see the call site in app.go), rather
// than relying on the renderer to push it later. Before the native queue
// cutover (progress/native-play-queue.md), every playSong() call went
// through the renderer's playLocal(), which pushed the slider's volume via
// AudioSetVolume on every playback start — incidentally masking the fact
// that the Go player always boots at volume 1.0. Once Go's startQueueItem
// began starting playback directly, that renderer-side push stopped
// happening on the first play after launch, so playback started at the
// player's default (1.0) until the user touched the volume slider.
func resolveInitialVolume(settings map[string]interface{}) (float64, bool) {
	if settings == nil {
		return 0, false
	}
	raw, exists := settings["volume"]
	if !exists {
		return 0, false
	}
	volume, ok := raw.(float64)
	if !ok {
		return 0, false
	}
	if volume < 0 {
		volume = 0
	}
	if volume > 1 {
		volume = 1
	}
	return volume, true
}

// AudioDebugOutputRMS returns the RMS of the most recent output callback
// buffer (post volume/gain/EQ). Diagnostic probe for E2E volume checks.
func (a *App) AudioDebugOutputRMS() float64 {
	if a.audioPlayer == nil {
		return 0
	}
	return sanitizeFiniteFloat64(a.audioPlayer.OutputRMS())
}

// AudioSetNormalisationGain sets loudness normalisation linear gain (1.0 = unity).
func (a *App) AudioSetNormalisationGain(gain float64) {
	unlock, err := a.lockLegacyPlayback()
	if err != nil {
		return
	}
	defer unlock()
	if a.audioPlayer == nil {
		return
	}
	a.audioPlayer.SetNormalisationGain(sanitizeFiniteFloat64(gain))
}

// AudioSetEqualizer updates equaliser settings for backend playback.
func (a *App) AudioSetEqualizer(settings AudioEqualizerSettings) {
	unlock, err := a.lockLegacyPlayback()
	if err != nil {
		return
	}
	defer unlock()
	if a.audioPlayer == nil {
		return
	}
	a.audioPlayer.SetEqualizer(settings.Active, sanitizeFiniteFloat64(settings.Preamp), settings.Bands)
}

// AudioGetPosition returns the current position in seconds
func (a *App) AudioGetPosition() float64 {
	if snapshot, active := a.nativeEmbedSnapshot(); active {
		return snapshot.Position
	}
	if a.audioPlayer == nil {
		return 0
	}
	return sanitizeFiniteFloat64(a.audioPlayer.GetPosition())
}

// AudioGetDuration returns the total duration in seconds
func (a *App) AudioGetDuration() float64 {
	if snapshot, active := a.nativeEmbedSnapshot(); active {
		return snapshot.Duration
	}
	if a.audioPlayer == nil {
		return 0
	}
	return sanitizeFiniteFloat64(a.audioPlayer.GetDuration())
}

// AudioIsPlaying returns true if currently playing
func (a *App) AudioIsPlaying() bool {
	if snapshot, active := a.nativeEmbedSnapshot(); active {
		return snapshot.Playing
	}
	if a.audioPlayer == nil {
		return false
	}
	return a.audioPlayer.IsPlaying()
}

// AudioIsPaused returns true if paused
func (a *App) AudioIsPaused() bool {
	if snapshot, active := a.nativeEmbedSnapshot(); active {
		return snapshot.Paused
	}
	if a.audioPlayer == nil {
		return false
	}
	return a.audioPlayer.IsPaused()
}

// AudioGetFrequencyData returns the current frequency data for visualization
func (a *App) AudioGetFrequencyData() []uint8 {
	if a.audioPlayer == nil {
		return []uint8{}
	}
	data := a.audioPlayer.GetFrequencyData()
	return data
}

// AudioGetStatus returns playback status in one call for Wails polling.
func (a *App) AudioGetStatus() map[string]interface{} {
	if s, active := a.nativeEmbedSnapshot(); active {
		return map[string]interface{}{"position": s.Position, "duration": s.Duration, "playing": s.Playing, "paused": s.Paused}
	}
	if a.audioPlayer == nil {
		return map[string]interface{}{
			"position": 0.0,
			"duration": 0.0,
			"playing":  false,
			"paused":   false,
		}
	}

	snapshot := a.audioPlayer.Snapshot()
	return map[string]interface{}{
		"position": sanitizeFiniteFloat64(snapshot.Position),
		"duration": sanitizeFiniteFloat64(snapshot.Duration),
		"playing":  snapshot.Playing,
		"paused":   snapshot.Paused,
	}
}

// AudioSetNowPlayingMetadata updates OS-level now playing metadata.
func (a *App) AudioSetNowPlayingMetadata(metadata map[string]interface{}) error {
	if metadata == nil {
		return nil
	}

	title, _ := metadata["title"].(string)
	artist, _ := metadata["artist"].(string)
	album, _ := metadata["album"].(string)
	artwork, _ := metadata["artwork"].(string)
	// Optional: not every caller knows the library song/artwork ID (e.g.
	// YouTube embeds), so these are additive and default to "" — see
	// remoteStateHandler's songId/artworkId fields.
	songID, _ := metadata["songId"].(string)
	artworkID, _ := metadata["artworkId"].(string)

	playing := false
	if a.audioPlayer != nil {
		playing = a.audioPlayer.IsPlaying()
	}
	a.updateOSNowPlayingMetadata(title, artist, album, artwork, playing)
	a.mediaStateMu.Lock()
	a.mediaSongID = strings.TrimSpace(songID)
	a.mediaArtworkID = strings.TrimSpace(artworkID)
	a.mediaStateMu.Unlock()
	a.pushDiscordPresence(playing)
	return nil
}

// defaultDeviceName returns the name of the device currently flagged as default, or empty string.
func defaultDeviceName(devices []audio.Device) string {
	for _, d := range devices {
		if d.IsDefault {
			return d.Name
		}
	}
	return ""
}

// StartDeviceWatcher begins polling for audio device changes.
// Emits "audio-devices-changed" when the device list changes (add/remove).
// Emits "audio-default-device-changed" when the system default output changes.
func (a *App) StartDeviceWatcher() {
	if a.audioPlayer == nil || a.ctx == nil {
		return
	}
	a.deviceWatcherStop = make(chan struct{})
	// The goroutine selects on this captured channel only. Stop closes and
	// nils the field; re-reading the field in the loop could observe the nil
	// and never exit.
	watcherStop := a.deviceWatcherStop

	// liveDefaultName returns the live OS default output name. On
	// darwin we go through CoreAudio because PortAudio caches its
	// DefaultOutputDevice() lookup at Pa_Initialize() time and never
	// observes runtime changes. On other platforms we fall back to
	// the PortAudio-reported default from ListDevices().
	liveDefaultName := func(devices []audio.Device) string {
		if name := audio.SystemDefaultOutputName(); name != "" {
			return name
		}
		return defaultDeviceName(devices)
	}

	// The baseline is observed before the goroutine starts, so the first
	// listOutputs after startup already lists the physical devices. Changes
	// are only observed from the poll loop, so without this the baseline
	// would never be committed.
	var lastListFP string
	var lastDefaultName string
	initialNames := systemOutputDeviceNames()
	lastNamesKey := outputNamesKey(initialNames)
	if devices, err := audioListDevicesPlayer(a.audioPlayer); err == nil {
		lastListFP = outputNamesKey(displayedOutputNames(initialNames, devices))
		lastDefaultName = liveDefaultName(devices)
		a.hostOutputsFingerprint = lastListFP
		a.observeHostOutputs(lastDefaultName)
	}

	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-watcherStop:
				return
			case <-ticker.C:
				// Refresh PortAudio first, so the list read below sees new devices.
				names := systemOutputDeviceNames()
				lastNamesKey = a.settleSystemOutputNames(lastNamesKey, names)
				devices, err := audioListDevicesPlayer(a.audioPlayer)
				if err != nil {
					continue
				}
				listFP := outputNamesKey(displayedOutputNames(names, devices))
				listChanged := listFP != lastListFP
				a.hostOutputsFingerprint = listFP
				if listChanged {
					lastListFP = listFP
					fmt.Println("[Audio] Device list changed, notifying frontend")
					a.emit("audio-devices-changed", nil)
					a.reconcilePreferredOutput()
				}
				currentDefault := liveDefaultName(devices)
				if currentDefault != lastDefaultName {
					lastDefaultName = a.settleDefaultOutput(lastDefaultName, currentDefault)
				} else if listChanged {
					a.observeHostOutputs(currentDefault)
				}
			}
		}
	}()
}

// outputNamesKey joins the CoreAudio output names into a comparable key.
func outputNamesKey(names []string) string {
	return strings.Join(names, "\x00")
}

// displayedOutputNames returns the sorted device names the output list shows.
// The live CoreAudio set is used when it can be read; otherwise PortAudio's list.
func displayedOutputNames(listed []string, devices []audio.Device) []string {
	if listed != nil {
		return append([]string(nil), listed...)
	}
	names := make([]string, 0, len(devices))
	for _, d := range devices {
		names = append(names, d.Name)
	}
	sort.Strings(names)
	return names
}

// settleSystemOutputNames returns the CoreAudio name-set key the watcher should
// remember. A nil reading means no information and changes nothing. A changed set
// refreshes the player only when the device in use has disappeared; otherwise
// PortAudio and the stream are left alone. A failed refresh keeps the previous key,
// so the next poll retries.
func (a *App) settleSystemOutputNames(remembered string, names []string) string {
	if names == nil {
		return remembered
	}
	key := outputNamesKey(names)
	if key == remembered {
		return remembered
	}
	if a.currentOutputListed(names) {
		return key
	}
	if a.refreshOutputDevices() {
		return key
	}
	return remembered
}

// currentOutputListed reports whether the device in use is still in names.
func (a *App) currentOutputListed(names []string) bool {
	if a.audioPlayer == nil {
		return false
	}
	current := audioCurrentDevicePlayer(a.audioPlayer)
	return current != "" && slices.Contains(names, current)
}

// refreshOutputDevices re-reads the player's PortAudio device list. Legacy playback
// holds the ownership read lock. Host-owned playback refreshes without it, as
// followSystemDefaultOutput does. It reports whether the refresh succeeded.
func (a *App) refreshOutputDevices() bool {
	if a.audioPlayer == nil {
		return true
	}
	if unlock, err := a.lockLegacyPlayback(); err == nil {
		defer unlock()
	}
	if err := audioRefreshOutputDevicesPlayer(a.audioPlayer); err != nil {
		fmt.Printf("[Audio] Failed to refresh output devices: %v\n", err)
		return false
	}
	return true
}

// settleDefaultOutput returns the default name the watcher should remember.
// A failed follow keeps the previous name, so the next poll sees the change again.
func (a *App) settleDefaultOutput(remembered, current string) string {
	if current == remembered {
		return remembered
	}
	if a.handleDefaultOutputChange(current) {
		return current
	}
	return remembered
}

// handleDefaultOutputChange moves playback before notifying device-list consumers.
// It reports whether the follow succeeded, so the caller can retry on failure.
func (a *App) handleDefaultOutputChange(name string) bool {
	followed := a.followSystemDefaultOutput(name)
	a.emit("audio-default-device-changed", nil)
	a.observeHostOutputs(name)
	return followed
}

// reconcilePreferredOutput pins playback back onto the preferred device once it
// is listed again. It does nothing while no device is preferred.
func (a *App) reconcilePreferredOutput() {
	if a.audioPlayer == nil {
		return
	}
	if unlock, err := a.lockLegacyPlayback(); err == nil {
		defer unlock()
	}
	if _, err := a.audioPlayer.ReconcilePreferredDevice(); err != nil {
		fmt.Printf("[Audio] Failed to reconcile preferred device: %v\n", err)
	}
}

// followSystemDefaultOutput moves the player to the new default. Legacy playback
// holds the ownership read lock. Host-owned playback follows without it, because
// the Player guards itself with its own mutex.
func (a *App) followSystemDefaultOutput(name string) bool {
	if a.audioPlayer == nil {
		return true
	}
	if unlock, err := a.lockLegacyPlayback(); err == nil {
		defer unlock()
	}
	switched, err := audioFollowSystemDefaultPlayer(a.audioPlayer, name)
	if err != nil {
		fmt.Printf("[Audio] Failed to follow default device %q: %v\n", name, err)
		return false
	}
	fmt.Printf("[Audio] Default device changed to: %s (stream switched: %t)\n", name, switched)
	return true
}

// hostOutputsObserverFunc receives the device-list fingerprint and the system
// default output name after either one changes.
type hostOutputsObserverFunc func(fingerprint, defaultName string)

// setHostOutputsObserver installs the observer that the API runtime provides.
// Passing nil detaches it.
func (a *App) setHostOutputsObserver(observe hostOutputsObserverFunc) {
	if observe == nil {
		a.hostOutputsObserver.Store(nil)
		return
	}
	a.hostOutputsObserver.Store(&observe)
}

// observeHostOutputs forwards the watcher's latest observation, if an observer
// is installed.
func (a *App) observeHostOutputs(defaultName string) {
	observe := a.hostOutputsObserver.Load()
	if observe == nil {
		return
	}
	(*observe)(a.hostOutputsFingerprint, defaultName)
}

// StopDeviceWatcher stops the device polling goroutine.
func (a *App) StopDeviceWatcher() {
	stop := a.deviceWatcherStop
	a.deviceWatcherStop = nil
	if stop != nil {
		close(stop)
	}
}

// handleWaveformLevels forwards one waveform snapshot to the frontend.
func (a *App) handleWaveformLevels(levels [audio.WaveformBandCount]float32) {
	payload := make([]float32, audio.WaveformBandCount)
	copy(payload, levels[:])
	a.emit(waveformEventName, payload)
}

// AudioSetWaveformEnabled switches the waveform level stream on or off.
func (a *App) AudioSetWaveformEnabled(enabled bool) {
	if a.audioPlayer == nil {
		return
	}
	a.audioPlayer.SetWaveformEnabled(enabled)
}

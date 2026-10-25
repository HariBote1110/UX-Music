package server

import (
	"fmt"
	"math"
	"net/url"
	"strings"
	"sync"
	"time"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/pkg/audio"
	"ux-music-sidecar/pkg/playqueue"
)

type EmbedSessionInfo struct {
	SongID     string `json:"songId"`
	VideoID    string `json:"videoId"`
	URL        string `json:"url"`
	HasVideo   bool   `json:"hasVideo"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	Generation uint64 `json:"generation"`
}

type EmbedTapResult struct {
	Established bool   `json:"established"`
	Reason      string `json:"reason,omitempty"`
}

type embedHooks struct {
	now        func() time.Time
	signalSeen func(*App) bool
	watch      func(func()) func()
	url        func(*App, string) (string, error)
	loudness   func(*App, string) YouTubeEmbedLoudness
	tapStart   func(*App) error
	tapStop    func(*App) error
	gain       func(*App, float64)
	liveStart  func(*App, float64)
	liveStop   func(*App)
	relay      func(*App, bool, string, string) error
	metadata   func(*App, playqueue.Item)
	count      func(*App, playqueue.Item)
}

var nativeEmbedHooks = embedHooks{
	signalSeen: func(a *App) bool { return a.audioPlayer != nil && a.audioPlayer.LiveInputSignalSeen() },
	watch:      watchNativeEmbedTap,
	now:        time.Now, url: (*App).GetYouTubeEmbedURL, loudness: (*App).GetYouTubeEmbedLoudness,
	tapStart: (*App).AudioStartWebViewTap, tapStop: (*App).AudioStopWebViewTap,
	gain: (*App).AudioSetNormalisationGain, liveStart: (*App).AudioStartLiveLoudnessCorrection,
	liveStop: (*App).AudioStopLiveLoudnessCorrection, relay: (*App).NotifyYouTubePlaybackState,
	metadata: (*App).applyQueueItemNowPlayingMetadata, count: (*App).incrementPlayCountForQueueItem,
}

// watchNativeEmbedTap schedules checks outside the audio callback. Cancellation
// is non-blocking; the session token rejects a check already waiting for op.
func watchNativeEmbedTap(check func()) func() {
	ticker := time.NewTicker(100 * time.Millisecond)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				check()
			}
		}
	}()
	return func() { ticker.Stop(); close(done) }
}

const nativeEmbedTapSignalTimeout = 3 * time.Second

type embedTapWatchdog struct {
	stop        func()
	updated     time.Time
	playingTime time.Duration
}

// The caller holds mu. Use a separate timestamp from the playback position so
// seeks cannot discard playing time or count paused time towards the guard.
func (w *embedTapWatchdog) account(now time.Time, playing bool) {
	if playing && now.After(w.updated) {
		w.playingTime += now.Sub(w.updated)
	}
	w.updated = now
}

func (a *App) checkNativeEmbedTap(w *embedTapWatchdog) {
	nativeEmbed.op.Lock()
	defer nativeEmbed.op.Unlock()
	nativeEmbed.mu.Lock()
	if nativeEmbed.owner != a || !nativeEmbed.active || nativeEmbed.watchdog != w {
		nativeEmbed.mu.Unlock()
		return
	}
	w.account(nativeEmbedHooks.now(), nativeEmbed.playing)
	signalSeen := nativeEmbedHooks.signalSeen(a)
	failed := !signalSeen && nativeEmbed.playing && w.playingTime >= nativeEmbedTapSignalTimeout
	if !signalSeen && !failed {
		nativeEmbed.mu.Unlock()
		return
	}
	nativeEmbed.watchdog = nil
	songID := nativeEmbed.item.ID
	nativeEmbed.mu.Unlock()
	w.stop()
	if failed {
		a.emit("embed-command", map[string]interface{}{"action": "mute", "value": 0.0, "songId": songID})
		a.emit("show-notification", "YouTube の音声を取り込めません。システム設定の「画面収録とシステムオーディオ録音」で UX Music Native の許可を確認してください。ミュートのまま再生を続けます。")
		fmt.Printf("[Embed] No live input signal after 3 seconds of playing; muting song %s; check system audio recording permission\n", songID)
	}
}

type embedLoudnessResult struct {
	done  chan struct{}
	value YouTubeEmbedLoudness
}

// Like the relay and embed report, the native session belongs to the single
// desktop playback pipeline. op serialises lifecycle side effects; mu only
// protects the small snapshot, and is never held during network or audio work.
var nativeEmbed struct {
	op                  sync.Mutex
	mu                  sync.Mutex
	owner               *App
	active, established bool
	tapStarted          bool
	ended               bool
	item                playqueue.Item
	generation          uint64
	position, duration  float64
	playing             bool
	reported            time.Time
	loudness            *embedLoudnessResult
	watchdog            *embedTapWatchdog
}

func nativeEmbedVideoID(path string) (string, error) {
	u, err := url.Parse(path)
	if err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		host := strings.ToLower(u.Hostname())
		id := ""
		switch host {
		case "youtu.be":
			id = strings.TrimPrefix(u.Path, "/")
		case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com":
			if u.Path == "/watch" {
				id = u.Query().Get("v")
			} else if strings.HasPrefix(u.Path, "/embed/") {
				id = strings.TrimPrefix(u.Path, "/embed/")
			}
		}
		if embedVideoIDPattern.MatchString(id) {
			return id, nil
		}
	}
	return "", fmt.Errorf("invalid YouTube video URL: %q", path)
}

// EmbedSessionBegin prepares the current queue item for the native WebView host.
func (a *App) EmbedSessionBegin(songID string) (EmbedSessionInfo, error) {
	nativeEmbed.op.Lock()
	defer nativeEmbed.op.Unlock()
	item, ok := a.ensureQueue().CurrentItem()
	if !ok || item.ID != songID || item.Type != playqueue.ItemTypeYouTube {
		return EmbedSessionInfo{}, fmt.Errorf("song is not the current YouTube queue item")
	}
	a.endNativeEmbedLocked(false)
	videoID, err := nativeEmbedVideoID(item.Path)
	if err != nil {
		return EmbedSessionInfo{}, err
	}
	pageURL, err := nativeEmbedHooks.url(a, videoID)
	if err != nil {
		return EmbedSessionInfo{}, err
	}
	duration := 0.0
	hasVideo := true
	if song, ok := remoteLibrarySongByID(item.ID); ok {
		if d, ok := song["duration"].(float64); ok {
			duration = math.Max(0, sanitizeFiniteFloat64(d))
		}
		if v, ok := song["hasVideo"].(bool); ok {
			hasVideo = v
		}
	}
	result := &embedLoudnessResult{done: make(chan struct{})}
	fetch := nativeEmbedHooks.loudness
	go func() { result.value = fetch(a, videoID); close(result.done) }()
	nativeEmbed.mu.Lock()
	nativeEmbed.owner = a
	nativeEmbed.active = true
	nativeEmbed.established = false
	nativeEmbed.tapStarted = false
	nativeEmbed.ended = false
	nativeEmbed.item = item
	// Preserve ordering when crossing from the player's generation domain.
	if a.audioPlayer != nil {
		nativeEmbed.generation += a.audioPlayer.Snapshot().Generation
	}
	nativeEmbed.generation++
	nativeEmbed.position = 0
	nativeEmbed.duration = duration
	nativeEmbed.playing = false
	nativeEmbed.reported = nativeEmbedHooks.now()
	nativeEmbed.loudness = result
	generation := nativeEmbed.generation
	currentEmbedPlaybackReport.Set(0, duration, false)
	nativeEmbed.mu.Unlock()
	return EmbedSessionInfo{
		SongID: item.ID, VideoID: videoID, URL: pageURL, HasVideo: hasVideo,
		Title: item.Title, Artist: item.Artist, Generation: generation,
	}, nil
}

func (a *App) nativeEmbedMatches(songID string) bool {
	nativeEmbed.mu.Lock()
	defer nativeEmbed.mu.Unlock()
	return nativeEmbed.owner == a && nativeEmbed.active && nativeEmbed.item.ID == songID
}

// EmbedStartAudioTap grants permission to unmute only after capture succeeds.
func (a *App) EmbedStartAudioTap(songID string) (EmbedTapResult, error) {
	nativeEmbed.op.Lock()
	defer nativeEmbed.op.Unlock()
	if !a.nativeEmbedMatches(songID) {
		return EmbedTapResult{Reason: "stale"}, nil
	}
	nativeEmbed.mu.Lock()
	established := nativeEmbed.established
	result := nativeEmbed.loudness
	item := nativeEmbed.item
	nativeEmbed.mu.Unlock()
	if established {
		return EmbedTapResult{Established: true}, nil
	}
	if err := nativeEmbedHooks.tapStart(a); err != nil {
		a.emit("show-notification", "YouTube の音声を取り込めなかったため、ミュートのまま再生しています。")
		return EmbedTapResult{Reason: err.Error()}, nil
	}
	nativeEmbed.mu.Lock()
	nativeEmbed.tapStarted = true
	nativeEmbed.mu.Unlock()
	loudness := YouTubeEmbedLoudness{}
	timer := time.NewTimer(1500 * time.Millisecond)
	select {
	case <-result.done:
		loudness = result.value
	case <-timer.C:
	}
	timer.Stop()
	target := defaultTargetLoudness
	if settings, err := store.Instance.LoadMap("settings"); err == nil {
		if v, ok := settings["targetLoudness"].(float64); ok {
			target = v
		}
	}
	nativeEmbedHooks.gain(a, resolveEmbedPlaybackGain(loudness, target))
	nativeEmbedHooks.liveStart(a, target)
	videoID, _ := nativeEmbedVideoID(item.Path)
	if err := nativeEmbedHooks.relay(a, true, item.Title, "https://i.ytimg.com/vi/"+videoID+"/hqdefault.jpg"); err != nil {
		fmt.Printf("[Embed] relay start failed: %v\n", err)
	}
	nativeEmbed.mu.Lock()
	nativeEmbed.established = true
	w := &embedTapWatchdog{updated: nativeEmbedHooks.now()}
	nativeEmbed.watchdog = w
	w.stop = nativeEmbedHooks.watch(func() { a.checkNativeEmbedTap(w) })
	nativeEmbed.mu.Unlock()
	nativeEmbedHooks.metadata(a, item)
	a.updateOSPlaybackState(true)
	nativeEmbedHooks.count(a, item)
	return EmbedTapResult{Established: true}, nil
}

func (a *App) nativeEmbedSnapshot() (audio.PlaybackSnapshot, bool) {
	nativeEmbed.mu.Lock()
	defer nativeEmbed.mu.Unlock()
	if nativeEmbed.owner != a {
		return audio.PlaybackSnapshot{}, false
	}
	s := audio.PlaybackSnapshot{Generation: nativeEmbed.generation}
	if !nativeEmbed.active {
		return s, false
	}
	s.Position = nativeEmbed.position
	s.Duration = nativeEmbed.duration
	s.Playing = nativeEmbed.playing
	s.Paused = !s.Playing
	if s.Playing {
		s.Position += math.Max(0, nativeEmbedHooks.now().Sub(nativeEmbed.reported).Seconds())
	}
	if s.Duration > 0 {
		s.Position = math.Min(s.Position, s.Duration)
	}
	return s, true
}

func (a *App) reportNativeEmbed(position, duration float64, playing bool) bool {
	nativeEmbed.mu.Lock()
	defer nativeEmbed.mu.Unlock()
	if nativeEmbed.owner != a || !nativeEmbed.active {
		return false
	}
	now := nativeEmbedHooks.now()
	if w := nativeEmbed.watchdog; w != nil {
		w.account(now, nativeEmbed.playing)
	}
	nativeEmbed.position = math.Max(0, sanitizeFiniteFloat64(position))
	if duration = sanitizeFiniteFloat64(duration); duration > 0 {
		nativeEmbed.duration = duration
	}
	nativeEmbed.playing = playing
	nativeEmbed.reported = now
	currentEmbedPlaybackReport.Set(nativeEmbed.position, nativeEmbed.duration, playing)
	return true
}

func (a *App) routeNativeEmbed(action string, value float64) bool {
	nativeEmbed.op.Lock()
	defer nativeEmbed.op.Unlock()
	nativeEmbed.mu.Lock()
	if nativeEmbed.owner != a || !nativeEmbed.active {
		nativeEmbed.mu.Unlock()
		return false
	}
	songID := nativeEmbed.item.ID
	if action == "toggle" {
		if nativeEmbed.playing {
			action = "pause"
		} else {
			action = "play"
		}
	}
	if action == "seek" {
		value = math.Max(0, sanitizeFiniteFloat64(value))
		if nativeEmbed.duration > 0 {
			value = math.Min(value, nativeEmbed.duration)
		}
		nativeEmbed.position = value
		nativeEmbed.reported = nativeEmbedHooks.now()
		nativeEmbed.generation++
		currentEmbedPlaybackReport.Set(value, nativeEmbed.duration, nativeEmbed.playing)
	} else {
		value = 0
	}
	nativeEmbed.mu.Unlock()
	a.emit("embed-command", map[string]interface{}{"action": action, "value": value, "songId": songID})
	if action == "stop" {
		a.endNativeEmbedLocked(false)
	}
	return true
}

// The caller holds op. Invalidate first, so snapshots leave the embed
// timeline while taps, loudness correction and the relay are stopping.
func (a *App) endNativeEmbedLocked(emitStop bool) {
	nativeEmbed.mu.Lock()
	if nativeEmbed.owner != a || !nativeEmbed.active {
		nativeEmbed.mu.Unlock()
		return
	}
	songID := nativeEmbed.item.ID
	clearMute := nativeEmbed.tapStarted
	if w := nativeEmbed.watchdog; w != nil {
		w.stop()
		nativeEmbed.watchdog = nil
	}
	nativeEmbed.tapStarted = false
	nativeEmbed.active = false
	nativeEmbed.established = false
	nativeEmbed.generation++
	nativeEmbed.loudness = nil
	nativeEmbed.mu.Unlock()
	if emitStop {
		a.emit("embed-command", map[string]interface{}{"action": "stop", "value": 0.0, "songId": songID})
	}
	_ = nativeEmbedHooks.tapStop(a)
	nativeEmbedHooks.liveStop(a)
	nativeEmbedHooks.gain(a, 1)
	_ = nativeEmbedHooks.relay(a, false, "", "")
	currentEmbedPlaybackReport.Clear()
	if clearMute && a.audioPlayer != nil {
		a.audioPlayer.SetLocalMuted(false)
	}
	a.clearOSNowPlayingState()
}

func (a *App) endNativeEmbed(emitStop bool) {
	nativeEmbed.op.Lock()
	defer nativeEmbed.op.Unlock()
	a.endNativeEmbedLocked(emitStop)
}

// EmbedSessionEnd abandons a session without advancing the queue.
func (a *App) EmbedSessionEnd(songID string) error {
	nativeEmbed.op.Lock()
	defer nativeEmbed.op.Unlock()
	if a.nativeEmbedMatches(songID) {
		a.endNativeEmbedLocked(false)
	}
	return nil
}

// EmbedReportEnded claims one terminal event and uses the normal finished path.
func (a *App) EmbedReportEnded(songID string) error {
	nativeEmbed.op.Lock()
	if !a.nativeEmbedMatches(songID) {
		nativeEmbed.op.Unlock()
		return nil
	}
	// Claim the terminal event once before advancing (which can call teardown).
	nativeEmbed.mu.Lock()
	if nativeEmbed.ended {
		nativeEmbed.mu.Unlock()
		nativeEmbed.op.Unlock()
		return nil
	}
	nativeEmbed.ended = true
	nativeEmbed.mu.Unlock()
	nativeEmbed.op.Unlock()
	a.QueueAdvanceFinished()
	return nil
}

// EmbedReportError tears down and reuses the bounded failed-start skip path.
func (a *App) EmbedReportError(songID string, code int) error {
	nativeEmbed.op.Lock()
	if !a.nativeEmbedMatches(songID) {
		nativeEmbed.op.Unlock()
		return nil
	}
	nativeEmbed.mu.Lock()
	ended := nativeEmbed.ended
	nativeEmbed.mu.Unlock()
	if ended {
		nativeEmbed.op.Unlock()
		return nil
	}
	a.emit("show-notification", fmt.Sprintf("この動画は埋め込み再生できません（コード %d）。次の曲へ進みます。", code))
	a.endNativeEmbedLocked(false)
	nativeEmbed.op.Unlock()
	a.autoAdvanceQueue()
	return nil
}

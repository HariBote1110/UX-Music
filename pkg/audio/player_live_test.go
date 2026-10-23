package audio

import (
	"io"
	"sync"
	"testing"
	"time"
)

// ---- normaliseTapTargets ----

func TestNormaliseTapTargetsTrimsAndDeduplicates(t *testing.T) {
	t.Parallel()
	got, err := normaliseTapTargets(ProcessTapTargets{
		BundleIDs: []string{" com.apple.WebKit.GPU ", "", "com.apple.WebKit.GPU", "com.apple.WebKit.WebContent"},
		PIDs:      []int{123, 0, -5, 123, 456},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantBundles := []string{"com.apple.WebKit.GPU", "com.apple.WebKit.WebContent"}
	if len(got.BundleIDs) != len(wantBundles) {
		t.Fatalf("bundle IDs: got %v, want %v", got.BundleIDs, wantBundles)
	}
	for i, want := range wantBundles {
		if got.BundleIDs[i] != want {
			t.Fatalf("bundle IDs[%d]: got %q, want %q", i, got.BundleIDs[i], want)
		}
	}
	wantPIDs := []int{123, 456}
	if len(got.PIDs) != len(wantPIDs) {
		t.Fatalf("PIDs: got %v, want %v", got.PIDs, wantPIDs)
	}
	for i, want := range wantPIDs {
		if got.PIDs[i] != want {
			t.Fatalf("PIDs[%d]: got %d, want %d", i, got.PIDs[i], want)
		}
	}
}

func TestNormaliseTapTargetsRejectsEmpty(t *testing.T) {
	t.Parallel()
	if _, err := normaliseTapTargets(ProcessTapTargets{}); err == nil {
		t.Fatal("expected error for empty targets")
	}
	if _, err := normaliseTapTargets(ProcessTapTargets{BundleIDs: []string{"  "}, PIDs: []int{0, -1}}); err == nil {
		t.Fatal("expected error when all targets are invalid")
	}
}

// ---- fake live source ----

type fakeLiveSource struct {
	mu         sync.Mutex
	samples    []float32
	sampleRate int
	channels   int
	stopCalls  int
}

func newFakeLiveSource() *fakeLiveSource {
	return &fakeLiveSource{sampleRate: 48000, channels: 2}
}

func (s *fakeLiveSource) queue(samples []float32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.samples = append(s.samples, samples...)
}

func (s *fakeLiveSource) ReadSamples(dst []float32) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := copy(dst, s.samples)
	s.samples = s.samples[n:]
	return n
}

func (s *fakeLiveSource) SampleRate() int { return s.sampleRate }
func (s *fakeLiveSource) Channels() int   { return s.channels }

func (s *fakeLiveSource) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopCalls++
	return nil
}

func (s *fakeLiveSource) stopCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopCalls
}

// ---- liveTapDecoder ----

func TestLiveTapDecoderDeliversQueuedSamples(t *testing.T) {
	t.Parallel()
	source := newFakeLiveSource()
	source.queue([]float32{0.1, -0.2, 0.3})
	dec := newLiveTapDecoder(source)
	defer dec.Close()

	dst := make([]float32, 8)
	n, err := dec.ReadFloat32(dst)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n != 3 {
		t.Fatalf("read: got %d, want 3", n)
	}
	if dst[0] != 0.1 || dst[1] != -0.2 || dst[2] != 0.3 {
		t.Fatalf("samples: got %v", dst[:3])
	}
}

func TestLiveTapDecoderInjectsSilenceWhenSourceIdle(t *testing.T) {
	t.Parallel()
	source := newFakeLiveSource()
	dec := newLiveTapDecoder(source)
	defer dec.Close()

	dst := make([]float32, 4096)
	for i := range dst {
		dst[i] = 99 // 上書き確認用の番兵値
	}
	start := time.Now()
	n, err := dec.ReadFloat32(dst)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n <= 0 {
		t.Fatal("expected silence injection to return samples, got 0 (would end the track)")
	}
	for i := 0; i < n; i++ {
		if dst[i] != 0 {
			t.Fatalf("expected silence, got %g at %d", dst[i], i)
		}
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("silence injection took too long: %v", elapsed)
	}
}

func TestLiveTapDecoderReturnsEOFAfterClose(t *testing.T) {
	t.Parallel()
	source := newFakeLiveSource()
	dec := newLiveTapDecoder(source)

	if err := dec.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if source.stopCount() != 1 {
		t.Fatalf("expected source.Stop once, got %d", source.stopCount())
	}
	// Close は冪等
	if err := dec.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if source.stopCount() != 1 {
		t.Fatalf("expected Stop to remain 1 after second close, got %d", source.stopCount())
	}

	dst := make([]float32, 16)
	n, err := dec.ReadFloat32(dst)
	if n != 0 || err != io.EOF {
		t.Fatalf("read after close: got (%d, %v), want (0, io.EOF)", n, err)
	}
}

func TestLiveTapDecoderReportsLiveMetadata(t *testing.T) {
	t.Parallel()
	source := newFakeLiveSource()
	dec := newLiveTapDecoder(source)
	defer dec.Close()

	if dec.SampleRate() != 48000 {
		t.Fatalf("sample rate: got %d, want 48000", dec.SampleRate())
	}
	if dec.Channels() != 2 {
		t.Fatalf("channels: got %d, want 2", dec.Channels())
	}
	if dec.Length() != 0 {
		t.Fatalf("length: got %d, want 0 (live source has no duration)", dec.Length())
	}
	if err := dec.Seek(12345); err != nil {
		t.Fatalf("seek must be a no-op for live sources: %v", err)
	}
}

// ---- Player ライブモード ----

func newLiveTestPlayer() *Player {
	return &Player{
		openOutputStream: func() (audioStream, error) {
			return &fakeAudioStream{}, nil
		},
	}
}

func TestPlayLiveSourceUsesTapFormatAndDisablesPositionDuration(t *testing.T) {
	source := newFakeLiveSource()
	player := newLiveTestPlayer()

	if err := player.playLiveSource(source, 1.0); err != nil {
		t.Fatalf("playLiveSource: %v", err)
	}
	defer player.Stop()

	// 出力ストリームはタップのフォーマット（48kHz/2ch）で開かれること。
	// 44.1kHz のまま流すとリサンプル無しで約9%低いピッチになる。
	player.mu.RLock()
	sampleRate, channels := player.sampleRate, player.channels
	player.mu.RUnlock()
	if sampleRate != 48000 {
		t.Fatalf("player sample rate: got %d, want 48000 (tap format)", sampleRate)
	}
	if channels != 2 {
		t.Fatalf("player channels: got %d, want 2", channels)
	}

	if !player.IsPlaying() {
		t.Fatal("expected live playback to report playing")
	}
	// ライブソースには位置・総時間の概念が無い。
	player.position.Store(48000 * 10)
	if got := player.GetPosition(); got != 0 {
		t.Fatalf("live position: got %g, want 0", got)
	}
	if got := player.GetDuration(); got != 0 {
		t.Fatalf("live duration: got %g, want 0", got)
	}
	if err := player.Seek(30); err != nil {
		t.Fatalf("live seek must be a harmless no-op: %v", err)
	}
}

func TestStopTearsDownLiveSourceAndRestoresNormalState(t *testing.T) {
	source := newFakeLiveSource()
	player := newLiveTestPlayer()

	if err := player.playLiveSource(source, 1.0); err != nil {
		t.Fatalf("playLiveSource: %v", err)
	}
	if err := player.Stop(); err != nil {
		t.Fatalf("stop: %v", err)
	}

	if source.stopCount() != 1 {
		t.Fatalf("expected capture Stop once on player Stop, got %d", source.stopCount())
	}
	player.mu.RLock()
	decoder := player.decoder
	currentPath := player.currentPath
	player.mu.RUnlock()
	if decoder != nil {
		t.Fatal("expected live decoder to be cleared on Stop")
	}
	if currentPath != "" {
		t.Fatalf("expected currentPath cleared, got %q", currentPath)
	}

	// ライブモード解除後は通常の位置計算に戻ること。
	player.mu.Lock()
	player.publishPlaybackState(44100, player.totalSamples, 44100*2, false)
	player.mu.Unlock()
	if got := player.GetPosition(); got != 2 {
		t.Fatalf("position after live teardown: got %g, want 2", got)
	}
}

func TestPlayLiveSourceOutputAppliesVolume(t *testing.T) {
	source := newFakeLiveSource()
	source.queue([]float32{0.8, 0.8, 0.8, 0.8})
	player := newLiveTestPlayer()

	if err := player.playLiveSource(source, 1.0); err != nil {
		t.Fatalf("playLiveSource: %v", err)
	}
	defer player.Stop()

	// このテストは定常時の音量反映を検証する。開始フェード（別テストで担保）は
	// 無効化して先頭サンプルを定常値で評価する。
	player.liveFadeTotal.Store(0)
	player.liveFadeRemaining.Store(0)

	// SetVolume がライブモードの出力コールバックにも反映されること。
	player.SetVolume(0.5)

	deadline := time.Now().Add(2 * time.Second)
	for player.ringAvailable.Load() < 4 {
		if time.Now().After(deadline) {
			t.Fatalf("live samples never reached playback ring (available=%d)", player.ringAvailable.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}

	out := make([]float32, 4)
	player.processAudio(out)
	for i, got := range out {
		if diff := got - 0.4; diff > 1e-6 || diff < -1e-6 {
			t.Fatalf("output sample %d: got %g, want 0.4 (0.8 * volume 0.5)", i, got)
		}
	}
}

// 正規化ゲインが 1 を超える場合（embed の実効ラウドネス正規化で発生）、
// クリップ前に volume を掛けると「sample×gain×volume が依然 1 以上」の
// 範囲でスライダーが無効化される。クリップはゲイン段直後に行い、volume は
// クリップ後の信号に必ず線形に効くこと。
func TestPlayLiveSourceVolumeRemainsEffectiveWhenGainClips(t *testing.T) {
	source := newFakeLiveSource()
	player := newLiveTestPlayer()

	// baseGain 2.0: 0.8 × 2.0 = 1.6 はクリップされて 1.0 になる
	if err := player.playLiveSource(source, 2.0); err != nil {
		t.Fatalf("playLiveSource: %v", err)
	}
	defer player.Stop()

	// 開始フェード（別テストで担保）を無効化し、クリップ順序を定常値で評価する。
	player.liveFadeTotal.Store(0)
	player.liveFadeRemaining.Store(0)

	player.SetVolume(0.5)
	source.queue([]float32{0.8, 0.8, 0.8, 0.8})
	deadline := time.Now().Add(2 * time.Second)
	for player.ringAvailable.Load() < 4 {
		if time.Now().After(deadline) {
			t.Fatalf("live samples never reached playback ring (available=%d)", player.ringAvailable.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}

	out := make([]float32, 4)
	player.processAudio(out)
	for i, got := range out {
		if diff := got - 0.5; diff > 1e-6 || diff < -1e-6 {
			t.Fatalf("output sample %d: got %g, want 0.5 (clip(0.8*2.0)=1.0 に volume 0.5)", i, got)
		}
	}
}

func TestPlayLiveSourceOutputRMSScalesWithVolume(t *testing.T) {
	source := newFakeLiveSource()
	player := newLiveTestPlayer()

	if err := player.playLiveSource(source, 1.0); err != nil {
		t.Fatalf("playLiveSource: %v", err)
	}
	defer player.Stop()

	// 開始フェード（別テストで担保）を無効化し、RMS を定常値で評価する。
	player.liveFadeTotal.Store(0)
	player.liveFadeRemaining.Store(0)

	waitForRing := func(want int64) {
		deadline := time.Now().Add(2 * time.Second)
		for player.ringAvailable.Load() < want {
			if time.Now().After(deadline) {
				t.Fatalf("live samples never reached playback ring (available=%d)", player.ringAvailable.Load())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	out := make([]float32, 4)

	player.SetVolume(1.0)
	source.queue([]float32{0.6, 0.6, 0.6, 0.6})
	waitForRing(4)
	player.processAudio(out)
	rmsFull := player.OutputRMS()
	if diff := rmsFull - 0.6; diff > 1e-6 || diff < -1e-6 {
		t.Fatalf("RMS at volume 1.0: got %g, want 0.6", rmsFull)
	}

	player.SetVolume(0.25)
	source.queue([]float32{0.6, 0.6, 0.6, 0.6})
	waitForRing(4)
	player.processAudio(out)
	rmsQuarter := player.OutputRMS()
	if diff := rmsQuarter - 0.15; diff > 1e-6 || diff < -1e-6 {
		t.Fatalf("RMS at volume 0.25: got %g, want 0.15 (0.6 * 0.25)", rmsQuarter)
	}
}

func TestPlayLiveSourceFeedsSamplesIntoPlaybackRing(t *testing.T) {
	source := newFakeLiveSource()
	source.queue([]float32{0.5, 0.5, 0.5, 0.5})
	player := newLiveTestPlayer()

	if err := player.playLiveSource(source, 1.0); err != nil {
		t.Fatalf("playLiveSource: %v", err)
	}
	defer player.Stop()

	deadline := time.Now().Add(2 * time.Second)
	for player.ringAvailable.Load() < 4 {
		if time.Now().After(deadline) {
			t.Fatalf("live samples never reached playback ring (available=%d)", player.ringAvailable.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}

	// リング先頭に float32 のまま（量子化なしで）書かれていること。
	readPos := player.ringReadPos.Load()
	for i := int64(0); i < 4; i++ {
		got := player.ringBuf[(readPos+i)%int64(player.ringBufSize)]
		if got != 0.5 {
			t.Fatalf("ring sample %d: got %g, want 0.5", i, got)
		}
	}
}

func TestLiveInputSignalSeenAndReset(t *testing.T) {
	player := newLiveTestPlayer()
	defer player.Stop()
	player.SetVolume(0)
	player.SetLocalMuted(true)
	if player.LiveInputSignalSeen() {
		t.Fatal("signal before live source")
	}
	start := func(samples []float32) {
		t.Helper()
		source := newFakeLiveSource()
		source.queue(samples)
		if err := player.playLiveSource(source, 1); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for player.ringAvailable.Load() < int64(len(samples)) {
			if time.Now().After(deadline) {
				t.Fatal("samples did not reach ring")
			}
			time.Sleep(time.Millisecond)
		}
	}
	for _, samples := range [][]float32{{0, 1e-6, -1e-6}, {0, 1.1e-6}, {0, -1.1e-6}, {0, 0}} {
		start(samples)
		want := len(samples) == 2 && samples[1] != 0
		if got := player.LiveInputSignalSeen(); got != want {
			t.Fatalf("samples %v: seen=%v, want %v", samples, got, want)
		}
		if want {
			player.mu.RLock()
			source := player.decoder.(*liveTapDecoder).source.(*fakeLiveSource)
			player.mu.RUnlock()
			available := player.ringAvailable.Load()
			source.queue([]float32{0, 0})
			deadline := time.Now().Add(time.Second)
			for player.ringAvailable.Load() <= available {
				if time.Now().After(deadline) {
					t.Fatal("silence did not reach ring")
				}
				time.Sleep(time.Millisecond)
			}
			if !player.LiveInputSignalSeen() {
				t.Fatal("signal flag did not latch")
			}
		}
	}
}

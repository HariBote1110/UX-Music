package audio

import (
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestSnapshotZeroValue(t *testing.T) {
	if got := (&Player{}).Snapshot(); got != (PlaybackSnapshot{}) {
		t.Fatalf("snapshot = %+v", got)
	}
}

func TestSnapshotGettersDoNotBlockOnPlayerLock(t *testing.T) {
	p := &Player{}
	p.mu.Lock()
	defer p.mu.Unlock()
	for name, read := range map[string]func(){
		"Snapshot":    func() { _ = p.Snapshot() },
		"GetPosition": func() { _ = p.GetPosition() },
		"GetDuration": func() { _ = p.GetDuration() },
	} {
		done := make(chan struct{})
		go func() { read(); close(done) }()
		select {
		case <-done:
		case <-time.After(100 * time.Millisecond):
			t.Errorf("%s waited for player lock", name)
		}
	}
}

func TestSnapshotValuesAndGeneration(t *testing.T) {
	p := &Player{}
	rate := int64(48000)
	total := 9 * rate
	position := 3 * rate
	p.publishPlaybackState(rate, total, position, false)
	p.playing.Store(true)
	want := PlaybackSnapshot{Position: float64(position) / float64(rate), Duration: float64(total) / float64(rate), Playing: true, Generation: 1}
	if got := p.Snapshot(); got != want {
		t.Fatalf("snapshot = %+v, want %+v", got, want)
	}
	p.paused.Store(true)
	want.Playing, want.Paused = false, true
	if got := p.Snapshot(); got != want {
		t.Fatalf("paused snapshot = %+v, want %+v", got, want)
	}
	p.paused.Store(false)
	p.publishPlaybackState(rate, total, position, true)
	want.Position, want.Live, want.Playing, want.Paused, want.Generation = 0, true, true, false, 2
	if got := p.Snapshot(); got != want {
		t.Fatalf("live snapshot = %+v, want %+v", got, want)
	}
	if got := p.GetPosition(); got != 0 {
		t.Fatalf("live position = %v", got)
	}
	if got := p.GetDuration(); got != want.Duration {
		t.Fatalf("duration = %v", got)
	}
}

func TestGenerationSeekStopAndPause(t *testing.T) {
	p := &Player{decoder: fakeDecoder{}, stream: &fakeAudioStream{}}
	rate := int64(p.decoder.SampleRate())
	p.publishPlaybackState(rate, p.decoder.Length(), 0, false)
	before := p.Snapshot().Generation
	if err := p.Pause(); err != nil {
		t.Fatal(err)
	}
	if err := p.Resume(); err != nil {
		t.Fatal(err)
	}
	if got := p.Snapshot().Generation; got != before {
		t.Fatalf("pause/resume generation = %d, want %d", got, before)
	}
	seconds := float64(p.decoder.Length()) / float64(rate) / 2
	if err := p.Seek(seconds); err != nil {
		t.Fatal(err)
	}
	if got := p.Snapshot().Generation; got != before+1 {
		t.Fatalf("seek generation = %d, want %d", got, before+1)
	}
	if got := p.Snapshot().Position; got != seconds {
		t.Fatalf("seek position = %v, want %v", got, seconds)
	}
	if err := p.Stop(); err != nil {
		t.Fatal(err)
	}
	if got := p.Snapshot(); got.Generation != before+2 || got.Position != 0 {
		t.Fatalf("stop snapshot = %+v", got)
	}
}

func TestCopyFrequencyDataAndAllocations(t *testing.T) {
	p := &Player{}
	p.fftResult = []uint8{1, 2, 3, 4}
	for _, size := range []int{0, 2, 8} {
		dst := make([]uint8, size)
		count := p.CopyFrequencyData(dst)
		want := min(size, len(p.fftResult))
		if count != want || !reflect.DeepEqual(dst[:count], p.fftResult[:want]) {
			t.Fatalf("size %d: count %d, data %v", size, count, dst)
		}
	}
	dst := make([]uint8, len(p.fftResult))
	if got := testing.AllocsPerRun(100, func() { _ = p.Snapshot() }); got != 0 {
		t.Fatalf("Snapshot allocations = %v", got)
	}
	if got := testing.AllocsPerRun(100, func() { _ = p.CopyFrequencyData(dst) }); got != 0 {
		t.Fatalf("CopyFrequencyData allocations = %v", got)
	}
}

func TestSnapshotConcurrentPublish(t *testing.T) {
	p := &Player{}
	done := make(chan struct{})
	var readers sync.WaitGroup
	for i := 0; i < 3; i++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-done:
					return
				default:
					_ = p.Snapshot()
				}
			}
		}()
	}
	until := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(until) {
		p.publishPlaybackState(48000, 48000*60, 0, false)
	}
	close(done)
	readers.Wait()
}

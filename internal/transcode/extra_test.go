package transcode

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
)

func TestProcessCancellation(t *testing.T) {
	started := make(chan struct{})
	reaped := make(chan *exec.Cmd, 1)
	s, j, a, open := fixture(t, func(ctx context.Context, in, out, p string) error {
		exe, e := os.Executable()
		if e != nil {
			return e
		}
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestEncoderProcess$")
		cmd.Env = append(os.Environ(), "UXM_FAKE_ENCODER="+out)
		stdout, e := cmd.StdoutPipe()
		if e != nil {
			return e
		}
		if e = cmd.Start(); e != nil {
			return e
		}
		var b [1]byte
		if _, e = io.ReadFull(stdout, b[:]); e != nil {
			cmd.Process.Kill()
			cmd.Wait()
			return e
		}
		close(started)
		e = cmd.Wait()
		reaped <- cmd
		return e
	})
	r, e := s.Resolve(context.Background(), apicore.LocalPrincipal(), a, "aac_320", open)
	if e != nil {
		t.Fatal(e)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("helper did not start")
	}
	if _, e = j.Cancel(context.Background(), apicore.LocalPrincipal(), r.JobID); e != nil {
		t.Fatal(e)
	}
	select {
	case cmd := <-reaped:
		if cmd.ProcessState == nil {
			t.Fatal("process was not reaped")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("process survived cancellation")
	}
	s.Close()
	if _, e = s.Cached(context.Background(), a, "aac_320"); e == nil {
		t.Fatal("cancelled bytes published")
	}
}
func TestEncoderProcess(t *testing.T) {
	if path := os.Getenv("UXM_FAKE_ENCODER"); path != "" {
		os.WriteFile(path, []byte("partial"), 0600)
		os.Stdout.Write([]byte{1})
		for {
			time.Sleep(time.Second)
		}
	}
}
func TestBoundAndShutdown(t *testing.T) {
	var active, maximum atomic.Int32
	started := make(chan struct{}, 3)
	s, j, a, open := fixture(t, func(ctx context.Context, in, out, p string) error {
		n := active.Add(1)
		for old := maximum.Load(); n > old && !maximum.CompareAndSwap(old, n); old = maximum.Load() {
		}
		started <- struct{}{}
		<-ctx.Done()
		active.Add(-1)
		return ctx.Err()
	})
	for _, p := range []string{"aac_128", "aac_192", "aac_256"} {
		if _, e := s.Resolve(context.Background(), apicore.LocalPrincipal(), a, p, open); e != nil {
			t.Fatal(e)
		}
	}
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("encoder did not start")
		}
	}
	select {
	case <-started:
		t.Fatal("third encoder started")
	case <-time.After(30 * time.Millisecond):
	}
	s.Close()
	j.Close()
	if maximum.Load() != 2 || active.Load() != 0 {
		t.Fatal(maximum.Load(), active.Load())
	}
}
func TestRealFFmpeg(t *testing.T) {
	path, e := exec.LookPath("ffmpeg")
	if e != nil {
		t.Skip("ffmpeg absent; deterministic encoder tests cover the service")
	}
	s, j, a, _ := fixture(t, nil)
	s.o.FFmpegPath = path
	// One second of silent PCM, generated without a device or another ffmpeg run.
	pcm := make([]byte, 44100*2*2)
	var wav bytes.Buffer
	wav.WriteString("RIFF")
	binary.Write(&wav, binary.LittleEndian, uint32(36+len(pcm)))
	wav.WriteString("WAVEfmt ")
	binary.Write(&wav, binary.LittleEndian, uint32(16))
	binary.Write(&wav, binary.LittleEndian, uint16(1))
	binary.Write(&wav, binary.LittleEndian, uint16(2))
	binary.Write(&wav, binary.LittleEndian, uint32(44100))
	binary.Write(&wav, binary.LittleEndian, uint32(176400))
	binary.Write(&wav, binary.LittleEndian, uint16(4))
	binary.Write(&wav, binary.LittleEndian, uint16(16))
	wav.WriteString("data")
	binary.Write(&wav, binary.LittleEndian, uint32(len(pcm)))
	wav.Write(pcm)
	file := filepath.Join(t.TempDir(), "input.wav")
	os.WriteFile(file, wav.Bytes(), 0600)
	// The source descriptor is computed from the actual bytes.
	a = assetFor(wav.Bytes(), "audio/wav")
	r, e := s.Resolve(context.Background(), apicore.LocalPrincipal(), a, "aac_128", func(context.Context) (io.ReadSeekCloser, error) { return os.Open(file) })
	if e != nil {
		t.Fatal(e)
	}
	if v := wait(t, j, r.JobID); v.Status != "succeeded" {
		t.Fatal(v)
	}
	f, e := s.Open(context.Background(), a, "aac_128")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	b, e := io.ReadAll(f)
	if e != nil {
		t.Fatal(e)
	}
	moov, mdat := bytes.Index(b, []byte("moov")), bytes.Index(b, []byte("mdat"))
	if moov < 0 || mdat < moov {
		t.Fatal("M4A is not faststart")
	}
	if !bytes.Contains(b, []byte("mp4a")) {
		t.Fatal("AAC sample entry missing")
	}
}
func assetFor(data []byte, content string) api.Asset {
	sum := fmt.Sprintf("%x", sha256.Sum256(data))
	return api.Asset{AssetId: "ast_" + sum[:32], Sha256: sum, ByteSize: fmt.Sprint(len(data)), ContentType: content}
}

func TestRenditionSourcesCountSharedBytesOnce(t *testing.T) {
	data := []byte("identical encoded bytes")
	s, _, a, open := fixture(t, func(ctx context.Context, in, out, p string) error { return os.WriteFile(out, data, 0600) })
	for _, profile := range []string{"aac_128", "aac_192"} {
		if _, e := s.Ensure(context.Background(), apicore.LocalPrincipal(), a, profile, open); e != nil {
			t.Fatal(e)
		}
	}
	snap, e := s.o.Repository.Snapshot(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	sources, e := RenditionSources(snap)
	if e != nil {
		t.Fatal(e)
	}
	child := assetFor(data, "audio/mp4")
	if got := sources[child.AssetId]; len(got) != 1 || got[0] != a.AssetId {
		t.Fatal("duplicate source would inflate eviction play counts", got)
	}
}

// A waiter whose context is cancelled leaves the shared transcode job
// running: other participants on the same key still get their rendition.
func TestEnsureWaiterCancelLeavesSharedJobRunning(t *testing.T) {
	release := make(chan struct{})
	s, _, a, open := fixture(t, func(ctx context.Context, in, out, p string) error {
		<-release
		return os.WriteFile(out, []byte("rendition"), 0600)
	})
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, e := s.Ensure(ctx, apicore.LocalPrincipal(), a, "aac_128", open)
		errCh <- e
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case e := <-errCh:
		if !errors.Is(e, context.Canceled) {
			t.Fatalf("waiter: %v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled waiter blocked on the shared job")
	}
	close(release)
	got, e := s.Ensure(context.Background(), apicore.LocalPrincipal(), a, "aac_128", open)
	if e != nil {
		t.Fatal(e)
	}
	if got.Sha256 == "" {
		t.Fatal(got)
	}
}

package transcode

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/uploadservice"
)

func fixture(t *testing.T, encode EncodeFunc) (*Service, *jobs.Service, api.Asset, OpenSource) {
	t.Helper()
	dir := t.TempDir()
	repo, e := repository.Open(filepath.Join(dir, "repo"), repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	j, e := jobs.New(repo, nil)
	if e != nil {
		t.Fatal(e)
	}
	s := New(Options{Repository: repo, Jobs: j, CacheDir: filepath.Join(dir, "cache"), Blobs: uploadservice.NewFileBlobStore(filepath.Join(dir, "blobs")), Encode: encode})
	t.Cleanup(func() { s.Close(); j.Close(); repo.Close() })
	data := []byte("source")
	path := filepath.Join(dir, "source.flac")
	os.WriteFile(path, data, 0600)
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	a := api.Asset{AssetId: "ast_" + hash[:32], Sha256: hash, ByteSize: fmt.Sprint(len(data)), ContentType: "audio/flac"}
	return s, j, a, func(context.Context) (io.ReadSeekCloser, error) { return os.Open(path) }
}
func wait(t *testing.T, j *jobs.Service, id string) api.Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		v, e := j.Get(context.Background(), apicore.LocalPrincipal(), id)
		if e != nil {
			t.Fatal(e)
		}
		if v.Status != "running" && v.Status != "queued" {
			return v
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("job did not finish")
	return api.Job{}
}
func TestMissJoinHit(t *testing.T) {
	var runs atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	data := []byte("deterministic AAC bytes")
	s, j, a, open := fixture(t, func(ctx context.Context, in, out string, p string) error {
		runs.Add(1)
		close(started)
		<-release
		return os.WriteFile(out, data, 0600)
	})
	first, e := s.Resolve(context.Background(), apicore.LocalPrincipal(), a, "aac_192", open)
	if e != nil || first.JobID == "" {
		t.Fatal(first, e)
	}
	<-started
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, e := s.Resolve(context.Background(), apicore.LocalPrincipal(), a, "aac_192", open)
			if e != nil || r.JobID != first.JobID || r.Ready != nil {
				t.Error(r, e)
			}
		}()
	}
	wg.Wait()
	close(release)
	if v := wait(t, j, first.JobID); v.Status != "succeeded" {
		t.Fatal(v)
	}
	r, e := s.Resolve(context.Background(), apicore.LocalPrincipal(), a, "aac_192", open)
	if e != nil || r.Ready == nil {
		t.Fatal(r, e)
	}
	if r.Ready.Sha256 != fmt.Sprintf("%x", sha256.Sum256(data)) || r.Ready.ByteSize != fmt.Sprint(len(data)) || runs.Load() != 1 {
		t.Fatal(r, runs.Load())
	}
	f, e := s.Open(context.Background(), a, "aac_192")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	got, _ := io.ReadAll(f)
	if string(got) != string(data) {
		t.Fatal(string(got))
	}
}
func TestCancelNoCache(t *testing.T) {
	started := make(chan struct{})
	reaped := make(chan struct{})
	s, j, a, open := fixture(t, func(ctx context.Context, in, out, p string) error {
		os.WriteFile(out, []byte("partial"), 0600)
		close(started)
		<-ctx.Done()
		close(reaped)
		return ctx.Err()
	})
	r, e := s.Resolve(context.Background(), apicore.LocalPrincipal(), a, "aac_128", open)
	if e != nil {
		t.Fatal(e)
	}
	<-started
	if _, e = j.Cancel(context.Background(), apicore.LocalPrincipal(), r.JobID); e != nil {
		t.Fatal(e)
	}
	select {
	case <-reaped:
	case <-time.After(5 * time.Second):
		t.Fatal("encoder was not reaped")
	}
	s.Close()
	if _, e = s.Open(context.Background(), a, "aac_128"); e == nil {
		t.Fatal("cancelled rendition published")
	}
	entries, _ := os.ReadDir(s.o.CacheDir)
	if len(entries) != 0 {
		t.Fatal(entries)
	}
}
func TestMissingAndFailed(t *testing.T) {
	for _, missing := range []bool{true, false} {
		t.Run(fmt.Sprint(missing), func(t *testing.T) {
			var encode EncodeFunc
			if !missing {
				encode = func(context.Context, string, string, string) error { return fmt.Errorf("encode failed") }
			}
			s, j, a, open := fixture(t, encode)
			s.o.FFmpegPath = filepath.Join(t.TempDir(), "absent")
			r, e := s.Resolve(context.Background(), apicore.LocalPrincipal(), a, "aac_256", open)
			if e != nil {
				t.Fatal(e)
			}
			if r.JobID != "" {
				if v := wait(t, j, r.JobID); v.Status != "failed" {
					t.Fatal(v)
				}
				r, e = s.Resolve(context.Background(), apicore.LocalPrincipal(), a, "aac_256", open)
			}
			want := "transcode_failed"
			if missing {
				want = "transcoder_unavailable"
			}
			if e != nil || r.Reason != want {
				t.Fatal(r, e)
			}
		})
	}
}

package media

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/transcode"
	"ux-music-sidecar/internal/uploadservice"
)

func TestAACResolveRead(t *testing.T) {
	f := setup(t)
	j, e := jobs.New(f.repo, nil)
	if e != nil {
		t.Fatal(e)
	}
	data := []byte("seekable deterministic m4a")
	release := make(chan struct{})
	tr := transcode.New(transcode.Options{Repository: f.repo, Jobs: j, Blobs: uploadservice.NewFileBlobStore(filepath.Join(t.TempDir(), "blobs")), CacheDir: t.TempDir(), Encode: func(ctx context.Context, in, out, p string) error { <-release; return os.WriteFile(out, data, 0600) }})
	t.Cleanup(func() { tr.Close(); j.Close() })
	f.s.options.Transcoder = tr
	q := resolveRequest()
	q.Body.AcceptedProfiles = []string{"aac_192"}
	res, e := f.s.ResolveMedia(context.Background(), f.caller, q)
	if e != nil {
		t.Fatal(e)
	}
	prep, _ := res.AsMediaPreparing()
	if prep.JobId == "" {
		t.Fatal(res)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	var a api.MediaReady
	for time.Now().Before(deadline) {
		res, e = f.s.ResolveMedia(context.Background(), f.caller, q)
		if e != nil {
			t.Fatal(e)
		}
		a, _ = res.AsMediaReady()
		if a.Kind == "ready" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if a.Profile != "aac_192" || a.RenditionId != "aac_192" || a.ContentType != "audio/mp4" || a.Sha256 != fmt.Sprintf("%x", sha256.Sum256(data)) || a.ByteSize != fmt.Sprint(len(data)) {
		t.Fatal(a)
	}
	req := apiRequest(a)
	f.s.VerifyLease(context.Background(), secret(t, a.Lease), req)
	r, e := f.s.Open(context.Background(), req)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	if _, e = r.Content.Seek(4, io.SeekStart); e != nil {
		t.Fatal(e)
	}
	got, e := io.ReadAll(r.Content)
	if e != nil || string(got) != string(data[4:]) {
		t.Fatal(string(got), e)
	}
	if !f.s.ActiveLease("ast_" + a.Sha256[:32]) {
		t.Fatal("rendition lease does not protect the cache blob")
	}
	fallback := q
	fallback.Body.AcceptedProfiles = []string{"aac_320", "aac_192"}
	if hit := ready(t, f, fallback); hit.Profile != "aac_192" {
		t.Fatal(hit)
	}
	q.Body.RenewLeaseId = &a.Lease.LeaseId
	renewed := ready(t, f, q)
	if renewed.Lease.RenditionId != a.RenditionId {
		t.Fatal(renewed)
	}
}

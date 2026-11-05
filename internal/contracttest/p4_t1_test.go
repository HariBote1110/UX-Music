package contracttest

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/server"
)

func TestP4T1RenditionRange(t *testing.T) {
	t.Setenv("UXM_USER_DATA_PATH", t.TempDir())
	data := []byte("deterministic seekable AAC fixture")
	f := phase2Fixture(t, server.APIRuntimeOptions{TranscodeEncode: func(ctx context.Context, in, out, p string) error { return os.WriteFile(out, data, 0600) }})
	e := newEndpoint(t, f, ipc)
	q := map[string]any{"body": map[string]any{"resource": map[string]any{"kind": "track", "trackId": "track_a"}, "acceptedProfiles": []string{"aac_192"}, "purpose": "download"}}
	r := invoke[api.MediaResolution](t, e, "resolveMedia", q)
	prep, _ := r.AsMediaPreparing()
	if prep.JobId == "" {
		t.Fatal(r)
	}
	awaitJob(t, e, invoke[api.Job](t, e, "getJob", pathInput(prep.JobId, nil)))
	r = invoke[api.MediaResolution](t, e, "resolveMedia", q)
	a, _ := r.AsMediaReady()
	if a.Kind != "ready" || a.Profile != "aac_192" || !a.Seekable || a.Sha256 != fmt.Sprintf("%x", sha256.Sum256(data)) || a.ByteSize != fmt.Sprint(len(data)) {
		t.Fatal(a)
	}
	req := httptest.NewRequest(http.MethodGet, a.Lease.Url, nil)
	req.Header.Set("Range", "bytes=3-9")
	req.Header.Set("If-Range", a.Etag)
	w := httptest.NewRecorder()
	f.runtime.LANHandler().ServeHTTP(w, req)
	if w.Code != http.StatusPartialContent || w.Body.String() != string(data[3:10]) || w.Header().Get("Content-Type") != "audio/mp4" || w.Header().Get("ETag") != a.Etag {
		t.Fatalf("status=%d headers=%v body=%q", w.Code, w.Header(), w.Body.String())
	}
	f.close()
}
func TestP4T1MissingTranscoder(t *testing.T) {
	t.Setenv("UXM_USER_DATA_PATH", t.TempDir())
	f := phase2Fixture(t, server.APIRuntimeOptions{TranscodeFFmpegPath: filepath.Join(t.TempDir(), "absent")})
	e := newEndpoint(t, f, ipc)
	r := invoke[api.MediaResolution](t, e, "resolveMedia", map[string]any{"body": map[string]any{"resource": map[string]any{"kind": "track", "trackId": "track_a"}, "acceptedProfiles": []string{"aac_128"}, "purpose": "playback"}})
	u, _ := r.AsMediaUnavailable()
	if u.Reason != "transcoder_unavailable" {
		t.Fatal(r)
	}
}

func TestP4T1JoinedDeviceCanReadJob(t *testing.T) {
	t.Setenv("UXM_USER_DATA_PATH", t.TempDir())
	release := make(chan struct{})
	defer close(release)
	f := phase2Fixture(t, server.APIRuntimeOptions{TranscodeEncode: func(ctx context.Context, in, out, p string) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-release:
			return os.WriteFile(out, []byte("AAC"), 0600)
		}
	}})
	local := newEndpoint(t, f, ipc)
	remote := newEndpoint(t, f, lan)
	q := map[string]any{"body": map[string]any{"resource": map[string]any{"kind": "track", "trackId": "track_a"}, "acceptedProfiles": []string{"aac_192"}, "purpose": "playback"}}
	r := invoke[api.MediaResolution](t, local, "resolveMedia", q)
	first, _ := r.AsMediaPreparing()
	r = invoke[api.MediaResolution](t, remote, "resolveMedia", q)
	joined, _ := r.AsMediaPreparing()
	if joined.JobId != first.JobId {
		t.Fatal(first, joined)
	}
	j := invoke[api.Job](t, remote, "getJob", pathInput(joined.JobId, nil))
	if j.JobId != first.JobId {
		t.Fatal(j)
	}
}

package libraryjobs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/media"
	"ux-music-sidecar/internal/storage"
)

// memArtwork is the artwork store seam: content-addressed bytes keyed by ArtworkId.
type memArtwork struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (s *memArtwork) Put(_ context.Context, id string, b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[id] = append([]byte(nil), b...)
	return nil
}
func (s *memArtwork) get(id string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[id]
}

type fileBlobsByHash map[string]string

func (b fileBlobsByHash) OpenBlob(_ context.Context, sha string) (io.ReadSeekCloser, error) {
	f, err := os.Open(b[sha])
	if err != nil {
		return nil, err
	}
	return f, nil
}
func (b fileBlobsByHash) StatBlob(_ context.Context, sha string) (os.FileInfo, error) {
	return os.Stat(b[sha])
}

func runFFmpeg(t *testing.T, args ...string) {
	t.Helper()
	out, err := exec.Command("ffmpeg", append([]string{"-y", "-loglevel", "error"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
}

// Two tracks carry the same embedded cover, one carries none. The scan must write
// one artwork, reference it from both tracks and their album, and leave the third bare.
func TestScanStoresEmbeddedCoverOnce(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	f := setup(t, 0)
	cover := filepath.Join(t.TempDir(), "cover.png")
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for x := 0; x < 64; x++ {
		for y := 0; y < 64; y++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 4), G: uint8(y * 4), B: 128, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cover, pngBuf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	withCover := filepath.Join(f.dir, "a.mp3")
	runFFmpeg(t, "-f", "lavfi", "-i", "sine=frequency=440:duration=0.3", "-i", cover, "-map", "0:a", "-map", "1:v", "-c:a", "libmp3lame", "-c:v", "mjpeg", "-id3v2_version", "3", "-disposition:v", "attached_pic", withCover)
	shared, err := os.ReadFile(withCover)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.dir, "b.mp3"), shared, 0600); err != nil {
		t.Fatal(err)
	}
	runFFmpeg(t, "-f", "lavfi", "-i", "sine=frequency=660:duration=0.3", "-c:a", "libmp3lame", filepath.Join(f.dir, "c.mp3"))

	store := &memArtwork{m: map[string][]byte{}}
	fixed := time.Now().UTC().Truncate(time.Second)
	f.s = New(Options{Repository: f.r, Clock: func() time.Time { return fixed }, Jobs: f.j, Grants: f.grants, Scanner: ProductionScanner{}, Files: remover{}, IDs: testIDs{}, Artwork: store})
	scan(t, f)

	paths := map[string]string{}
	for _, e := range entities(t, f, storage.FileLocators) {
		var loc api.FileLocator
		if err := json.Unmarshal(e.Value, &loc); err != nil {
			t.Fatal(err)
		}
		paths[e.ID] = filepath.Base(loc.Path)
	}
	descriptors := entities(t, f, storage.ArtworkDescriptors)
	if len(descriptors) != 1 {
		t.Fatalf("artwork descriptors: %d, want one shared", len(descriptors))
	}
	var d api.ArtworkDescriptor
	if err := json.Unmarshal(descriptors[0].Value, &d); err != nil {
		t.Fatal(err)
	}
	if descriptors[0].ID != d.ArtworkId || len(d.Renditions) != 1 {
		t.Fatalf("descriptor: %+v", d)
	}
	artID := d.ArtworkId
	if got := len(entities(t, f, storage.Assets)); got != 1 {
		t.Fatalf("assets: %d, want one", got)
	}
	for _, e := range entities(t, f, storage.Tracks) {
		var tr api.Track
		if err := json.Unmarshal(e.Value, &tr); err != nil {
			t.Fatal(err)
		}
		switch paths[e.ID] {
		case "a.mp3", "b.mp3":
			if tr.ArtworkId == nil || *tr.ArtworkId != artID {
				t.Fatalf("%s artwork: %v want %s", paths[e.ID], tr.ArtworkId, artID)
			}
		case "c.mp3":
			if tr.ArtworkId != nil {
				t.Fatalf("track without embedded cover has artwork %s", *tr.ArtworkId)
			}
		default:
			t.Fatalf("unexpected track %q", paths[e.ID])
		}
	}
	albums := entities(t, f, storage.Albums)
	if len(albums) == 0 {
		t.Fatal("no album")
	}
	for _, e := range albums {
		var a api.Album
		if err := json.Unmarshal(e.Value, &a); err != nil {
			t.Fatal(err)
		}
		if a.ArtworkId == nil || *a.ArtworkId != artID {
			t.Fatalf("album %s artwork: %v want %s", e.ID, a.ArtworkId, artID)
		}
	}

	stored := store.get(artID)
	sum := sha256.Sum256(stored)
	if len(stored) == 0 || hex.EncodeToString(sum[:]) != d.Renditions[0].Sha256 {
		t.Fatal("stored artwork bytes do not match the descriptor")
	}
	blobPath := filepath.Join(t.TempDir(), "cover.bin")
	if err := os.WriteFile(blobPath, stored, 0600); err != nil {
		t.Fatal(err)
	}
	svc := media.New(media.Options{Repository: f.r, Blobs: fileBlobsByHash{d.Renditions[0].Sha256: blobPath}, Clock: func() time.Time { return fixed }})
	var resource api.MediaResource
	if err := json.Unmarshal([]byte(fmt.Sprintf(`{"kind":"artwork","artworkId":%q}`, artID)), &resource); err != nil {
		t.Fatal(err)
	}
	resolved, err := svc.ResolveMedia(ctx, application.Caller{Principal: apicore.LocalPrincipal()}, api.ResolveMediaRequest{Body: api.MediaResolve{Resource: resource, AcceptedProfiles: []string{"original"}, Purpose: "artwork"}})
	if err != nil {
		t.Fatal(err)
	}
	ready, err := resolved.AsMediaReady()
	if err != nil || ready.Kind != "ready" {
		t.Fatalf("resolve: %+v %v", ready, err)
	}
	u, err := url.Parse(ready.Lease.Url)
	if err != nil {
		t.Fatal(err)
	}
	in := fmt.Sprintf(`{"path":{"id":%q,"renditionId":"original"},"query":{"lease":%q}}`, ready.AssetId, u.Query().Get("lease"))
	opened, err := svc.Open(ctx, &apicore.Request{OperationID: "readMedia", Principal: apicore.LocalPrincipal(), Input: []byte(in)})
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	got, err := io.ReadAll(opened.Content)
	if err != nil || !bytes.Equal(got, stored) {
		t.Fatalf("resolved bytes: %d want %d err %v", len(got), len(stored), err)
	}
}

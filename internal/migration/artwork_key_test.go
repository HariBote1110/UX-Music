package migration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/media"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// Two tracks share one cover. The descriptor must be keyed by ArtworkId, once.
func TestMigrationArtworkDescriptorsKeyedByArtworkID(t *testing.T) {
	dir := fixture(t)
	songs := readFixtureJSON(t, dir, "library.json").([]any)
	songs[0].(map[string]any)["artwork"] = map[string]string{"full": "cover.png"}
	songs[1].(map[string]any)["artwork"] = map[string]string{"full": "cover.png"}
	writeJSON(t, dir, "library.json", songs)
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, e := range entitiesIn(r, storage.ArtworkDescriptors) {
		var d api.ArtworkDescriptor
		if err := json.Unmarshal(e.Value, &d); err != nil {
			t.Fatal(err)
		}
		if e.ID != d.ArtworkId {
			t.Fatalf("descriptor keyed %q, want its ArtworkId %q", e.ID, d.ArtworkId)
		}
		if seen[e.ID] {
			t.Fatalf("duplicate descriptor %q", e.ID)
		}
		seen[e.ID] = true
	}
	if len(seen) != 1 {
		t.Fatalf("descriptors: %d, want 1 shared", len(seen))
	}
	seenAssets := map[string]bool{}
	for _, e := range entitiesIn(r, storage.Assets) {
		if seenAssets[e.ID] {
			t.Fatalf("duplicate asset %q", e.ID)
		}
		seenAssets[e.ID] = true
	}
}

// listCounter counts List calls on one collection, to prove the lookup path is by key.
type listCounter struct {
	repository.Repository
	collection string
	lists      *atomic.Int32
}

func (r listCounter) Snapshot(c context.Context) (repository.Snapshot, error) {
	s, err := r.Repository.Snapshot(c)
	if err != nil {
		return nil, err
	}
	return listSnapshot{s, r}, nil
}

type listSnapshot struct {
	repository.Snapshot
	r listCounter
}

func (s listSnapshot) List(c string, o repository.ListOptions) ([]repository.Entity, string) {
	if c == s.r.collection {
		s.r.lists.Add(1)
	}
	return s.Snapshot.List(c, o)
}

// A migrated track resolves its artwork by ArtworkId, without scanning descriptors.
func TestMigratedArtworkResolvesByKey(t *testing.T) {
	dir := fixture(t)
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	if _, err = repo.Commit(ctx, repository.CommitRequest{Entities: r.Entities}); err != nil {
		t.Fatal(err)
	}
	var artworkID string
	for _, e := range entitiesIn(r, storage.Tracks) {
		var tr api.Track
		if err := json.Unmarshal(e.Value, &tr); err != nil {
			t.Fatal(err)
		}
		if tr.ArtworkId != nil && artworkID == "" {
			artworkID = *tr.ArtworkId
		}
	}
	if artworkID == "" {
		t.Fatal("no migrated track references artwork")
	}
	data, err := os.ReadFile(filepath.Join(dir, "Artworks", "cover.png"))
	if err != nil {
		t.Fatal(err)
	}
	var d api.ArtworkDescriptor
	for _, e := range entitiesIn(r, storage.ArtworkDescriptors) {
		if e.ID == artworkID {
			if err := json.Unmarshal(e.Value, &d); err != nil {
				t.Fatal(err)
			}
		}
	}
	if d.ArtworkId != artworkID || len(d.Renditions) == 0 {
		t.Fatalf("no descriptor keyed by track artwork %q", artworkID)
	}
	lists := &atomic.Int32{}
	counting := listCounter{Repository: repo, collection: storage.ArtworkDescriptors, lists: lists}
	blobs := blobsByHash{d.Renditions[0].Sha256: filepath.Join(dir, "Artworks", "cover.png")}
	svc := media.New(media.Options{Repository: counting, Blobs: blobs, Clock: time.Now})
	var resource api.MediaResource
	if err := json.Unmarshal([]byte(`{"kind":"artwork","artworkId":"`+artworkID+`"}`), &resource); err != nil {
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
	if n := lists.Load(); n != 0 {
		t.Fatalf("descriptor lookup scanned the collection %d times, want key lookup only", n)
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
	if err != nil || string(got) != string(data) {
		t.Fatalf("artwork bytes: %d want %d err %v", len(got), len(data), err)
	}
}

type blobsByHash map[string]string

func (b blobsByHash) OpenBlob(_ context.Context, sha string) (io.ReadSeekCloser, error) {
	f, err := os.Open(b[sha])
	if err != nil {
		return nil, err
	}
	return f, nil
}
func (b blobsByHash) StatBlob(_ context.Context, sha string) (os.FileInfo, error) {
	return os.Stat(b[sha])
}

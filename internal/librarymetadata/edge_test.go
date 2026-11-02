package librarymetadata

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func assertCode(t *testing.T, e error, want string) {
	t.Helper()
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != want {
		t.Fatalf("got %v, want %s", e, want)
	}
	valid(t, "ApiError", a.ErrorDTO())
}
func TestRevisionAndLocalRules(t *testing.T) {
	f := setup(t)
	q := api.UpdateTrackMetadataRequest{Body: api.TrackMetadataUpdate{ExpectedRevision: "0", TrackIds: []string{"t1"}, Patch: api.TrackMetadataPatch{}}}
	_, e := f.s.UpdateTrackMetadata(testCtx, f.c, q)
	assertCode(t, e, "revision_conflict")
	var a *apicore.APIError
	_ = errors.As(e, &a)
	if a.CurrentRevision != f.revision(t) {
		t.Fatal(a)
	}
	f.c.RequestID = ""
	q.Body.ExpectedRevision = f.revision(t)
	_, e = f.s.UpdateTrackMetadata(testCtx, f.c, q)
	assertCode(t, e, "invalid_request")
	device := application.Caller{Principal: apicore.DevicePrincipal("dev_peer", apicore.DefaultDeviceGrant()), RequestID: "peer"}
	_, e = f.s.ReloadTrackTags(testCtx, device, api.ReloadTrackTagsRequest{Body: api.TrackSelection{TrackIds: []string{"t1"}}})
	assertCode(t, e, "permission_denied")
	_, e = f.s.ImportArtwork(testCtx, device, api.LocalFileImport{Purpose: "artwork", GrantIds: []string{"g"}})
	assertCode(t, e, "permission_denied")
	f.c.RequestID = "grant"
	_, e = f.s.ImportArtwork(testCtx, f.c, api.LocalFileImport{Purpose: "artwork", GrantIds: []string{"absent"}})
	assertCode(t, e, "not_found")
}
func TestJobResultPageRef(t *testing.T) {
	f := setup(t)
	j := f.update(t, []string{"t1"}, false)
	f.wait(t, j)
	job, e := f.j.Get(testCtx, f.c.Principal, j.JobId)
	if e != nil {
		t.Fatal(e)
	}
	result, e := job.Result.AsMetadataUpdateResult()
	if e != nil {
		t.Fatal(e)
	}
	ref := result.UpdatedTracksRef
	page, e := f.j.ListJobItems(testCtx, f.c.Principal, j.JobId, api.JobItemQuery{Cursor: &ref.Cursor, SnapshotRevision: &ref.SnapshotRevision})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "JobItemPage", page)
	if len(page.Items) != 1 {
		t.Fatal(page)
	}
}
func TestPatchSetClearAndOmitted(t *testing.T) {
	f := setup(t)
	patch := decode[api.TrackMetadataPatch](t, `{"artistText":{"kind":"set","value":""},"trackNumber":{"kind":"set","value":0},"composers":{"kind":"clear"},"genres":{"kind":"set","value":[]},"discNumber":{"kind":"clear"}}`)
	j, e := f.s.UpdateTrackMetadata(testCtx, f.c, api.UpdateTrackMetadataRequest{Body: api.TrackMetadataUpdate{ExpectedRevision: f.revision(t), TrackIds: []string{"t1", "t2", "t1"}, Patch: patch}})
	if e != nil {
		t.Fatal(e)
	}
	items := f.wait(t, j)
	if len(items) != 2 {
		t.Fatal(items)
	}
	for _, id := range []string{"t1", "t2"} {
		tr := f.track(t, id)
		if tr.Metadata.ArtistText != "" || tr.Metadata.TrackNumber == nil || *tr.Metadata.TrackNumber != 0 || tr.Metadata.AlbumArtistText != "Artist" || tr.Metadata.Genres == nil || len(tr.Metadata.Genres) != 0 {
			t.Fatal(tr)
		}
	}
}

type gatedTags struct {
	once    sync.Once
	base    *fakeTags
	entered chan struct{}
	release chan struct{}
}

func (g *gatedTags) Read(ctx context.Context, p string) (TagData, error) { return g.base.Read(ctx, p) }
func (g *gatedTags) Write(ctx context.Context, p string, w TagWrite) error {
	g.once.Do(func() { close(g.entered) })
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-g.release:
		return g.base.Write(ctx, p, w)
	}
}
func TestCancellationDiscardsPreparedFile(t *testing.T) {
	f := setup(t)
	g := &gatedTags{base: f.tags, entered: make(chan struct{}), release: make(chan struct{})}
	f.s.options.Tags = g
	j := f.update(t, []string{"t1"}, true)
	select {
	case <-g.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("write did not start")
	}
	cancelled, e := f.j.Cancel(testCtx, f.c.Principal, j.JobId)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Job", cancelled)
	f.j.Close()
	if f.track(t, "t1").Metadata.ArtistText != "Artist" {
		t.Fatal("cancelled changes committed")
	}
	s, _ := f.r.Snapshot(testCtx)
	defer s.Close()
	pages, _ := s.List(storage.JobItems, repository.ListOptions{})
	if len(pages) != 0 {
		t.Fatal(pages)
	}
	noCopies(t, f.dir)
}

type conflicts struct {
	repository.Repository
	remaining atomic.Int32
}

func (c *conflicts) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	for _, v := range q.Entities {
		if v.Collection == storage.Tracks && c.remaining.Add(-1) >= 0 {
			return repository.CommitResult{}, repository.ErrRevisionConflict
		}
	}
	return c.Repository.Commit(ctx, q)
}
func TestConflictRetry(t *testing.T) {
	f := setup(t)
	c := &conflicts{Repository: f.r}
	c.remaining.Store(2)
	f.s.options.Repository = c
	items := f.wait(t, f.update(t, []string{"t1"}, true))
	if len(items) != 1 || items[0].Status != "succeeded" {
		t.Fatal(items)
	}
	noCopies(t, f.dir)
}
func TestTaglibAdapter(t *testing.T) {
	const rate = 8000
	const samples = rate
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+samples*2))
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, binary.LittleEndian, uint32(16))
	for _, v := range []uint16{1, 1} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	for _, v := range []uint32{rate, rate * 2} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	for _, v := range []uint16{2, 16} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(samples*2))
	b.Write(make([]byte, samples*2))
	p := filepath.Join(t.TempDir(), "tiny.wav")
	if e := os.WriteFile(p, b.Bytes(), 0600); e != nil {
		t.Fatal(e)
	}
	d, e := (TaglibIO{}).Read(testCtx, p)
	if e != nil {
		t.Fatal(e)
	}
	if d.DurationSeconds != float64(samples)/rate || d.BitrateBitsPerSecond != rate*16 || d.Writable {
		t.Fatal(d)
	}
	valid(t, "TrackMetadata", d.Metadata)
}
func TestTrackArtworkTags(t *testing.T) {
	f := setup(t)
	store := f.s.options.Artwork.(*memoryArt)
	art := "art_test"
	_ = store.Put(testCtx, art, []byte("image"))
	s, _ := f.r.Snapshot(testCtx)
	q := repository.CommitRequest{ExpectedRevision: s.Revision()}
	s.Close()
	put(&q, storage.ArtworkDescriptors, art, api.ArtworkDescriptor{ArtworkId: art, Availability: api.ArtworkAvailability{State: "local"}, Renditions: []api.ArtworkRendition{}})
	if _, e := f.r.Commit(testCtx, q); e != nil {
		t.Fatal(e)
	}
	for i, patch := range []string{`{"kind":"set","value":"art_test"}`, `{"kind":"clear"}`} {
		f.c.RequestID += string(rune('a' + i))
		req := api.UpdateTrackMetadataRequest{Body: api.TrackMetadataUpdate{ExpectedRevision: f.revision(t), TrackIds: []string{"t1"}, Patch: api.TrackMetadataPatch{}, WriteTags: true, ArtworkId: ptr(decode[api.IdPatch](t, patch))}}
		j, e := f.s.UpdateTrackMetadata(testCtx, f.c, req)
		if e != nil {
			t.Fatal(e)
		}
		items := f.wait(t, j)
		if len(items) != 1 || items[0].Status != "succeeded" {
			t.Fatal(items)
		}
		d, _ := f.tags.Read(testCtx, filepath.Join(f.dir, "t1.flac"))
		if d.HasArtwork != (i == 0) {
			t.Fatal(d)
		}
		tr := f.track(t, "t1")
		if (tr.ArtworkId != nil) != (i == 0) {
			t.Fatal(tr)
		}
		s, _ := f.r.Snapshot(testCtx)
		_, associated := s.Get(storage.ArtworkAssociations, "t1")
		s.Close()
		if associated != (i == 0) {
			t.Fatal("association incorrect")
		}
		noCopies(t, f.dir)
	}
}
func ptr[T any](v T) *T { return &v }
func TestStoredSchemas(t *testing.T) {
	f := setup(t)
	f.wait(t, f.update(t, []string{"t1", "t2"}, true))
	s, _ := f.r.Snapshot(testCtx)
	defer s.Close()
	for _, col := range []string{storage.Tracks, storage.Albums, storage.JobItems, storage.JobDefinitions} {
		entities, _ := s.List(col, repository.ListOptions{})
		for _, entity := range entities {
			var v any
			_ = json.Unmarshal(entity.Value, &v)
			valid(t, storage.Schemas[col], v)
		}
	}
	if e := s.Err(); e != nil {
		t.Fatal(e)
	}
	if !slices.Contains(writableFields, "trackNumber") {
		t.Fatal("missing writable field")
	}
}

func TestAcceptanceHasNoReceiptOnlyCommit(t *testing.T) {
	f := setup(t)
	j := f.update(t, []string{"t1"}, false)
	f.wait(t, j)
	if f.r.receiptOnly.Load() != 0 {
		t.Fatal("acceptance used a separate receipt-only commit")
	}
}

func TestPendingAcceptanceReplay(t *testing.T) {
	f := setup(t)
	g := &gatedTags{base: f.tags, entered: make(chan struct{}), release: make(chan struct{})}
	f.s.options.Tags = g
	req := api.UpdateTrackMetadataRequest{Body: api.TrackMetadataUpdate{ExpectedRevision: f.revision(t), TrackIds: []string{"t1"}, WriteTags: true, Patch: api.TrackMetadataPatch{}}}
	first, e := f.s.UpdateTrackMetadata(testCtx, f.c, req)
	if e != nil {
		t.Fatal(e)
	}
	select {
	case <-g.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("write did not start")
	}
	rev := f.revision(t)
	second, e := f.s.UpdateTrackMetadata(testCtx, f.c, req)
	if e != nil || first.JobId != second.JobId || rev != f.revision(t) {
		t.Fatal("pending request was accepted twice", e)
	}
	close(g.release)
	f.wait(t, first)
}
func TestConflictLimit(t *testing.T) {
	f := setup(t)
	c := &conflicts{Repository: f.r}
	c.remaining.Store(20)
	f.s.options.Repository = c
	items := f.wait(t, f.update(t, []string{"t1"}, true))
	if len(items) != 1 || items[0].Status != "failed" || items[0].Error == nil || items[0].Error.Code != "resource_busy" {
		t.Fatal(items)
	}
	if f.tags.writes.Load() != 8 {
		t.Fatal(f.tags.writes.Load())
	}
	if f.track(t, "t1").Metadata.ArtistText != "Artist" {
		t.Fatal("library changed")
	}
	noCopies(t, f.dir)
}
func TestWaitingJobCancellation(t *testing.T) {
	f := setup(t)
	g := &gatedTags{base: f.tags, entered: make(chan struct{}), release: make(chan struct{})}
	f.s.options.Tags = g
	first := f.update(t, []string{"t1"}, true)
	select {
	case <-g.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("write did not start")
	}
	f.c.RequestID += "-waiting"
	second := f.update(t, []string{"t1"}, true)
	if _, e := f.j.Cancel(testCtx, f.c.Principal, second.JobId); e != nil {
		t.Fatal(e)
	}
	close(g.release)
	f.wait(t, first)
	if items := f.wait(t, second); len(items) != 0 {
		t.Fatal("cancelled waiter committed items", items)
	}
	f.j.Close()
	noCopies(t, f.dir)
}
func TestReplicaOwnership(t *testing.T) {
	f := setup(t)
	s, _ := f.r.Snapshot(testCtx)
	q := repository.CommitRequest{ExpectedRevision: s.Revision()}
	s.Close()
	put(&q, storage.ReplicaProvenance, "t1", api.ReplicaProvenance{OriginDeviceId: "dev_other", OriginTrackId: "origin", LastKnownDisplayName: "Peer"})
	if _, e := f.r.Commit(testCtx, q); e != nil {
		t.Fatal(e)
	}
	_, e := f.s.UpdateTrackMetadata(testCtx, f.c, api.UpdateTrackMetadataRequest{Body: api.TrackMetadataUpdate{ExpectedRevision: f.revision(t), TrackIds: []string{"t1"}, Patch: api.TrackMetadataPatch{}}})
	assertCode(t, e, "permission_denied")
}

func TestArtistAndAlbumReloadProjection(t *testing.T) {
	f := setup(t)
	path := filepath.Join(f.dir, "t1.flac")
	d, e := f.tags.Read(testCtx, path)
	if e != nil {
		t.Fatal(e)
	}
	d.Album = "Reloaded album"
	d.Metadata.ArtistText = "Reloaded artist"
	d.Metadata.AlbumArtistText = d.Metadata.ArtistText
	if e = os.WriteFile(path, raw(d), 0600); e != nil {
		t.Fatal(e)
	}
	j, e := f.s.ReloadTrackTags(testCtx, f.c, api.ReloadTrackTagsRequest{Body: api.TrackSelection{TrackIds: []string{"t1"}}})
	if e != nil {
		t.Fatal(e)
	}
	items := f.wait(t, j)
	if len(items) != 1 || items[0].Status != "succeeded" {
		t.Fatal(items)
	}
	tr := f.track(t, "t1")
	if len(tr.Artists) != 1 || tr.Artists[0].Name != d.Metadata.ArtistText || tr.AlbumId == nil || *tr.AlbumId == "a1" {
		t.Fatal("projection not refreshed", tr)
	}
	s, _ := f.r.Snapshot(testCtx)
	defer s.Close()
	a, e := load[api.Album](s, storage.Albums, *tr.AlbumId)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Album", a)
	if a.Title != d.Album || a.TrackCount != 1 || !slices.Contains(a.TrackOrder, tr.Id) {
		t.Fatal(a)
	}
	artist, e := load[api.Artist](s, storage.Artists, tr.Artists[0].ArtistId)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Artist", artist)
}

type renameFailureRepo struct {
	repository.Repository
	path     string
	injected atomic.Bool
	errs     chan error
}

func (r *renameFailureRepo) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	result, e := r.Repository.Commit(ctx, q)
	if e != nil {
		return result, e
	}
	for _, entity := range q.Entities {
		if entity.Collection == storage.Tracks && r.injected.CompareAndSwap(false, true) {
			e = os.Rename(r.path, r.path+".saved")
			if e == nil {
				e = os.Mkdir(r.path, 0700)
			}
			r.errs <- e
			break
		}
	}
	return result, nil
}
func TestInstallFailureHasFailedItem(t *testing.T) {
	f := setup(t)
	r := &renameFailureRepo{Repository: f.r, path: filepath.Join(f.dir, "t1.flac"), errs: make(chan error, 1)}
	f.s.options.Repository = r
	items := f.wait(t, f.update(t, []string{"t1"}, true))
	if e := <-r.errs; e != nil {
		t.Fatal(e)
	}
	if len(items) != 1 || items[0].Status != "failed" || items[0].Error == nil {
		t.Fatal("install failure retained a successful item", items)
	}
	noCopies(t, f.dir)
}

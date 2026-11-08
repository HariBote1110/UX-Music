package librarymetadata

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

var testCtx = context.Background()

func decode[T any](t *testing.T, text string) T {
	t.Helper()
	var v T
	if e := json.Unmarshal([]byte(text), &v); e != nil {
		t.Fatal(e)
	}
	return v
}

var contractOnce sync.Once
var contract *openapi3.T
var contractErr error

func valid(t *testing.T, name string, v any) {
	t.Helper()
	contractOnce.Do(func() { contract, contractErr = openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml") })
	if contractErr != nil {
		t.Fatal(contractErr)
	}
	var x any
	b, _ := json.Marshal(v)
	if e := json.Unmarshal(b, &x); e != nil {
		t.Fatal(e)
	}
	if e := contract.Components.Schemas[name].Value.VisitJSON(x); e != nil {
		t.Fatalf("%s: %v\n%s", name, e, b)
	}
}

type fakeTags struct {
	active  atomic.Int32
	overlap atomic.Bool
	writes  atomic.Int32
}

func (f *fakeTags) Read(_ context.Context, path string) (TagData, error) {
	b, e := os.ReadFile(path)
	var d TagData
	if e == nil {
		e = json.Unmarshal(b, &d)
	}
	return d, e
}
func (f *fakeTags) Write(ctx context.Context, path string, w TagWrite) error {
	if f.active.Add(1) != 1 {
		f.overlap.Store(true)
	}
	defer f.active.Add(-1)
	f.writes.Add(1)
	time.Sleep(time.Millisecond * 5)
	d, e := f.Read(ctx, path)
	if e != nil {
		return e
	}
	tr := api.Track{Title: d.Title, Metadata: d.Metadata}
	if e = applyPatch(&tr, w.Patch); e != nil {
		return e
	}
	d.Title = tr.Title
	d.Metadata = tr.Metadata
	if w.Album != nil {
		d.Album = *w.Album
	}
	if w.Artwork != nil {
		d.HasArtwork = len(*w.Artwork) > 0
	}
	b, _ := json.Marshal(d)
	return os.WriteFile(path, b, 0600)
}

type faultRepo struct {
	repository.Repository
	fail        atomic.Bool
	observed    atomic.Bool
	receiptOnly atomic.Int32
}

func (r *faultRepo) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	if len(q.Receipts) > 0 && len(q.Entities) == 0 && len(q.Jobs) == 0 {
		r.receiptOnly.Add(1)
	}
	for _, e := range q.Entities {
		if e.Collection == storage.Tracks && r.fail.CompareAndSwap(true, false) {
			r.observed.Store(true)
			return repository.CommitResult{}, errors.New("injected commit failure")
		}
	}
	return r.Repository.Commit(ctx, q)
}

type memoryArt struct {
	mu   sync.Mutex
	data map[string][]byte
}

func (m *memoryArt) Put(_ context.Context, id string, b []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[id] = slices.Clone(b)
	return nil
}
func (m *memoryArt) Get(_ context.Context, id string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.data[id]
	if !ok {
		return nil, os.ErrNotExist
	}
	return slices.Clone(b), nil
}

type fakeGrants map[string][]string

func (g fakeGrants) ResolveGrant(_ context.Context, _ application.Caller, id api.GrantId) ([]string, api.FileGrantKind, error) {
	p, ok := g[id]
	if !ok {
		return nil, "", apicore.NotFound()
	}
	return p, "file", nil
}

type fixture struct {
	s    *Service
	r    *faultRepo
	j    *jobs.Service
	c    application.Caller
	tags *fakeTags
	dir  string
}

func setup(t *testing.T) *fixture {
	t.Helper()
	base, e := repository.Open(t.TempDir(), repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	r := &faultRepo{Repository: base}
	j, e := jobs.New(r, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { j.Close(); base.Close() })
	f := &fixture{r: r, j: j, c: application.Caller{Principal: apicore.LocalPrincipal(), RequestID: t.Name()}, tags: &fakeTags{}, dir: t.TempDir()}
	f.s = New(Options{Repository: r, Jobs: j, Tags: f.tags, Clock: func() time.Time { return time.Unix(1800000000, 0) }, Artwork: &memoryArt{data: map[string][]byte{}}, Grants: fakeGrants{}})
	q := repository.CommitRequest{ExpectedRevision: "0"}
	for i := 1; i <= 3; i++ {
		id := fmt.Sprintf("t%d", i)
		tr := decode[api.Track](t, `{"id":"`+id+`","title":"Song","revision":"1","albumId":"a1","artists":[],"source":{"kind":"file"},"metadata":{"albumArtistText":"Artist","artistText":"Artist","composerText":"","composers":[],"genreText":"","genres":[],"trackNumber":`+fmt.Sprint(i)+`,"originalTechnicalMetadata":{"format":"flac","formatLabel":"FLAC"}},"statistics":{"playCount":"0"},"availability":{"localAudio":true,"playable":true,"remoteDeviceIds":[],"state":"local","revision":"1"}}`)
		valid(t, "Track", tr)
		put(&q, storage.Tracks, id, tr)
		p := filepath.Join(f.dir, id+".flac")
		d := TagData{Title: tr.Title, Metadata: tr.Metadata, Writable: i != 2, UnwritableReason: "unsupported format", HasArtwork: true, BitrateBitsPerSecond: 1000, DurationSeconds: 10}
		b, _ := json.Marshal(d)
		if i != 3 {
			if e = os.WriteFile(p, b, 0600); e != nil {
				t.Fatal(e)
			}
		}
		put(&q, storage.FileLocators, id, api.FileLocator{Path: p})
	}
	put(&q, storage.Albums, "a1", decode[api.Album](t, `{"id":"a1","title":"Album","artists":[],"revision":"1","trackCount":3,"trackOrder":["t1","t2","t3"],"artworkId":"art_shared","tracksPageRef":{"resource":"tracks","snapshotRevision":"1","cursor":"seed"}}`))
	put(&q, storage.LocalIdentity, storage.SingletonID, api.LocalIdentity{DeviceId: "dev_host"})
	if _, e = r.Commit(testCtx, q); e != nil {
		t.Fatal(e)
	}
	return f
}
func (f *fixture) revision(t *testing.T) string {
	t.Helper()
	s, e := f.r.Snapshot(testCtx)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	return s.Revision()
}
func (f *fixture) track(t *testing.T, id string) api.Track {
	t.Helper()
	s, e := f.r.Snapshot(testCtx)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	b, _ := s.Get(storage.Tracks, id)
	tr := decode[api.Track](t, string(b))
	valid(t, "Track", tr)
	return tr
}
func (f *fixture) wait(t *testing.T, j api.Job) []api.JobItem {
	t.Helper()
	valid(t, "Job", j)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		s, e := f.r.Snapshot(testCtx)
		if e != nil {
			t.Fatal(e)
		}
		rec, _ := s.Job(j.JobId)
		var job api.Job
		_ = json.Unmarshal(rec.Value, &job)
		items := []api.JobItem{}
		for p := 0; ; p++ {
			b, ok := s.Get(storage.JobItems, fmt.Sprintf("%s/%020d", j.JobId, p))
			if !ok {
				break
			}
			page := decode[api.JobItemPage](t, string(b))
			valid(t, "JobItemPage", page)
			items = append(items, page.Items...)
		}
		s.Close()
		if slices.Contains([]api.JobStatus{"succeeded", "failed", "partiallySucceeded", "cancelled"}, job.Status) {
			valid(t, "Job", job)
			return items
		}
		time.Sleep(time.Millisecond * 5)
	}
	t.Fatal("job timeout")
	return nil
}
func (f *fixture) update(t *testing.T, ids []string, write bool) api.Job {
	t.Helper()
	q := api.UpdateTrackMetadataRequest{Body: api.TrackMetadataUpdate{ExpectedRevision: f.revision(t), TrackIds: ids, WriteTags: write, Patch: decode[api.TrackMetadataPatch](t, `{"artistText":{"kind":"set","value":"New"},"trackNumber":{"kind":"clear"}}`)}}
	j, e := f.s.UpdateTrackMetadata(testCtx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	return j
}
func noCopies(t *testing.T, dir string) {
	t.Helper()
	e, _ := os.ReadDir(dir)
	for _, v := range e {
		if len(v.Name()) > 0 && v.Name()[0] == '.' {
			t.Fatalf("transaction copy remains: %s", v.Name())
		}
	}
}
func TestMetadataSnapshot(t *testing.T) {
	f := setup(t)
	q := api.GetTrackMetadataRequest{Body: api.TrackMetadataQuery{TrackIds: []string{"t1", "t2", "t3"}}}
	v, e := f.s.GetTrackMetadata(testCtx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "TrackMetadataSnapshot", v)
	if len(v.Items) != len(q.Body.TrackIds) {
		t.Fatal(v)
	}
	for _, it := range v.Items {
		if !slices.Contains(it.MixedFields, "trackNumber") {
			t.Fatal(it)
		}
	}
	if slices.Contains(*v.Items[0].MismatchedFields, "artwork") {
		t.Fatal("shared album artwork mismatched")
	}
	if *v.Items[2].TagWritable || v.Items[2].FileMetadata != nil || v.Items[2].UnwritableReason == nil {
		t.Fatal(v.Items[2])
	}
	if len(v.Items[0].WritableFields) == 0 {
		t.Fatal(v.Items[0])
	}
	p := filepath.Join(f.dir, "t1.flac")
	d, _ := f.tags.Read(testCtx, p)
	d.Metadata.ArtistText = "Other"
	b, _ := json.Marshal(d)
	_ = os.WriteFile(p, b, 0600)
	v, e = f.s.GetTrackMetadata(testCtx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "TrackMetadataSnapshot", v)
	if !slices.Contains(*v.Items[0].MismatchedFields, "artistText") {
		t.Fatal(v)
	}
}
func TestUpdateLibraryOnly(t *testing.T) {
	for _, write := range []bool{false, true} {
		t.Run(fmt.Sprint(write), func(t *testing.T) {
			f := setup(t)
			items := f.wait(t, f.update(t, []string{"t2"}, write))
			if len(items) != 1 {
				t.Fatal(items)
			}
			v, e := items[0].Result.AsMetadataUpdateItemResult()
			if e != nil || !v.LibraryOnly || items[0].Error == nil {
				t.Fatal(items)
			}
			if f.track(t, "t2").Metadata.ArtistText != "New" {
				t.Fatal("not updated")
			}
		})
	}
}
func TestUpdateWritesTags(t *testing.T) {
	f := setup(t)
	items := f.wait(t, f.update(t, []string{"t1"}, true))
	if len(items) != 1 || items[0].Status != "succeeded" {
		t.Fatal(items)
	}
	d, e := f.tags.Read(testCtx, filepath.Join(f.dir, "t1.flac"))
	if e != nil || d.Metadata.ArtistText != "New" || d.Metadata.TrackNumber != nil {
		t.Fatal(d, e)
	}
	if f.track(t, "t1").Metadata.ArtistText != d.Metadata.ArtistText {
		t.Fatal("library differs")
	}
	noCopies(t, f.dir)
}
func TestCommitFailureRestoresFile(t *testing.T) {
	f := setup(t)
	p := filepath.Join(f.dir, "t1.flac")
	before, _ := os.ReadFile(p)
	f.r.fail.Store(true)
	items := f.wait(t, f.update(t, []string{"t1"}, true))
	after, _ := os.ReadFile(p)
	if !f.r.observed.Load() || f.tags.writes.Load() == 0 || !bytes.Equal(before, after) {
		t.Fatal("restore guarantee failed")
	}
	if len(items) != 1 || items[0].Status != "failed" {
		t.Fatal(items)
	}
	if f.track(t, "t1").Metadata.ArtistText != "Artist" {
		t.Fatal("library changed")
	}
	noCopies(t, f.dir)
}
func TestConcurrentSameFile(t *testing.T) {
	f := setup(t)
	j1 := f.update(t, []string{"t1"}, true)
	f.c.RequestID += "-2"
	j2 := f.update(t, []string{"t1"}, true)
	for _, job := range []api.Job{j1, j2} {
		items := f.wait(t, job)
		if len(items) != 1 || items[0].Status != "succeeded" {
			t.Fatal(items)
		}
	}
	if f.tags.overlap.Load() || f.tags.writes.Load() < 2 {
		t.Fatal("writes interleaved or lost")
	}
	noCopies(t, f.dir)
}
func TestArtworkAssignment(t *testing.T) {
	f := setup(t)
	var b bytes.Buffer
	if e := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(f.dir, "art.png")
	_ = os.WriteFile(p, b.Bytes(), 0600)
	f.s.options.Grants = fakeGrants{"g1": {p}}
	q := api.LocalFileImport{Purpose: "artwork", GrantIds: []string{"g1"}}
	j, e := f.s.ImportArtwork(testCtx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	f.wait(t, j)
	rev := f.revision(t)
	same, e := f.s.ImportArtwork(testCtx, f.c, q)
	if e != nil || same.JobId != j.JobId || rev != f.revision(t) {
		t.Fatal("import not idempotent", e)
	}
	s, _ := f.r.Snapshot(testCtx)
	entities, _ := s.List(storage.ArtworkDescriptors, repository.ListOptions{})
	s.Close()
	if len(entities) != 1 {
		t.Fatal(entities)
	}
	d := decode[api.ArtworkDescriptor](t, string(entities[0].Value))
	valid(t, "ArtworkDescriptor", d)
	if d.ArtworkId != "art_"+digest(b.Bytes())[:32] {
		t.Fatal(d)
	}
	for i, patch := range []string{`null`, `{"kind":"set","value":"` + d.ArtworkId + `"}`, `{"kind":"clear"}`} {
		s, _ := f.r.Snapshot(testCtx)
		raw, _ := s.Get(storage.Albums, "a1")
		s.Close()
		a := decode[api.Album](t, string(raw))
		f.c.RequestID = fmt.Sprint("album-", i)
		req := api.SetAlbumArtworkRequest{Path: api.SetAlbumArtworkPath{Id: "a1"}, Body: api.ArtworkAssignment{ExpectedRevision: a.Revision, ArtworkId: decode[api.IdPatch](t, patch)}}
		job, e := f.s.SetAlbumArtwork(testCtx, f.c, req)
		if i == 0 {
			if e == nil {
				t.Fatal("omitted artworkId accepted")
			}
			continue
		}
		if e != nil {
			t.Fatal(e)
		}
		f.wait(t, job)
		s, _ = f.r.Snapshot(testCtx)
		raw, _ = s.Get(storage.Albums, "a1")
		s.Close()
		a = decode[api.Album](t, string(raw))
		valid(t, "Album", a)
		if i == 1 && (a.ArtworkId == nil || *a.ArtworkId != d.ArtworkId) {
			t.Fatal(a)
		}
		if i == 2 && a.ArtworkId != nil {
			t.Fatal(a)
		}
	}
}
func TestReloadAndIdempotency(t *testing.T) {
	f := setup(t)
	q := api.ReloadTrackTagsRequest{Body: api.TrackSelection{TrackIds: []string{"t1", "t3"}}}
	j, e := f.s.ReloadTrackTags(testCtx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	items := f.wait(t, j)
	if len(items) != 2 || items[0].Status != "succeeded" || items[1].Status != "failed" {
		t.Fatal(items)
	}
	rev := f.revision(t)
	j2, e := f.s.ReloadTrackTags(testCtx, f.c, q)
	if e != nil || !reflect.DeepEqual(j, j2) || rev != f.revision(t) {
		t.Fatal(j, j2, e)
	}
	q.Body.TrackIds = []string{"t2"}
	_, e = f.s.ReloadTrackTags(testCtx, f.c, q)
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != "precondition_failed" {
		t.Fatal(e)
	}
	valid(t, "ApiError", a.ErrorDTO())
}

func (f *fixture) album(t *testing.T, id string) api.Album {
	t.Helper()
	s, e := f.r.Snapshot(testCtx)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	b, ok := s.Get(storage.Albums, id)
	if !ok {
		t.Fatalf("album %s missing", id)
	}
	return decode[api.Album](t, string(b))
}

var patchSeq atomic.Int64

func (f *fixture) patch(t *testing.T, ids []string, body string) (api.Job, error) {
	t.Helper()
	f.c.RequestID = fmt.Sprintf("%s/%d", t.Name(), patchSeq.Add(1))
	q := api.UpdateTrackMetadataRequest{Body: api.TrackMetadataUpdate{ExpectedRevision: f.revision(t), TrackIds: ids, WriteTags: true, Patch: decode[api.TrackMetadataPatch](t, body)}}
	return f.s.UpdateTrackMetadata(testCtx, f.c, q)
}
func (f *fixture) applyAlbumPatch(t *testing.T, id, body string) {
	t.Helper()
	j, e := f.patch(t, []string{id}, body)
	if e != nil {
		t.Fatal(e)
	}
	items := f.wait(t, j)
	if len(items) != 1 || items[0].Status != "succeeded" {
		t.Fatal(items)
	}
}
func albumTag(t *testing.T, f *fixture, id string) string {
	t.Helper()
	d, e := f.tags.Read(testCtx, filepath.Join(f.dir, id+".flac"))
	if e != nil {
		t.Fatal(e)
	}
	return d.Album
}

func TestAlbumTitlePatch(t *testing.T) {
	t.Run("set creates an album and writes the tag", func(t *testing.T) {
		f := setup(t)
		f.applyAlbumPatch(t, "t1", `{"albumTitle":{"kind":"set","value":"Fresh"}}`)
		id := f.track(t, "t1").AlbumId
		if id == nil || *id == "a1" {
			t.Fatalf("albumId=%v", id)
		}
		if a := f.album(t, *id); a.Title != "Fresh" {
			t.Fatalf("album=%+v", a)
		}
		if got := albumTag(t, f, "t1"); got != "Fresh" {
			t.Fatalf("ALBUM tag=%q", got)
		}
		noCopies(t, f.dir)
	})
	t.Run("set to an existing title and artist reuses the album", func(t *testing.T) {
		// t1 is the only writable fixture track with a file, so the reuse is checked on it.
		f := setup(t)
		f.applyAlbumPatch(t, "t1", `{"albumTitle":{"kind":"set","value":"Fresh"}}`)
		first := f.track(t, "t1").AlbumId
		f.applyAlbumPatch(t, "t1", `{"albumTitle":{"kind":"set","value":"Other"}}`)
		f.applyAlbumPatch(t, "t1", `{"albumTitle":{"kind":"set","value":"Fresh"}}`)
		again := f.track(t, "t1").AlbumId
		if first == nil || again == nil || *first != *again {
			t.Fatalf("first=%v again=%v", first, again)
		}
		if got := albumTag(t, f, "t1"); got != "Fresh" {
			t.Fatalf("ALBUM tag=%q", got)
		}
	})
	t.Run("clear removes the album and the tag", func(t *testing.T) {
		f := setup(t)
		f.applyAlbumPatch(t, "t1", `{"albumTitle":{"kind":"clear"}}`)
		if id := f.track(t, "t1").AlbumId; id != nil {
			t.Fatalf("albumId=%v", *id)
		}
		if got := albumTag(t, f, "t1"); got != "" {
			t.Fatalf("ALBUM tag=%q", got)
		}
	})
	t.Run("albumId with albumTitle is invalid_request", func(t *testing.T) {
		f := setup(t)
		_, e := f.patch(t, []string{"t1"}, `{"albumId":{"kind":"clear"},"albumTitle":{"kind":"set","value":"Fresh"}}`)
		var a *apicore.APIError
		if !errors.As(e, &a) || a.Code != "invalid_request" {
			t.Fatal(e)
		}
	})
}

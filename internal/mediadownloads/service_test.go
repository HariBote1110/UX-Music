package mediadownloads

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/getkin/kin-openapi/openapi3"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"

	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/uploadservice"
)

func TestDownloadTarget(t *testing.T) {
	s := New(Options{HostDeviceID: func() string { return "dev_host" }})
	_, e := s.DownloadTracks(context.Background(), application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "target"}, api.DownloadTracksRequest{Body: api.DownloadCreate{TrackIds: []string{"trk_a"}, TargetDeviceId: "dev_phone"}})
	if a, ok := e.(*apicore.APIError); !ok || a.Code != "invalid_request" {
		t.Fatalf("target: %v", e)
	}
}

func TestDownloadFirst(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	f.seedLocal("trk_local")
	j := f.download([]string{"trk_local", "trk_remote"})
	items := f.items(j.JobId)
	if len(items) != 2 || items[0].Status != "succeeded" || items[1].Status != "succeeded" {
		t.Fatalf("items: %+v", items)
	}
	if len(f.peer.offsets) != 1 {
		t.Fatal(f.peer.offsets)
	}
	a := f.asset()
	if a.AssetId != assetID(f.peer.hash) {
		t.Fatal(a)
	}
	f.validate("Asset", a)
	f.validateStored()
}
func TestDownloadHashMismatch(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	f.peer.hash = strings.Repeat("0", 64)
	j := f.download([]string{"trk_remote"})
	if f.items(j.JobId)[0].Status != "failed" {
		t.Fatal("hash accepted")
	}
	snap, _ := f.repo.Snapshot(f.ctx)
	defer snap.Close()
	rows, _ := snap.List(storage.CacheEntries, repository.ListOptions{Limit: 200})
	if len(rows) != 0 {
		t.Fatal(rows)
	}
	refs, _ := f.blobs.ListStaging(f.ctx)
	if len(refs) != 0 {
		t.Fatal(refs)
	}
}
func TestDownloadResume(t *testing.T) {
	f := setup(t)
	f.peer.interrupt = true
	f.seedReplica("trk_remote")
	j := f.download([]string{"trk_remote"})
	if f.items(j.JobId)[0].Status != "succeeded" {
		t.Fatal(f.items(j.JobId))
	}
	if len(f.peer.offsets) != 2 || f.peer.offsets[1] != int64(len(f.peer.data)/2) {
		t.Fatal(f.peer.offsets)
	}
}
func TestDownloadCapacity(t *testing.T) {
	for _, quota := range []bool{false, true} {
		t.Run(fmt.Sprint(quota), func(t *testing.T) {
			f := setup(t)
			f.seedReplica("trk_remote")
			f.seedLocal("trk_local")
			f.changePolicy(func(p *api.CachePolicy) {
				if quota {
					p.QuotaBytes = "1"
				} else {
					p.MinimumFreeBytes = strconv.FormatInt(f.free, 10)
				}
			})
			j := f.download([]string{"trk_remote", "trk_local"})
			items := f.items(j.JobId)
			if items[0].Error == nil || items[0].Error.Code != "insufficient_storage" || items[1].Status != "succeeded" {
				t.Fatal(items)
			}
		})
	}
}
func TestCachePolicy(t *testing.T) {
	f := setup(t)
	state, e := f.s.GetCache(f.ctx, f.c, api.GetCacheRequest{})
	f.check(e)
	f.validate("CacheState", state)
	var p api.CachePolicyPatch
	f.check(json.Unmarshal([]byte(`{"expectedRevision":"`+state.Revision+`","quotaBytes":{"kind":"set","value":"2000"},"evictionPolicy":{"kind":"set","value":"lru"}}`), &p))
	out, e := f.s.SetCachePolicy(f.ctx, f.c, api.SetCachePolicyRequest{Body: p})
	f.check(e)
	f.validate("CacheState", out)
	if out.Policy.QuotaBytes != "2000" {
		t.Fatal(out)
	}
	again, e := f.s.SetCachePolicy(f.ctx, f.c, api.SetCachePolicyRequest{Body: p})
	f.check(e)
	if again != out {
		t.Fatal("replay")
	}
	f.c.RequestID = "conflict"
	_, e = f.s.SetCachePolicy(f.ctx, f.c, api.SetCachePolicyRequest{Body: p})
	f.code(e, "revision_conflict")
	p.ExpectedRevision = out.Revision
	var patch api.ByteSizePatch
	f.check(json.Unmarshal([]byte(`{"kind":"set","value":"3000"}`), &patch))
	p.MinimumFreeBytes = &patch
	_, e = f.s.SetCachePolicy(f.ctx, f.c, api.SetCachePolicyRequest{Body: p})
	f.code(e, "invalid_request")
	f.validateStored()
}
func TestPrefetchOrder(t *testing.T) {
	for _, repeat := range []api.QueuePolicyRepeat{"off", "all", "one"} {
		t.Run(string(repeat), func(t *testing.T) {
			f := setup(t)
			q := api.PlaybackQueueRecord{Policy: api.QueuePolicy{Shuffle: true, Repeat: repeat}, PlayOrder: []string{"qe_c", "qe_a", "qe_b"}, CurrentEntryId: ptr("qe_a")}
			for _, id := range []string{"a", "b", "c"} {
				f.seedLocal("trk_" + id)
				q.Entries = append(q.Entries, api.QueueEntry{EntryId: "qe_" + id, TrackId: "trk_" + id})
			}
			f.s.o.Sessions = queueFake{q}
			p, e := f.s.PlanPrefetch(f.ctx, f.c, api.PlanPrefetchRequest{Body: api.PrefetchPlanCreate{SessionId: "ses_test"}})
			f.check(e)
			f.validate("TransferPlan", p)
			want := []string{"trk_a", "trk_b"}
			if repeat == "all" {
				want = append(want, "trk_c")
			}
			if repeat == "one" {
				want = want[:1]
			}
			for i, v := range p.Items {
				r, _ := v.AsTrackMediaRef()
				if i >= len(want) || r.TrackId != want[i] {
					t.Fatal(p)
				}
			}
			if len(p.Items) != len(want) {
				t.Fatal(p)
			}
		})
	}
	t.Run("cap", func(t *testing.T) {
		f := setup(t)
		q := api.PlaybackQueueRecord{}
		for i := 0; i < 205; i++ {
			id := fmt.Sprintf("trk_%d", i)
			f.seedLocal(id)
			entry := fmt.Sprintf("qe_%d", i)
			q.Entries = append(q.Entries, api.QueueEntry{EntryId: entry, TrackId: id})
			q.PlayOrder = append(q.PlayOrder, entry)
		}
		f.s.o.Sessions = queueFake{q}
		p, e := f.s.PlanPrefetch(f.ctx, f.c, api.PlanPrefetchRequest{Body: api.PrefetchPlanCreate{SessionId: "ses_test"}})
		f.check(e)
		f.validate("TransferPlan", p)
		if len(p.Items) != 200 {
			t.Fatal(len(p.Items))
		}
	})
}
func TestEvictionPolicies(t *testing.T) {
	for _, policy := range []api.CachePolicyEvictionPolicy{"lru", "leastPlayed", "manual"} {
		t.Run(string(policy), func(t *testing.T) {
			f := setup(t)
			f.seedReplica("trk_remote")
			j := f.download([]string{"trk_remote"})
			_ = j
			f.changePolicy(func(p *api.CachePolicy) { p.EvictionPolicy = policy })
			snap, _ := f.repo.Snapshot(f.ctx)
			rev := snap.Revision()
			snap.Close()
			f.c.RequestID = "evict"
			q := api.EvictCacheRequest{Body: api.CacheEviction{ExpectedRevision: rev, TargetFreeBytes: strconv.FormatInt(f.free+1, 10)}}
			if policy == "manual" {
				_, e := f.s.EvictCache(f.ctx, f.c, q)
				f.code(e, "invalid_request")
				q.Body.TrackIds = &[]string{"trk_remote"}
			}
			job, e := f.s.EvictCache(f.ctx, f.c, q)
			f.check(e)
			f.validate("Job", job)
			f.wait(job.JobId)
			items := f.items(job.JobId)
			if len(items) != 1 || items[0].Status != "succeeded" {
				t.Fatal(items)
			}
			snap, _ = f.repo.Snapshot(f.ctx)
			defer snap.Close()
			if _, ok := snap.Get(storage.Assets, assetID(f.peer.hash)); ok {
				t.Fatal("unreferenced cache asset retained")
			}
			if _, ok := snap.Get(storage.CacheEntries, assetID(f.peer.hash)); ok {
				t.Fatal("cache retained")
			}
		})
	}
}

type fixture struct {
	t       *testing.T
	ctx     context.Context
	repo    repository.Repository
	s       *Service
	c       application.Caller
	blobs   *uploadservice.FileBlobStore
	peer    *fakePeer
	jobs    *jobs.Service
	free    int64
	dir     string
	schemas map[string]*openapi3.SchemaRef
}

func setup(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	r, e := repository.Open(dir, repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	j, e := jobs.New(r, nil)
	if e != nil {
		t.Fatal(e)
	}
	data := bytes.Repeat([]byte("music"), 20000)
	h := sha256.Sum256(data)
	f := &fixture{t: t, ctx: context.Background(), repo: r, jobs: j, free: 10000000, dir: dir, blobs: uploadservice.NewFileBlobStore(filepath.Join(dir, "cache")), peer: &fakePeer{data: data, hash: hex.EncodeToString(h[:])}, c: application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "request"}, schemas: New(Options{}).schemas}
	now := time.Now().UTC().Truncate(time.Second)
	f.s = New(Options{Repository: r, Clock: func() time.Time { return now }, Jobs: j, Blobs: f.blobs, Peers: f.peer, Leases: leaseFake{}, HostDeviceID: func() string { return "dev_host" }, FreeSpace: func(context.Context) (int64, error) { return f.free, nil }})
	t.Cleanup(func() { j.Close(); r.Close() })
	f.put(storage.Settings, storage.SingletonID, defaultSettings())
	return f
}
func (f *fixture) check(e error) {
	f.t.Helper()
	if e != nil {
		f.t.Fatal(e)
	}
}
func (f *fixture) code(e error, c string) {
	f.t.Helper()
	a, ok := e.(*apicore.APIError)
	if !ok || a.Code != c {
		f.t.Fatalf("want %s: %v", c, e)
	}
}
func (f *fixture) put(c, id string, v any) {
	f.t.Helper()
	snap, e := f.repo.Snapshot(f.ctx)
	f.check(e)
	rev := snap.Revision()
	snap.Close()
	_, e = f.repo.Commit(f.ctx, repository.CommitRequest{ExpectedRevision: rev, Entities: []repository.EntityChange{{Collection: c, ID: id, Value: raw(v)}}})
	f.check(e)
}
func (f *fixture) seedReplica(id string) {
	var track api.Track
	b, e := os.ReadFile("../../api/fixtures/track-extra.json")
	f.check(e)
	f.check(json.Unmarshal(b, &track))
	track.Id = id
	f.put(storage.Tracks, id, track)
	f.put(storage.ReplicaProvenance, id, api.ReplicaProvenance{OriginDeviceId: "dev_peer", OriginTrackId: id})
}
func (f *fixture) seedLocal(id string) {
	f.seedReplica(id)
	p := filepath.Join(f.dir, id)
	f.check(os.WriteFile(p, []byte(id), 0600))
	f.put(storage.FileLocators, id, api.FileLocator{Path: p})
}
func (f *fixture) changePolicy(fn func(*api.CachePolicy)) {
	snap, e := f.repo.Snapshot(f.ctx)
	f.check(e)
	v, _, _ := read[api.Settings](snap, storage.Settings, storage.SingletonID)
	snap.Close()
	fn(&v.Cache)
	f.put(storage.Settings, storage.SingletonID, v)
}
func (f *fixture) download(ids []string) api.Job {
	f.t.Helper()
	j, e := f.s.DownloadTracks(f.ctx, f.c, api.DownloadTracksRequest{Body: api.DownloadCreate{TargetDeviceId: "dev_host", TrackIds: ids}})
	f.check(e)
	f.validate("Job", j)
	f.wait(j.JobId)
	return j
}
func (f *fixture) wait(id string) {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		j, e := f.jobs.Get(f.ctx, f.c.Principal, id)
		f.check(e)
		if j.Status != "running" && j.Status != "queued" {
			f.validate("Job", j)
			if j.Status == "failed" {
				f.t.Fatalf("job: %+v", j)
			}
			return
		}
		time.Sleep(time.Millisecond * 5)
	}
	f.t.Fatal("job timeout")
}
func (f *fixture) items(id string) []api.JobItem {
	snap, e := f.repo.Snapshot(f.ctx)
	f.check(e)
	defer snap.Close()
	d, _, e := read[api.JobDefinition](snap, storage.JobDefinitions, id)
	f.check(e)
	out := []api.JobItem{}
	for i := 0; i < d.ItemPages; i++ {
		p, _, e := read[api.JobItemPage](snap, storage.JobItems, fmt.Sprintf("%s/%020d", id, i))
		f.check(e)
		f.validate("JobItemPage", p)
		out = append(out, p.Items...)
	}
	return out
}
func (f *fixture) asset() api.Asset {
	snap, e := f.repo.Snapshot(f.ctx)
	f.check(e)
	defer snap.Close()
	a, ok, e := read[api.Asset](snap, storage.Assets, assetID(f.peer.hash))
	f.check(e)
	if !ok {
		f.t.Fatal("asset missing")
	}
	return a
}
func (f *fixture) validate(name string, v any) {
	f.t.Helper()
	var x any
	f.check(json.Unmarshal(raw(v), &x))
	if e := f.schemas[name].Value.VisitJSON(x); e != nil {
		f.t.Fatalf("%s: %v\n%s", name, e, raw(v))
	}
}
func (f *fixture) validateStored() {
	snap, e := f.repo.Snapshot(f.ctx)
	f.check(e)
	defer snap.Close()
	for _, c := range []string{storage.Tracks, storage.Assets, storage.CacheEntries, storage.FileLocators, storage.Settings, storage.JobDefinitions, storage.JobItems} {
		rows, _ := snap.List(c, repository.ListOptions{Limit: 200})
		for _, r := range rows {
			var v any
			f.check(json.Unmarshal(r.Value, &v))
			f.validate(storage.Schemas[c], v)
		}
	}
}

type fakePeer struct {
	mu        sync.Mutex
	data      []byte
	hash      string
	offsets   []int64
	interrupt bool
}

func (p *fakePeer) Resolve(context.Context, string, string) (api.MediaReady, error) {
	return api.MediaReady{AssetId: assetID(p.hash), Sha256: p.hash, Etag: `"` + p.hash + `"`, ByteSize: strconv.Itoa(len(p.data)), ContentType: "audio/mpeg"}, nil
}
func (p *fakePeer) Read(_ context.Context, _ string, _ api.MediaReady, off int64) (io.ReadCloser, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.offsets = append(p.offsets, off)
	if p.interrupt && off == 0 {
		return io.NopCloser(&brokenReader{data: p.data[:len(p.data)/2]}), nil
	}
	return io.NopCloser(bytes.NewReader(p.data[off:])), nil
}

type brokenReader struct{ data []byte }

func (r *brokenReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

type leaseFake map[string]bool

func (l leaseFake) ActiveLease(id string) bool { return l[id] }

type queueFake struct{ q api.PlaybackQueueRecord }

func (q queueFake) ReadQueue(context.Context, application.Caller, repository.Snapshot, string) (api.PlaybackQueueRecord, error) {
	return q.q, nil
}

func TestDownloadReadyCacheAndReplay(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	j := f.download([]string{"trk_remote"})
	snap, _ := f.repo.Snapshot(f.ctx)
	tr, _, e := read[api.Track](snap, storage.Tracks, "trk_remote")
	f.check(e)
	src, e := tr.Source.AsFileTrackSource()
	f.check(e)
	if src.AssetId == nil || *src.AssetId != assetID(f.peer.hash) {
		t.Fatal("missing durable track asset association")
	}
	rev := snap.Revision()
	snap.Close()
	again, e := f.s.DownloadTracks(f.ctx, f.c, api.DownloadTracksRequest{Body: api.DownloadCreate{TargetDeviceId: "dev_host", TrackIds: []string{"trk_remote"}}})
	f.check(e)
	f.validate("Job", again)
	if !bytes.Equal(raw(j), raw(again)) {
		t.Fatal("replay response changed")
	}
	snap, _ = f.repo.Snapshot(f.ctx)
	if snap.Revision() != rev {
		t.Fatal("replay committed")
	}
	snap.Close()
	f.c.RequestID = "pin"
	q := api.DownloadTracksRequest{Body: api.DownloadCreate{TargetDeviceId: "dev_host", TrackIds: []string{"trk_remote"}, Pin: true}}
	job, e := f.s.DownloadTracks(f.ctx, f.c, q)
	f.check(e)
	f.wait(job.JobId)
	snap, _ = f.repo.Snapshot(f.ctx)
	entry, _, e := read[api.CacheEntryRecord](snap, storage.CacheEntries, assetID(f.peer.hash))
	f.check(e)
	snap.Close()
	if !entry.Pinned {
		t.Fatal("cached pin ignored")
	}
	if len(f.peer.offsets) != 1 {
		t.Fatal("transferred cached asset")
	}
	f.validateStored()
}
func TestEvictionOrderingAndProtection(t *testing.T) {
	for _, policy := range []api.CachePolicyEvictionPolicy{"lru", "leastPlayed"} {
		t.Run(string(policy), func(t *testing.T) {
			f := setup(t)
			entries := []struct {
				id         string
				age        int
				plays      int
				pin, lease bool
			}{{"old", 4, 20, false, false}, {"rare", 3, 1, false, false}, {"pin", 6, 0, true, false}, {"lease", 5, 0, false, true}}
			ids := map[string]string{}
			for _, v := range entries {
				data := []byte(v.id)
				hash := digest(data)
				id := assetID(hash)
				ids[v.id] = id
				ref, e := f.blobs.Create(f.ctx)
				f.check(e)
				f.check(f.blobs.Append(f.ctx, ref, 0, bytes.NewReader(data), int64(len(data))))
				f.check(f.blobs.Promote(f.ctx, ref, hash))
				track := "trk_" + v.id
				f.seedReplica(track)
				var source api.TrackSource
				f.check(source.FromFileTrackSource(api.FileTrackSource{Kind: "file", AssetId: &id}))
				snap, e := f.repo.Snapshot(f.ctx)
				f.check(e)
				tr, _, e := read[api.Track](snap, storage.Tracks, track)
				f.check(e)
				snap.Close()
				tr.Source = source
				f.put(storage.Tracks, track, tr)
				f.put(storage.Assets, id, api.Asset{AssetId: id, Sha256: hash, ByteSize: strconv.Itoa(len(data)), ContentType: "audio/mpeg"})
				f.put(storage.CacheEntries, id, api.CacheEntryRecord{AssetId: id, ByteSize: strconv.Itoa(len(data)), Pinned: v.pin, LastAccessedAt: f.s.o.Clock().Add(-time.Duration(v.age) * time.Hour), State: "ready"})
				f.put(storage.TrackStatistics, track, api.TrackStatistics{PlayCount: strconv.Itoa(v.plays)})
			}
			f.s.o.Leases = leaseFake{ids["lease"]: true}
			f.observeBlobFreeSpace()
			f.changePolicy(func(p *api.CachePolicy) { p.EvictionPolicy = policy })
			snap, _ := f.repo.Snapshot(f.ctx)
			rev := snap.Revision()
			snap.Close()
			j, e := f.s.EvictCache(f.ctx, f.c, api.EvictCacheRequest{Body: api.CacheEviction{ExpectedRevision: rev, TargetFreeBytes: strconv.FormatInt(f.free+1, 10)}})
			f.check(e)
			f.wait(j.JobId)
			items := f.items(j.JobId)
			if len(items) != 3 || items[0].Status != "skipped" || items[1].Status != "skipped" {
				t.Fatalf("protected: %+v", items)
			}
			result, e := items[2].Result.AsTransferItemResult()
			f.check(e)
			want := ids["old"]
			if policy == "leastPlayed" {
				want = ids["rare"]
			}
			if result.AssetId != want {
				t.Fatal(result)
			}
			f.validateStored()
		})
	}
}
func TestTouchCoalesces(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	f.download([]string{"trk_remote"})
	id := assetID(f.peer.hash)
	snap, _ := f.repo.Snapshot(f.ctx)
	rev := snap.Revision()
	snap.Close()
	f.check(f.s.Touch(f.ctx, id))
	snap, _ = f.repo.Snapshot(f.ctx)
	if snap.Revision() != rev {
		t.Fatal("too frequent touch")
	}
	snap.Close()
	now := f.s.o.Clock().Add(time.Minute)
	f.s.o.Clock = func() time.Time { return now }
	f.check(f.s.Touch(f.ctx, id))
	snap, _ = f.repo.Snapshot(f.ctx)
	entry, _, e := read[api.CacheEntryRecord](snap, storage.CacheEntries, id)
	f.check(e)
	snap.Close()
	if !entry.LastAccessedAt.Equal(now) {
		t.Fatal(entry)
	}
	f.validate("CacheEntryRecord", entry)
}

type gatedPeer struct {
	base    *fakePeer
	entered chan struct{}
	closed  chan struct{}
	calls   int
}

func (p *gatedPeer) Resolve(ctx context.Context, dev, track string) (api.MediaReady, error) {
	return p.base.Resolve(ctx, dev, track)
}
func (p *gatedPeer) Read(ctx context.Context, dev string, m api.MediaReady, off int64) (io.ReadCloser, error) {
	p.calls++
	if p.calls == 1 {
		return p.base.Read(ctx, dev, m, off)
	}
	select {
	case <-p.entered:
	default:
		close(p.entered)
	}
	<-ctx.Done()
	select {
	case <-p.closed:
	default:
		close(p.closed)
	}
	return nil, ctx.Err()
}
func TestDownloadCancellation(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_first")
	f.seedReplica("trk_second")
	g := &gatedPeer{base: f.peer, entered: make(chan struct{}), closed: make(chan struct{})}
	f.s.o.Peers = g
	j, e := f.s.DownloadTracks(f.ctx, f.c, api.DownloadTracksRequest{Body: api.DownloadCreate{TargetDeviceId: "dev_host", TrackIds: []string{"trk_first", "trk_second"}}})
	f.check(e)
	select {
	case <-g.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("not entered")
	}
	cancelled, e := f.jobs.Cancel(f.ctx, f.c.Principal, j.JobId)
	f.check(e)
	f.validate("Job", cancelled)
	f.jobs.Close()
	replayed, e := f.s.DownloadTracks(f.ctx, f.c, api.DownloadTracksRequest{Body: api.DownloadCreate{TargetDeviceId: "dev_host", TrackIds: []string{"trk_first", "trk_second"}}})
	f.check(e)
	f.validate("Job", replayed)
	if !bytes.Equal(raw(j), raw(replayed)) {
		t.Fatal("cancelled job changed acceptance replay")
	}
	items := f.items(j.JobId)
	if len(items) != 1 || items[0].Status != "succeeded" {
		t.Fatal(items)
	}
	refs, e := f.blobs.ListStaging(f.ctx)
	f.check(e)
	if len(refs) != 0 {
		t.Fatal("partial staging retained")
	}
	f.validateStored()
}

func TestPrefetchSkipsUnresolvableReplica(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	f.s.o.Sessions = queueFake{api.PlaybackQueueRecord{Entries: []api.QueueEntry{{EntryId: "qe_remote", TrackId: "trk_remote"}}, PlayOrder: []string{"qe_remote"}}}
	q := api.PlanPrefetchRequest{Body: api.PrefetchPlanCreate{SessionId: "ses_test"}}
	p, e := f.s.PlanPrefetch(f.ctx, f.c, q)
	f.check(e)
	f.validate("TransferPlan", p)
	if len(p.Items) != 0 {
		t.Fatal("host cannot resolve a catalogue-only replica")
	}
	snap, _ := f.repo.Snapshot(f.ctx)
	rev := snap.Revision()
	snap.Close()
	again, e := f.s.PlanPrefetch(f.ctx, f.c, q)
	f.check(e)
	f.validate("TransferPlan", again)
	if !bytes.Equal(raw(p), raw(again)) {
		t.Fatal("changed plan")
	}
	snap, _ = f.repo.Snapshot(f.ctx)
	if snap.Revision() != rev {
		t.Fatal("replayed plan committed")
	}
	snap.Close()
}
func TestDownloadResultPage(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	j := f.download([]string{"trk_remote"})
	done, e := f.jobs.Get(f.ctx, f.c.Principal, j.JobId)
	f.check(e)
	result, e := done.Result.AsDownloadResult()
	f.check(e)
	f.validate("DownloadResult", result)
	page, e := f.jobs.ListJobItems(f.ctx, f.c.Principal, j.JobId, api.JobItemQuery{Cursor: &result.AssetsPageRef.Cursor, SnapshotRevision: &result.AssetsPageRef.SnapshotRevision})
	f.check(e)
	f.validate("JobItemPage", page)
	if len(page.Items) != 1 {
		t.Fatal(page)
	}
}

func TestUploadDownloadAssetIdentity(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	f.download([]string{"trk_remote"})
	upload := uploadservice.New(uploadservice.Options{Repository: f.repo, Store: f.blobs, Clock: f.s.o.Clock, HostDeviceID: f.s.o.HostDeviceID, FreeSpace: f.s.o.FreeSpace})
	c := f.c
	c.RequestID = "upload-create"
	hash := sha256.Sum256(f.peer.data)
	sum := hex.EncodeToString(hash[:])
	size := strconv.Itoa(len(f.peer.data))
	u, e := upload.CreateUpload(f.ctx, c, api.CreateUploadRequest{Body: api.UploadCreate{ByteSize: size, Sha256: sum, ContentType: "audio/mpeg", Purpose: "library"}})
	f.check(e)
	f.validate("Upload", u)
	c.RequestID = "upload-write"
	offset, e := upload.WriteUpload(uploadservice.WithUploadBody(f.ctx, bytes.NewReader(f.peer.data)), c, api.WriteUploadRequest{Path: api.WriteUploadPath{Id: u.UploadId}, Headers: api.WriteUploadHeaders{UploadOffset: "0"}, Transfer: api.UploadBytes{Offset: "0", ByteSize: size}})
	f.check(e)
	f.validate("UploadOffset", offset)
	c.RequestID = "upload-commit"
	asset, e := upload.CommitUpload(f.ctx, c, api.CommitUploadRequest{Path: api.CommitUploadPath{Id: u.UploadId}, Body: api.UploadCommit{ExpectedByteSize: size, Sha256: sum}})
	f.check(e)
	f.validate("Asset", asset)
	downloaded := f.asset()
	if asset.AssetId != downloaded.AssetId || asset.AssetId != "ast_"+sum[:32] {
		t.Fatal("content-addressed identity differs")
	}
	f.validateStored()
}

type conflictRepository struct {
	repository.Repository
	remaining int
	attempts  int
}

func (r *conflictRepository) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.attempts++
	if r.remaining > 0 {
		r.remaining--
		return repository.CommitResult{}, repository.ErrRevisionConflict
	}
	return r.Repository.Commit(ctx, q)
}
func TestCachePolicyConflictRetry(t *testing.T) {
	for _, conflicts := range []int{1, 8} {
		t.Run(strconv.Itoa(conflicts), func(t *testing.T) {
			f := setup(t)
			r := &conflictRepository{Repository: f.repo, remaining: conflicts}
			f.s.o.Repository = r
			snap, _ := f.repo.Snapshot(f.ctx)
			revision := snap.Revision()
			snap.Close()
			var p api.CachePolicyPatch
			f.check(json.Unmarshal([]byte(`{"expectedRevision":"`+revision+`","preferredProfile":{"kind":"clear"}}`), &p))
			v, e := f.s.SetCachePolicy(f.ctx, f.c, api.SetCachePolicyRequest{Body: p})
			if conflicts == 8 {
				f.code(e, "resource_busy")
				if r.attempts != 8 {
					t.Fatal(r.attempts)
				}
			} else {
				f.check(e)
				f.validate("CacheState", v)
				if r.attempts != 2 {
					t.Fatal(r.attempts)
				}
			}
		})
	}
}

type recordingRepository struct {
	repository.Repository
	mu     sync.Mutex
	writes []repository.CommitRequest
}

func (r *recordingRepository) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	v, e := r.Repository.Commit(ctx, q)
	if e == nil {
		r.mu.Lock()
		r.writes = append(r.writes, q)
		r.mu.Unlock()
	}
	return v, e
}
func TestDownloadAtomicCommit(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	r := &recordingRepository{Repository: f.repo}
	j, e := jobs.New(r, nil)
	f.check(e)
	defer j.Close()
	f.s.o.Repository = r
	f.s.o.Jobs = j
	f.jobs.Close()
	f.jobs = j
	job := f.download([]string{"trk_remote"})
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	accepted := 0
	for _, q := range r.writes {
		collections := map[string]bool{}
		for _, change := range q.Entities {
			collections[change.Collection] = true
		}
		if collections[storage.Assets] {
			if collections[storage.FileLocators] {
				t.Fatal("cached replica wrote a locator")
			}
			count++
			for _, collection := range []string{storage.CacheEntries, storage.Tracks, storage.JobItems, storage.JobDefinitions} {
				if !collections[collection] {
					t.Fatal("missing atomic collection", collection)
				}
			}
			if len(q.Jobs) != 1 || len(q.Receipts) != 1 || len(q.ChangeLog) != len(q.Entities) {
				t.Fatal("not atomic")
			}
		}
		if len(q.Receipts) == 1 && q.Receipts[0].Key == key(f.c, "downloadTracks") {
			accepted++
			if len(q.Jobs) != 1 || !collections[storage.JobDefinitions] {
				t.Fatal("acceptance receipt separated")
			}
		}
	}
	if count != 1 || accepted != 1 {
		t.Fatal(count, accepted, job)
	}
}

func TestEvictNamedPinnedWithoutLocator(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	f.download([]string{"trk_remote"})
	id := assetID(f.peer.hash)
	snap, _ := f.repo.Snapshot(f.ctx)
	entry, _, e := read[api.CacheEntryRecord](snap, storage.CacheEntries, id)
	f.check(e)
	rev := snap.Revision()
	snap.Close()
	entry.Pinned = true
	_, e = f.repo.Commit(f.ctx, repository.CommitRequest{ExpectedRevision: rev, Entities: []repository.EntityChange{{Collection: storage.FileLocators, ID: "trk_remote", Delete: true}, entity(storage.CacheEntries, id, entry)}})
	f.check(e)
	snap, _ = f.repo.Snapshot(f.ctx)
	rev = snap.Revision()
	snap.Close()
	f.c.RequestID = "named"
	j, e := f.s.EvictCache(f.ctx, f.c, api.EvictCacheRequest{Body: api.CacheEviction{ExpectedRevision: rev, TargetFreeBytes: "0", TrackIds: &[]string{"trk_remote"}}})
	f.check(e)
	f.validate("Job", j)
	f.wait(j.JobId)
	items := f.items(j.JobId)
	if len(items) != 1 || items[0].Status != "succeeded" {
		t.Fatal(items)
	}
	snap, _ = f.repo.Snapshot(f.ctx)
	defer snap.Close()
	if _, ok := snap.Get(storage.Assets, id); ok {
		t.Fatal("unreferenced asset retained")
	}
	if _, ok := snap.Get(storage.CacheEntries, id); ok {
		t.Fatal("named pinned asset retained")
	}
}

type guardedLease struct{ active atomic.Bool }

func (l *guardedLease) ActiveLease(string) bool { return l.active.Load() }
func TestLeaseIssuanceGuard(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	f.download([]string{"trk_remote"})
	l := &guardedLease{}
	f.s.o.Leases = l
	entered := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		finished <- f.s.WithLeaseGuard(f.ctx, func() error { close(entered); <-release; l.active.Store(true); return nil })
	}()
	<-entered
	f.changePolicy(func(p *api.CachePolicy) { p.EvictionPolicy = "lru" })
	snap, _ := f.repo.Snapshot(f.ctx)
	rev := snap.Revision()
	snap.Close()
	f.c.RequestID = "guarded"
	j, e := f.s.EvictCache(f.ctx, f.c, api.EvictCacheRequest{Body: api.CacheEviction{ExpectedRevision: rev, TargetFreeBytes: strconv.FormatInt(f.free+1, 10)}})
	if e != nil {
		close(release)
		t.Fatal(e)
	}
	f.validate("Job", j)
	close(release)
	f.check(<-finished)
	f.wait(j.JobId)
	items := f.items(j.JobId)
	if len(items) != 1 || items[0].Status != "skipped" {
		t.Fatal(items)
	}
	snap, _ = f.repo.Snapshot(f.ctx)
	defer snap.Close()
	entry, ok, e := read[api.CacheEntryRecord](snap, storage.CacheEntries, assetID(f.peer.hash))
	f.check(e)
	if !ok || entry.State != "ready" {
		t.Fatal(entry)
	}
	f.validate("CacheEntryRecord", entry)
}

type deferredStarter struct {
	*jobs.Service
	id     string
	runner jobs.Runner
}

func (d *deferredStarter) Start(id string, r jobs.Runner) error { d.id = id; d.runner = r; return nil }
func TestDownloadOwnsRequest(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	d := &deferredStarter{Service: f.jobs}
	f.s.o.Jobs = d
	ids := []string{"trk_remote"}
	j, e := f.s.DownloadTracks(f.ctx, f.c, api.DownloadTracksRequest{Body: api.DownloadCreate{TargetDeviceId: "dev_host", TrackIds: ids}})
	f.check(e)
	f.validate("Job", j)
	ids[0] = "trk_missing"
	f.check(f.jobs.Start(d.id, d.runner))
	f.wait(j.JobId)
	if items := f.items(j.JobId); len(items) != 1 || items[0].Status != "succeeded" {
		t.Fatal(items)
	}
}

func TestEvictionUsesMeasuredFreeSpace(t *testing.T) {
	f := setup(t)
	for i := 0; i < 2; i++ {
		f.peer.data = []byte(fmt.Sprintf("track_%d", i))
		f.peer.hash = digest(f.peer.data)
		id := fmt.Sprintf("trk_%d", i)
		f.seedReplica(id)
		f.c.RequestID = fmt.Sprintf("download_%d", i)
		f.download([]string{id})
	}
	f.changePolicy(func(p *api.CachePolicy) { p.EvictionPolicy = "lru" })
	snap, _ := f.repo.Snapshot(f.ctx)
	rev := snap.Revision()
	snap.Close()
	f.c.RequestID = "measured"
	j, e := f.s.EvictCache(f.ctx, f.c, api.EvictCacheRequest{Body: api.CacheEviction{ExpectedRevision: rev, TargetFreeBytes: strconv.FormatInt(f.free+1, 10)}})
	f.check(e)
	f.validate("Job", j)
	f.wait(j.JobId)
	if items := f.items(j.JobId); len(items) != 2 {
		t.Fatal("stopped before measured free space reached target", items)
	}
}

// Simulate the measured volume space changing after real blob removals.
func (f *fixture) observeBlobFreeSpace() {
	snap, e := f.repo.Snapshot(f.ctx)
	f.check(e)
	assets, e := list[api.Asset](snap, storage.Assets)
	f.check(e)
	snap.Close()
	sizes := map[string]int64{}
	for _, a := range assets {
		path, e := f.blobs.BlobPath(f.ctx, a.Sha256)
		f.check(e)
		n, e := strconv.ParseInt(a.ByteSize, 10, 64)
		f.check(e)
		sizes[path] = n
	}
	f.s.o.FreeSpace = func(context.Context) (int64, error) {
		n := f.free
		for path, size := range sizes {
			if _, e := os.Stat(path); os.IsNotExist(e) {
				n += size
			} else if e != nil {
				return 0, e
			}
		}
		return n, nil
	}
}

func TestAssetReferenceSurvivesMissingLocatorFile(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	f.download([]string{"trk_remote"})
	id := assetID(f.peer.hash)
	f.put(storage.FileLocators, "trk_remote", api.FileLocator{Path: filepath.Join(f.dir, "missing-local-copy")})
	snap, _ := f.repo.Snapshot(f.ctx)
	rev := snap.Revision()
	snap.Close()
	f.c.RequestID = "missing-locator"
	j, e := f.s.EvictCache(f.ctx, f.c, api.EvictCacheRequest{Body: api.CacheEviction{ExpectedRevision: rev, TargetFreeBytes: "0", TrackIds: &[]string{"trk_remote"}}})
	f.check(e)
	f.validate("Job", j)
	f.wait(j.JobId)
	snap, _ = f.repo.Snapshot(f.ctx)
	defer snap.Close()
	if _, ok := snap.Get(storage.Assets, id); !ok {
		t.Fatal("descriptor removed while a file locator still references it")
	}
	if _, e := f.blobs.BlobPath(f.ctx, f.peer.hash); e != nil {
		t.Fatal("locator-referenced bytes removed")
	}
}

func TestDownloadNoLocator(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	f.download([]string{"trk_remote"})
	snap, e := f.repo.Snapshot(f.ctx)
	f.check(e)
	defer snap.Close()
	if _, ok := snap.Get(storage.FileLocators, "trk_remote"); ok {
		t.Fatal("cached replica created a locator")
	}
	track, ok, e := read[api.Track](snap, storage.Tracks, "trk_remote")
	f.check(e)
	source, e := track.Source.AsFileTrackSource()
	f.check(e)
	if !ok || source.AssetId == nil || *source.AssetId != assetID(f.peer.hash) {
		t.Fatal("missing track asset association")
	}
	for _, collection := range []string{storage.Assets, storage.CacheEntries} {
		if _, ok := snap.Get(collection, *source.AssetId); !ok {
			t.Fatalf("missing %s", collection)
		}
	}
	f.validateStored()
}

type evictionLockStore struct {
	*uploadservice.FileBlobStore
	enter   func()
	calls   atomic.Int32
	guarded atomic.Bool
	deletes atomic.Int32
}

func (b *evictionLockStore) WithBlobLock(ctx context.Context, hash string, fn func() error) error {
	b.calls.Add(1)
	return b.FileBlobStore.WithBlobLock(ctx, hash, func() error { b.guarded.Store(true); defer b.guarded.Store(false); b.enter(); return fn() })
}

func (b *evictionLockStore) DeleteBlob(ctx context.Context, hash string) error {
	if !b.guarded.Load() {
		return fmt.Errorf("deletion outside blob guard")
	}
	b.deletes.Add(1)
	return b.FileBlobStore.DeleteBlob(ctx, hash)
}

func TestEvictionUsesBlobLock(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	f.download([]string{"trk_remote"})
	ref, e := f.blobs.Create(f.ctx)
	f.check(e)
	f.check(f.blobs.Append(f.ctx, ref, 0, bytes.NewReader(f.peer.data), int64(len(f.peer.data))))
	attempted, promoted := make(chan struct{}), make(chan error, 1)
	store := &evictionLockStore{FileBlobStore: f.blobs}
	store.enter = func() {
		go func() {
			close(attempted)
			promoted <- f.blobs.Promote(f.ctx, ref, f.peer.hash)
		}()
		<-attempted
		select {
		case <-promoted:
			t.Error("promotion escaped blob guard")
		case <-time.After(20 * time.Millisecond):
		}
	}
	f.s.o.Blobs = store
	snap, e := f.repo.Snapshot(f.ctx)
	f.check(e)
	rev := snap.Revision()
	snap.Close()
	f.c.RequestID = "locked-eviction"
	j, e := f.s.EvictCache(f.ctx, f.c, api.EvictCacheRequest{Body: api.CacheEviction{ExpectedRevision: rev, TargetFreeBytes: "0", TrackIds: &[]string{"trk_remote"}}})
	f.check(e)
	f.wait(j.JobId)
	if store.calls.Load() == 0 || store.deletes.Load() == 0 {
		t.Fatal("eviction bypassed shared blob lock")
	}
	select {
	case e := <-promoted:
		f.check(e)
	case <-time.After(5 * time.Second):
		t.Fatal("promotion did not finish")
	}
	a := api.Asset{AssetId: assetID(f.peer.hash), Sha256: f.peer.hash, ByteSize: strconv.Itoa(len(f.peer.data)), ContentType: "audio/mpeg"}
	f.put(storage.Assets, a.AssetId, a)
	path, e := f.blobs.BlobPath(f.ctx, a.Sha256)
	f.check(e)
	f.put(storage.FileLocators, "trk_uploaded", api.FileLocator{Path: path})
	data, e := os.ReadFile(path)
	f.check(e)
	if digest(data) != a.Sha256 {
		t.Fatal("referenced asset lost its bytes")
	}
}

func TestReconcile(t *testing.T) {
	f := setup(t)
	expected := ReconcileReport{}
	hashes := map[string]string{}
	for _, name := range []string{"present", "missing", "orphan", "asset", "locator"} {
		data := []byte(name)
		hash := digest(data)
		hashes[name] = hash
		if name != "missing" {
			ref, e := f.blobs.Create(f.ctx)
			f.check(e)
			f.check(f.blobs.Append(f.ctx, ref, 0, bytes.NewReader(data), int64(len(data))))
			f.check(f.blobs.Promote(f.ctx, ref, hash))
		}
		a := api.Asset{AssetId: assetID(hash), Sha256: hash, ByteSize: strconv.Itoa(len(data)), ContentType: "audio/mpeg"}
		if name == "present" || name == "missing" || name == "asset" {
			f.put(storage.Assets, a.AssetId, a)
		}
		if name == "present" || name == "missing" {
			if name == "present" {
				expected.RestoredEntries++
			} else {
				expected.DeletedEntries++
			}
			f.put(storage.CacheEntries, a.AssetId, api.CacheEntryRecord{AssetId: a.AssetId, ByteSize: a.ByteSize, LastAccessedAt: f.s.o.Clock(), State: "evicting"})
		}
		if name == "orphan" {
			expected.DeletedBlobs++
		}
		if name == "locator" {
			path, e := f.blobs.BlobPath(f.ctx, hash)
			f.check(e)
			f.put(storage.FileLocators, "trk_locator", api.FileLocator{Path: path})
		}
	}
	staging, e := f.blobs.Create(f.ctx)
	f.check(e)
	data := []byte("pending upload")
	f.check(f.blobs.Append(f.ctx, staging, 0, bytes.NewReader(data), int64(len(data))))
	report, e := f.s.Reconcile(f.ctx)
	f.check(e)
	if report != expected {
		t.Fatal(report)
	}
	snap, e := f.repo.Snapshot(f.ctx)
	f.check(e)
	defer snap.Close()
	entry, ok, e := read[api.CacheEntryRecord](snap, storage.CacheEntries, assetID(hashes["present"]))
	f.check(e)
	if !ok || entry.State != "ready" {
		t.Fatal("present blob not restored")
	}
	if _, ok := snap.Get(storage.CacheEntries, assetID(hashes["missing"])); ok {
		t.Fatal("missing blob entry retained")
	}
	changes, _ := snap.ChangeLog("", 200)
	found := map[string]bool{}
	for _, c := range changes {
		if c.Collection == storage.CacheEntries {
			found[c.ID] = c.Delete
		}
	}
	if deleted, ok := found[assetID(hashes["present"])]; !ok || deleted {
		t.Fatal("missing ready change")
	}
	if !found[assetID(hashes["missing"])] {
		t.Fatal("missing deletion change")
	}
	for _, name := range []string{"present", "asset", "locator"} {
		_, e := f.blobs.StatBlob(f.ctx, hashes[name])
		f.check(e)
	}
	if _, e := f.blobs.StatBlob(f.ctx, hashes["orphan"]); e == nil {
		t.Fatal("orphan retained")
	}
	file, e := f.blobs.OpenStaging(f.ctx, staging)
	f.check(e)
	got, e := io.ReadAll(file)
	file.Close()
	f.check(e)
	if !bytes.Equal(got, data) {
		t.Fatal("staging changed")
	}
	f.validateStored()
	again, e := f.s.Reconcile(f.ctx)
	f.check(e)
	if again != (ReconcileReport{}) {
		t.Fatal("reconcile not stable", again)
	}
}

func TestEvictionRechecksReferencesUnderLock(t *testing.T) {
	for _, kind := range []string{"ready", "locator", "lease"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			f.seedReplica("trk_remote")
			f.download([]string{"trk_remote"})
			a := f.asset()
			store := &evictionLockStore{FileBlobStore: f.blobs}
			lease := &guardedLease{}
			f.s.o.Leases = lease
			store.enter = func() {
				switch kind {
				case "ready":
					f.put(storage.CacheEntries, a.AssetId, api.CacheEntryRecord{AssetId: a.AssetId, ByteSize: a.ByteSize, LastAccessedAt: f.s.o.Clock(), State: "ready"})
				case "locator":
					path, e := f.blobs.BlobPath(f.ctx, a.Sha256)
					f.check(e)
					f.put(storage.FileLocators, "trk_uploaded", api.FileLocator{Path: path})
				case "lease":
					lease.active.Store(true)
				}
			}
			f.s.o.Blobs = store
			snap, e := f.repo.Snapshot(f.ctx)
			f.check(e)
			rev := snap.Revision()
			snap.Close()
			f.c.RequestID = "recheck-" + kind
			j, e := f.s.EvictCache(f.ctx, f.c, api.EvictCacheRequest{Body: api.CacheEviction{ExpectedRevision: rev, TargetFreeBytes: "0", TrackIds: &[]string{"trk_remote"}}})
			f.check(e)
			f.wait(j.JobId)
			items := f.items(j.JobId)
			if len(items) != 1 || items[0].Status != "skipped" || store.deletes.Load() != 0 {
				t.Fatal("reference was not rechecked", items)
			}
			if _, e := f.blobs.BlobPath(f.ctx, a.Sha256); e != nil {
				t.Fatal("referenced bytes removed")
			}
		})
	}
}

func TestReconcileBatches(t *testing.T) {
	f := setup(t)
	const count = 201
	snap, e := f.repo.Snapshot(f.ctx)
	f.check(e)
	commit := repository.CommitRequest{ExpectedRevision: snap.Revision()}
	snap.Close()
	for i := range count {
		hash := digest([]byte(strconv.Itoa(i)))
		a := api.Asset{AssetId: assetID(hash), Sha256: hash, ByteSize: "0", ContentType: "audio/mpeg"}
		add(&commit, entity(storage.Assets, a.AssetId, a), entity(storage.CacheEntries, a.AssetId, api.CacheEntryRecord{AssetId: a.AssetId, ByteSize: a.ByteSize, State: "evicting", LastAccessedAt: f.s.o.Clock()}))
	}
	_, e = f.repo.Commit(f.ctx, commit)
	f.check(e)
	r := &recordingRepository{Repository: f.repo}
	f.s.o.Repository = r
	report, e := f.s.Reconcile(f.ctx)
	f.check(e)
	if report.DeletedEntries != count {
		t.Fatal(report)
	}
	total := 0
	for _, q := range r.writes {
		if len(q.Entities) > 200 || len(q.Entities) == 0 || len(q.ChangeLog) != len(q.Entities) || len(q.Receipts) != 1 {
			t.Fatal("invalid recovery batch")
		}
		total += len(q.Entities)
	}
	if len(r.writes) != (count+199)/200 || total != count {
		t.Fatal("incorrect batch count", len(r.writes), total)
	}
	f.validateStored()
}

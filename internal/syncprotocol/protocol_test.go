package syncprotocol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

var ctx = context.Background()
var contractOnce sync.Once
var contract *openapi3.T
var contractErr error

func validate(t *testing.T, schema string, v any) {
	t.Helper()
	contractOnce.Do(func() {
		l := openapi3.NewLoader()
		l.IsExternalRefsAllowed = true
		contract, contractErr = l.LoadFromFile("../../api/openapi.yaml")
	})
	if contractErr != nil {
		t.Fatal(contractErr)
	}
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	var decoded any
	if e = json.Unmarshal(b, &decoded); e != nil {
		t.Fatal(e)
	}
	if e = contract.Components.Schemas[schema].Value.VisitJSON(decoded); e != nil {
		t.Fatalf("%s: %v", schema, e)
	}
}

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) get() time.Time          { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *testClock) advance(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.now = c.now.Add(d) }

type fixture struct {
	t       *testing.T
	repo    repository.Repository
	service *Service
	clock   *testClock
	spool   SnapshotSpool
	root    string
	counter int
}

func setup(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	r, e := repository.Open(filepath.Join(root, "repo"), repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { r.Close() })
	spool, e := NewFileSnapshotSpool(filepath.Join(root, "spool"))
	if e != nil {
		t.Fatal(e)
	}
	f := &fixture{t: t, repo: r, clock: &testClock{now: time.Now().UTC().Truncate(time.Second)}, spool: spool, root: root}
	f.service = f.newService(r, 0)
	return f
}
func (f *fixture) newService(r repository.Repository, cap int64) *Service {
	s, e := New(Options{Repository: r, Clock: f.clock.get, HostDeviceID: func() string { return "dev_host" }, Spool: f.spool, MaxSpoolBytes: cap})
	if e != nil {
		f.t.Fatal(e)
	}
	return s
}
func caller(id string) application.Caller {
	return application.Caller{Principal: apicore.DevicePrincipal(id, apicore.ScopeSet{"sync.read": {}, "sync.write": {}, "history.append": {}})}
}
func (f *fixture) command(id string) application.Caller {
	f.counter++
	c := caller(id)
	c.RequestID = fmt.Sprintf("req_%d", f.counter)
	return c
}
func ptr[T any](v T) *T   { return &v }
func number(v int) string { return strconv.Itoa(v) }
func track(id string) api.Track {
	var source api.TrackSource
	_ = json.Unmarshal([]byte(`{"kind":"file"}`), &source)
	return api.Track{Id: id, Title: id, Revision: "1", Artists: []api.ArtistCredit{}, Source: source, Metadata: api.TrackMetadata{Genres: []string{}, Composers: []api.Credit{}, OriginalTechnicalMetadata: api.OriginalTechnicalMetadata{Format: "unknown", FormatLabel: "Unknown"}}, Statistics: api.TrackStatistics{PlayCount: "0"}, Availability: api.TrackAvailability{State: "unavailable", LocalAudio: false, Revision: "1", RemoteDeviceIds: []string{}}}
}
func (f *fixture) put(col, id string, v any) {
	f.t.Helper()
	s, e := f.repo.Snapshot(ctx)
	if e != nil {
		f.t.Fatal(e)
	}
	rev := s.Revision()
	s.Close()
	b, _ := json.Marshal(v)
	_, e = f.repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: rev, Entities: []repository.EntityChange{{Collection: col, ID: id, Value: b}}, ChangeLog: []repository.ChangeLogEntry{{Collection: col, ID: id, Value: b}}})
	if e != nil {
		f.t.Fatal(e)
	}
}
func (f *fixture) del(col, id string) {
	s, _ := f.repo.Snapshot(ctx)
	rev := s.Revision()
	s.Close()
	_, e := f.repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: rev, Entities: []repository.EntityChange{{Collection: col, ID: id, Delete: true}}, ChangeLog: []repository.ChangeLogEntry{{Collection: col, ID: id, Delete: true}}})
	if e != nil {
		f.t.Fatal(e)
	}
}
func (f *fixture) read(col, id string, v any) bool {
	s, e := f.repo.Snapshot(ctx)
	if e != nil {
		f.t.Fatal(e)
	}
	defer s.Close()
	b, ok := s.Get(col, id)
	if ok && json.Unmarshal(b, v) != nil {
		f.t.Fatal("decode")
	}
	if s.Err() != nil {
		f.t.Fatal(s.Err())
	}
	return ok
}
func code(t *testing.T, e error, want string) {
	t.Helper()
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != want {
		t.Fatalf("error=%v want=%s", e, want)
	}
	validate(t, "ApiError", a.ErrorDTO())
}
func change(t *testing.T, owner string, seq, rev int, kind, id string, v any) api.SyncChange {
	t.Helper()
	var p *api.SyncEntityPayload
	if v != nil {
		p = &api.SyncEntityPayload{}
		b, _ := json.Marshal(map[string]any{"kind": kind, "value": v})
		if e := json.Unmarshal(b, p); e != nil {
			t.Fatal(e)
		}
	}
	h, e := PayloadHash(p)
	if e != nil {
		t.Fatal(e)
	}
	k := "upsert"
	if kind == "observation" {
		k = "observation"
	}
	if v == nil {
		k = "tombstone"
	}
	c := api.SyncChange{ChangeId: fmt.Sprintf("chg_%s_%d", owner, seq), EntityId: id, Kind: api.SyncChangeKind(k), OriginDeviceId: owner, OriginSequence: number(seq), OwnerDeviceId: owner, OwnerRevision: number(rev), Payload: p, PayloadHash: h, Provenance: api.Provenance{OwnerDeviceId: owner, OriginDeviceId: owner, OwnerRevision: number(rev), OriginSequence: number(seq)}}
	validate(t, "SyncChange", c)
	return c
}
func (f *fixture) importAs(c application.Caller, changes ...api.SyncChange) api.SyncImportResult {
	f.t.Helper()
	r, e := f.service.ImportSyncChanges(ctx, c, api.ImportSyncChangesRequest{Body: api.SyncImportBatch{Changes: changes}})
	if e != nil {
		f.t.Fatal(e)
	}
	validate(f.t, "SyncImportResult", r)
	return r
}
func statuses(t *testing.T, r api.SyncImportResult, want ...string) {
	t.Helper()
	got := []string{}
	for _, i := range r.Items {
		got = append(got, string(i.Status))
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("statuses=%v want=%v result=%+v", got, want, r)
	}
}
func (f *fixture) snapshot(c application.Caller) api.SyncSnapshot {
	f.t.Helper()
	v, e := f.service.CreateSyncSnapshot(ctx, c, api.CreateSyncSnapshotRequest{})
	if e != nil {
		f.t.Fatal(e)
	}
	validate(f.t, "SyncSnapshot", v)
	return v
}
func (f *fixture) changes(c application.Caller, cursor *string) api.SyncChangePage {
	f.t.Helper()
	v, e := f.service.ListSyncChanges(ctx, c, api.ListSyncChangesRequest{Query: &api.ListSyncChangesQuery{Cursor: cursor, Limit: ptr(200)}})
	if e != nil {
		f.t.Fatal(e)
	}
	validate(f.t, "SyncChangePage", v)
	return v
}

func TestSnapshotFixedView(t *testing.T) {
	f := setup(t)
	const count = 203
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("trk_%03d", i)
		f.put(storage.Tracks, id, track(id))
	}
	c := f.command("dev_a")
	snap := f.snapshot(c)
	updated := track("trk_000")
	updated.Title = "changed"
	updated.Revision = number(count + 2)
	f.put(storage.Tracks, updated.Id, updated)
	f.del(storage.Tracks, "trk_001")
	var cursor *string
	seen := map[string]string{}
	pages := 0
	for {
		p, e := f.service.ReadSyncSnapshot(ctx, c, api.ReadSyncSnapshotRequest{Path: api.ReadSyncSnapshotPath{Id: snap.SnapshotId}, Query: &api.ReadSyncSnapshotQuery{Cursor: cursor}})
		if e != nil {
			t.Fatal(e)
		}
		validate(t, "SyncSnapshotPage", p)
		pages++
		for _, v := range p.Items {
			tr, e := v.Payload.AsSyncTrackPayload()
			if e != nil {
				t.Fatal(e)
			}
			seen[v.EntityId] = tr.Value.Title
		}
		if p.NextCursor == nil {
			break
		}
		cursor = p.NextCursor
	}
	if len(seen) != count || seen["trk_000"] != "trk_000" || seen["trk_001"] != "trk_001" || pages < 2 {
		t.Fatalf("fixed view: %d %d", len(seen), pages)
	}
	_, e := f.service.ReadSyncSnapshot(ctx, caller("dev_b"), api.ReadSyncSnapshotRequest{Path: api.ReadSyncSnapshotPath{Id: snap.SnapshotId}})
	code(t, e, "not_found")
	other := f.snapshot(f.command("dev_a"))
	_, e = f.service.ReadSyncSnapshot(ctx, c, api.ReadSyncSnapshotRequest{Path: api.ReadSyncSnapshotPath{Id: other.SnapshotId}, Query: &api.ReadSyncSnapshotQuery{Cursor: cursor}})
	code(t, e, "cursor_expired")
	p := f.changes(c, &snap.Checkpoint)
	if len(p.Items) != 2 || p.Items[0].Kind != "upsert" || p.Items[1].Kind != "tombstone" {
		t.Fatalf("later changes=%+v", p.Items)
	}
	f.clock.advance(16 * time.Minute)
	_, e = f.service.ReadSyncSnapshot(ctx, c, api.ReadSyncSnapshotRequest{Path: api.ReadSyncSnapshotPath{Id: snap.SnapshotId}})
	code(t, e, "cursor_expired")
	if e = f.service.ExpireSnapshots(ctx); e != nil {
		t.Fatal(e)
	}
	ids, e := f.spool.IDs(ctx)
	if e != nil || len(ids) != 0 {
		t.Fatalf("expired spools=%v %v", ids, e)
	}
}

type compactRepo struct {
	repository.Repository
	floor string
}
type compactSnapshot struct {
	repository.Snapshot
	floor string
}

func (r compactRepo) Snapshot(c context.Context) (repository.Snapshot, error) {
	s, e := r.Repository.Snapshot(c)
	return compactSnapshot{s, r.floor}, e
}
func (s compactSnapshot) ChangeLog(after string, limit int) ([]repository.ChangeLogEntry, string) {
	if numeric(after) < numeric(s.floor) {
		after = s.floor
	}
	return s.Snapshot.ChangeLog(after, limit)
}
func TestChangePaging(t *testing.T) {
	f := setup(t)
	c := f.command("dev_a")
	snap := f.snapshot(c)
	const count = 207
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("trk_%03d", i)
		f.put(storage.Tracks, id, track(id))
	}
	first := f.changes(c, &snap.Checkpoint)
	if len(first.Items) != 200 || first.NextCursor == nil {
		t.Fatalf("first=%d", len(first.Items))
	}
	second := f.changes(c, first.NextCursor)
	if len(second.Items) != count-len(first.Items) {
		t.Fatal("second page")
	}
	_, e := f.service.ListSyncChanges(ctx, caller("dev_b"), api.ListSyncChangesRequest{Query: &api.ListSyncChangesQuery{Cursor: first.NextCursor}})
	code(t, e, "cursor_expired")
	incoming := change(t, "dev_a", 1, 1, "track", "remote", track("remote"))
	f.importAs(f.command("dev_a"), incoming)
	p := f.changes(c, &second.SnapshotCursor)
	for _, v := range p.Items {
		if v.OriginDeviceId == "dev_a" {
			t.Fatal("echo")
		}
	}
	f.service.options.Repository = compactRepo{f.repo, first.Items[len(first.Items)-1].OriginSequence}
	_, e = f.service.ListSyncChanges(ctx, c, api.ListSyncChangesRequest{Query: &api.ListSyncChangesQuery{Cursor: &snap.Checkpoint}})
	code(t, e, "cursor_expired")
}
func authorise(f *fixture, peer, owner string) {
	v := api.PeerAuthorisationRecord{DeviceId: peer, RelayAllowed: true, Roles: []string{}, UpdatedAt: f.clock.get(), Authorisation: &api.PeerAuthorisation{PeerDeviceId: peer, AllowedOwnerIds: []string{owner}, AllowedOriginIds: []string{owner}, MayRelay: true, Revision: "1"}}
	v.Reachability.Addresses = []string{}
	f.put(storage.PeerAuthorisations, peer, v)
}
func TestSyncThreePartyAuthorisation(t *testing.T) {
	f := setup(t)
	badDelete := change(t, "dev_b", 1, 2, "track", "victim", nil)
	badDelete.OriginDeviceId = "dev_a"
	badDelete.Provenance.OriginDeviceId = "dev_a"
	forged := change(t, "dev_b", 2, 2, "track", "forged", track("forged"))
	relay := change(t, "dev_b", 3, 3, "track", "relay", track("relay"))
	host := change(t, "dev_host", 4, 4, "track", "host", track("host"))
	r := f.importAs(f.command("dev_a"), badDelete, forged, relay, host)
	statuses(t, r, "rejected", "rejected", "rejected", "rejected")
	for _, i := range r.Items {
		if i.Error == nil || i.Error.Code != "permission_denied" {
			t.Fatalf("item=%+v", i)
		}
	}
	authorise(f, "dev_a", "dev_b")
	relay = change(t, "dev_b", 5, 3, "track", "relay", track("relay"))
	r = f.importAs(f.command("dev_a"), relay)
	statuses(t, r, "applied")
	var p api.ReplicaProvenance
	if !f.read(storage.ReplicaProvenance, "relay", &p) {
		t.Fatal("provenance")
	}
	b, _ := json.Marshal(p.OriginalValue)
	if !json.Valid(b) {
		t.Fatal("provenance body")
	}
	var envelope struct {
		Change api.SyncChange `json:"change"`
	}
	_ = json.Unmarshal(b, &envelope)
	if envelope.Change.Provenance.RelayDeviceId == nil || *envelope.Change.Provenance.RelayDeviceId != "dev_a" {
		t.Fatalf("relay=%s", b)
	}
	local := application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "local"}
	_, e := f.service.ImportSyncChanges(ctx, local, api.ImportSyncChangesRequest{})
	code(t, e, "permission_denied")
}
func TestSyncDurableAck(t *testing.T) {
	f := setup(t)
	one := change(t, "dev_a", 1, 1, "track", "one", track("one"))
	three := change(t, "dev_a", 3, 3, "track", "three", track("three"))
	r := f.importAs(f.command("dev_a"), one, three)
	statuses(t, r, "applied", "applied")
	if r.Ack.ReceivedThrough != number(1) || !reflect.DeepEqual(r.Ack.MissingRanges, []api.SequenceRange{{First: number(2), Last: number(2)}}) {
		t.Fatalf("ack=%+v", r.Ack)
	}
	f.service = f.newService(f.repo, 0)
	two := change(t, "dev_a", 2, 2, "track", "two", track("two"))
	two.PayloadHash = hex.EncodeToString(make([]byte, sha256.Size))
	r = f.importAs(f.command("dev_a"), two)
	statuses(t, r, "rejected")
	if r.Ack.ReceivedThrough != number(3) || r.Ack.AppliedThrough != number(1) {
		t.Fatalf("ack=%+v", r.Ack)
	}
	r = f.importAs(f.command("dev_a"), one)
	statuses(t, r, "duplicate")
	other := change(t, "dev_a", 1, 1, "track", "different", track("different"))
	r = f.importAs(f.command("dev_a"), other)
	statuses(t, r, "rejected")
	if r.Ack.AppliedThrough != number(1) {
		t.Fatal("resend changed original disposition")
	}
	obs := api.PlayObservation{ObservationId: "obs", OriginDeviceId: "dev_a", DeviceSequence: number(4), TrackId: "absent", OccurredAt: f.clock.get(), FinishReason: "ended"}
	r = f.importAs(f.command("dev_a"), change(t, "dev_a", 4, 4, "observation", "obs", obs))
	statuses(t, r, "deferred")
	if r.Ack.ReceivedThrough != number(3) {
		t.Fatal("deferred advanced ack")
	}
}
func TestSyncCrashAtomicity(t *testing.T) {
	for _, point := range []repository.CrashPoint{repository.BeforeCommit, repository.AfterCommit} {
		t.Run(string(point), func(t *testing.T) {
			f := setup(t)
			dir := filepath.Join(f.root, "crash")
			armed := true
			r, e := repository.Open(dir, repository.Options{CrashHook: func(p repository.CrashPoint) error {
				if armed && p == point {
					return errors.New("injected")
				}
				return nil
			}})
			if e != nil {
				t.Fatal(e)
			}
			f.service = f.newService(r, 0)
			c := f.command("dev_a")
			ch := change(t, "dev_a", 1, 1, "track", "one", track("one"))
			_, e = f.service.ImportSyncChanges(ctx, c, api.ImportSyncChangesRequest{Body: api.SyncImportBatch{Changes: []api.SyncChange{ch}}})
			code(t, e, "internal_error")
			r.Close()
			armed = false
			r, e = repository.Open(dir, repository.Options{})
			if e != nil {
				t.Fatal(e)
			}
			defer r.Close()
			s, _ := r.Snapshot(ctx)
			_, entity := s.Get(storage.Tracks, "one")
			_, ack := s.Get(storage.SyncAcks, "dev_a")
			if entity != ack || entity != (point == repository.AfterCommit) {
				t.Fatal("partial commit")
			}
			s.Close()
			f.service = f.newService(r, 0)
			a := f.importAs(c, ch)
			b := f.importAs(c, ch)
			if !reflect.DeepEqual(a, b) {
				t.Fatal("receipt replay")
			}
			s, _ = r.Snapshot(ctx)
			rev := s.Revision()
			s.Close()
			f.importAs(c, ch)
			s, _ = r.Snapshot(ctx)
			defer s.Close()
			if s.Revision() != rev {
				t.Fatal("replay committed")
			}
		})
	}
}
func TestTombstoneNoResurrection(t *testing.T) {
	f := setup(t)
	id := "gone"
	f.importAs(f.command("dev_a"), change(t, "dev_a", 1, 1, "track", id, track(id)))
	f.importAs(f.command("dev_a"), change(t, "dev_a", 2, 5, "track", id, nil))
	for i, rev := range []int{1, 5} {
		r := f.importAs(f.command("dev_a"), change(t, "dev_a", i+3, rev, "track", id, track(id)))
		statuses(t, r, "rejected")
	}
	n, e := f.service.CompactTombstones(ctx)
	if e != nil || n != 0 {
		t.Fatalf("early=%d %v", n, e)
	}
	f.clock.advance(91 * 24 * time.Hour)
	n, e = f.service.CompactTombstones(ctx)
	if e != nil || n != 0 {
		t.Fatalf("unacked=%d %v", n, e)
	}
	page := f.changes(caller("dev_a"), nil)
	ack := api.SyncAck{StreamId: "sync", OriginDeviceId: "dev_host", ReceivedThrough: page.EventWatermark, AppliedThrough: page.EventWatermark, RejectedRanges: []api.SequenceRange{}, MissingRanges: []api.SequenceRange{}, Checkpoint: page.SnapshotCursor}
	out, e := f.service.AckSyncChanges(ctx, f.command("dev_a"), api.AckSyncChangesRequest{Body: ack})
	if e != nil {
		t.Fatal(e)
	}
	validate(t, "MutationReceipt", out)
	n, e = f.service.CompactTombstones(ctx)
	if e != nil || n != 1 {
		t.Fatalf("compact=%d %v", n, e)
	}
	r := f.importAs(f.command("dev_a"), change(t, "dev_a", 6, 5, "track", id, track(id)))
	statuses(t, r, "rejected")
}
func TestHistoryNoDoubleCount(t *testing.T) {
	f := setup(t)
	id := "track"
	f.put(storage.Tracks, id, track(id))
	o := api.PlayObservation{ObservationId: "obs_one", OriginDeviceId: "dev_a", DeviceSequence: "1", TrackId: id, OccurredAt: f.clock.get(), FinishReason: "ended", ElapsedMilliseconds: 1000}
	ch := change(t, "dev_a", 1, 1, "observation", o.ObservationId, o)
	first := f.command("dev_a")
	statuses(t, f.importAs(first, ch), "applied")
	statuses(t, f.importAs(f.command("dev_a"), ch), "duplicate")
	authorise(f, "dev_b", "dev_a")
	statuses(t, f.importAs(f.command("dev_b"), ch), "duplicate")
	f.importAs(first, ch)
	f.service = f.newService(f.repo, 0)
	statuses(t, f.importAs(f.command("dev_a"), ch), "duplicate")
	var stats api.TrackStatistics
	if !f.read(storage.TrackStatistics, id, &stats) || stats.PlayCount != number(1) || stats.LastPlayedAt == nil || !stats.LastPlayedAt.Equal(o.OccurredAt) {
		t.Fatalf("stats=%+v", stats)
	}
	validate(t, "TrackStatistics", stats)
	collision := o
	collision.ObservationId = "other"
	statuses(t, f.importAs(f.command("dev_a"), change(t, "dev_a", 1, 1, "observation", collision.ObservationId, collision)), "rejected")
}
func TestPayloadHashJCS(t *testing.T) {
	cases := [][2]string{{`{"z":1,"a":{"é":[true,null,"😀",1e+30]}}`, `{"a":{"é":[true,null,"😀",1e30]},"z":1.0}`}, {`{"\ud83d\ude00":2,"\ue000":1}`, `{"":1,"😀":2}`}}
	for _, v := range cases {
		a, e := CanonicalJSON([]byte(v[0]))
		if e != nil {
			t.Fatal(e)
		}
		b, e := CanonicalJSON([]byte(v[1]))
		if e != nil {
			t.Fatal(e)
		}
		if string(a) != string(b) {
			t.Fatalf("canonical %s != %s", a, b)
		}
	}
	raw := []byte(`{"numbers":[333333333.33333329,1E30,4.50,2e-3,0.000000000000000000000000001],"string":"€$\u000f\nA'B\"\\\"/"}`)
	got, e := CanonicalJSON(raw)
	if e != nil {
		t.Fatal(e)
	}
	want := `{"numbers":[333333333.3333333,1e+30,4.5,0.002,1e-27],"string":"€$\u000f\nA'B\"\\\"/"}`
	if string(got) != want {
		t.Fatalf("JCS=%s", got)
	}
	sum := sha256.Sum256([]byte("null"))
	h, e := PayloadHash(nil)
	if e != nil || h != hex.EncodeToString(sum[:]) {
		t.Fatal("null hash")
	}
	for _, invalid := range []string{`{"a":1,"a":2}`, `"\ud800"`, `1e400`} {
		if _, e = CanonicalJSON([]byte(invalid)); e == nil {
			t.Fatalf("accepted %s", invalid)
		}
	}
	f := setup(t)
	ch := change(t, "dev_a", 1, 1, "track", "bad", track("bad"))
	ch.PayloadHash = hex.EncodeToString(make([]byte, sha256.Size))
	r := f.importAs(f.command("dev_a"), ch)
	statuses(t, r, "rejected")
	if r.Items[0].Error.Code != "invalid_request" {
		t.Fatal("hash error")
	}
}
func TestAckBounds(t *testing.T) {
	f := setup(t)
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("t%d", i)
		f.put(storage.Tracks, id, track(id))
	}
	p := f.changes(caller("dev_a"), nil)
	ack := api.SyncAck{StreamId: "sync", OriginDeviceId: "dev_host", ReceivedThrough: number(int(numeric(p.EventWatermark)) + 1), AppliedThrough: "0", RejectedRanges: []api.SequenceRange{}, MissingRanges: []api.SequenceRange{}, Checkpoint: p.SnapshotCursor}
	_, e := f.service.AckSyncChanges(ctx, f.command("dev_a"), api.AckSyncChangesRequest{Body: ack})
	code(t, e, "invalid_request")
	ack.ReceivedThrough = "1"
	ack.AppliedThrough = "1"
	ack.MissingRanges = []api.SequenceRange{{First: "2", Last: "2"}}
	ack.RejectedRanges = []api.SequenceRange{{First: "3", Last: "3"}}
	out, e := f.service.AckSyncChanges(ctx, f.command("dev_a"), api.AckSyncChangesRequest{Body: ack})
	if e != nil {
		t.Fatal(e)
	}
	validate(t, "MutationReceipt", out)
	ack.ReceivedThrough = "3"
	ack.MissingRanges = []api.SequenceRange{}
	out, e = f.service.AckSyncChanges(ctx, f.command("dev_a"), api.AckSyncChangesRequest{Body: ack})
	if e != nil {
		t.Fatal(e)
	}
	validate(t, "MutationReceipt", out)
	var record api.SyncAckRecord
	if !f.read(storage.SyncAcks, "dev_a", &record) || record.AckedThroughSequence != "3" || len(record.ReceivedRanges) != 1 {
		t.Fatalf("record=%+v", record)
	}
	validate(t, "SyncAckRecord", record)
}
func TestSpoolCapacity(t *testing.T) {
	f := setup(t)
	f.put(storage.Tracks, "one", track("one"))
	f.service = f.newService(f.repo, 1)
	_, e := f.service.CreateSyncSnapshot(ctx, f.command("dev_a"), api.CreateSyncSnapshotRequest{})
	code(t, e, "insufficient_storage")
	s, _ := f.repo.Snapshot(ctx)
	defer s.Close()
	records, _ := s.List(storage.SyncCheckpoints, repository.ListOptions{Limit: 200})
	if len(records) != 0 {
		t.Fatal("checkpoint on failure")
	}
	ids, e := f.spool.IDs(ctx)
	if e != nil || len(ids) != 0 {
		t.Fatalf("spools=%v %v", ids, e)
	}
}
func TestSpoolPermissionsAndBootCleanup(t *testing.T) {
	f := setup(t)
	f.put(storage.Tracks, "one", track("one"))
	snap := f.snapshot(f.command("dev_a"))
	_ = snap
	var files int
	err := filepath.WalkDir(filepath.Join(f.root, "spool"), func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		want := os.FileMode(0600)
		if d.IsDir() {
			want = 0700
		} else {
			files++
		}
		if info.Mode().Perm() != want {
			t.Errorf("permissions=%v", info.Mode().Perm())
		}
		return nil
	})
	if err != nil || files == 0 {
		t.Fatalf("spool=%d %v", files, err)
	}
	f.del(storage.SyncCheckpoints, "dev_a/"+snap.SnapshotId)
	f.service = f.newService(f.repo, 0)
	ids, e := f.spool.IDs(ctx)
	if e != nil || len(ids) != 0 {
		t.Fatalf("orphans=%v %v", ids, e)
	}
}

func TestResendChecksPayloadHash(t *testing.T) {
	f := setup(t)
	ch := change(t, "dev_a", 1, 1, "track", "one", track("one"))
	f.importAs(f.command("dev_a"), ch)
	tampered := change(t, "dev_a", 1, 1, "track", "one", track("different"))
	tampered.PayloadHash = ch.PayloadHash
	result := f.importAs(f.command("dev_a"), tampered)
	statuses(t, result, "rejected")
	if result.Items[0].Error.Code != "invalid_request" {
		t.Fatal("resend skipped payload hash")
	}
}
func TestSnapshotRestartAndLimits(t *testing.T) {
	f := setup(t)
	for i := 0; i < 204; i++ {
		id := fmt.Sprintf("t_%03d", i)
		f.put(storage.Tracks, id, track(id))
	}
	c := f.command("dev_a")
	view := f.snapshot(c)
	f.service = f.newService(f.repo, 0)
	var cursor *string
	seen := map[string]bool{}
	for {
		p, e := f.service.ReadSyncSnapshot(ctx, c, api.ReadSyncSnapshotRequest{Path: api.ReadSyncSnapshotPath{Id: view.SnapshotId}, Query: &api.ReadSyncSnapshotQuery{Cursor: cursor, Limit: ptr(73)}})
		if e != nil {
			t.Fatal(e)
		}
		validate(t, "SyncSnapshotPage", p)
		if len(p.Items) > 73 {
			t.Fatal("limit")
		}
		for _, v := range p.Items {
			if seen[v.EntityId] {
				t.Fatal("duplicate page item")
			}
			seen[v.EntityId] = true
		}
		if p.NextCursor == nil {
			break
		}
		cursor = p.NextCursor
	}
	if len(seen) != 204 {
		t.Fatal("incomplete pages")
	}
}
func TestDeltaKeepsEveryImportedVersion(t *testing.T) {
	f := setup(t)
	start := f.snapshot(f.command("dev_c"))
	first := change(t, "dev_a", 1, 2, "track", "one", track("one"))
	second := change(t, "dev_a", 2, 8, "track", "one", track("new title"))
	var body api.SyncTrackPayload
	_ = json.Unmarshal(encoded(second.Payload), &body)
	body.Value.Id = "one"
	_ = second.Payload.FromSyncTrackPayload(body)
	second.PayloadHash, _ = PayloadHash(second.Payload)
	f.importAs(f.command("dev_a"), first, second)
	p := f.changes(caller("dev_c"), &start.Checkpoint)
	if len(p.Items) != 2 || p.Items[0].PayloadHash != first.PayloadHash || p.Items[1].PayloadHash != second.PayloadHash {
		t.Fatalf("delta versions=%+v", p.Items)
	}
}
func TestAllStoredValuesMatchContract(t *testing.T) {
	f := setup(t)
	f.put(storage.Tracks, "local", track("local"))
	f.snapshot(f.command("dev_a"))
	f.importAs(f.command("dev_a"), change(t, "dev_a", 1, 2, "track", "remote", track("remote")))
	f.importAs(f.command("dev_a"), change(t, "dev_a", 2, 4, "track", "remote", nil))
	s, e := f.repo.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	for col, schema := range storage.Schemas {
		if e := walk(s, col, func(v repository.Entity) error {
			var value any
			if e := json.Unmarshal(v.Value, &value); e != nil {
				return e
			}
			validate(t, schema, value)
			return nil
		}); e != nil {
			t.Fatal(e)
		}
	}
}

type countingRepo struct {
	repository.Repository
	mu                            sync.Mutex
	commits, snapshots, conflicts int
	fault                         error
}

func (r *countingRepo) Snapshot(ctx context.Context) (repository.Snapshot, error) {
	r.mu.Lock()
	r.snapshots++
	r.mu.Unlock()
	return r.Repository.Snapshot(ctx)
}
func (r *countingRepo) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.mu.Lock()
	r.commits++
	fail := r.fault
	conflict := r.conflicts > 0
	if conflict {
		r.conflicts--
	}
	r.mu.Unlock()
	if fail != nil {
		return repository.CommitResult{}, fail
	}
	if conflict {
		return repository.CommitResult{}, repository.ErrRevisionConflict
	}
	return r.Repository.Commit(ctx, q)
}
func TestCommitReceiptAndConflicts(t *testing.T) {
	f := setup(t)
	r := &countingRepo{Repository: f.repo, conflicts: 2}
	f.service = f.newService(r, 0)
	c := f.command("dev_a")
	ch := change(t, "dev_a", 1, 1, "track", "one", track("one"))
	first := f.importAs(c, ch)
	if r.commits != 3 {
		t.Fatalf("commits=%d", r.commits)
	}
	second := f.importAs(c, ch)
	if !reflect.DeepEqual(first, second) || r.commits != 3 {
		t.Fatal("receipt replay")
	}
	ch.OwnerRevision = "2"
	_, e := f.service.ImportSyncChanges(ctx, c, api.ImportSyncChangesRequest{Body: api.SyncImportBatch{Changes: []api.SyncChange{ch}}})
	code(t, e, "precondition_failed")
	c.RequestID = ""
	_, e = f.service.ImportSyncChanges(ctx, c, api.ImportSyncChangesRequest{Body: api.SyncImportBatch{Changes: []api.SyncChange{ch}}})
	code(t, e, "invalid_request")
	r.conflicts = 8
	_, e = f.service.ImportSyncChanges(ctx, f.command("dev_a"), api.ImportSyncChangesRequest{Body: api.SyncImportBatch{Changes: []api.SyncChange{ch}}})
	code(t, e, "resource_busy")
}
func TestConcurrentImports(t *testing.T) {
	f := setup(t)
	f.put(storage.Tracks, "local", track("local"))
	o := api.PlayObservation{ObservationId: "concurrent", OriginDeviceId: "dev_a", DeviceSequence: "1", TrackId: "local", OccurredAt: f.clock.get(), FinishReason: "ended"}
	ch := change(t, "dev_a", 1, 1, "observation", o.ObservationId, o)
	var wg sync.WaitGroup
	errors := make(chan error, 8)
	results := make(chan api.SyncImportResult, 8)
	for i := 0; i < 8; i++ {
		c := f.command("dev_a")
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, e := f.service.ImportSyncChanges(ctx, c, api.ImportSyncChangesRequest{Body: api.SyncImportBatch{Changes: []api.SyncChange{ch}}})
			if e != nil {
				errors <- e
			} else {
				results <- v
			}
		}()
	}
	wg.Wait()
	close(errors)
	close(results)
	for e := range errors {
		t.Error(e)
	}
	applied := 0
	for v := range results {
		validate(t, "SyncImportResult", v)
		if v.Items[0].Status == "applied" {
			applied++
		}
	}
	if applied != 1 {
		t.Fatalf("applied=%d", applied)
	}
	var stats api.TrackStatistics
	f.read(storage.TrackStatistics, "local", &stats)
	if stats.PlayCount != number(applied) {
		t.Fatal("count")
	}
}

func TestObservationUpdatesSharedHistory(t *testing.T) {
	f := setup(t)
	f.put(storage.Tracks, "one", track("one"))
	o := api.PlayObservation{ObservationId: "shared", OriginDeviceId: "dev_a", DeviceSequence: "1", TrackId: "one", OccurredAt: f.clock.get(), FinishReason: "ended"}
	f.importAs(f.command("dev_a"), change(t, "dev_a", 1, 1, "observation", o.ObservationId, o))
	var receipt api.ObservationReceiptRecord
	key := fmt.Sprintf("%s/%020d", o.OriginDeviceId, numeric(o.DeviceSequence))
	if !f.read(storage.ObservationReceipts, key, &receipt) {
		t.Fatal("shared observation receipt missing")
	}
	validate(t, "ObservationReceiptRecord", receipt)
	snap, e := f.repo.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	history, _ := snap.ScanStream(storage.HistoryStream, "", 200)
	if len(history) != 1 {
		t.Fatalf("history=%d", len(history))
	}
	var value any
	_ = json.Unmarshal(history[0].Value, &value)
	validate(t, "PlayHistoryEntry", value)
}
func TestStorageFailureDoesNotAck(t *testing.T) {
	f := setup(t)
	r := &countingRepo{Repository: f.repo, fault: apicore.InsufficientStorage()}
	f.service = f.newService(r, 0)
	c := f.command("dev_a")
	ch := change(t, "dev_a", 1, 1, "track", "one", track("one"))
	_, e := f.service.ImportSyncChanges(ctx, c, api.ImportSyncChangesRequest{Body: api.SyncImportBatch{Changes: []api.SyncChange{ch}}})
	code(t, e, "insufficient_storage")
	for _, col := range []string{storage.Tracks, storage.SyncAcks, storage.ReplicaProvenance} {
		var value any
		if f.read(col, "one", &value) || col == storage.SyncAcks && f.read(col, "dev_a", &value) {
			t.Fatal("partial storage failure")
		}
	}
	r.fault = nil
	statuses(t, f.importAs(c, ch), "applied")
}
func TestObservationScopeAndEnvelope(t *testing.T) {
	f := setup(t)
	f.put(storage.Tracks, "one", track("one"))
	o := api.PlayObservation{ObservationId: "limited", OriginDeviceId: "dev_a", DeviceSequence: "1", TrackId: "one", OccurredAt: f.clock.get(), FinishReason: "ended"}
	ch := change(t, "dev_a", 1, 1, "observation", o.ObservationId, o)
	c := f.command("dev_a")
	delete(c.Principal.Scopes, "history.append")
	r := f.importAs(c, ch)
	statuses(t, r, "rejected")
	if r.Items[0].Error.Code != "permission_denied" {
		t.Fatal("scope")
	}
	o.DeviceSequence = "2"
	o.ObservationId = "forged"
	o.OriginDeviceId = "dev_forged"
	ch = change(t, "dev_a", 2, 2, "observation", o.ObservationId, o)
	statuses(t, f.importAs(f.command("dev_a"), ch), "rejected")
}

func TestSnapshotIncludesRetainedTombstones(t *testing.T) {
	f := setup(t)
	f.importAs(f.command("dev_a"), change(t, "dev_a", 1, 1, "track", "a_deleted", track("a_deleted")))
	f.importAs(f.command("dev_a"), change(t, "dev_a", 2, 5, "track", "a_deleted", nil))
	f.put(storage.Tracks, "z_live", track("z_live"))
	c := f.command("dev_b")
	snap := f.snapshot(c)
	page, e := f.service.ReadSyncSnapshot(ctx, c, api.ReadSyncSnapshotRequest{Path: api.ReadSyncSnapshotPath{Id: snap.SnapshotId}})
	if e != nil {
		t.Fatal(e)
	}
	validate(t, "SyncSnapshotPage", page)
	if len(page.Items) != 2 || page.Items[0].EntityId != "a_deleted" || !page.Items[0].Deleted || page.Items[0].OwnerRevision != number(5) || page.Items[1].EntityId != "z_live" {
		t.Fatalf("retained deletion=%+v", page.Items)
	}
}

// playlistChange is a playlist upsert carrying its entries, as the contract now requires.
func playlistChange(t *testing.T, owner string, seq, rev int, p api.Playlist, entries []api.PlaylistEntry) api.SyncChange {
	t.Helper()
	pl := &api.SyncEntityPayload{}
	b, _ := json.Marshal(map[string]any{"kind": "playlist", "value": p, "entries": entries})
	if e := json.Unmarshal(b, pl); e != nil {
		t.Fatal(e)
	}
	h, e := PayloadHash(pl)
	if e != nil {
		t.Fatal(e)
	}
	c := api.SyncChange{ChangeId: fmt.Sprintf("chg_%s_%d", owner, seq), EntityId: p.Id, Kind: "upsert", OriginDeviceId: owner, OriginSequence: number(seq), OwnerDeviceId: owner, OwnerRevision: number(rev), Payload: pl, PayloadHash: h, Provenance: api.Provenance{OwnerDeviceId: owner, OriginDeviceId: owner, OwnerRevision: number(rev), OriginSequence: number(seq)}}
	validate(t, "SyncChange", c)
	return c
}
func TestPlaylistWithMissingTrackDefers(t *testing.T) {
	f := setup(t)
	p := api.Playlist{Id: "playlist", Title: "Playlist", Revision: "1", EntryCount: 1, EntriesPageRef: api.PageRef{Resource: "playlistEntries", SnapshotRevision: "1", Cursor: "opaque"}}
	entries := []api.PlaylistEntry{{EntryId: "playlist/e1", TrackId: "tr_missing", Position: 0}}
	ch := playlistChange(t, "dev_a", 1, 1, p, entries)
	r := f.importAs(f.command("dev_a"), ch)
	statuses(t, r, "deferred")
	if r.Ack.ReceivedThrough != "0" {
		t.Fatal("incomplete playlist ack")
	}
}

func TestHostTombstoneOwnership(t *testing.T) {
	f := setup(t)
	f.put(storage.Tombstones, "tracks/local", api.TombstoneRecord{Collection: storage.Tracks, EntityId: "local", Revision: "2", DeletedAt: f.clock.get()})
	r := f.importAs(f.command("dev_a"), change(t, "dev_a", 1, 9, "track", "local", track("local")))
	statuses(t, r, "rejected")
	if r.Items[0].Error.Code != "permission_denied" {
		t.Fatal("host graveyard ownership")
	}
}

func TestCatalogueBeforeMedia(t *testing.T) {
	f := setup(t)
	tr := track("asset_track")
	var source api.TrackSource
	_ = json.Unmarshal([]byte(`{"kind":"file","assetId":"asset_missing"}`), &source)
	tr.Source = source
	ch := change(t, "dev_a", 1, 1, "track", tr.Id, tr)
	r := f.importAs(f.command("dev_a"), ch)
	statuses(t, r, "applied")
	if r.Ack.ReceivedThrough != ch.OriginSequence {
		t.Fatal("catalogue import did not advance ack")
	}
	var value api.Track
	if !f.read(storage.Tracks, tr.Id, &value) {
		t.Fatal("catalogue replica missing")
	}
	validate(t, "Track", value)
	var provenance api.ReplicaProvenance
	if !f.read(storage.ReplicaProvenance, tr.Id, &provenance) || provenance.OriginDeviceId != ch.OriginDeviceId || provenance.OriginTrackId != tr.Id {
		t.Fatal("replica provenance missing")
	}
	validate(t, "ReplicaProvenance", provenance)
	var locator api.FileLocator
	if f.read(storage.FileLocators, tr.Id, &locator) {
		t.Fatal("catalogue import created a locator")
	}
	kind, data, err := payloadValue(ch.Payload)
	if err != nil || kind != "track" || len(data) == 0 {
		t.Fatal(err)
	}
	var sourceValue struct {
		AssetID string `json:"assetId"`
	}
	_ = json.Unmarshal(encoded(value.Source), &sourceValue)
	if sourceValue.AssetID != "asset_missing" {
		t.Fatal("asset reference lost")
	}

}

func TestCataloguePreservesYouTubeSource(t *testing.T) {
	for _, mode := range []string{"delta", "snapshot"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			tr := track("youtube_catalogue")
			source := api.YouTubeTrackSource{Kind: "youtube", VideoId: "dQw4w9WgXcQ", CanonicalUrl: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", Playback: "officialEmbed", PresentationHint: "video"}
			if err := tr.Source.FromYouTubeTrackSource(source); err != nil {
				t.Fatal(err)
			}
			validate(t, "Track", tr)
			ch := change(t, "dev_a", 1, 1, "track", tr.Id, tr)
			if mode == "delta" {
				statuses(t, f.importAs(f.command("dev_a"), ch), "applied")
			} else {
				marks := []api.OriginWatermark{{OriginDeviceId: ch.OriginDeviceId, Sequence: ch.OriginSequence}}
				entity := api.SyncEntity{EntityId: tr.Id, EntityType: "track", OwnerDeviceId: ch.OwnerDeviceId, OwnerRevision: ch.OwnerRevision, Payload: ch.Payload}
				page := api.SyncSnapshotPage{SnapshotId: "snapshot", Checkpoint: "checkpoint", Revision: tr.Revision, EventWatermark: ch.OriginSequence, SnapshotCursor: "page", Items: []api.SyncEntity{entity}, OwnerWatermarks: []api.OwnerWatermark{}, OriginWatermarks: &marks}
				validate(t, "SyncSnapshotPage", page)
				if _, err := f.service.ImportSyncSnapshot(ctx, f.command("dev_a"), []api.SyncSnapshotPage{page}, marks); err != nil {
					t.Fatal(err)
				}
			}
			var got api.Track
			if !f.read(storage.Tracks, tr.Id, &got) {
				t.Fatal("catalogue replica missing")
			}
			if !reflect.DeepEqual(encoded(got.Source), encoded(tr.Source)) || !reflect.DeepEqual(got.Availability, tr.Availability) {
				t.Fatal("catalogue import changed the YouTube source or availability")
			}
			validate(t, "Track", got)
		})
	}
}

func TestProvenanceKeyCannotTransferOwnership(t *testing.T) {
	f := setup(t)
	f.put(storage.Tracks, "album/owned", track("album/owned"))
	album := api.Album{Id: "owned", Title: "Album", Revision: "1", Artists: []api.ArtistCredit{}, TrackOrder: []string{}, TracksPageRef: api.PageRef{Resource: "albumTracks", SnapshotRevision: "1", Cursor: "opaque"}}
	r := f.importAs(f.command("dev_a"), change(t, "dev_a", 1, 1, "album", album.Id, album))
	statuses(t, r, "rejected")
	if r.Items[0].Error.Code != "permission_denied" {
		t.Fatal("provenance key collision")
	}
	r = f.importAs(f.command("dev_a"), change(t, "dev_a", 2, 2, "track", "album/owned", track("album/owned")))
	statuses(t, r, "rejected")
}

func TestChangePagingFixesHead(t *testing.T) {
	f := setup(t)
	c := f.command("dev_a")
	view := f.snapshot(c)
	for i := 0; i < 202; i++ {
		id := fmt.Sprintf("fixed_%03d", i)
		f.put(storage.Tracks, id, track(id))
	}
	first := f.changes(c, &view.Checkpoint)
	f.put(storage.Tracks, "later", track("later"))
	second := f.changes(c, first.NextCursor)
	if len(second.Items) != 2 {
		t.Fatalf("fixed delta head: %d", len(second.Items))
	}
	later := f.changes(c, &second.SnapshotCursor)
	if len(later.Items) != 1 || later.Items[0].EntityId != "later" {
		t.Fatalf("continuation=%+v", later.Items)
	}
}

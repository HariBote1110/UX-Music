package syncrunner

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/deviceservice"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/syncprotocol"
)

var _ Protocol = (*syncprotocol.Service)(nil)
var _ application.SyncService = (*Service)(nil)
var background = context.Background()
var schemaOnce sync.Once
var schemas *openapi3.T
var schemaErr error

func validate(t *testing.T, name string, v any) {
	t.Helper()
	schemaOnce.Do(func() { schemas, schemaErr = openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml") })
	if schemaErr != nil {
		t.Fatal(schemaErr)
	}
	var value any
	if e := json.Unmarshal(raw(v), &value); e != nil {
		t.Fatal(e)
	}
	if e := schemas.Components.Schemas[name].Value.VisitJSON(value); e != nil {
		t.Fatalf("%s: %v", name, e)
	}
}
func require(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func code(t *testing.T, e error, want string) {
	t.Helper()
	a, ok := e.(*apicore.APIError)
	if !ok || a.Code != want {
		t.Fatalf("got %v, want %s", e, want)
	}
	validate(t, "ApiError", a.ErrorDTO())
}
func local(id string) application.Caller {
	return application.Caller{Principal: apicore.LocalPrincipal(), RequestID: id}
}
func device(id, request string) application.Caller {
	return application.Caller{Principal: apicore.DevicePrincipal(id, apicore.DefaultDeviceGrant()), RequestID: request}
}
func fixtureTrack(id string) api.Track {
	var source api.TrackSource
	_ = json.Unmarshal([]byte(`{"kind":"file"}`), &source)
	return api.Track{Id: id, Title: id, Revision: "1", Artists: []api.ArtistCredit{}, Source: source, Metadata: api.TrackMetadata{Genres: []string{}, Composers: []api.Credit{}, OriginalTechnicalMetadata: api.OriginalTechnicalMetadata{Format: "unknown", FormatLabel: "Unknown"}}, Statistics: api.TrackStatistics{PlayCount: "0"}, Availability: api.TrackAvailability{State: "unavailable", Revision: "1", RemoteDeviceIds: []string{}}}
}

type host struct {
	repo     repository.Repository
	protocol *syncprotocol.Service
	jobs     *jobs.Service
	service  *Service
	peer     *fakePeer
	free     atomic.Int64
	id       string
}

func newHost(t *testing.T, id string) *host {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	root := t.TempDir()
	repo, e := repository.Open(filepath.Join(root, "repo"), repository.Options{})
	require(t, e)
	t.Cleanup(func() { repo.Close() })
	spool, e := syncprotocol.NewFileSnapshotSpool(filepath.Join(root, "spool"))
	require(t, e)
	p, e := syncprotocol.New(syncprotocol.Options{Repository: repo, Spool: spool, Clock: func() time.Time { return now }, HostDeviceID: func() string { return id }})
	require(t, e)
	j, e := jobs.New(repo, nil)
	require(t, e)
	t.Cleanup(j.Close)
	h := &host{repo: repo, protocol: p, jobs: j, id: id}
	h.free.Store(1 << 40)
	h.service = New(Options{Repository: repo, Clock: func() time.Time { return now }, Jobs: j, Protocol: p, HostDeviceID: func() string { return id }, FreeSpace: func(context.Context) (int64, error) { return h.free.Load(), nil }})
	h.service.options.Downloader = &fakeDownloader{h: h}
	return h
}
func seed(t *testing.T, h *host, col, id string, v any) {
	t.Helper()
	if name := storage.Schemas[col]; name != "" {
		validate(t, name, v)
	}
	snap, e := h.repo.Snapshot(background)
	require(t, e)
	rev := snap.Revision()
	require(t, snap.Close())
	b := raw(v)
	_, e = h.repo.Commit(background, repository.CommitRequest{ExpectedRevision: rev, Entities: []repository.EntityChange{{Collection: col, ID: id, Value: b}}, ChangeLog: []repository.ChangeLogEntry{{Collection: col, ID: id, Value: b}}})
	require(t, e)
}
func pair(t *testing.T, a, b *host) {
	t.Helper()
	for _, v := range [][2]*host{{a, b}, {b, a}} {
		h, p := v[0], v[1]
		scopes := []api.FeatureScope{}
		for scope := range apicore.DefaultDeviceGrant() {
			scopes = append(scopes, api.FeatureScope(scope))
		}
		now := h.service.options.Clock()
		seed(t, h, storage.Devices, p.id, api.Device{DeviceId: p.id, DisplayName: p.id, Revision: "1", CredentialExpiresAt: now.Add(time.Hour), Scopes: scopes, Roles: []api.DeviceRoles{}, ReportRelayDeviceIds: []string{}})
		seed(t, h, storage.Credentials, p.id, api.CredentialRecord{DeviceId: p.id, CredentialGeneration: "1", CreatedAt: now, ExpiresAt: now.Add(time.Hour), Scopes: scopes, SecretRef: "secret", TokenHash: strings.Repeat("0", 64)})
		pRec := api.PeerAuthorisationRecord{DeviceId: p.id, Roles: []string{}, UpdatedAt: now, Authorisation: &api.PeerAuthorisation{PeerDeviceId: p.id, AllowedOwnerIds: []string{p.id}, AllowedOriginIds: []string{p.id}, Revision: "1"}}
		pRec.Reachability.Addresses = []string{}
		seed(t, h, storage.PeerAuthorisations, p.id, pRec)
	}
	a.peer = &fakePeer{protocol: b.protocol, caller: device(a.id, "")}
	b.peer = &fakePeer{protocol: a.protocol, caller: device(b.id, "")}
	a.service.options.Peers = a.peer
	b.service.options.Peers = b.peer
}

type fakePeer struct {
	protocol       *syncprotocol.Service
	caller         application.Caller
	mu             sync.Mutex
	unreachable    bool
	hideChanges    bool
	omitWatermarks bool
	expired        bool
	snapshots      int
	imports        []string
	changes        int
	before         func(context.Context) error
	rewrite        func(api.SyncImportResult) api.SyncImportResult
}

func (f *fakePeer) check(ctx context.Context) error {
	f.mu.Lock()
	down := f.unreachable
	before := f.before
	f.mu.Unlock()
	if before != nil {
		if e := before(ctx); e != nil {
			return e
		}
	}
	if down {
		return apicore.DependencyUnavailable()
	}
	return ctx.Err()
}
func (f *fakePeer) c(c application.Caller) application.Caller {
	v := f.caller
	v.RequestID = c.RequestID
	return v
}
func (f *fakePeer) CreateSyncSnapshot(ctx context.Context, _ string, c application.Caller, r api.CreateSyncSnapshotRequest) (api.SyncSnapshot, error) {
	if e := f.check(ctx); e != nil {
		return api.SyncSnapshot{}, e
	}
	f.mu.Lock()
	f.snapshots++
	f.mu.Unlock()
	view, err := f.protocol.CreateSyncSnapshot(ctx, f.c(c), r)
	if f.omitWatermarks {
		view.OriginWatermarks = nil
	}
	return view, err
}
func (f *fakePeer) ReadSyncSnapshot(ctx context.Context, _ string, c application.Caller, r api.ReadSyncSnapshotRequest) (api.SyncSnapshotPage, error) {
	page, err := f.protocol.ReadSyncSnapshot(ctx, f.c(c), r)
	if f.omitWatermarks {
		page.OriginWatermarks = nil
	}
	return page, err
}
func (f *fakePeer) ListSyncChanges(ctx context.Context, _ string, c application.Caller, r api.ListSyncChangesRequest) (api.SyncChangePage, error) {
	if e := f.check(ctx); e != nil {
		return api.SyncChangePage{}, e
	}
	f.mu.Lock()
	f.changes++
	expired := f.expired && r.Query != nil && r.Query.Cursor != nil
	f.expired = false
	f.mu.Unlock()
	if expired {
		return api.SyncChangePage{}, apicore.CursorExpired()
	}
	page, e := f.protocol.ListSyncChanges(ctx, f.c(c), r)
	f.mu.Lock()
	hide := f.hideChanges
	f.mu.Unlock()
	if hide {
		page.Items = []api.SyncChange{}
	}
	return page, e
}
func (f *fakePeer) ImportSyncChanges(ctx context.Context, _ string, c application.Caller, r api.ImportSyncChangesRequest) (api.SyncImportResult, error) {
	if e := f.check(ctx); e != nil {
		return api.SyncImportResult{}, e
	}
	f.mu.Lock()
	f.imports = append(f.imports, c.RequestID)
	rewrite := f.rewrite
	f.mu.Unlock()
	result, e := f.protocol.ImportSyncChanges(ctx, f.c(c), r)
	if e == nil && rewrite != nil {
		result = rewrite(result)
	}
	return result, e
}
func (f *fakePeer) AckSyncChanges(ctx context.Context, _ string, c application.Caller, r api.AckSyncChangesRequest) (api.MutationReceipt, error) {
	return f.protocol.AckSyncChanges(ctx, f.c(c), r)
}
func (f *fakePeer) CreateUpload(context.Context, string, application.Caller, api.CreateUploadRequest) (api.Upload, error) {
	return api.Upload{}, apicore.DependencyUnavailable()
}
func (f *fakePeer) WriteUpload(context.Context, string, application.Caller, api.WriteUploadRequest, io.Reader) (api.UploadOffset, error) {
	return api.UploadOffset{}, apicore.DependencyUnavailable()
}
func (f *fakePeer) CommitUpload(context.Context, string, application.Caller, api.CommitUploadRequest) (api.Asset, error) {
	return api.Asset{}, apicore.DependencyUnavailable()
}
func waitJob(t *testing.T, h *host, id string) api.Job {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		j, e := h.jobs.Get(background, apicore.LocalPrincipal(), id)
		require(t, e)
		if j.Status != "queued" && j.Status != "running" {
			validate(t, "Job", j)
			if j.Result != nil {
				validate(t, "JobResult", j.Result)
			}
			p, e := h.jobs.ListJobItems(background, apicore.LocalPrincipal(), id, api.JobItemQuery{})
			require(t, e)
			validate(t, "JobItemPage", p)
			return j
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("job did not finish")
	return api.Job{}
}
func targetRun(t *testing.T, h *host, target, direction string, catalogue bool, request string) api.Job {
	t.Helper()
	j, e := h.service.RunSync(background, local(request), api.RunSyncRequest{Body: api.SyncRunCreate{PeerIds: []string{target}, Direction: api.SyncRunCreateDirection(direction), CatalogueOnly: catalogue, Encoding: api.DiscEncoding{Format: "flac"}}})
	require(t, e)
	validate(t, "Job", j)
	return waitJob(t, h, j.JobId)
}
func getTrack(t *testing.T, h *host, id string) (api.Track, bool) {
	t.Helper()
	s, e := h.repo.Snapshot(background)
	require(t, e)
	defer s.Close()
	b, ok := s.Get(storage.Tracks, id)
	var tr api.Track
	if ok {
		require(t, json.Unmarshal(b, &tr))
		validate(t, "Track", tr)
	}
	return tr, ok
}
func TestSyncModes(t *testing.T) {
	for _, direction := range []string{"pull", "push", "both"} {
		for _, catalogue := range []bool{false, true} {
			t.Run(fmt.Sprint(direction, catalogue), func(t *testing.T) {
				a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
				pair(t, a, b)
				seed(t, a, storage.Tracks, "track_a", fixtureTrack("track_a"))
				seed(t, b, storage.Tracks, "track_b", fixtureTrack("track_b"))
				j := targetRun(t, a, b.id, direction, catalogue, "run")
				if j.Status != "succeeded" {
					t.Fatal(j)
				}
				if direction != "push" {
					if _, ok := getTrack(t, a, "track_b"); !ok {
						t.Fatal("pull missing")
					}
				}
				if direction != "pull" {
					if _, ok := getTrack(t, b, "track_a"); !ok {
						t.Fatal("push missing")
					}
				}
				result, e := j.Result.AsSyncRunResult()
				require(t, e)
				validate(t, "SyncRunResult", result)
				if result.Resumable {
					t.Fatal(result)
				}
				s, e := a.repo.Snapshot(background)
				require(t, e)
				defer s.Close()
				record, ok, e := read[api.SyncPolicyRecord](s, storage.SyncPolicy, storage.SingletonID)
				require(t, e)
				if !ok || record.Encoding.Format != "flac" {
					t.Fatal("encoding missing")
				}
			})
		}
	}
}
func TestPolicyAndAuthorisation(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	p, e := a.service.GetSyncPolicy(background, local(""), api.GetSyncPolicyRequest{})
	require(t, e)
	validate(t, "SyncPolicy", p)
	q := api.SetSyncPolicyRequest{Body: api.SyncPolicySet{ExpectedRevision: p.Revision, Enabled: true, PeerIds: []string{b.id}, Direction: "push", Encoding: api.DiscEncoding{Format: "mp3"}}}
	c := local("policy")
	p, e = a.service.SetSyncPolicy(background, c, q)
	require(t, e)
	validate(t, "SyncPolicy", p)
	again, e := a.service.SetSyncPolicy(background, c, q)
	require(t, e)
	if !reflect.DeepEqual(p, again) {
		t.Fatal("receipt changed")
	}
	q.Body.Enabled = false
	_, e = a.service.SetSyncPolicy(background, c, q)
	code(t, e, "precondition_failed")
	c.RequestID = "stale"
	_, e = a.service.SetSyncPolicy(background, c, q)
	code(t, e, "revision_conflict")
	ar := api.SetSyncPeerAuthorisationRequest{Path: api.SetSyncPeerAuthorisationPath{Id: b.id}, Body: api.PeerAuthorisationSet{ExpectedRevision: "1", AllowedOwnerIds: []string{b.id}, AllowedOriginIds: []string{b.id}, MayRelay: true}}
	auth, e := a.service.SetSyncPeerAuthorisation(background, local("auth"), ar)
	require(t, e)
	validate(t, "PeerAuthorisation", auth)
	s, e := a.repo.Snapshot(background)
	require(t, e)
	rec, _, e := read[api.PeerAuthorisationRecord](s, storage.PeerAuthorisations, b.id)
	require(t, e)
	s.Close()
	validate(t, "PeerAuthorisationRecord", rec)
	if rec.RelayAllowed != auth.MayRelay {
		t.Fatal(rec)
	}
	ar.Path.Id = "dev_missing"
	_, e = a.service.SetSyncPeerAuthorisation(background, local("missing"), ar)
	code(t, e, "not_found")
}
func TestSyncResume(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	seed(t, b, storage.Tracks, "remote", fixtureTrack("remote"))
	a.peer.unreachable = true
	j := targetRun(t, a, b.id, "pull", true, "offline")
	r, _ := j.Result.AsSyncRunResult()
	if r.PauseReason == nil || *r.PauseReason != "peerUnreachable" || !r.Resumable {
		t.Fatal(r)
	}
	a.peer.mu.Lock()
	a.peer.unreachable = false
	a.peer.mu.Unlock()
	a.free.Store(0)
	j = targetRun(t, a, b.id, "pull", true, "space")
	r, _ = j.Result.AsSyncRunResult()
	if r.PauseReason == nil || *r.PauseReason != "insufficientStorage" {
		t.Fatal(r)
	}
	a.free.Store(1 << 40)
	targetRun(t, a, b.id, "pull", true, "resume")
	s, e := a.repo.Snapshot(background)
	require(t, e)
	rev := s.Revision()
	s.Close()
	targetRun(t, a, b.id, "pull", true, "again")
	a.peer.mu.Lock()
	snapshots := a.peer.snapshots
	a.peer.mu.Unlock()
	if snapshots != 1 {
		t.Fatalf("snapshot count %d", snapshots)
	}
	s, e = a.repo.Snapshot(background)
	require(t, e)
	defer s.Close()
	tr, ok := s.Get(storage.Tracks, "remote")
	if !ok || len(tr) == 0 || s.Revision() == rev {
		t.Fatal("missing durable progress")
	}
}
func TestSnapshotFallback(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	targetRun(t, a, b.id, "pull", true, "first")
	a.peer.mu.Lock()
	a.peer.expired = true
	a.peer.mu.Unlock()
	seed(t, b, storage.Tracks, "after", fixtureTrack("after"))
	targetRun(t, a, b.id, "pull", true, "fallback")
	a.peer.mu.Lock()
	count := a.peer.snapshots
	a.peer.mu.Unlock()
	if count != 2 {
		t.Fatalf("snapshots=%d", count)
	}
	if _, ok := getTrack(t, a, "after"); !ok {
		t.Fatal("fallback lost track")
	}
}
func TestDeferredAndRejected(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	pl := api.Playlist{Id: "playlist", Title: "playlist", Revision: "1", EntryCount: 1, EntriesPageRef: api.PageRef{Resource: "/playlists/playlist/entries", Cursor: "playlist", SnapshotRevision: "1"}}
	seed(t, a, storage.Playlists, pl.Id, pl)
	// The entry track never reaches b, so the playlist stays deferred and the run stays resumable.
	seed(t, a, storage.PlaylistEntries, pl.Id+"/e1", api.PlaylistEntry{EntryId: pl.Id + "/e1", TrackId: "track_never_sent", Position: 0})
	seed(t, a, storage.Tracks, "rejected", assetTrack(t, "rejected", "asset_absent"))
	a.peer.rewrite = func(r api.SyncImportResult) api.SyncImportResult {
		for i := range r.Items {
			if r.Items[i].Status != "deferred" {
				r.Items[i].Status = "rejected"
				err := apicore.PermissionDenied().ErrorDTO()
				r.Items[i].Error = &err
			}
		}
		return r
	}
	j := targetRun(t, a, b.id, "push", true, "incomplete")
	r, _ := j.Result.AsSyncRunResult()
	if !r.Resumable {
		t.Fatal("non-empty playlist reported complete")
	}
	archive, e := a.service.TransferArchive(background, apicore.LocalPrincipal(), j.JobId)
	require(t, e)
	if len(archive) != 1 || archive[0].Deferred == 0 || len(archive[0].Rejected) == 0 {
		t.Fatal(archive)
	}
}
func TestNoDuplicateTransfer(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	seed(t, b, storage.Tracks, "remote", assetTrack(t, "remote", "asset_absent"))
	targetRun(t, a, b.id, "pull", false, "first")
	targetRun(t, a, b.id, "pull", false, "second")
	a.peer.mu.Lock()
	n := a.peer.snapshots
	a.peer.mu.Unlock()
	if n != 1 {
		t.Fatal(n)
	}
}
func proposal(t *testing.T, tr api.Track, owner, revision string) api.ProposeSyncMutationRequest {
	t.Helper()
	var p api.SyncEntityPayload
	require(t, p.FromSyncTrackPayload(api.SyncTrackPayload{Kind: "track", Value: tr}))
	return api.ProposeSyncMutationRequest{Body: api.SyncMutationProposal{OwnerDeviceId: owner, EntityId: tr.Id, ExpectedOwnerRevision: revision, Mutation: p}}
}
func TestOwnerProposal(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	tr := fixtureTrack("track")
	tr.Statistics.PlayCount = "9"
	seed(t, a, storage.Tracks, tr.Id, tr)
	replacement := tr
	replacement.Title = "changed"
	replacement.Statistics.PlayCount = "100"
	q := proposal(t, replacement, a.id, tr.Revision)
	j, e := a.service.ProposeSyncMutation(background, device(b.id, "proposal"), q)
	require(t, e)
	validate(t, "Job", j)
	j = waitJob(t, a, j.JobId)
	if j.Status != "succeeded" {
		t.Fatal(j)
	}
	got, _ := getTrack(t, a, tr.Id)
	if got.Title != replacement.Title || got.Statistics.PlayCount != tr.Statistics.PlayCount {
		t.Fatal(got)
	}
	j, e = a.service.ProposeSyncMutation(background, device(b.id, "conflict"), q)
	require(t, e)
	j = waitJob(t, a, j.JobId)
	if j.Status != "failed" || j.Error == nil || j.Error.Code != "revision_conflict" {
		t.Fatal(j)
	}
	q.Body.OwnerDeviceId = b.id
	_, e = a.service.ProposeSyncMutation(background, device(b.id, "notowner"), q)
	code(t, e, "invalid_request")
	q.Body.OwnerDeviceId = a.id
	_, e = a.service.ProposeSyncMutation(background, device("dev_other", "denied"), q)
	code(t, e, "permission_denied")
}
func TestAutoSync(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	require(t, a.service.RunAuto(background))
	a.peer.mu.Lock()
	n := a.peer.snapshots
	a.peer.mu.Unlock()
	if n != 0 {
		t.Fatal("disabled ran")
	}
	p, e := a.service.GetSyncPolicy(background, local(""), api.GetSyncPolicyRequest{})
	require(t, e)
	_, e = a.service.SetSyncPolicy(background, local("policy"), api.SetSyncPolicyRequest{Body: api.SyncPolicySet{ExpectedRevision: p.Revision, Enabled: true, PeerIds: []string{b.id}, Direction: "pull", CatalogueOnly: true, Encoding: api.DiscEncoding{Format: "flac"}}})
	require(t, e)
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	a.peer.before = func(ctx context.Context) error {
		once.Do(func() { close(entered) })
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	require(t, a.service.RunAuto(background))
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("auto did not run")
	}
	require(t, a.service.RunAuto(background))
	close(release)
	a.jobs.Close()
	a.peer.mu.Lock()
	n = a.peer.snapshots
	a.peer.mu.Unlock()
	if n > 1 {
		t.Fatalf("duplicate runs %d", n)
	}
}

type secret string

func (s secret) Get(string) ([]byte, error) { return []byte(s), nil }
func TestPeerSyncPinning(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprint(shared), func(t *testing.T) { testPeerSyncPinning(t, shared) })
	}
}
func testPeerSyncPinning(t *testing.T, shared bool) {
	h := newHost(t, "dev_a")
	var bad atomic.Bool
	var hits atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Authorization") != "Bearer private-token" {
			t.Error("missing bearer")
		}
		w.Header().Set("Content-Type", "application/json")
		if bad.Load() {
			io.WriteString(w, `{"apiMajor":1,"requestId":"request","operation":"listSyncChanges","result":{}}`)
			return
		}
		result := api.SyncChangePage{Items: []api.SyncChange{}, Revision: "1", SnapshotCursor: "cursor", EventWatermark: "0"}
		json.NewEncoder(w).Encode(map[string]any{"apiMajor": 1, "requestId": r.Header.Get("X-Request-ID"), "operation": "listSyncChanges", "result": result, "snapshotCursor": "cursor", "eventWatermark": "0"})
	}))
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	srv.StartTLS()
	defer srv.Close()
	hash := sha256.Sum256(srv.Certificate().RawSubjectPublicKeyInfo)
	pin := base64.RawURLEncoding.EncodeToString(hash[:])
	now := h.service.options.Clock()
	rec := api.PeerAuthorisationRecord{DeviceId: "dev_b", Roles: []string{}, UpdatedAt: now}
	rec.Reachability.Addresses = []string{strings.TrimPrefix(srv.URL, "https://")}
	rec.Reachability.SpkiFingerprint = &pin
	seed(t, h, storage.PeerAuthorisations, rec.DeviceId, rec)
	seed(t, h, storage.Credentials, rec.DeviceId, api.CredentialRecord{DeviceId: rec.DeviceId, CredentialGeneration: "1", CreatedAt: now, ExpiresAt: now.Add(time.Hour), Scopes: []api.FeatureScope{"sync.read", "sync.write"}, SecretRef: "private", TokenHash: strings.Repeat("0", 64)})
	opts := PeerClientOptions{Repository: h.repo, Secrets: secret("private-token"), Clock: func() time.Time { return now }}
	if shared {
		opts.Client = deviceservice.NewPinningClient()
	}
	client := NewPeerClient(opts)
	out, e := client.ListSyncChanges(background, rec.DeviceId, local("request"), api.ListSyncChangesRequest{})
	require(t, e)
	validate(t, "SyncChangePage", out)
	bad.Store(true)
	_, e = client.ListSyncChanges(background, rec.DeviceId, local("invalid"), api.ListSyncChangesRequest{})
	code(t, e, "dependency_unavailable")
	before := hits.Load()
	wrong := base64.RawURLEncoding.EncodeToString(make([]byte, sha256.Size))
	rec.Reachability.SpkiFingerprint = &wrong
	seed(t, h, storage.PeerAuthorisations, rec.DeviceId, rec)
	_, e = client.ListSyncChanges(background, rec.DeviceId, local("pin"), api.ListSyncChangesRequest{})
	if e == nil || hits.Load() != before {
		t.Fatal("pin failure sent HTTP")
	}
}

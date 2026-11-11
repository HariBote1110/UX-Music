package syncrunner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/uploadservice"
)

type assetPeer struct {
	*fakePeer
	uploads   *uploadservice.Service
	mu        sync.Mutex
	writes    int
	creates   int
	failWrite int
}

func (p *assetPeer) CreateUpload(ctx context.Context, _ string, c application.Caller, r api.CreateUploadRequest) (api.Upload, error) {
	p.mu.Lock()
	p.creates++
	p.mu.Unlock()
	return p.uploads.CreateUpload(ctx, p.c(c), r)
}
func (p *assetPeer) WriteUpload(ctx context.Context, _ string, c application.Caller, r api.WriteUploadRequest, body io.Reader) (api.UploadOffset, error) {
	p.mu.Lock()
	p.writes++
	fail := p.failWrite == p.writes
	p.mu.Unlock()
	if fail {
		return api.UploadOffset{}, apicore.DependencyUnavailable()
	}
	return p.uploads.WriteUpload(uploadservice.WithUploadBody(ctx, body), p.c(c), r)
}
func (p *assetPeer) CommitUpload(ctx context.Context, _ string, c application.Caller, r api.CommitUploadRequest) (api.Asset, error) {
	return p.uploads.CommitUpload(ctx, p.c(c), r)
}
func uploader(t *testing.T, h *host) *uploadservice.Service {
	t.Helper()
	return uploadservice.New(uploadservice.Options{Repository: h.repo, Clock: h.service.options.Clock, Store: uploadservice.NewFileBlobStore(t.TempDir()), HostDeviceID: func() string { return h.id }})
}
func putAsset(t *testing.T, u *uploadservice.Service, data []byte) api.Asset {
	t.Helper()
	hash := sha256.Sum256(data)
	sum := hex.EncodeToString(hash[:])
	c := local("asset-create")
	up, e := u.CreateUpload(background, c, api.CreateUploadRequest{Body: api.UploadCreate{Purpose: "sync", ByteSize: number(uint64(len(data))), Sha256: sum, ContentType: "audio/flac"}})
	require(t, e)
	validate(t, "Upload", up)
	c.RequestID = "asset-write"
	offset, e := u.WriteUpload(uploadservice.WithUploadBody(background, bytes.NewReader(data)), c, api.WriteUploadRequest{Path: api.WriteUploadPath{Id: up.UploadId}, Headers: api.WriteUploadHeaders{UploadOffset: "0"}, Transfer: api.UploadBytes{Offset: "0", ByteSize: number(uint64(len(data)))}})
	require(t, e)
	validate(t, "UploadOffset", offset)
	c.RequestID = "asset-commit"
	receipt, e := u.CommitUpload(background, c, api.CommitUploadRequest{Path: api.CommitUploadPath{Id: up.UploadId}, Body: api.UploadCommit{ExpectedByteSize: number(uint64(len(data))), Sha256: sum}})
	require(t, e)
	validate(t, "Asset", receipt)
	return receipt
}
func assetTrack(t *testing.T, id, asset string) api.Track {
	tr := fixtureTrack(id)
	tr.Availability.AssetId = &asset
	tr.Availability.LocalAudio = true
	tr.Availability.Playable = true
	tr.Availability.State = "local"
	validate(t, "Track", tr)
	return tr
}
func TestDeferredAssetResendAndResume(t *testing.T) {
	for _, interrupt := range []bool{false, true} {
		t.Run(map[bool]string{false: "resend", true: "resume"}[interrupt], func(t *testing.T) {
			a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
			pair(t, a, b)
			source, destination := uploader(t, a), uploader(t, b)
			data := bytes.Repeat([]byte("audio"), 300000)
			asset := putAsset(t, source, data)
			tr := assetTrack(t, "remote_asset", asset.AssetId)
			seed(t, a, storage.Tracks, tr.Id, tr)
			peer := &assetPeer{fakePeer: a.peer, uploads: destination}
			if interrupt {
				peer.failWrite = 2
			}
			a.service.options.Uploader = source
			a.service.options.Peers = peer
			j := targetRun(t, a, b.id, "push", false, "first")
			if interrupt {
				r, e := j.Result.AsSyncRunResult()
				require(t, e)
				if r.PauseReason == nil || *r.PauseReason != "peerUnreachable" {
					t.Fatal(r)
				}
				archived, e := a.service.TransferArchive(background, apicore.LocalPrincipal(), j.JobId)
				require(t, e)
				if len(archived) != 1 || archived[0].Applied != 1 || archived[0].Deferred != 0 {
					t.Fatal("paused upload lost its applied catalogue disposition", archived)
				}
				j = targetRun(t, a, b.id, "push", false, "resumed")
			}
			if j.Status != "succeeded" {
				t.Fatal(j)
			}
			got, ok := getTrack(t, b, tr.Id)
			if !ok || got.Availability.AssetId == nil || *got.Availability.AssetId != asset.AssetId {
				t.Fatal(got)
			}
			a.peer.mu.Lock()
			requests := append([]string{}, a.peer.imports...)
			a.peer.mu.Unlock()
			wantImports := 1
			if interrupt {
				wantImports++
			}
			if len(requests) != wantImports {
				t.Fatalf("catalogue imports=%d want=%d", len(requests), wantImports)
			}
			if interrupt && requests[0] == requests[1] {
				t.Fatal("retry reused request ID")
			}
			peer.mu.Lock()
			writes := peer.writes
			peer.mu.Unlock()
			targetRun(t, a, b.id, "push", false, "again")
			peer.mu.Lock()
			defer peer.mu.Unlock()
			if peer.writes != writes {
				t.Fatal("duplicate asset transfer")
			}
			expectedWrites := (len(data) + (1 << 20) - 1) / (1 << 20)
			if interrupt {
				expectedWrites++
			}
			if peer.writes != expectedWrites {
				t.Fatalf("writes=%d expected=%d; resume resent accepted bytes", peer.writes, expectedWrites)
			}
			file, descriptor, e := destination.OpenAsset(background, asset.AssetId)
			require(t, e)
			defer file.Close()
			actual, e := io.ReadAll(file)
			require(t, e)
			validate(t, "Asset", descriptor)
			if !bytes.Equal(data, actual) {
				t.Fatal("bytes changed")
			}
		})
	}
}

type gatedJobs struct {
	*jobs.Service
	entered chan struct{}
	release chan struct{}
}

func (g gatedJobs) Start(id string, r jobs.Runner) error {
	return g.Service.Start(id, runnerFunc(func(ctx context.Context, h jobs.JobHandle) error { close(g.entered); <-g.release; return r.Run(ctx, h) }))
}
func TestOwnerProposalCancellation(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	tr := fixtureTrack("original")
	seed(t, a, storage.Tracks, tr.Id, tr)
	g := gatedJobs{a.jobs, make(chan struct{}), make(chan struct{})}
	a.service.options.Jobs = g
	replacement := tr
	replacement.Title = "edited"
	q := proposal(t, replacement, a.id, tr.Revision)
	j, e := a.service.ProposeSyncMutation(background, device(b.id, "before"), q)
	require(t, e)
	<-g.entered
	cancelled, e := a.jobs.Cancel(background, apicore.LocalPrincipal(), j.JobId)
	require(t, e)
	validate(t, "Job", cancelled)
	close(g.release)
	a.jobs.Close()
	got, _ := getTrack(t, a, tr.Id)
	if got.Title != tr.Title {
		t.Fatal("cancelled mutation applied")
	}
	// A separate host verifies the post-application cancellation hook for P3-16.
	c, d := newHost(t, "dev_c"), newHost(t, "dev_d")
	pair(t, c, d)
	seed(t, c, storage.Tracks, tr.Id, tr)
	j, e = c.service.ProposeSyncMutation(background, device(d.id, "after"), proposal(t, replacement, c.id, tr.Revision))
	require(t, e)
	j = waitJob(t, c, j.JobId)
	cancelled, e = c.service.CancelAppliedProposal(background, local("cancel-after"), j.JobId)
	require(t, e)
	validate(t, "Job", cancelled)
	if cancelled.Status != "succeeded" || cancelled.CancelOutcome == nil || *cancelled.CancelOutcome != "tooLate" {
		t.Fatal(cancelled)
	}
}

type recordingRepository struct {
	repository.Repository
	mu        sync.Mutex
	commits   []repository.CommitRequest
	conflicts int
}

func (r *recordingRepository) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.mu.Lock()
	r.commits = append(r.commits, q)
	conflict := r.conflicts > 0
	if conflict {
		r.conflicts--
	}
	r.mu.Unlock()
	if conflict {
		return repository.CommitResult{}, repository.ErrRevisionConflict
	}
	return r.Repository.Commit(ctx, q)
}
func TestAtomicSettingsAndAcceptance(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	record := &recordingRepository{Repository: a.repo}
	a.service.options.Repository = record
	p, e := a.service.GetSyncPolicy(background, local(""), api.GetSyncPolicyRequest{})
	require(t, e)
	record.conflicts = 2
	q := api.SetSyncPolicyRequest{Body: api.SyncPolicySet{ExpectedRevision: p.Revision, PeerIds: []string{b.id}, Direction: "both", CatalogueOnly: true, Encoding: api.DiscEncoding{Format: "flac"}}}
	p, e = a.service.SetSyncPolicy(background, local("set"), q)
	require(t, e)
	record.mu.Lock()
	commits := append([]repository.CommitRequest{}, record.commits...)
	record.mu.Unlock()
	if len(commits) != 3 {
		t.Fatal(len(commits))
	}
	last := commits[len(commits)-1]
	if len(last.Entities) != 1 || len(last.ChangeLog) != len(last.Entities) || len(last.Receipts) != 1 {
		t.Fatal(last)
	}
	for _, entity := range last.Entities {
		validate(t, storage.Schemas[entity.Collection], json.RawMessage(entity.Value))
	}
	_, e = a.service.SetSyncPolicy(background, local(""), q)
	code(t, e, "invalid_request")
	_, e = a.service.SetSyncPolicy(background, device(b.id, "remote"), q)
	code(t, e, "permission_denied")
	record.mu.Lock()
	record.commits = nil
	record.conflicts = 8
	record.mu.Unlock()
	q.Body.ExpectedRevision = p.Revision
	_, e = a.service.SetSyncPolicy(background, local("busy"), q)
	code(t, e, "resource_busy")
	record.mu.Lock()
	n := len(record.commits)
	record.mu.Unlock()
	if n != 8 {
		t.Fatal(n)
	}
	if strings.Contains(string(raw(last)), "private-token") {
		t.Fatal("secret stored")
	}
}

type fakeDownloader struct {
	h        *host
	mu       sync.Mutex
	calls    int
	requests []api.DownloadTracksRequest
	// unservable is a track whose audio the peer cannot serve: its child item fails and the child job
	// ends partiallySucceeded, as mediadownloads does for a per-track failure.
	unservable string
}

func (d *fakeDownloader) DownloadTracks(ctx context.Context, c application.Caller, q api.DownloadTracksRequest) (api.Job, error) {
	d.mu.Lock()
	d.calls++
	d.requests = append(d.requests, q)
	d.mu.Unlock()
	if q.Body.TargetDeviceId != d.h.id || q.Body.Pin {
		return api.Job{}, apicore.InvalidRequest()
	}
	c.Principal.DeviceID = d.h.id
	j, e := d.h.jobs.Accept(ctx, jobs.AcceptRequest{OperationID: "downloadTracks", Owner: c.Principal, ResultKind: "downloadResult"})
	if e != nil {
		return j, e
	}
	e = d.h.jobs.Start(j.JobId, runnerFunc(func(ctx context.Context, h jobs.JobHandle) error {
		snap, e := d.h.repo.Snapshot(ctx)
		if e != nil {
			return e
		}
		q2 := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		failed := false
		for i, id := range q.Body.TrackIds {
			if _, ok := snap.Get(storage.Tracks, id); !ok {
				snap.Close()
				return apicore.NotFound()
			}
			if id == d.unservable {
				failed = true
				page := api.JobItemPage{Items: []api.JobItem{{ItemId: fmt.Sprintf("transfer_%020d", i), Status: "failed", Error: &api.ApiError{Code: "dependency_unavailable", Message: "dependency unavailable"}}}, Revision: "1", SnapshotCursor: "1"}
				put(&q2, storage.JobItems, fmt.Sprintf("%s/%020d", j.JobId, i), page)
				continue
			}
			put(&q2, storage.FileLocators, id, api.FileLocator{Path: "/private/fixture/" + id})
		}
		snap.Close()
		if _, e = d.h.repo.Commit(ctx, q2); e != nil {
			return e
		}
		if failed {
			return h.Finish(ctx, "partiallySucceeded", nil)
		}
		return nil
	}))
	return j, e
}
func TestPullDownloadsImportedReplica(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	seed(t, b, storage.Tracks, "remote", fixtureTrack("remote"))
	downloader := &fakeDownloader{h: a}
	a.service.options.Downloader = downloader
	j := targetRun(t, a, b.id, "pull", false, "download")
	if j.Status != "succeeded" {
		t.Fatal(j)
	}
	downloader.mu.Lock()
	count := downloader.calls
	requests := append([]api.DownloadTracksRequest{}, downloader.requests...)
	downloader.mu.Unlock()
	if count != 1 {
		t.Fatalf("child downloads=%d", count)
	}
	for _, r := range requests {
		validate(t, "DownloadTracksRequest", r)
	}
	targetRun(t, a, b.id, "pull", false, "again")
	downloader.mu.Lock()
	defer downloader.mu.Unlock()
	if downloader.calls != count {
		t.Fatal("download repeated")
	}
}

func TestCatalogueBeforeMedia(t *testing.T) {
	for _, catalogue := range []bool{false, true} {
		t.Run(map[bool]string{false: "download", true: "catalogueOnly"}[catalogue], func(t *testing.T) {
			a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
			pair(t, a, b)
			tr := assetTrack(t, "catalogue", "asset_absent")
			seed(t, b, storage.Tracks, tr.Id, tr)
			j := targetRun(t, a, b.id, "pull", catalogue, "catalogue")
			if j.Status != "succeeded" {
				t.Fatal(string(raw(j)))
			}
			got, ok := getTrack(t, a, tr.Id)
			if !ok || trackAsset(got) != trackAsset(tr) {
				t.Fatal("catalogue replica missing")
			}
			d := a.service.options.Downloader.(*fakeDownloader)
			d.mu.Lock()
			calls := d.calls
			d.mu.Unlock()
			want := 0
			if !catalogue {
				want++
			}
			if calls != want {
				t.Fatalf("downloads=%d want=%d", calls, want)
			}
		})
	}
}

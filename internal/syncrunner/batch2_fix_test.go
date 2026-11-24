package syncrunner

import (
	"context"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// F438: cancellation of the parent run must not be converted into permanent
// per-track rejections.
func TestRecordUnservableKeepsCancellation(t *testing.T) {
	s := &Service{}
	ctx, cancel := context.WithCancel(background)
	cancel()
	cause := apicore.Cancelled()
	archive := &TransferArchive{}
	if e := recordUnservable(ctx, s, "child", []string{"t1"}, archive, cause); e != cause {
		t.Fatalf("got %v, want the cancellation cause", e)
	}
	if len(archive.Rejected) != 0 {
		t.Fatalf("cancellation recorded rejections: %v", archive.Rejected)
	}
}

// F440: an asset record without a cache entry (and no file locator) does not
// prove local audio; the track must still be downloaded.
func TestDownloadReplicasFetchesAssetWithoutCacheEntry(t *testing.T) {
	h := newHost(t, "dev_a")
	tr := fixtureTrack("remote1")
	tr.Availability.AssetId = ptr("ast_remote1")
	seed(t, h, storage.Tracks, "remote1", tr)
	seed(t, h, storage.Assets, "ast_remote1", api.Asset{AssetId: "ast_remote1", Sha256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ByteSize: "3", ContentType: "audio/flac"})
	downloader := &fakeDownloader{h: h}
	h.service.options.Downloader = downloader
	archive := &TransferArchive{}
	if e := h.service.downloadReplicas(background, []string{"remote1"}, archive); e != nil {
		t.Fatal(e)
	}
	if downloader.calls != 1 || len(downloader.requests) != 1 || len(downloader.requests[0].Body.TrackIds) != 1 || downloader.requests[0].Body.TrackIds[0] != "remote1" {
		t.Fatalf("downloader calls=%d requests=%+v", downloader.calls, downloader.requests)
	}
}

type flakyStartJobs struct {
	inner     *jobs.Service
	failStart bool
	started   []string
}

func (f *flakyStartJobs) AcceptInCommit(ctx context.Context, r jobs.AcceptRequest, x jobs.CommitExtras) (api.Job, error) {
	return f.inner.AcceptInCommit(ctx, r, x)
}
func (f *flakyStartJobs) Start(id string, runner jobs.Runner) error {
	if f.failStart {
		return apicore.InternalError()
	}
	f.started = append(f.started, id)
	return f.inner.Start(id, runner)
}

// F441: when Start fails after the accept commit, replaying the same request
// must start the stranded job instead of returning it queued forever.
func TestAcceptReplayStartsStrandedJob(t *testing.T) {
	h := newHost(t, "dev_a")
	flaky := &flakyStartJobs{inner: h.jobs, failStart: true}
	h.service.options.Jobs = flaky
	c := local("req_accept_retry")
	check := func(repository.Snapshot, *repository.CommitRequest) error { return nil }
	runner := func(string) jobs.Runner {
		return runnerFunc(func(context.Context, jobs.JobHandle) error { return nil })
	}
	r := api.RunSyncRequest{}
	if _, e := h.service.accept(background, c, "runSync", r, nil, check, runner); e == nil {
		t.Fatal("first accept should surface the Start failure")
	}
	flaky.failStart = false
	j, e := h.service.accept(background, c, "runSync", r, nil, check, runner)
	if e != nil {
		t.Fatal(e)
	}
	if len(flaky.started) != 1 || flaky.started[0] != j.JobId {
		t.Fatalf("started=%v job=%s", flaky.started, j.JobId)
	}
}

package syncrunner

import (
	"testing"

	"ux-music-sidecar/internal/storage"
)

// A pull whose peer cannot serve one track's audio must not report a peer pause: the audio failure is
// recorded as a rejection of that track, and the run ends partiallySucceeded with no pauseReason.
func TestPullWithUnservableAudioRecordsRejectionNotPause(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	seed(t, b, storage.Tracks, "remote", fixtureTrack("remote"))
	a.service.options.Downloader = &fakeDownloader{h: a, unservable: "remote"}
	j := targetRun(t, a, b.id, "pull", false, "unservable-audio")
	run, err := j.Result.AsSyncRunResult()
	require(t, err)
	if run.PauseReason != nil {
		t.Fatalf("per-track audio failure reported as a pause: %s", *run.PauseReason)
	}
	if j.Status != "partiallySucceeded" {
		t.Fatal(j)
	}
	items := jobItems(t, a, j)
	if len(items) != 1 || items[0].Result == nil {
		t.Fatal("transfer item absent")
	}
	value, err := items[0].Result.AsSyncTransferItemResult()
	require(t, err)
	validate(t, "SyncTransferItemResult", value)
	if value.PauseReason != nil {
		t.Fatal(value)
	}
	if value.Rejected != 1 || value.Rejections == nil || len(*value.Rejections) != 1 {
		t.Fatal("unservable track missing from rejections", value)
	}
	if r := (*value.Rejections)[0]; r.EntityId != "remote" || r.Code != "dependency_unavailable" {
		t.Fatal(r)
	}
}

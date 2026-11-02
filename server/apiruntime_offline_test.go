package server

import (
	"context"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/playback"
)

func TestRuntimeOfflineAssetWiring(t *testing.T) {
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t)})
	seedHostTracks(t, r)
	resolver := runtimeOfflineAssets{resolver: runtimeMediaResolver{repo: r.repo, media: r.Media, host: r.hostDeviceID, clock: time.Now}}
	snapshot := playback.OfflineSnapshot{Session: api.PlaybackSession{TargetDeviceId: r.hostDeviceID}, Runtime: api.PlaybackRuntimeRecord{Processing: &api.PlaybackProcessing{Normalisation: true, TargetLufs: -14, Equaliser: api.Equaliser{Bands: []api.EqualiserBand{}}}}, Queue: api.PlaybackQueueRecord{Policy: api.QueuePolicy{Analysed: true}}}
	c := application.Caller{Principal: apicore.LocalPrincipal()}
	profile := api.EngineProfile{Kind: "iPhone", AcceptedProfiles: []string{"original"}, SupportedActions: []string{"play"}}
	entry, available, err := resolver.ResolveSnapshotAsset(context.Background(), c, "a", profile, snapshot)
	if err != nil || !available || entry.GainDb == nil || *entry.GainDb != 6 || entry.Processing.TargetLufs != -14 || entry.DownloadRequirement != "required" {
		t.Fatalf("entry=%+v available=%v err=%v", entry, available, err)
	}
	snapshot.Queue.Policy.Analysed = false
	entry, available, err = resolver.ResolveSnapshotAsset(context.Background(), c, "a", profile, snapshot)
	if err != nil || !available || entry.GainDb != nil {
		t.Fatalf("unanalysed gain=%v %v", entry.GainDb, err)
	}
	if r.Offline == nil || r.Facade.Limits().MaxOfflineBytes != "10737418240" {
		t.Fatal("offline not wired")
	}
}

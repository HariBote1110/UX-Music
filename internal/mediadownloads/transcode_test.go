package mediadownloads

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/media"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/transcode"
)

type profilePeer struct {
	*fakePeer
	profile string
}

func (p *profilePeer) ResolveProfile(ctx context.Context, dev, track, profile string) (api.MediaReady, error) {
	p.profile = profile
	r, e := p.fakePeer.Resolve(ctx, dev, track)
	r.Profile = profile
	r.RenditionId = profile
	r.ContentType = "audio/mp4"
	return r, e
}
func TestDownloadAACProfile(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	peer := &profilePeer{fakePeer: f.peer}
	f.s.o.Peers = peer
	profile := "aac_192"
	j, e := f.s.DownloadTracks(f.ctx, application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "aac"}, api.DownloadTracksRequest{Body: api.DownloadCreate{TrackIds: []string{"trk_remote"}, TargetDeviceId: "dev_host", Profile: &profile}})
	f.check(e)
	f.wait(j.JobId)
	if peer.profile != profile || f.items(j.JobId)[0].Status != "succeeded" {
		t.Fatal(peer.profile, f.items(j.JobId))
	}
}

func TestLocalAACUsesSharedCacheGuard(t *testing.T) {
	f := setup(t)
	f.seedLocal("trk_local")
	var runs atomic.Int32
	tr := transcode.New(transcode.Options{Repository: f.repo, Jobs: f.jobs, Blobs: f.blobs, CacheDir: t.TempDir(), Guard: f.s.WithLeaseGuard, Encode: func(ctx context.Context, in, out, p string) error {
		runs.Add(1)
		return os.WriteFile(out, []byte("AAC local bytes"), 0600)
	}})
	t.Cleanup(tr.Close)
	f.s.o.Transcoder = tr
	profile := "aac_256"
	for _, request := range []string{"first", "cached"} {
		j, e := f.s.DownloadTracks(f.ctx, application.Caller{Principal: apicore.LocalPrincipal(), RequestID: request}, api.DownloadTracksRequest{Body: api.DownloadCreate{TrackIds: []string{"trk_local"}, TargetDeviceId: "dev_host", Profile: &profile}})
		f.check(e)
		f.wait(j.JobId)
		if f.items(j.JobId)[0].Status != "succeeded" {
			t.Fatal(f.items(j.JobId))
		}
	}
	if runs.Load() != 1 {
		t.Fatal(runs.Load())
	}
}

func TestEvictOriginalKeepsAACSourceDescriptor(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	f.download([]string{"trk_remote"})
	source := f.asset()
	f.changePolicy(func(p *api.CachePolicy) { p.EvictionPolicy = "lru" })
	tr := transcode.New(transcode.Options{Repository: f.repo, Jobs: f.jobs, Blobs: f.blobs, Clock: func() time.Time { return f.s.o.Clock().Add(time.Hour) }, CacheDir: t.TempDir(), Encode: func(ctx context.Context, in, out, p string) error {
		return os.WriteFile(out, []byte("AAC kept after original eviction"), 0600)
	}})
	t.Cleanup(tr.Close)
	owner := apicore.LocalPrincipal()
	owner.DeviceID = "dev_host"
	_, e := tr.Ensure(f.ctx, owner, source, "aac_192", func(ctx context.Context) (io.ReadSeekCloser, error) { return f.blobs.OpenBlob(ctx, source.Sha256) })
	f.check(e)
	f.s.o.FreeSpace = func(ctx context.Context) (int64, error) {
		if _, e := f.blobs.BlobPath(ctx, source.Sha256); e != nil {
			return f.free + 1, nil
		}
		return f.free, nil
	}
	snap, e := f.repo.Snapshot(f.ctx)
	f.check(e)
	rev := snap.Revision()
	snap.Close()
	f.c.RequestID = "evict-original"
	j, e := f.s.EvictCache(f.ctx, f.c, api.EvictCacheRequest{Body: api.CacheEviction{ExpectedRevision: rev, TargetFreeBytes: fmt.Sprint(f.free + 1)}})
	f.check(e)
	f.wait(j.JobId)
	resolver := media.New(media.Options{Repository: f.repo, Blobs: f.blobs, Transcoder: tr})
	var ref api.MediaResource
	ref.FromTrackMediaRef(api.TrackMediaRef{Kind: "track", TrackId: "trk_remote"})
	result, e := resolver.ResolveMedia(f.ctx, application.Caller{Principal: apicore.DevicePrincipal("dev_host", apicore.DefaultDeviceGrant())}, api.ResolveMediaRequest{Body: api.MediaResolve{Resource: ref, AcceptedProfiles: []string{"aac_192"}, Purpose: "playback"}})
	f.check(e)
	ready, _ := result.AsMediaReady()
	if ready.Kind != "ready" {
		t.Fatal("AAC lost its source descriptor", result)
	}
	resolver.RevokeSubject(ready.Lease.SubjectDeviceId)
}

func TestRenditionEvictionCountsTrackOnce(t *testing.T) {
	f := setup(t)
	f.seedReplica("trk_remote")
	f.s.o.Peers = &profilePeer{fakePeer: f.peer}
	profile := "aac_128"
	j, e := f.s.DownloadTracks(f.ctx, f.c, api.DownloadTracksRequest{Body: api.DownloadCreate{TrackIds: []string{"trk_remote"}, TargetDeviceId: "dev_host", Profile: &profile}})
	f.check(e)
	f.wait(j.JobId)
	f.put(storage.TrackStatistics, "trk_remote", api.TrackStatistics{PlayCount: "3"})
	victims, e := (&evictionRunner{s: f.s}).victims(f.ctx)
	f.check(e)
	if len(victims) != 1 || victims[0].plays != 3 {
		t.Fatalf("victims=%+v", victims)
	}
}

// resolvePeer must refuse a nil Peers instead of panicking on the
// "original" fallthrough.
func TestResolvePeerWithoutPeers(t *testing.T) {
	s := &Service{}
	_, e := s.resolvePeer(context.Background(), "dev", "trk", "original")
	var apiErr *apicore.APIError
	if !errors.As(e, &apiErr) || apiErr.Code != "dependency_unavailable" {
		t.Fatalf("nil peers: %v", e)
	}
}

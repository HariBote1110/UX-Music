package syncrunner

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/media"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/transcode"
	"ux-music-sidecar/internal/uploadservice"
)

func TestPushAppliesAACEncoding(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	source := uploader(t, a)
	destBlobs := uploadservice.NewFileBlobStore(t.TempDir())
	dest := uploadservice.New(uploadservice.Options{Repository: b.repo, Store: destBlobs, HostDeviceID: func() string { return b.id }})
	original := putAsset(t, source, []byte("original audio"))
	tr := assetTrack(t, "encoded", original.AssetId)
	seed(t, a, storage.Tracks, tr.Id, tr)
	data := []byte("encoded AAC data")
	cache := transcode.New(transcode.Options{Repository: a.repo, Jobs: a.jobs, Blobs: uploadservice.NewFileBlobStore(t.TempDir()), CacheDir: t.TempDir(), Encode: func(ctx context.Context, in, out, p string) error {
		if p != "aac_192" {
			t.Error(p)
		}
		return os.WriteFile(out, data, 0600)
	}})
	t.Cleanup(cache.Close)
	a.service.options.Transcoder = cache
	a.service.options.Uploader = source
	a.service.options.Peers = &assetPeer{fakePeer: a.peer, uploads: dest}
	bitrate := 192
	j, e := a.service.RunSync(background, local("aac-push"), api.RunSyncRequest{Body: api.SyncRunCreate{PeerIds: []string{b.id}, Direction: "push", Encoding: api.DiscEncoding{Format: "aac", BitrateKbps: &bitrate}}})
	require(t, e)
	j = waitJob(t, a, j.JobId)
	if j.Status != "succeeded" {
		archive, _ := a.service.TransferArchive(background, apicore.LocalPrincipal(), j.JobId)
		t.Fatalf("job=%+v result=%s archive=%+v", j, raw(j.Result), archive)
	}
	got, ok := getTrack(t, b, tr.Id)
	if !ok || got.Availability.AssetId == nil {
		t.Fatal(got)
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(data))
	if *got.Availability.AssetId != original.AssetId {
		t.Fatal("canonical catalogue was changed", got.Availability)
	}
	file, asset, e := dest.OpenAsset(context.Background(), "ast_"+sum[:32])
	require(t, e)
	file.Close()
	if asset.Sha256 != sum {
		t.Fatal(asset)
	}
	receiving := transcode.New(transcode.Options{Repository: b.repo, Jobs: b.jobs, Blobs: destBlobs, CacheDir: t.TempDir(), Encode: func(context.Context, string, string, string) error {
		t.Error("cached upload was re-encoded")
		return apicore.InternalError()
	}})
	t.Cleanup(receiving.Close)
	resolver := media.New(media.Options{Repository: b.repo, Blobs: destBlobs, Transcoder: receiving})
	var ref api.MediaResource
	ref.FromTrackMediaRef(api.TrackMediaRef{Kind: "track", TrackId: tr.Id})
	result, e := resolver.ResolveMedia(background, application.Caller{Principal: apicore.LocalPrincipal()}, api.ResolveMediaRequest{Body: api.MediaResolve{Resource: ref, AcceptedProfiles: []string{"aac_192"}, Purpose: "playback"}})
	require(t, e)
	ready, _ := result.AsMediaReady()
	if ready.Kind != "ready" || ready.AssetId != original.AssetId || ready.Sha256 != sum {
		t.Fatal(ready)
	}
	resolver.RevokeSubject(ready.Lease.SubjectDeviceId)
}

func TestPushLocalFileWithoutAsset(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	path := filepath.Join(t.TempDir(), "source.flac")
	require(t, os.WriteFile(path, []byte("local source"), 0600))
	tr := fixtureTrack("local_file")
	seed(t, a, storage.Tracks, tr.Id, tr)
	seed(t, a, storage.FileLocators, tr.Id, api.FileLocator{Path: path})
	destBlobs := uploadservice.NewFileBlobStore(t.TempDir())
	dest := uploadservice.New(uploadservice.Options{Repository: b.repo, Store: destBlobs, HostDeviceID: func() string { return b.id }})
	cache := transcode.New(transcode.Options{Repository: a.repo, Jobs: a.jobs, Blobs: uploadservice.NewFileBlobStore(t.TempDir()), CacheDir: t.TempDir(), Encode: func(ctx context.Context, in, out, p string) error {
		return os.WriteFile(out, []byte("local AAC"), 0600)
	}})
	t.Cleanup(cache.Close)
	a.service.options.Transcoder = cache
	a.service.options.Uploader = uploader(t, a)
	a.service.options.Peers = &assetPeer{fakePeer: a.peer, uploads: dest}
	bitrate := 128
	j, e := a.service.RunSync(background, local("local-aac"), api.RunSyncRequest{Body: api.SyncRunCreate{PeerIds: []string{b.id}, Direction: "push", Encoding: api.DiscEncoding{Format: "aac", BitrateKbps: &bitrate}}})
	require(t, e)
	j = waitJob(t, a, j.JobId)
	if j.Status != "succeeded" {
		t.Fatal(j)
	}
	receiving := transcode.New(transcode.Options{Repository: b.repo, Jobs: b.jobs, Blobs: destBlobs, CacheDir: t.TempDir()})
	t.Cleanup(receiving.Close)
	resolver := media.New(media.Options{Repository: b.repo, Blobs: destBlobs, Transcoder: receiving})
	var ref api.MediaResource
	ref.FromTrackMediaRef(api.TrackMediaRef{Kind: "track", TrackId: tr.Id})
	result, e := resolver.ResolveMedia(background, application.Caller{Principal: apicore.LocalPrincipal()}, api.ResolveMediaRequest{Body: api.MediaResolve{Resource: ref, AcceptedProfiles: []string{"aac_128"}, Purpose: "playback"}})
	require(t, e)
	ready, _ := result.AsMediaReady()
	if ready.Kind != "ready" {
		t.Fatal(result)
	}
	resolver.RevokeSubject(ready.Lease.SubjectDeviceId)
}

func TestPushDoesNotEncodeOfficialYouTube(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	tr := fixtureTrack("official")
	require(t, tr.Source.FromYouTubeTrackSource(api.YouTubeTrackSource{Kind: "youtube", VideoId: "dQw4w9WgXcQ", CanonicalUrl: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", Playback: "officialEmbed", PresentationHint: "video"}))
	seed(t, a, storage.Tracks, tr.Id, tr)
	path := filepath.Join(t.TempDir(), "cached.flac")
	require(t, os.WriteFile(path, []byte("local auxiliary file"), 0600))
	seed(t, a, storage.FileLocators, tr.Id, api.FileLocator{Path: path})
	peer := &assetPeer{fakePeer: a.peer, uploads: uploader(t, b)}
	a.service.options.Uploader = uploader(t, a)
	a.service.options.Peers = peer
	j := targetRun(t, a, b.id, "push", false, "official")
	if j.Status != "succeeded" {
		t.Fatal(j)
	}
	peer.mu.Lock()
	defer peer.mu.Unlock()
	if peer.creates != 0 {
		t.Fatal("official media was uploaded", peer.creates)
	}
}

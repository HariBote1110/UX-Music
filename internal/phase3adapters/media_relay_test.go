package phase3adapters

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/relayservice"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func put(t *testing.T, c *Composition, col, id string, value any) {
	t.Helper()
	b := encoded(value)
	if _, err := c.options.Repository.Commit(context.Background(), repository.CommitRequest{Entities: []repository.EntityChange{{Collection: col, ID: id, Value: b}}, ChangeLog: []repository.ChangeLogEntry{{Collection: col, ID: id, Value: b}}}); err != nil {
		t.Fatal(err)
	}
}
func cacheAsset(t *testing.T, c *Composition) api.Asset {
	t.Helper()
	ctx := context.Background()
	data := []byte("composition audio bytes")
	hash := hashBytes(data)
	ref, err := c.blobs.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.blobs.Append(ctx, ref, 0, bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	if err = c.blobs.Promote(ctx, ref, hash); err != nil {
		t.Fatal(err)
	}
	a := api.Asset{AssetId: "ast_" + hash[:32], Sha256: hash, ByteSize: strconv.Itoa(len(data)), ContentType: "audio/flac"}
	put(t, c, storage.Assets, a.AssetId, a)
	put(t, c, storage.CacheEntries, a.AssetId, api.CacheEntryRecord{AssetId: a.AssetId, ByteSize: a.ByteSize, State: "ready", LastAccessedAt: time.Unix(1, 0)})
	put(t, c, storage.Tracks, "track_test", json.RawMessage(`{"id":"track_test","title":"test","source":{"kind":"file","assetId":"`+a.AssetId+`"},"statistics":{"playCount":"0"}}`))
	return a
}
func resolveAsset(t *testing.T, c *Composition, a api.Asset, caller application.Caller) api.MediaReady {
	t.Helper()
	var resource api.MediaResource
	if err := resource.FromAssetRef(api.AssetRef{Kind: "asset", AssetId: a.AssetId}); err != nil {
		t.Fatal(err)
	}
	result, err := c.mediaPort.ResolveMedia(context.Background(), caller, api.ResolveMediaRequest{Body: api.MediaResolve{Resource: resource, AcceptedProfiles: []string{"original"}, Purpose: "download"}})
	if err != nil {
		t.Fatal(err)
	}
	ready, err := result.AsMediaReady()
	if err != nil || ready.Kind != "ready" {
		t.Fatalf("not ready: %+v %v", ready, err)
	}
	return ready
}
func caller() application.Caller {
	p := apicore.DevicePrincipal("dev_receiver", apicore.DefaultDeviceGrant())
	p.CredentialGeneration = "1"
	return application.Caller{Principal: p, RequestID: "media-test"}
}
func TestMediaHooksWired(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	a := cacheAsset(t, c)
	principal := caller()
	ready := resolveAsset(t, c, a, principal)
	if !c.downloadOptions.Leases.ActiveLease(a.AssetId) {
		t.Fatal("download service cannot see media lease")
	}
	m := c.current().Media
	u, err := url.Parse(ready.Lease.Url)
	if err != nil {
		t.Fatal(err)
	}
	secret := u.Query().Get("lease")
	req := &apicore.Request{OperationID: "readMedia", Principal: principal.Principal, Input: encoded(api.ReadMediaRequest{Path: api.ReadMediaPath{Id: a.AssetId, RenditionId: ready.RenditionId}, Query: &api.ReadMediaQuery{Lease: &secret}})}
	opened, err := m.Open(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.Copy(io.Discard, opened.Content); err != nil {
		t.Fatal(err)
	}
	opened.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		snap, err := c.options.Repository.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		entry, err := read[api.CacheEntryRecord](snap, storage.CacheEntries, a.AssetId)
		snap.Close()
		if err != nil {
			t.Fatal(err)
		}
		if entry.LastAccessedAt.After(time.Unix(1, 0)) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("local read did not touch cache")
		}
		time.Sleep(time.Millisecond)
	}
	snap, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rev := snap.Revision()
	snap.Close()
	j, err := c.downloads.EvictCache(ctx, application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "eviction"}, api.EvictCacheRequest{Body: api.CacheEviction{ExpectedRevision: rev, TargetFreeBytes: "1", TrackIds: ptr([]string{"track_test"})}})
	if err != nil {
		t.Fatal(err)
	}
	done := waitJob(t, c, j.JobId)
	if done.Status != "succeeded" {
		t.Fatalf("evict job: %+v", done)
	}
	if _, err = c.blobs.StatBlob(ctx, a.Sha256); err != nil {
		t.Fatal("leased blob was evicted")
	}
	m.RevokeSubject(principal.Principal.DeviceID)
}
func ptr[T any](v T) *T { return &v }
func waitJob(t *testing.T, c *Composition, id string) api.Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		j, err := c.options.Jobs.Get(context.Background(), apicore.LocalPrincipal(), id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status != "queued" && j.Status != "running" {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatal("job did not finish")
		}
		time.Sleep(time.Millisecond)
	}
}

type playbackFake struct{ application.PlaybackService }

func (playbackFake) GetPlaybackSession(context.Context, application.Caller, api.GetPlaybackSessionRequest) (api.PlaybackSession, error) {
	return api.PlaybackSession{State: "open"}, nil
}

type pcmFake struct {
	once sync.Once
	done chan struct{}
}

func (p *pcmFake) Read([]byte) (int, error) { <-p.done; return 0, io.EOF }
func (p *pcmFake) Close() error             { p.once.Do(func() { close(p.done) }); return nil }
func (*pcmFake) Format() relayservice.PCMFormat {
	return relayservice.PCMFormat{SampleRate: 44100, Channels: 2}
}

type tapFake struct{}

func (tapFake) Open(context.Context, string) (relayservice.PCMSource, error) {
	return &pcmFake{done: make(chan struct{})}, nil
}

type framesFake struct {
	once sync.Once
	done chan struct{}
}

func (f *framesFake) Next(ctx context.Context) ([]byte, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-f.done:
		return nil, io.EOF
	}
}
func (f *framesFake) Close() error { f.once.Do(func() { close(f.done) }); return nil }

type encoderFake struct{}

func (encoderFake) Open(context.Context, relayservice.PCMSource) (apihttp.FrameReader, error) {
	return &framesFake{done: make(chan struct{})}, nil
}
func TestRelayAndRevokeHooks(t *testing.T) {
	var sessionClosed func(string)
	var sourceChanged func(string)
	detached := 0
	c := fixtureRuntime(t, Runtime{Playback: playbackFake{}, OnSessionClosed: func(callback func(string)) func() { sessionClosed = callback; return func() { detached++ } }, OnSourceChanged: func(callback func(string)) func() { sourceChanged = callback; return func() { detached++ } }})
	c.relay = relayservice.New(relayservice.Options{Repository: c.options.Repository, Sessions: lateSessions{c}, Devices: pairedDevices{c}, HostAudio: tapFake{}, Encoder: encoderFake{}})
	defer c.relay.Close()
	principal := caller()
	put(t, c, storage.Credentials, principal.Principal.DeviceID, api.CredentialRecord{DeviceId: principal.Principal.DeviceID, CredentialGeneration: "1", ExpiresAt: time.Now().Add(time.Hour)})
	put(t, c, storage.Devices, principal.Principal.DeviceID, api.Device{DeviceId: principal.Principal.DeviceID, CredentialExpiresAt: time.Now().Add(time.Hour)})
	a := cacheAsset(t, c)
	for _, trigger := range []string{"session", "source", "revoke", "rotation"} {
		local := application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "relay-" + trigger}
		q := api.CreateRelayRequest{Body: api.RelayCreate{SessionId: "session_" + trigger, PrimaryReceiverDeviceId: principal.Principal.DeviceID, Source: "hostAudio"}}
		relay, err := c.relay.CreateRelay(context.Background(), local, q)
		if err != nil {
			t.Fatal(err)
		}
		resolveAsset(t, c, a, principal)
		switch trigger {
		case "session":
			sessionClosed(q.Body.SessionId)
		case "source":
			sourceChanged(q.Body.SessionId)
		case "revoke":
			in := api.RevokeDeviceRequest{Path: api.RevokeDevicePath{Id: principal.Principal.DeviceID}, Body: api.DeviceIdRequest{Id: principal.Principal.DeviceID}}
			_, err = c.pairingPort.RevokeDevice(context.Background(), local, in)
			if err != nil {
				t.Fatal(err)
			}
			if c.current().Media.ActiveLease(a.AssetId) {
				t.Fatal("revoked media lease remains active")
			}
		case "rotation":
			c.RevokeGeneration(principal.Principal.DeviceID, "1")
		}
		list, err := c.relay.ListRelays(context.Background(), local, api.ListRelaysRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range list.Items {
			if item.RelayId == relay.RelayId && trigger == "session" && item.State != "stopped" {
				t.Fatal("relay not stopped", trigger, item.State)
			}
		}
		if trigger == "revoke" || trigger == "rotation" {
			u, _ := url.Parse(relay.Lease.Url)
			secret := u.Query().Get("lease")
			request := &apicore.Request{OperationID: "readRelay", Principal: principal.Principal, Input: encoded(api.ReadRelayRequest{Path: api.ReadRelayPath{Id: relay.RelayId}, Query: &api.ReadRelayQuery{Lease: &secret}})}
			if _, err := c.relay.VerifyLease(context.Background(), secret, request); err == nil {
				t.Fatal("revoked relay lease remains usable")
			}
		}
		if trigger == "source" {
			sessionClosed(q.Body.SessionId)
		}
		if trigger == "revoke" {
			put(t, c, storage.Credentials, principal.Principal.DeviceID, api.CredentialRecord{DeviceId: principal.Principal.DeviceID, CredentialGeneration: "1", ExpiresAt: time.Now().Add(time.Hour)})
			put(t, c, storage.Devices, principal.Principal.DeviceID, api.Device{DeviceId: principal.Principal.DeviceID, CredentialExpiresAt: time.Now().Add(time.Hour)})
		}
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if detached != 2 {
		t.Fatal("hook registrars not detached", detached)
	}
}

var _ jobs.Notifier = runnerJobs{}

func TestArtworkUsesSharedBlobs(t *testing.T) {
	c := fixture(t)
	data := []byte("artwork bytes")
	hash := hashBytes(data)
	id := "art_" + hash[:32]
	asset := api.Asset{AssetId: "ast_" + hash[:32], Sha256: hash, ByteSize: strconv.Itoa(len(data)), ContentType: "image/png"}
	store := artworkStore{c}
	if err := store.Put(context.Background(), id, data); err != nil {
		t.Fatal(err)
	}
	put(t, c, storage.Assets, asset.AssetId, asset)
	got, err := store.Get(context.Background(), id)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("artwork read: %q %v", got, err)
	}
	if _, err = c.blobs.StatBlob(context.Background(), hash); err != nil {
		t.Fatal("artwork bypassed shared blob store")
	}
	resolveAsset(t, c, asset, caller())
	c.current().Media.RevokeSubject(caller().Principal.DeviceID)
}

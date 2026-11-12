package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/events"
	"ux-music-sidecar/internal/media"
	"ux-music-sidecar/internal/offline"
	"ux-music-sidecar/internal/playback"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func runtimeRead[T any](s repository.Snapshot, collection, id string) (T, error) {
	var v T
	raw, ok := s.Get(collection, id)
	if err := s.Err(); err != nil {
		return v, err
	}
	if !ok {
		return v, apicore.NotFound()
	}
	return v, json.Unmarshal(raw, &v)
}

// Core reports have already committed the acknowledgement or fencing before
// Drop calls Broker.Ack. This store must never perform a second commit.
type committedDirectiveAck struct{}

func (committedDirectiveAck) Ack(context.Context, apicore.Principal, api.PlaybackDirective) error {
	return nil
}

type runtimeDirectives struct {
	repo   repository.Repository
	broker *events.Broker
}

func (s runtimeDirectives) Publish(ctx context.Context, directives []api.PlaybackDirective) error {
	snap, err := s.repo.Snapshot(ctx)
	if err != nil {
		return err
	}
	defer snap.Close()
	pending := map[string]bool{}
	for _, d := range s.broker.PendingDirectives("") {
		pending[d.DirectiveId] = true
	}
	for _, d := range directives {
		if pending[d.DirectiveId] {
			continue
		}
		session, err := runtimeRead[api.PlaybackSession](snap, storage.PlaybackSessions, d.SessionId)
		if err != nil {
			return err
		}
		topic := "engine"
		revision := session.Revision
		var payload api.EventPayload
		if err = payload.FromPlaybackDirective(d); err != nil {
			return err
		}
		envelope := events.Envelope{ResourceID: d.SessionId, EventEnvelope: api.EventEnvelope{Kind: "engine.directive", Topic: &topic, Lane: events.Directive, Revision: &revision, Payload: payload}}
		// Enqueue depends on a repository revision; the wire revision is the session's.
		if err = s.broker.Enqueue(ctx, snap.Revision(), envelope); err != nil {
			return err
		}
	}
	return snap.Err()
}
func (s runtimeDirectives) Drop(ctx context.Context, ids []api.DirectiveId) error {
	for _, id := range ids {
		if err := s.broker.Ack(ctx, apicore.LocalPrincipal(), id); err != nil {
			var e *apicore.APIError
			if !errors.As(err, &e) || e.Code != "not_found" {
				return err
			}
		}
	}
	return nil
}

type runtimePlaybackEvents struct{ broker *events.Broker }

func (s runtimePlaybackEvents) Invalidate(ctx context.Context, changes []playback.Invalidation) error {
	for _, change := range changes {
		topic, revision, requestID := change.Topic, change.Revision, change.RequestID
		if err := s.broker.Publish(ctx, events.Envelope{ResourceID: change.ResourceID, EventEnvelope: api.EventEnvelope{Kind: change.Kind, Topic: &topic, Lane: events.Invalidation, Revision: &revision, CausationId: &requestID, Payload: change.Payload, OccurredAt: change.OccurredAt}}); err != nil {
			return err
		}
	}
	return nil
}

// Track lease subjects so shutdown also cancels leases issued to injected
// credentials. Service has no Close port at this phase.
type runtimeMedia struct {
	*media.Service
	mu       sync.Mutex
	subjects map[string]bool
	closed   bool
	host     string
}

func (s *runtimeMedia) ResolveMedia(ctx context.Context, c application.Caller, in api.ResolveMediaRequest) (api.MediaResolution, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return api.MediaResolution{}, apicore.Cancelled()
	}
	subject := c.Principal.DeviceID
	if c.Principal.Kind == apicore.Local {
		subject = s.host
	}
	s.subjects[subject] = true
	return s.Service.ResolveMedia(ctx, c, in)
}
func (s *runtimeMedia) RevokeSubject(deviceID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Service.RevokeSubject(deviceID)
}
func (s *runtimeMedia) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for subject := range s.subjects {
		s.Service.RevokeSubject(subject)
	}
}

type runtimeMediaResolver struct {
	repo  repository.Repository
	media application.MediaService
	host  string
	clock func() time.Time
}

func (s runtimeMediaResolver) Resolve(ctx context.Context, c application.Caller, track api.TrackId, target api.DeviceId, profile api.EngineProfile) (api.MediaResolution, error) {
	if target == s.host {
		c.Principal = apicore.LocalPrincipal()
		c.Principal.DeviceID = target
	} else {
		snap, err := s.repo.Snapshot(ctx)
		if err != nil {
			return api.MediaResolution{}, err
		}
		record, err := runtimeRead[api.CredentialRecord](snap, storage.Credentials, target)
		_ = snap.Close()
		if err != nil {
			return api.MediaResolution{}, err
		}
		if record.RevokedAt != nil || record.NeedsPairing {
			return api.MediaResolution{}, apicore.Unauthenticated()
		}
		if !s.clock().Before(record.ExpiresAt) {
			return api.MediaResolution{}, apicore.CredentialExpired()
		}
		scopes := apicore.ScopeSet{}
		for _, scope := range record.Scopes {
			scopes[string(scope)] = struct{}{}
		}
		c.Principal = apicore.DevicePrincipal(target, scopes)
		c.Principal.CredentialGeneration = record.CredentialGeneration
	}
	var resource api.MediaResource
	if err := resource.FromTrackMediaRef(api.TrackMediaRef{Kind: "track", TrackId: track}); err != nil {
		return api.MediaResolution{}, err
	}
	return s.media.ResolveMedia(ctx, c, api.ResolveMediaRequest{Body: api.MediaResolve{Resource: resource, AcceptedProfiles: profile.AcceptedProfiles, Purpose: "playback"}})
}

type runtimeLoudness struct{ repo repository.Repository }

func (s runtimeLoudness) IntegratedLoudness(ctx context.Context, track api.TrackId) (float64, bool, error) {
	snap, err := s.repo.Snapshot(ctx)
	if err != nil {
		return 0, false, err
	}
	defer snap.Close()
	if value, err := runtimeRead[api.Track](snap, storage.Tracks, track); err == nil && value.Loudness != nil {
		for _, measurement := range *value.Loudness {
			if measurement.Metric == "integratedLufs" {
				return measurement.Value, true, nil
			}
		}
	}
	locator, err := runtimeRead[api.FileLocator](snap, storage.FileLocators, track)
	if err != nil {
		var e *apicore.APIError
		if errors.As(err, &e) && e.Code == "not_found" {
			return 0, false, nil
		}
		return 0, false, err
	}
	raw, ok := snap.Get(storage.Legacy, "loudness")
	if err = snap.Err(); err != nil {
		return 0, false, err
	}
	if !ok {
		return 0, false, nil
	}
	var values map[string]any
	if err = json.Unmarshal(raw, &values); err != nil {
		return 0, false, err
	}
	for _, path := range loudnessPathCandidates(locator.Path) {
		if v, _, _, ok := extractLoudnessEntry(values[path]); ok {
			return v, true, nil
		}
	}
	return 0, false, nil
}
func (r *APIRuntime) RevokeDevice(deviceID string) {
	r.Media.RevokeSubject(deviceID)
	r.Broker.Revoke(deviceID)
}
func (r *APIRuntime) readMedia(ctx context.Context, request *apicore.Request) (apicore.Result, error) {
	input, err := apicore.DecodeInput[api.ReadMediaRequest](request)
	if err != nil {
		return apicore.Result{}, apicore.InvalidRequest()
	}
	headers, err := r.Media.ReadMedia(ctx, application.Caller{Principal: request.Principal, RequestID: request.RequestID}, input)
	return apicore.Result{Status: 200, Body: headers}, err
}

// observeHostOutputs is the legacy watcher's hook. It commits host output
// changes so that outputs.changed is published for the abstract host output.
func (r *APIRuntime) observeHostOutputs(fingerprint, defaultName string) {
	err := r.Playback.ObserveHostOutputs(r.ctx, playback.HostOutputState{DeviceFingerprint: fingerprint, DefaultName: defaultName, Available: r.hostOutputAvailable()})
	if err != nil {
		fmt.Printf("[API] host output observation failed: %v\n", err)
	}
}

func (r *APIRuntime) wirePlayback(lifetime context.Context, o APIRuntimeOptions) error {
	r.hostDeviceID = r.composition.HostDeviceID()
	r.bootEpoch = "boot_" + uuid.NewString()
	r.Media = &runtimeMedia{Service: media.New(r.composition.MediaOptions(media.Options{Repository: r.repo, Clock: o.Clock, Transcoder: r.transcoder})), subjects: map[string]bool{}, host: r.hostDeviceID}
	r.hostOutputAvailable = func() bool { return !o.Headless && o.HostPlayer != nil }
	host := o.HostPlayer
	selectOutput := func(name string) error {
		if host == nil {
			return apicore.CapabilityUnavailable()
		}
		return selectHostOutput(host, name)
	}
	persistOutput := func(ctx context.Context, outputID string) error {
		return persistPreferredOutput(ctx, r.repo, outputID)
	}
	r.Playback = playback.New(playback.Options{Repository: r.repo, Clock: o.Clock, HostDeviceID: r.hostDeviceID, Collections: r.composition.CollectionResolver(), BootEpoch: r.bootEpoch, Media: runtimeMediaResolver{repo: r.repo, media: r.composition.Ports().Media, host: r.hostDeviceID, clock: o.Clock}, Directives: runtimeDirectives{repo: r.repo, broker: r.Broker}, Events: runtimePlaybackEvents{broker: r.Broker}, Loudness: runtimeLoudness{repo: r.repo}, HostOutputAvailable: r.hostOutputAvailable, HostOutputSelect: selectOutput, PersistPreferredOutput: persistOutput})
	r.Offline = offline.New(offline.Options{Repository: r.repo, Playback: r.Playback, Jobs: r.Jobs, Assets: runtimeOfflineAssets{resolver: runtimeMediaResolver{repo: r.repo, media: r.composition.Ports().Media, host: r.hostDeviceID, clock: o.Clock}}, MaxOfflineBytes: offline.DefaultMaxOfflineBytes, Clock: o.Clock, CredentialExpiry: func(device api.DeviceId) (time.Time, bool) {
		snap, err := r.repo.Snapshot(lifetime)
		if err != nil {
			return time.Time{}, false
		}
		defer snap.Close()
		record, err := runtimeRead[api.CredentialRecord](snap, storage.Credentials, device)
		return record.ExpiresAt, err == nil
	}})
	return r.Playback.Recover(lifetime)
}

// Plan metadata uses short-lived leases. Downloads resolve their own lease;
// these leases expire after the media service's five-minute TTL (or shutdown).
type runtimeOfflineAssets struct{ resolver runtimeMediaResolver }

func (s runtimeOfflineAssets) ResolveAsset(ctx context.Context, c application.Caller, track api.TrackId, profile api.EngineProfile) (api.OfflineManifestEntry, bool, error) {
	return s.ResolveSnapshotAsset(ctx, c, track, profile, playback.OfflineSnapshot{Session: api.PlaybackSession{TargetDeviceId: c.Principal.DeviceID}})
}
func (s runtimeOfflineAssets) ResolveSnapshotAsset(ctx context.Context, c application.Caller, track api.TrackId, profile api.EngineProfile, snapshot playback.OfflineSnapshot) (api.OfflineManifestEntry, bool, error) {
	resolution, err := s.resolver.Resolve(ctx, c, track, snapshot.Session.TargetDeviceId, profile)
	if err != nil {
		return api.OfflineManifestEntry{}, false, err
	}
	kind, err := resolution.Discriminator()
	if err != nil {
		return api.OfflineManifestEntry{}, false, err
	}
	if kind != "ready" {
		return api.OfflineManifestEntry{}, false, nil
	}
	ready, err := resolution.AsMediaReady()
	if err != nil {
		return api.OfflineManifestEntry{}, false, err
	}
	processing := api.PlaybackProcessing{Equaliser: api.Equaliser{Bands: []api.EqualiserBand{}}}
	if snapshot.Runtime.Processing != nil {
		processing = *snapshot.Runtime.Processing
	}
	entry := api.OfflineManifestEntry{AssetId: ready.AssetId, RenditionId: ready.RenditionId, ByteSize: ready.ByteSize, Sha256: ready.Sha256, Processing: processing, DownloadRequirement: "required"}
	if snapshot.Queue.Policy.Analysed {
		measured, ok, err := (runtimeLoudness{repo: s.resolver.repo}).IntegratedLoudness(ctx, track)
		if err != nil {
			return entry, false, err
		}
		entry.GainDb = playback.NormalisationGainDb(&processing, measured, ok)
	}
	return entry, true, nil
}

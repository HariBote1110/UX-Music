package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/events"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

const eventBatchIdleTimeout = time.Millisecond

func decodeCursorPayload(v string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(v) }

// Only public collections are projected. Private persistence records never
// enter the event payload or become invalidations merely because they changed.
var runtimeCollections = []string{
	storage.Tracks, storage.Albums, storage.Artists, storage.Playlists, storage.PlaylistEntries,
	storage.Lyrics, storage.TrackStatistics, storage.ArtworkAssociations, storage.ArtworkDescriptors, storage.RemoteArtworkAvailability,
	storage.LibraryRoots, storage.CollectionPreferences, storage.Settings, storage.Devices, storage.PairingInvites, storage.Assets,
}

func scanRuntimeEntities(snap repository.Snapshot) (map[string]repository.Entity, error) {
	out := map[string]repository.Entity{}
	for _, collection := range runtimeCollections {
		after := ""
		for {
			page, next := snap.List(collection, repository.ListOptions{After: after, Limit: 200})
			for _, entity := range page {
				out[collection+"/"+entity.ID] = entity
			}
			if next == "" {
				break
			}
			after = next
		}
	}
	return out, snap.Err()
}

// CommitResult carries only the revision. Diff committed snapshots so even a
// producer without a change-log entry causes an invalidation. Never Commit or
// Close the repository from its synchronous Subscribe callback.
func (r *APIRuntime) watchRepository(clock func() time.Time) (func(), error) {
	var mu sync.Mutex
	mu.Lock()
	var previous map[string]repository.Entity
	lastSequence := "0"
	allowed := map[string]bool{}
	for _, collection := range runtimeCollections {
		allowed[collection] = true
	}
	detach := r.repo.Subscribe(func(result repository.CommitResult) {
		mu.Lock()
		defer mu.Unlock()
		snap, err := r.repo.Snapshot(context.Background())
		if err != nil {
			slog.Error("API event snapshot failed")
			return
		}
		current, err := scanRuntimeEntities(snap)
		logged := map[string]repository.Entity{}
		for err == nil {
			entries, next := snap.ChangeLog(lastSequence, 1000)
			for _, entry := range entries {
				lastSequence = entry.Sequence
				if allowed[entry.Collection] {
					value := entry.Value
					if entry.Delete {
						value = nil
					}
					logged[entry.Collection+"/"+entry.ID] = repository.Entity{Collection: entry.Collection, ID: entry.ID, Value: value}
				}
			}
			if next == "" {
				break
			}
		}
		if err == nil {
			err = snap.Err()
		}
		snap.Close()
		if err != nil {
			slog.Error("API event scan failed")
			return
		}
		keys := make([]string, 0, len(current)+len(previous))
		for key, entity := range current {
			old, exists := previous[key]
			if !exists || !bytes.Equal(old.Value, entity.Value) {
				keys = append(keys, key)
			}
		}
		for key := range previous {
			if _, exists := current[key]; !exists {
				keys = append(keys, key)
			}
		}
		for key := range logged {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		keys = slices.Compact(keys)
		for _, key := range keys {
			entity, exists := current[key]
			if !exists {
				entity = previous[key]
				entity.Value = nil
			}
			if entry, ok := logged[key]; ok {
				entity = entry
			}
			if entity.Collection == storage.PlaylistEntries && logged[storage.Playlists+"/"+strings.SplitN(entity.ID, "/", 2)[0]].Collection != "" {
				continue
			}
			for _, projected := range runtimeEventEntities(entity, current, previous) {
				envelope, err := runtimeInvalidation(projected, result.Revision, clock())
				if err == nil {
					err = r.Broker.Publish(context.Background(), envelope)
				}
				if err != nil {
					slog.Error("API invalidation failed", "collection", entity.Collection)
				}
			}
		}
		previous = current
	})
	snap, err := r.repo.Snapshot(r.ctx)
	if err == nil {
		previous, err = scanRuntimeEntities(snap)
		for err == nil {
			entries, next := snap.ChangeLog(lastSequence, 1000)
			for _, entry := range entries {
				lastSequence = entry.Sequence
			}
			if next == "" {
				break
			}
		}
		if err == nil {
			err = snap.Err()
		}
		snap.Close()
	}
	mu.Unlock()
	if err != nil {
		detach()
		return nil, err
	}
	return detach, nil
}

func runtimeEventEntities(entity repository.Entity, current, previous map[string]repository.Entity) []repository.Entity {
	if entity.Collection != storage.Assets {
		return []repository.Entity{entity}
	}
	ids := map[string]bool{}
	for _, view := range []map[string]repository.Entity{previous, current} {
		for _, candidate := range view {
			if candidate.Collection != storage.Tracks {
				continue
			}
			var track apitypes.Track
			if json.Unmarshal(candidate.Value, &track) != nil {
				continue
			}
			source, err := track.Source.AsFileTrackSource()
			if err == nil && source.AssetId != nil && *source.AssetId == entity.ID {
				ids[candidate.ID] = true
			}
		}
	}
	keys := make([]string, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	slices.Sort(keys)
	out := make([]repository.Entity, 0, len(keys))
	for _, id := range keys {
		v := entity
		v.ID = id
		out = append(out, v)
	}
	if len(out) == 0 {
		// An unreferenced public asset changes the catalogue, not a track's availability.
		entity.Collection = storage.Tracks
		out = append(out, entity)
	}
	return out
}

func runtimeInvalidation(entity repository.Entity, revision string, at time.Time) (events.Envelope, error) {
	topic := "library"
	var payload apitypes.EventPayload
	var err error
	switch entity.Collection {
	case storage.Playlists, storage.PlaylistEntries:
		id := entity.ID
		if entity.Collection == storage.PlaylistEntries {
			id = strings.SplitN(id, "/", 2)[0]
		}
		playlistRevision := revision
		var playlist apitypes.Playlist
		if entity.Collection == storage.Playlists && json.Unmarshal(entity.Value, &playlist) == nil && playlist.Revision != "" {
			playlistRevision = playlist.Revision
		}
		// Deleted describes the playlist itself; a removed playlist ENTRY
		// (whose own value is empty) must not read as a deleted playlist.
		err = payload.FromPlaylistChanged(apitypes.PlaylistChanged{Kind: "library.playlistChanged", PlaylistId: id, PlaylistRevision: playlistRevision, Deleted: entity.Collection == storage.Playlists && len(entity.Value) == 0})
	case storage.Settings:
		topic = "local.settings"
		err = payload.FromSettingsChanged(apitypes.SettingsChanged{Kind: "local.settings.changed", SettingsRevision: revision, Sections: []apitypes.SettingsChangedSections{"playback", "library", "import", "cache", "platform"}})
	case storage.Assets:
		topic = "availability"
		err = payload.FromAvailabilityChanged(apitypes.AvailabilityChanged{Kind: "availability.changed", AvailabilityRevision: revision, TrackId: entity.ID})
	case storage.Devices, storage.PairingInvites:
		topic = "local.network"
		err = payload.FromNetworkChanged(apitypes.NetworkChanged{Kind: "local.network.changed", NetworkRevision: revision})
	default:
		err = payload.FromLibraryChanged(apitypes.LibraryChanged{Kind: "library.changed", LibraryRevision: revision, CommitId: revision})
	}
	kind, kindErr := payload.Discriminator()
	if err == nil {
		err = kindErr
	}
	return events.Envelope{EventEnvelope: apitypes.EventEnvelope{Kind: kind, Lane: events.Invalidation, OccurredAt: at, Payload: payload, Revision: &revision, Topic: &topic, ResourceId: entity.ID}}, err
}

type jobNotifier struct {
	broker    *events.Broker
	repo      repository.Repository
	clock     func() time.Time
	mu        sync.Mutex
	revisions map[string]uint64
}

func (n *jobNotifier) Notify(v jobs.Notification) {
	n.mu.Lock()
	defer n.mu.Unlock()
	revisionNumber, err := strconv.ParseUint(v.Job.Revision, 10, 64)
	if err != nil {
		slog.Error("API job revision invalid", "error", err)
		return
	}
	if revisionNumber <= n.revisions[v.Job.JobId] {
		return
	}

	snap, err := n.repo.Snapshot(context.Background())
	if err != nil {
		slog.Error("API job snapshot failed", "error", err)
		return
	}
	raw, exists := snap.Get(storage.JobDefinitions, v.Job.JobId)
	readErr := snap.Err()
	snap.Close()
	if readErr != nil || !exists {
		slog.Error("API job definition missing", "jobId", v.Job.JobId, "error", readErr)
		return
	}
	var definition apitypes.JobDefinition
	if err = json.Unmarshal(raw, &definition); err != nil {
		slog.Error("API job definition invalid", "error", err)
		return
	}
	var payload apitypes.EventPayload
	lane := events.Invalidation
	if v.Progress != nil {
		lane = events.Progress
		err = payload.FromJobProgressEvent(apitypes.JobProgressEvent{Kind: "jobs.progress", Progress: *v.Progress})
	} else {
		resultKind := "none"
		if v.Job.ResultKind != nil {
			resultKind = *v.Job.ResultKind
		}
		err = payload.FromJobCompleted(apitypes.JobCompleted{Kind: "jobs.completed", JobId: v.Job.JobId, JobRevision: v.Job.Revision, Status: apitypes.JobCompletedStatus(v.Job.Status), ResultKind: resultKind})
	}
	if err != nil {
		slog.Error("API job event encoding failed", "error", err)
		return
	}
	op, ok := registry.Lookup(definition.OperationId)
	if !ok {
		return
	}
	scope, ok := jobEventScope(op)
	if !ok {
		slog.Error("API job event skipped: no declared scope is valid for events", "operationId", op.ID, "scopes", op.Scopes)
		return
	}
	topic := "jobs"
	kind, _ := payload.Discriminator()
	revision := v.Job.Revision
	err = n.broker.Publish(context.Background(), events.Envelope{EventEnvelope: apitypes.EventEnvelope{Kind: kind, Lane: lane, Payload: payload, Topic: &topic, ResourceId: v.Job.JobId, Revision: &revision, OccurredAt: n.clock()}, RequiredScope: scope, OwnerDeviceID: v.Job.OwnerDeviceId})
	if err != nil {
		slog.Error("API job event publication failed", "error", err)
	} else {
		n.revisions[v.Job.JobId] = revisionNumber
	}
}

var (
	eventScopeOnce sync.Once
	eventScopeSet  map[string]bool
	eventScopeErr  error
)

// eventFeatureScopes is the set event envelopes accept as RequiredScope: the
// FeatureScope enum of the registry spec plus "local". It mirrors
// internal/events, which owns the validation and is not modified here.
func eventFeatureScopes() (map[string]bool, error) {
	eventScopeOnce.Do(func() {
		doc, err := openapi3.NewLoader().LoadFromData(registry.Spec)
		if err != nil {
			eventScopeErr = err
			return
		}
		eventScopeSet = map[string]bool{"local": true}
		for _, v := range doc.Components.Schemas["FeatureScope"].Value.Enum {
			eventScopeSet[v.(string)] = true
		}
	})
	return eventScopeSet, eventScopeErr
}

// jobEventScope returns the operation's first declared scope that event
// envelopes accept. Earlier scopes are preferred so the event keeps the most
// specific declared visibility. ok is false when no declared scope is valid for
// events; the caller must report that operation rather than guess a scope.
func jobEventScope(op registry.Operation) (string, bool) {
	valid, err := eventFeatureScopes()
	if err != nil {
		return "", false
	}
	for _, candidate := range op.Scopes {
		if valid[candidate] {
			return candidate, true
		}
	}
	return "", false
}

package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// Read helpers decode only named contract schemas and never expose repository bytes.
func readEntity[T any](snap repository.Snapshot, collection, id string) (T, error) {
	var value T
	raw, ok := snap.Get(collection, id)
	if err := snap.Err(); err != nil {
		return value, err
	}
	if !ok {
		return value, ErrNotFound
	}
	err := json.Unmarshal(raw, &value)
	return value, err
}
func ReadTrack(s repository.Snapshot, id apitypes.TrackId) (apitypes.Track, error) {
	return readEntity[apitypes.Track](s, storage.Tracks, string(id))
}
func ReadAlbum(s repository.Snapshot, id apitypes.AlbumId) (apitypes.Album, error) {
	return readEntity[apitypes.Album](s, storage.Albums, string(id))
}
func ReadArtist(s repository.Snapshot, id apitypes.ArtistId) (apitypes.Artist, error) {
	return readEntity[apitypes.Artist](s, storage.Artists, string(id))
}
func ReadPlaylist(s repository.Snapshot, id apitypes.PlaylistId) (apitypes.Playlist, error) {
	return readEntity[apitypes.Playlist](s, storage.Playlists, string(id))
}
func ReadSettings(s repository.Snapshot) (apitypes.Settings, error) {
	return readEntity[apitypes.Settings](s, storage.Settings, storage.SingletonID)
}
func ReadJob(s repository.Snapshot, id apitypes.JobId) (apitypes.Job, error) {
	var value apitypes.Job
	record, ok := s.Job(string(id))
	if err := s.Err(); err != nil {
		return value, err
	}
	if !ok {
		return value, ErrNotFound
	}
	err := json.Unmarshal(record.Value, &value)
	return value, err
}

// ProjectTrack overlays the stored statistics for one track, then projects availability.
func ProjectTrack(ctx context.Context, snap repository.Snapshot, caller Caller, value apitypes.Track, library LibraryService) (apitypes.Track, error) {
	stat, ok, err := ReadTrackStatistics(snap, string(value.Id))
	if err != nil {
		return value, err
	}
	if ok {
		value.Statistics = stat
	}
	return ProjectTrackAvailability(ctx, snap, caller, value, library)
}

// ProjectTrackAvailability discards every stored availability field, including asset and job IDs.
// It leaves statistics untouched so that list callers can overlay them in bulk.
func ProjectTrackAvailability(ctx context.Context, snap repository.Snapshot, caller Caller, value apitypes.Track, library LibraryService) (apitypes.Track, error) {
	var locator *apitypes.FileLocator
	raw, ok := snap.Get(storage.FileLocators, string(value.Id))
	if err := snap.Err(); err != nil {
		return value, err
	}
	if ok {
		var decoded apitypes.FileLocator
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return value, err
		}
		locator = &decoded
	}
	inventory, err := library.TrackInventory(ctx, caller, value.Id, locator)
	if err != nil {
		return value, err
	}
	remote := append([]apitypes.DeviceId{}, inventory.RemoteDeviceIDs...)
	a := apitypes.TrackAvailability{Revision: apitypes.Revision(snap.Revision()), RemoteDeviceIds: remote, State: "unavailable", AssetId: inventory.AssetID, DownloadJobId: inventory.DownloadJobID}
	kind, err := value.Source.Discriminator()
	if err != nil {
		return value, err
	}
	if kind == "youtube" {
		a.State = "officialPlayerRequired"
		a.AssetId = nil
		a.DownloadJobId = nil
		a.RemoteDeviceIds = []apitypes.DeviceId{}
	} else {
		a.LocalAudio = inventory.LocalAudio && (locator != nil && locator.Path != "" || inventory.AssetID != nil)
		a.Playable = a.LocalAudio || len(remote) > 0
		switch {
		case a.LocalAudio:
			a.State = "local"
		case inventory.DownloadJobID != nil:
			a.State = "downloading"
		case len(remote) > 0:
			a.State = "remote"
		}
	}
	value.Availability = a
	if value.Artists == nil {
		value.Artists = []apitypes.ArtistCredit{}
	}
	return value, nil
}

func ProjectAlbum(value apitypes.Album) apitypes.Album {
	if value.Artists == nil {
		value.Artists = []apitypes.ArtistCredit{}
	}
	if value.TrackOrder == nil {
		value.TrackOrder = []apitypes.TrackId{}
	}
	return value
}
func ProjectArtist(value apitypes.Artist) apitypes.Artist       { return value }
func ProjectPlaylist(value apitypes.Playlist) apitypes.Playlist { return value }
func ProjectSettings(value apitypes.Settings) apitypes.Settings { return value }
func ProjectJob(value apitypes.Job) apitypes.Job                { return value }
func ProjectCapabilities(d *apicore.Dispatcher, provider apicore.CapabilityProvider, revision string, r apicore.Request) apitypes.Capabilities {
	return apicore.BuildCapabilities(d, provider, revision, r)
}

func (f *Facade) project(ctx context.Context, caller Caller, operationID string, value any) (any, error) {
	switch operationID {
	case "getTrack", "getAlbum", "getArtist", "getPlaylist", "getSettings", "getJob", "getIdentity":
		return f.projectEntity(ctx, caller, value)
	}
	switch v := value.(type) {
	case apitypes.Track:
		snap, err := f.deps.Repository.Snapshot(ctx)
		if err != nil {
			return nil, err
		}
		defer snap.Close()
		return ProjectTrack(ctx, snap, caller, v, f.deps.Library)

	case apitypes.TrackPage:
		items, err := f.projectTracks(ctx, caller, v.Items)
		v.Items = items
		return v, err
	case apitypes.AlbumTrackPage:
		items, err := f.projectTracks(ctx, caller, v.Items)
		v.Items = items
		return v, err
	case apitypes.Album:
		return ProjectAlbum(v), nil
	case apitypes.Artist:
		return ProjectArtist(v), nil
	case apitypes.Playlist:
		return ProjectPlaylist(v), nil
	case apitypes.Settings:
		return ProjectSettings(v), nil
	case apitypes.Job:
		return ProjectJob(v), nil
	case apitypes.AlbumPage:
		items := make([]apitypes.Album, len(v.Items))
		for i, item := range v.Items {
			items[i] = ProjectAlbum(item)
		}
		v.Items = items
		return v, nil
	case apitypes.ArtistPage:
		items := make([]apitypes.Artist, len(v.Items))
		for i, item := range v.Items {
			items[i] = ProjectArtist(item)
		}
		v.Items = items
		return v, nil
	case apitypes.PlaylistPage:
		items := make([]apitypes.Playlist, len(v.Items))
		for i, item := range v.Items {
			items[i] = ProjectPlaylist(item)
		}
		v.Items = items
		return v, nil
	case apitypes.JobPage:
		items := make([]apitypes.Job, len(v.Items))
		for i, item := range v.Items {
			items[i] = ProjectJob(item)
		}
		v.Items = items
		return v, nil
	default:
		return value, nil
	}
}

func (f *Facade) projectTracks(ctx context.Context, caller Caller, tracks []apitypes.Track) ([]apitypes.Track, error) {
	snap, err := f.deps.Repository.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	defer snap.Close()
	index, err := ReadTrackStatisticsIndex(snap)
	if err != nil {
		return nil, err
	}
	items := append([]apitypes.Track{}, tracks...)
	index.Overlay(items)
	for i := range items {
		items[i], err = ProjectTrackAvailability(ctx, snap, caller, items[i], f.deps.Library)
		if err != nil {
			return nil, err
		}
	}
	return items, snap.Err()
}

// Entity queries authorise through the port before reading the committed source of truth.
// Mutations and paginated snapshots retain the revision returned by the service.
func (f *Facade) projectEntity(ctx context.Context, caller Caller, value any) (any, error) {
	snap, err := f.deps.Repository.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	defer snap.Close()
	switch v := value.(type) {
	case apitypes.Track:
		stored, err := ReadTrack(snap, v.Id)
		if err != nil {
			return nil, err
		}
		return ProjectTrack(ctx, snap, caller, stored, f.deps.Library)
	case apitypes.Album:
		stored, err := ReadAlbum(snap, v.Id)
		return ProjectAlbum(stored), err
	case apitypes.Artist:
		stored, err := ReadArtist(snap, v.Id)
		return ProjectArtist(stored), err
	case apitypes.Playlist:
		stored, err := ReadPlaylist(snap, v.Id)
		return ProjectPlaylist(stored), err
	case apitypes.Settings:
		stored, err := ReadSettings(snap)
		return ProjectSettings(stored), err
	case apitypes.Job:
		stored, err := ReadJob(snap, v.JobId)
		return ProjectJob(stored), err
	case apitypes.Identity:
		return ProjectIdentity(snap, v)
	default:
		return nil, apicore.InternalError()
	}
}

func ProjectIdentity(snap repository.Snapshot, value apitypes.Identity) (apitypes.Identity, error) {
	identity, err := readEntity[apitypes.LocalIdentity](snap, storage.LocalIdentity, storage.SingletonID)
	if err != nil {
		return value, err
	}
	value.DeviceId = identity.DeviceId
	digest := sha256.Sum256(registry.Spec)
	value.ContractFingerprint = apitypes.Sha256(hex.EncodeToString(digest[:]))
	return value, nil
}

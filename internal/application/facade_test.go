package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

var testSpec *openapi3.T
var testFixtures = map[string]json.RawMessage{}

func TestMain(m *testing.M) {
	var err error
	testSpec, err = openapi3.NewLoader().LoadFromData(registry.Spec)
	if err != nil {
		panic(err)
	}
	raw, err := os.ReadFile("../../api/fixtures/manifest.json")
	if err != nil {
		panic(err)
	}
	var manifest []struct{ File, Schema, Expectation string }
	if err := json.Unmarshal(raw, &manifest); err != nil {
		panic(err)
	}
	for _, entry := range manifest {
		if entry.Expectation == "accept" {
			if _, ok := testFixtures[entry.Schema]; !ok {
				b, e := os.ReadFile(filepath.Join("../../api/fixtures", entry.File))
				if e != nil {
					panic(e)
				}
				testFixtures[entry.Schema] = b
			}
		}
	}
	os.Exit(m.Run())
}
func sample(s *openapi3.Schema) any {
	if len(s.Enum) > 0 {
		return s.Enum[0]
	}
	if len(s.OneOf) > 0 {
		return sample(s.OneOf[0].Value)
	}
	if len(s.AllOf) > 0 {
		v := map[string]any{}
		for _, ref := range s.AllOf {
			for k, x := range sample(ref.Value).(map[string]any) {
				v[k] = x
			}
		}
		return v
	}
	if s.Type.Is("object") {
		v := map[string]any{}
		for _, k := range s.Required {
			ref := s.Properties[k]
			name := strings.TrimPrefix(ref.Ref, "#/components/schemas/")
			if b, ok := testFixtures[name]; ok {
				var x any
				if err := json.Unmarshal(b, &x); err != nil {
					panic(err)
				}
				v[k] = x
			} else {
				v[k] = sample(ref.Value)
			}
		}
		return v
	}
	if s.Type.Is("array") {
		a := []any{}
		for range s.MinItems {
			a = append(a, sample(s.Items.Value))
		}
		return a
	}
	if s.Type.Is("boolean") {
		return false
	}
	if s.Type.Is("integer") || s.Type.Is("number") {
		if s.Min != nil {
			return *s.Min
		}
		return 0
	}
	switch s.Pattern {
	case "^dev_.+$":
		return "dev_x"
	case "^[a-f0-9]{64}$":
		return strings.Repeat("a", 64)
	case "^[A-Za-z0-9_-]{43}$":
		return strings.Repeat("a", 43)
	case "^/[^/].*$":
		return "/sample"
	}
	if strings.Contains(s.Pattern, "0-9") || strings.Contains(s.Description, "decimal") {
		return "1"
	}
	if s.Format == "date-time" {
		return "2026-11-02T00:00:00Z"
	}
	if s.Format == "uri" {
		return "https://example.test/sample"
	}
	if s.MinLength > 1 {
		return strings.Repeat("x", int(s.MinLength))
	}
	return "x"
}
func fixture(name string) json.RawMessage {
	if raw, ok := testFixtures[name]; ok {
		return raw
	}
	raw, err := json.Marshal(sample(testSpec.Components.Schemas[name].Value))
	if err != nil {
		panic(err)
	}
	return raw
}
func dto[T any](name string) T {
	var v T
	if err := json.Unmarshal(fixture(name), &v); err != nil {
		panic(err)
	}
	return v
}

type fakePorts struct {
	repo          repository.Repository
	reason        string
	failure       error
	expected      string
	calls         atomic.Int64
	inventory     *TrackInventory
	settingsInput apitypes.UpdateSettingsRequest
}

func (p *fakePorts) OperationAvailability(string) (bool, string) { return p.reason == "", p.reason }
func (p *fakePorts) TrackInventory(context.Context, Caller, apitypes.TrackId, *apitypes.FileLocator) (TrackInventory, error) {
	if p.inventory != nil {
		return *p.inventory, nil
	}
	return TrackInventory{RemoteDeviceIDs: []apitypes.DeviceId{"dev_replica"}}, nil
}
func (p *fakePorts) result(ctx context.Context, name, schema string, input any) (json.RawMessage, error) {
	p.calls.Add(1)
	if p.failure != nil {
		return nil, p.failure
	}
	if name == "updateSettings" {
		p.settingsInput = input.(apitypes.UpdateSettingsRequest)
		result, err := p.repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: string(p.settingsInput.Body.ExpectedRevision)})
		if err != nil {
			return nil, err
		}
		value := dto[apitypes.Settings]("Settings")
		value.Revision = apitypes.Revision(result.Revision)
		return json.Marshal(value)
	}
	if name == "deletePlaylist" || name == "updatePlaylist" {
		raw, _ := json.Marshal(input)
		var request struct {
			Body struct{ ExpectedRevision string }
		}
		json.Unmarshal(raw, &request)
		p.expected = request.Body.ExpectedRevision
		result, err := p.repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: p.expected})
		if err != nil {
			return nil, err
		}
		if name == "deletePlaylist" {
			return json.Marshal(apitypes.MutationReceipt{AcceptedRevision: apitypes.Revision(result.Revision), CommitId: "commit", RequestId: "request"})
		}
		v := dto[apitypes.Playlist]("Playlist")
		v.Revision = apitypes.Revision(result.Revision)
		return json.Marshal(v)
	}
	if name == "getTrack" || name == "getAlbum" || name == "getSettings" {
		collection, id := storage.Tracks, "x"
		if name == "getAlbum" {
			collection = storage.Albums
		}
		if name == "getSettings" {
			collection = storage.Settings
			id = storage.SingletonID
		}
		snap, err := p.repo.Snapshot(ctx)
		if err != nil {
			return nil, err
		}
		defer snap.Close()
		raw, ok := snap.Get(collection, id)
		if err := snap.Err(); err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrNotFound
		}
		return raw, nil
	}

	if name == "listAlbumTracks" {
		v := dto[apitypes.AlbumTrackPage]("AlbumTrackPage")
		v.Items = []apitypes.Track{dto[apitypes.Track]("Track")}
		return json.Marshal(v)
	}
	return fixture(schema), nil
}
func (p *fakePorts) AddPlaylistEntries(ctx context.Context, caller Caller, input apitypes.AddPlaylistEntriesRequest) (apitypes.Playlist, error) {
	var out apitypes.Playlist
	raw, err := p.result(ctx, "addPlaylistEntries", "Playlist", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) AnalyseLoudness(ctx context.Context, caller Caller, input apitypes.AnalyseLoudnessRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "analyseLoudness", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) CancelJob(ctx context.Context, caller Caller, input apitypes.CancelJobRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "cancelJob", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ConfirmPairingSession(ctx context.Context, caller Caller, input apitypes.ConfirmPairingSessionRequest) (apitypes.DeviceCredential, error) {
	var out apitypes.DeviceCredential
	raw, err := p.result(ctx, "confirmPairingSession", "DeviceCredential", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) CreatePairingInvitation(ctx context.Context, caller Caller, input apitypes.CreatePairingInvitationRequest) (apitypes.PairingInvitation, error) {
	var out apitypes.PairingInvitation
	raw, err := p.result(ctx, "createPairingInvitation", "PairingInvitation", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) CreatePlaylist(ctx context.Context, caller Caller, input apitypes.CreatePlaylistRequest) (apitypes.Playlist, error) {
	var out apitypes.Playlist
	raw, err := p.result(ctx, "createPlaylist", "Playlist", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) DeletePlaylist(ctx context.Context, caller Caller, input apitypes.DeletePlaylistRequest) (apitypes.MutationReceipt, error) {
	var out apitypes.MutationReceipt
	raw, err := p.result(ctx, "deletePlaylist", "MutationReceipt", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) DeleteTracks(ctx context.Context, caller Caller, input apitypes.DeleteTracksRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "deleteTracks", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) DiscoverDevices(ctx context.Context, caller Caller, input apitypes.DiscoverDevicesRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "discoverDevices", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) DownloadTracks(ctx context.Context, caller Caller, input apitypes.DownloadTracksRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "downloadTracks", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) EvictCache(ctx context.Context, caller Caller, input apitypes.EvictCacheRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "evictCache", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ExportLyrics(ctx context.Context, caller Caller, input apitypes.ExportLyricsRequest) (apitypes.TextAssetDescriptor, error) {
	var out apitypes.TextAssetDescriptor
	raw, err := p.result(ctx, "exportLyrics", "TextAssetDescriptor", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) GetAlbum(ctx context.Context, caller Caller, input apitypes.GetAlbumRequest) (apitypes.Album, error) {
	var out apitypes.Album
	raw, err := p.result(ctx, "getAlbum", "Album", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) GetArtist(ctx context.Context, caller Caller, input apitypes.GetArtistRequest) (apitypes.Artist, error) {
	var out apitypes.Artist
	raw, err := p.result(ctx, "getArtist", "Artist", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) GetIdentity(ctx context.Context, caller Caller, input apitypes.GetIdentityRequest) (apitypes.Identity, error) {
	var out apitypes.Identity
	raw, err := p.result(ctx, "getIdentity", "Identity", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) GetJob(ctx context.Context, caller Caller, input apitypes.GetJobRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "getJob", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) GetLibraryRoots(ctx context.Context, caller Caller, input apitypes.GetLibraryRootsRequest) (apitypes.LibraryRoots, error) {
	var out apitypes.LibraryRoots
	raw, err := p.result(ctx, "getLibraryRoots", "LibraryRoots", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) GetLyrics(ctx context.Context, caller Caller, input apitypes.GetLyricsRequest) (apitypes.LyricsDocument, error) {
	var out apitypes.LyricsDocument
	raw, err := p.result(ctx, "getLyrics", "LyricsDocument", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) GetPlaybackSession(ctx context.Context, caller Caller, input apitypes.GetPlaybackSessionRequest) (apitypes.PlaybackSession, error) {
	var out apitypes.PlaybackSession
	raw, err := p.result(ctx, "getPlaybackSession", "PlaybackSession", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) GetPlaylist(ctx context.Context, caller Caller, input apitypes.GetPlaylistRequest) (apitypes.Playlist, error) {
	var out apitypes.Playlist
	raw, err := p.result(ctx, "getPlaylist", "Playlist", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) GetSettings(ctx context.Context, caller Caller, input apitypes.GetSettingsRequest) (apitypes.Settings, error) {
	var out apitypes.Settings
	raw, err := p.result(ctx, "getSettings", "Settings", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) GetTrack(ctx context.Context, caller Caller, input apitypes.GetTrackRequest) (apitypes.Track, error) {
	var out apitypes.Track
	raw, err := p.result(ctx, "getTrack", "Track", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) GetTrackMetadata(ctx context.Context, caller Caller, input apitypes.GetTrackMetadataRequest) (apitypes.TrackMetadataSnapshot, error) {
	var out apitypes.TrackMetadataSnapshot
	raw, err := p.result(ctx, "getTrackMetadata", "TrackMetadataSnapshot", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ImportLocalFiles(ctx context.Context, caller Caller, input apitypes.ImportLocalFilesRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "importLocalFiles", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ImportLyrics(ctx context.Context, caller Caller, input apitypes.ImportLyricsRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "importLyrics", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ImportYouTubePlaylist(ctx context.Context, caller Caller, input apitypes.ImportYouTubePlaylistRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "importYouTubePlaylist", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ListAlbumTracks(ctx context.Context, caller Caller, input apitypes.ListAlbumTracksRequest) (apitypes.AlbumTrackPage, error) {
	var out apitypes.AlbumTrackPage
	raw, err := p.result(ctx, "listAlbumTracks", "AlbumTrackPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ListAlbums(ctx context.Context, caller Caller, input apitypes.ListAlbumsRequest) (apitypes.AlbumPage, error) {
	var out apitypes.AlbumPage
	raw, err := p.result(ctx, "listAlbums", "AlbumPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ListArtists(ctx context.Context, caller Caller, input apitypes.ListArtistsRequest) (apitypes.ArtistPage, error) {
	var out apitypes.ArtistPage
	raw, err := p.result(ctx, "listArtists", "ArtistPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ListJobItems(ctx context.Context, caller Caller, input apitypes.ListJobItemsRequest) (apitypes.JobItemPage, error) {
	var out apitypes.JobItemPage
	raw, err := p.result(ctx, "listJobItems", "JobItemPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ListJobs(ctx context.Context, caller Caller, input apitypes.ListJobsRequest) (apitypes.JobPage, error) {
	var out apitypes.JobPage
	raw, err := p.result(ctx, "listJobs", "JobPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ListLoudness(ctx context.Context, caller Caller, input apitypes.ListLoudnessRequest) (apitypes.LoudnessPage, error) {
	var out apitypes.LoudnessPage
	raw, err := p.result(ctx, "listLoudness", "LoudnessPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ListPlaylistEntries(ctx context.Context, caller Caller, input apitypes.ListPlaylistEntriesRequest) (apitypes.PlaylistEntryPage, error) {
	var out apitypes.PlaylistEntryPage
	raw, err := p.result(ctx, "listPlaylistEntries", "PlaylistEntryPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ListPlaylistRecommendations(ctx context.Context, caller Caller, input apitypes.ListPlaylistRecommendationsRequest) (apitypes.PlaylistRecommendationPage, error) {
	var out apitypes.PlaylistRecommendationPage
	raw, err := p.result(ctx, "listPlaylistRecommendations", "PlaylistRecommendationPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ListPlaylists(ctx context.Context, caller Caller, input apitypes.ListPlaylistsRequest) (apitypes.PlaylistPage, error) {
	var out apitypes.PlaylistPage
	raw, err := p.result(ctx, "listPlaylists", "PlaylistPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ListTracks(ctx context.Context, caller Caller, input apitypes.ListTracksRequest) (apitypes.TrackPage, error) {
	var out apitypes.TrackPage
	raw, err := p.result(ctx, "listTracks", "TrackPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) NormaliseAudio(ctx context.Context, caller Caller, input apitypes.NormaliseAudioRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "normaliseAudio", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) PreviewNormalisation(ctx context.Context, caller Caller, input apitypes.PreviewNormalisationRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "previewNormalisation", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) PairPeer(ctx context.Context, caller Caller, input apitypes.PairPeerRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "pairPeer", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) PlanMtpTransfer(ctx context.Context, caller Caller, input apitypes.PlanMtpTransferRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "planMtpTransfer", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ProposeSyncMutation(ctx context.Context, caller Caller, input apitypes.ProposeSyncMutationRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "proposeSyncMutation", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) PutLyrics(ctx context.Context, caller Caller, input apitypes.PutLyricsRequest) (apitypes.LyricsDocument, error) {
	var out apitypes.LyricsDocument
	raw, err := p.result(ctx, "putLyrics", "LyricsDocument", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ReadEventBatch(ctx context.Context, caller Caller, input apitypes.ReadEventBatchRequest) (apitypes.EventBatch, error) {
	var out apitypes.EventBatch
	raw, err := p.result(ctx, "readEventBatch", "EventBatch", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) RedeemPairingInvitation(ctx context.Context, caller Caller, input apitypes.RedeemPairingInvitationRequest) (apitypes.DeviceCredential, error) {
	var out apitypes.DeviceCredential
	raw, err := p.result(ctx, "redeemPairingInvitation", "DeviceCredential", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) RegisterYouTube(ctx context.Context, caller Caller, input apitypes.RegisterYouTubeRequest) (apitypes.Track, error) {
	var out apitypes.Track
	raw, err := p.result(ctx, "registerYouTube", "Track", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ReloadTrackTags(ctx context.Context, caller Caller, input apitypes.ReloadTrackTagsRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "reloadTrackTags", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) RemovePlaylistEntry(ctx context.Context, caller Caller, input apitypes.RemovePlaylistEntryRequest) (apitypes.Playlist, error) {
	var out apitypes.Playlist
	raw, err := p.result(ctx, "removePlaylistEntry", "Playlist", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ResolveYouTube(ctx context.Context, caller Caller, input apitypes.ResolveYouTubeRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "resolveYouTube", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) RipDisc(ctx context.Context, caller Caller, input apitypes.RipDiscRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "ripDisc", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) RunSync(ctx context.Context, caller Caller, input apitypes.RunSyncRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "runSync", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ScanLibrary(ctx context.Context, caller Caller, input apitypes.ScanLibraryRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "scanLibrary", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) SearchDiscMetadata(ctx context.Context, caller Caller, input apitypes.SearchDiscMetadataRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "searchDiscMetadata", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) SelectLocalFiles(ctx context.Context, caller Caller, input apitypes.SelectLocalFilesRequest) (apitypes.FileSelection, error) {
	var out apitypes.FileSelection
	raw, err := p.result(ctx, "selectLocalFiles", "FileSelection", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) GrantDroppedFiles(ctx context.Context, caller Caller, input apitypes.GrantDroppedFilesRequest) (apitypes.FileSelection, error) {
	var out apitypes.FileSelection
	raw, err := p.result(ctx, "grantDroppedFiles", "FileSelection", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) SetAlbumArtwork(ctx context.Context, caller Caller, input apitypes.SetAlbumArtworkRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "setAlbumArtwork", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) SetAlbumTrackOrder(ctx context.Context, caller Caller, input apitypes.SetAlbumTrackOrderRequest) (apitypes.Album, error) {
	var out apitypes.Album
	raw, err := p.result(ctx, "setAlbumTrackOrder", "Album", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) SetLibraryRoots(ctx context.Context, caller Caller, input apitypes.SetLibraryRootsRequest) (apitypes.LibraryRoots, error) {
	var out apitypes.LibraryRoots
	raw, err := p.result(ctx, "setLibraryRoots", "LibraryRoots", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) SetPlaylistEntryOrder(ctx context.Context, caller Caller, input apitypes.SetPlaylistEntryOrderRequest) (apitypes.Playlist, error) {
	var out apitypes.Playlist
	raw, err := p.result(ctx, "setPlaylistEntryOrder", "Playlist", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) ShutdownLocalInstance(ctx context.Context, caller Caller, input apitypes.ShutdownLocalInstanceRequest) (apitypes.MutationReceipt, error) {
	var out apitypes.MutationReceipt
	raw, err := p.result(ctx, "shutdownLocalInstance", "MutationReceipt", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) StartPairingSession(ctx context.Context, caller Caller, input apitypes.StartPairingSessionRequest) (apitypes.PairingSession, error) {
	var out apitypes.PairingSession
	raw, err := p.result(ctx, "startPairingSession", "PairingSession", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) TransferMtpFiles(ctx context.Context, caller Caller, input apitypes.TransferMtpFilesRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "transferMtpFiles", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) UpdatePlaylist(ctx context.Context, caller Caller, input apitypes.UpdatePlaylistRequest) (apitypes.Playlist, error) {
	var out apitypes.Playlist
	raw, err := p.result(ctx, "updatePlaylist", "Playlist", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) UpdateSettings(ctx context.Context, caller Caller, input apitypes.UpdateSettingsRequest) (apitypes.Settings, error) {
	var out apitypes.Settings
	raw, err := p.result(ctx, "updateSettings", "Settings", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}
func (p *fakePorts) UpdateTrackMetadata(ctx context.Context, caller Caller, input apitypes.UpdateTrackMetadataRequest) (apitypes.Job, error) {
	var out apitypes.Job
	raw, err := p.result(ctx, "updateTrackMetadata", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func setup(t *testing.T, configure ...func(*Deps)) (*Facade, *apicore.Dispatcher, *fakePorts) {
	t.Helper()
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	_, err = repo.Commit(context.Background(), repository.CommitRequest{ExpectedRevision: "0", Entities: []repository.EntityChange{
		{Collection: storage.LocalIdentity, ID: storage.SingletonID, Value: []byte(`{"deviceId":"dev_x"}`)}, {Collection: storage.Artists, ID: "x", Value: fixture("Artist")}, {Collection: storage.Playlists, ID: "x", Value: fixture("Playlist")}, {Collection: storage.Tracks, ID: "x", Value: fixture("Track")}, {Collection: storage.Albums, ID: "x", Value: fixture("Album")}, {Collection: storage.Settings, ID: storage.SingletonID, Value: fixture("Settings")}, {Collection: storage.FileLocators, ID: "x", Value: []byte(`{"path":"/private/music.flac"}`)},
	}, Jobs: []repository.JobRecord{{ID: "x", Value: fixture("Job")}}})
	if err != nil {
		t.Fatal(err)
	}
	p := &fakePorts{repo: repo}
	deps := Deps{Repository: repo, Upload: p, Relay: p, Library: p, Playlist: p, Settings: p, Jobs: p, Device: p, Pairing: p, Media: p, Sync: p, Platform: p, Playback: p, Offline: p, Events: p}
	for _, apply := range configure {
		apply(&deps)
	}
	f := New(deps)
	d, err := apicore.NewDispatcher(apicore.Options{ValidateResponses: true, Capabilities: f})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.RegisterAll(d); err != nil {
		t.Fatal(err)
	}
	return f, d, p
}
func invoke(d *apicore.Dispatcher, id string, input json.RawMessage, tr registry.Transport) (apicore.Result, *apicore.APIError) {
	return d.Invoke(context.Background(), apicore.Request{OperationID: id, RequestID: "request", Principal: apicore.LocalPrincipal(), Transport: tr, Input: input})
}
func TestFacadeProjection(t *testing.T) {
	_, d, _ := setup(t)
	for _, id := range []string{"getTrack", "getAlbum", "getSettings", "getJob", "getIdentity", "getCapabilities"} {
		t.Run(id, func(t *testing.T) {
			op, _ := registry.Lookup(id)
			r, e := invoke(d, id, fixture(op.RequestSchema), registry.Bridge)
			if e != nil {
				t.Fatal(e)
			}
			if r.Status != op.SuccessStatus {
				t.Fatal(r.Status)
			}
			raw, _ := json.Marshal(r.Body)
			if strings.Contains(string(raw), "futureField") || strings.Contains(string(raw), "/private/") {
				t.Fatal("private fields leaked")
			}
			if id == "getTrack" {
				v, ok := r.Body.(apitypes.Track)
				if !ok {
					t.Fatalf("untyped result %T", r.Body)
				}
				if v.Availability.LocalAudio || v.Availability.State != "remote" || !v.Availability.Playable || len(v.Availability.RemoteDeviceIds) != 1 {
					t.Fatalf("stored availability reused: %+v", v.Availability)
				}
			}
		})
	}
}
func TestRequestEffects(t *testing.T) {
	_, d, p := setup(t)
	input := json.RawMessage(`{"path":{"id":"x"},"body":{"expectedRevision":"1"}}`)
	r, e := invoke(d, "deletePlaylist", input, registry.Bridge)
	if e != nil {
		t.Fatal(e)
	}
	if p.expected != "1" || r.Body.(apitypes.MutationReceipt).AcceptedRevision != "2" {
		t.Fatal(r, p.expected)
	}
	_, e = invoke(d, "deletePlaylist", input, registry.Bridge)
	if e == nil || e.Code != "revision_conflict" || e.CurrentRevision != "2" {
		t.Fatalf("%+v", e)
	}
	r, e = invoke(d, "updatePlaylist", json.RawMessage(`{"path":{"id":"x"},"body":{"expectedRevision":"2"}}`), registry.Bridge)
	if e != nil || r.Body.(apitypes.Playlist).Revision != "3" {
		t.Fatal(r, e)
	}
}
func TestCapabilityUnavailable(t *testing.T) {
	f, d, p := setup(t, func(deps *Deps) { deps.Relay = nil })
	for _, op := range registry.Operations {
		if _, reason := f.OperationAvailability(op.ID); reason == "notImplemented" {
			t.Errorf("unrouted operation: %s", op.ID)
		}
	}
	for _, tc := range []struct{ id, reason string }{{"listRelays", "missingService"}, {"getTrack", "missingPlatform"}} {
		p.reason = ""
		if tc.id == "getTrack" {
			p.reason = tc.reason
		}
		var previous string
		for _, tr := range []registry.Transport{registry.LAN, registry.Bridge, registry.Wails} {
			_, e := invoke(d, tc.id, json.RawMessage(`{}`), tr)
			if e == nil || e.Code != "capability_unavailable" {
				t.Fatal(e)
			}
			if e.Details.(apitypes.CapabilityErrorDetails).Reason != tc.reason {
				t.Fatal(e)
			}
			raw, _ := json.Marshal(e.ToDTO("request"))
			if previous != "" && previous != string(raw) {
				t.Fatal("transport differs")
			}
			previous = string(raw)
		}
	}
}
func TestRegisteredOperations(t *testing.T) {
	f, d, p := setup(t)
	for _, id := range f.RegisteredOperations() {
		t.Run(id, func(t *testing.T) {
			op, ok := registry.Lookup(id)
			if !ok {
				t.Fatal("unknown operation")
			}
			input := fixture(op.RequestSchema)
			if id == "deletePlaylist" || id == "updatePlaylist" || id == "updateSettings" {
				snap, err := p.repo.Snapshot(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				rev := snap.Revision()
				snap.Close()
				var v map[string]any
				json.Unmarshal(input, &v)
				v["body"].(map[string]any)["expectedRevision"] = rev
				input, _ = json.Marshal(v)
			}
			r, e := invoke(d, id, input, op.Transports[0])
			if e != nil {
				t.Fatalf("%s: %v; input=%s", id, e, input)
			}
			if r.Status != op.SuccessStatus {
				t.Fatal(r.Status)
			}
		})
	}
}
func TestPortErrors(t *testing.T) {
	_, d, p := setup(t)
	for _, tc := range []struct {
		err  error
		code string
	}{{fmt.Errorf("wrapped: %w", ErrNotFound), "not_found"}, {ErrBusy, "resource_busy"}, {&UnavailableError{Reason: "headless"}, "capability_unavailable"}, {&ConflictError{CurrentRevision: "4"}, "revision_conflict"}, {errors.New("private"), "internal_error"}} {
		p.failure = tc.err
		_, e := invoke(d, "getTrack", json.RawMessage(`{"path":{"id":"x"}}`), registry.Bridge)
		if e == nil || e.Code != tc.code {
			t.Fatal(e, tc.code)
		}
	}
}

func TestJobOperationCoverage(t *testing.T) {
	f, _, _ := setup(t)
	registered := map[string]bool{}
	for _, id := range f.RegisteredOperations() {
		registered[id] = true
	}
	for _, op := range registry.Operations {
		if op.ResponseSchema == "Job" && !registered[op.ID] {
			t.Errorf("job operation has no handler: %s", op.ID)
		}
	}
}

func TestAlbumTracksAvailability(t *testing.T) {
	_, d, _ := setup(t)
	r, e := invoke(d, "listAlbumTracks", json.RawMessage(`{"path":{"id":"x"}}`), registry.Bridge)
	if e != nil {
		t.Fatal(e)
	}
	page := r.Body.(apitypes.AlbumTrackPage)
	if len(page.Items) != 1 || page.Items[0].Availability.State != "remote" {
		t.Fatalf("availability was not projected: %+v", page)
	}
}

func (p *fakePorts) CreateOfflinePlaybackPlan(ctx context.Context, caller Caller, input apitypes.CreateOfflinePlaybackPlanRequest) (apitypes.Job, error) {
	var v apitypes.Job
	raw, err := p.result(ctx, "createOfflinePlaybackPlan", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &v)
	}
	return v, err
}

func (p *fakePorts) DeleteMtpEntry(ctx context.Context, caller Caller, input apitypes.DeleteMtpEntryRequest) (apitypes.Job, error) {
	var v apitypes.Job
	raw, err := p.result(ctx, "deleteMtpEntry", "Job", input)
	if err == nil {
		err = json.Unmarshal(raw, &v)
	}
	return v, err
}

func TestDurableJobAndIdentityProjection(t *testing.T) {
	_, d, p := setup(t)
	job := dto[apitypes.Job]("Job")
	job.Revision = "42"
	raw, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.repo.Commit(context.Background(), repository.CommitRequest{ExpectedRevision: "1", Jobs: []repository.JobRecord{{ID: string(job.JobId), Value: raw}}, Entities: []repository.EntityChange{{Collection: storage.LocalIdentity, ID: storage.SingletonID, Value: []byte(`{"deviceId":"dev_local"}`)}}})
	if err != nil {
		t.Fatal(err)
	}
	r, e := invoke(d, "getJob", json.RawMessage(`{"path":{"id":"x"}}`), registry.Bridge)
	if e != nil {
		t.Fatal(e)
	}
	if r.Body.(apitypes.Job).Revision != "42" {
		t.Fatal("job projection did not use durable state")
	}
	r, e = invoke(d, "getIdentity", json.RawMessage(`{}`), registry.Bridge)
	if e != nil {
		t.Fatal(e)
	}
	if r.Body.(apitypes.Identity).DeviceId != "dev_local" {
		t.Fatal("identity projection did not use durable identity")
	}
}

func (p *fakePorts) ListPlaylistRecommendationTracks(ctx context.Context, caller Caller, input apitypes.ListPlaylistRecommendationTracksRequest) (apitypes.TrackPage, error) {
	var out apitypes.TrackPage
	raw, err := p.result(ctx, "listPlaylistRecommendationTracks", "TrackPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) ListPairingSessions(ctx context.Context, caller Caller, input apitypes.ListPairingSessionsRequest) (apitypes.PairingSessionPage, error) {
	var out apitypes.PairingSessionPage
	raw, err := p.result(ctx, "listPairingSessions", "PairingSessionPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) ApprovePairingSession(ctx context.Context, caller Caller, input apitypes.ApprovePairingSessionRequest) (apitypes.PairingSession, error) {
	var out apitypes.PairingSession
	raw, err := p.result(ctx, "approvePairingSession", "PairingSession", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) RejectPairingSession(ctx context.Context, caller Caller, input apitypes.RejectPairingSessionRequest) (apitypes.PairingSession, error) {
	var out apitypes.PairingSession
	raw, err := p.result(ctx, "rejectPairingSession", "PairingSession", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func TestBindRejectsOperationMissingFromRegistry(t *testing.T) {
	f := &Facade{routes: map[string]route{}}
	called := false
	handler := bind(f, "operationThatDoesNotExist", func(context.Context, Caller, struct{}) (struct{}, error) {
		called = true
		return struct{}{}, nil
	})
	_, err := handler(context.Background(), &apicore.Request{})
	var apiErr *apicore.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "internal_error" {
		t.Fatalf("expected internal_error, got %v", err)
	}
	if called {
		t.Fatal("service was called for an operation missing from the registry")
	}
}

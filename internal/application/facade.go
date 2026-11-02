package application

import (
	"context"
	"sort"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
)

type route struct {
	port    any
	handler apicore.Handler
}
type Facade struct {
	deps   Deps
	routes map[string]route
}

func New(deps Deps) *Facade {
	if deps.Limits != nil {
		limits := *deps.Limits
		deps.Limits = &limits
	}
	f := &Facade{deps: deps, routes: map[string]route{}}
	f.routes["addPlaylistEntries"] = route{port: deps.Playlist, handler: bind(f, "addPlaylistEntries", func(ctx context.Context, caller Caller, input apitypes.AddPlaylistEntriesRequest) (apitypes.Playlist, error) {
		return deps.Playlist.AddPlaylistEntries(ctx, caller, input)
	})}
	f.routes["analyseLoudness"] = route{port: deps.Library, handler: bind(f, "analyseLoudness", func(ctx context.Context, caller Caller, input apitypes.AnalyseLoudnessRequest) (apitypes.Job, error) {
		return deps.Library.AnalyseLoudness(ctx, caller, input)
	})}
	f.routes["cancelJob"] = route{port: deps.Jobs, handler: bind(f, "cancelJob", func(ctx context.Context, caller Caller, input apitypes.CancelJobRequest) (apitypes.Job, error) {
		return deps.Jobs.CancelJob(ctx, caller, input)
	})}
	f.routes["confirmPairingSession"] = route{port: deps.Pairing, handler: bind(f, "confirmPairingSession", func(ctx context.Context, caller Caller, input apitypes.ConfirmPairingSessionRequest) (apitypes.DeviceCredential, error) {
		return deps.Pairing.ConfirmPairingSession(ctx, caller, input)
	})}
	f.routes["createPairingInvitation"] = route{port: deps.Pairing, handler: bind(f, "createPairingInvitation", func(ctx context.Context, caller Caller, input apitypes.CreatePairingInvitationRequest) (apitypes.PairingInvitation, error) {
		return deps.Pairing.CreatePairingInvitation(ctx, caller, input)
	})}
	f.routes["createPlaylist"] = route{port: deps.Playlist, handler: bind(f, "createPlaylist", func(ctx context.Context, caller Caller, input apitypes.CreatePlaylistRequest) (apitypes.Playlist, error) {
		return deps.Playlist.CreatePlaylist(ctx, caller, input)
	})}
	f.routes["deletePlaylist"] = route{port: deps.Playlist, handler: bind(f, "deletePlaylist", func(ctx context.Context, caller Caller, input apitypes.DeletePlaylistRequest) (apitypes.MutationReceipt, error) {
		return deps.Playlist.DeletePlaylist(ctx, caller, input)
	})}
	f.routes["deleteTracks"] = route{port: deps.Library, handler: bind(f, "deleteTracks", func(ctx context.Context, caller Caller, input apitypes.DeleteTracksRequest) (apitypes.Job, error) {
		return deps.Library.DeleteTracks(ctx, caller, input)
	})}
	f.routes["discoverDevices"] = route{port: deps.Device, handler: bind(f, "discoverDevices", func(ctx context.Context, caller Caller, input apitypes.DiscoverDevicesRequest) (apitypes.Job, error) {
		return deps.Device.DiscoverDevices(ctx, caller, input)
	})}
	f.routes["downloadTracks"] = route{port: deps.Media, handler: bind(f, "downloadTracks", func(ctx context.Context, caller Caller, input apitypes.DownloadTracksRequest) (apitypes.Job, error) {
		return deps.Media.DownloadTracks(ctx, caller, input)
	})}
	f.routes["evictCache"] = route{port: deps.Media, handler: bind(f, "evictCache", func(ctx context.Context, caller Caller, input apitypes.EvictCacheRequest) (apitypes.Job, error) {
		return deps.Media.EvictCache(ctx, caller, input)
	})}
	f.routes["exportLyrics"] = route{port: deps.Library, handler: bind(f, "exportLyrics", func(ctx context.Context, caller Caller, input apitypes.ExportLyricsRequest) (apitypes.TextAssetDescriptor, error) {
		return deps.Library.ExportLyrics(ctx, caller, input)
	})}
	f.routes["getAlbum"] = route{port: deps.Library, handler: bind(f, "getAlbum", func(ctx context.Context, caller Caller, input apitypes.GetAlbumRequest) (apitypes.Album, error) {
		return deps.Library.GetAlbum(ctx, caller, input)
	})}
	f.routes["getArtist"] = route{port: deps.Library, handler: bind(f, "getArtist", func(ctx context.Context, caller Caller, input apitypes.GetArtistRequest) (apitypes.Artist, error) {
		return deps.Library.GetArtist(ctx, caller, input)
	})}
	f.routes["getIdentity"] = route{port: deps.Device, handler: bind(f, "getIdentity", func(ctx context.Context, caller Caller, input apitypes.GetIdentityRequest) (apitypes.Identity, error) {
		return deps.Device.GetIdentity(ctx, caller, input)
	})}
	f.routes["getJob"] = route{port: deps.Jobs, handler: bind(f, "getJob", func(ctx context.Context, caller Caller, input apitypes.GetJobRequest) (apitypes.Job, error) {
		return deps.Jobs.GetJob(ctx, caller, input)
	})}
	f.routes["getLibraryRoots"] = route{port: deps.Library, handler: bind(f, "getLibraryRoots", func(ctx context.Context, caller Caller, input apitypes.GetLibraryRootsRequest) (apitypes.LibraryRoots, error) {
		return deps.Library.GetLibraryRoots(ctx, caller, input)
	})}
	f.routes["getLyrics"] = route{port: deps.Library, handler: bind(f, "getLyrics", func(ctx context.Context, caller Caller, input apitypes.GetLyricsRequest) (apitypes.LyricsDocument, error) {
		return deps.Library.GetLyrics(ctx, caller, input)
	})}
	f.routes["getPlaybackSession"] = route{port: deps.Playback, handler: bind(f, "getPlaybackSession", func(ctx context.Context, caller Caller, input apitypes.GetPlaybackSessionRequest) (apitypes.PlaybackSession, error) {
		return deps.Playback.GetPlaybackSession(ctx, caller, input)
	})}
	f.routes["getPlaylist"] = route{port: deps.Playlist, handler: bind(f, "getPlaylist", func(ctx context.Context, caller Caller, input apitypes.GetPlaylistRequest) (apitypes.Playlist, error) {
		return deps.Playlist.GetPlaylist(ctx, caller, input)
	})}
	f.routes["getSettings"] = route{port: deps.Settings, handler: bind(f, "getSettings", func(ctx context.Context, caller Caller, input apitypes.GetSettingsRequest) (apitypes.Settings, error) {
		return deps.Settings.GetSettings(ctx, caller, input)
	})}
	f.routes["getTrack"] = route{port: deps.Library, handler: bind(f, "getTrack", func(ctx context.Context, caller Caller, input apitypes.GetTrackRequest) (apitypes.Track, error) {
		return deps.Library.GetTrack(ctx, caller, input)
	})}
	f.routes["getTrackMetadata"] = route{port: deps.Library, handler: bind(f, "getTrackMetadata", func(ctx context.Context, caller Caller, input apitypes.GetTrackMetadataRequest) (apitypes.TrackMetadataSnapshot, error) {
		return deps.Library.GetTrackMetadata(ctx, caller, input)
	})}
	f.routes["importLocalFiles"] = route{port: deps.Library, handler: bind(f, "importLocalFiles", func(ctx context.Context, caller Caller, input apitypes.ImportLocalFilesRequest) (apitypes.Job, error) {
		return deps.Library.ImportLocalFiles(ctx, caller, input)
	})}
	f.routes["importLyrics"] = route{port: deps.Library, handler: bind(f, "importLyrics", func(ctx context.Context, caller Caller, input apitypes.ImportLyricsRequest) (apitypes.Job, error) {
		return deps.Library.ImportLyrics(ctx, caller, input)
	})}
	f.routes["importYouTubePlaylist"] = route{port: deps.Library, handler: bind(f, "importYouTubePlaylist", func(ctx context.Context, caller Caller, input apitypes.ImportYouTubePlaylistRequest) (apitypes.Job, error) {
		return deps.Library.ImportYouTubePlaylist(ctx, caller, input)
	})}
	f.routes["listAlbumTracks"] = route{port: deps.Library, handler: bind(f, "listAlbumTracks", func(ctx context.Context, caller Caller, input apitypes.ListAlbumTracksRequest) (apitypes.AlbumTrackPage, error) {
		return deps.Library.ListAlbumTracks(ctx, caller, input)
	})}
	f.routes["listAlbums"] = route{port: deps.Library, handler: bind(f, "listAlbums", func(ctx context.Context, caller Caller, input apitypes.ListAlbumsRequest) (apitypes.AlbumPage, error) {
		return deps.Library.ListAlbums(ctx, caller, input)
	})}
	f.routes["listArtists"] = route{port: deps.Library, handler: bind(f, "listArtists", func(ctx context.Context, caller Caller, input apitypes.ListArtistsRequest) (apitypes.ArtistPage, error) {
		return deps.Library.ListArtists(ctx, caller, input)
	})}
	f.routes["listJobItems"] = route{port: deps.Jobs, handler: bind(f, "listJobItems", func(ctx context.Context, caller Caller, input apitypes.ListJobItemsRequest) (apitypes.JobItemPage, error) {
		return deps.Jobs.ListJobItems(ctx, caller, input)
	})}
	f.routes["listJobs"] = route{port: deps.Jobs, handler: bind(f, "listJobs", func(ctx context.Context, caller Caller, input apitypes.ListJobsRequest) (apitypes.JobPage, error) {
		return deps.Jobs.ListJobs(ctx, caller, input)
	})}
	f.routes["listLoudness"] = route{port: deps.Library, handler: bind(f, "listLoudness", func(ctx context.Context, caller Caller, input apitypes.ListLoudnessRequest) (apitypes.LoudnessPage, error) {
		return deps.Library.ListLoudness(ctx, caller, input)
	})}
	f.routes["listPlaylistEntries"] = route{port: deps.Playlist, handler: bind(f, "listPlaylistEntries", func(ctx context.Context, caller Caller, input apitypes.ListPlaylistEntriesRequest) (apitypes.PlaylistEntryPage, error) {
		return deps.Playlist.ListPlaylistEntries(ctx, caller, input)
	})}
	f.routes["listPlaylistRecommendations"] = route{port: deps.Playlist, handler: bind(f, "listPlaylistRecommendations", func(ctx context.Context, caller Caller, input apitypes.ListPlaylistRecommendationsRequest) (apitypes.PlaylistRecommendationPage, error) {
		return deps.Playlist.ListPlaylistRecommendations(ctx, caller, input)
	})}
	f.routes["listPlaylists"] = route{port: deps.Playlist, handler: bind(f, "listPlaylists", func(ctx context.Context, caller Caller, input apitypes.ListPlaylistsRequest) (apitypes.PlaylistPage, error) {
		return deps.Playlist.ListPlaylists(ctx, caller, input)
	})}
	f.routes["listTracks"] = route{port: deps.Library, handler: bind(f, "listTracks", func(ctx context.Context, caller Caller, input apitypes.ListTracksRequest) (apitypes.TrackPage, error) {
		return deps.Library.ListTracks(ctx, caller, input)
	})}
	f.routes["normaliseAudio"] = route{port: deps.Library, handler: bind(f, "normaliseAudio", func(ctx context.Context, caller Caller, input apitypes.NormaliseAudioRequest) (apitypes.Job, error) {
		return deps.Library.NormaliseAudio(ctx, caller, input)
	})}
	f.routes["pairPeer"] = route{port: deps.Device, handler: bind(f, "pairPeer", func(ctx context.Context, caller Caller, input apitypes.PairPeerRequest) (apitypes.Job, error) {
		return deps.Device.PairPeer(ctx, caller, input)
	})}
	f.routes["planMtpTransfer"] = route{port: deps.Platform, handler: bind(f, "planMtpTransfer", func(ctx context.Context, caller Caller, input apitypes.PlanMtpTransferRequest) (apitypes.Job, error) {
		return deps.Platform.PlanMtpTransfer(ctx, caller, input)
	})}
	f.routes["proposeSyncMutation"] = route{port: deps.Sync, handler: bind(f, "proposeSyncMutation", func(ctx context.Context, caller Caller, input apitypes.ProposeSyncMutationRequest) (apitypes.Job, error) {
		return deps.Sync.ProposeSyncMutation(ctx, caller, input)
	})}
	f.routes["putLyrics"] = route{port: deps.Library, handler: bind(f, "putLyrics", func(ctx context.Context, caller Caller, input apitypes.PutLyricsRequest) (apitypes.LyricsDocument, error) {
		return deps.Library.PutLyrics(ctx, caller, input)
	})}
	f.routes["readEventBatch"] = route{port: deps.Events, handler: bind(f, "readEventBatch", func(ctx context.Context, caller Caller, input apitypes.ReadEventBatchRequest) (apitypes.EventBatch, error) {
		return deps.Events.ReadEventBatch(ctx, caller, input)
	})}
	f.routes["redeemPairingInvitation"] = route{port: deps.Pairing, handler: bind(f, "redeemPairingInvitation", func(ctx context.Context, caller Caller, input apitypes.RedeemPairingInvitationRequest) (apitypes.DeviceCredential, error) {
		return deps.Pairing.RedeemPairingInvitation(ctx, caller, input)
	})}
	f.routes["registerYouTube"] = route{port: deps.Library, handler: bind(f, "registerYouTube", func(ctx context.Context, caller Caller, input apitypes.RegisterYouTubeRequest) (apitypes.Track, error) {
		return deps.Library.RegisterYouTube(ctx, caller, input)
	})}
	f.routes["reloadTrackTags"] = route{port: deps.Library, handler: bind(f, "reloadTrackTags", func(ctx context.Context, caller Caller, input apitypes.ReloadTrackTagsRequest) (apitypes.Job, error) {
		return deps.Library.ReloadTrackTags(ctx, caller, input)
	})}
	f.routes["removePlaylistEntry"] = route{port: deps.Playlist, handler: bind(f, "removePlaylistEntry", func(ctx context.Context, caller Caller, input apitypes.RemovePlaylistEntryRequest) (apitypes.Playlist, error) {
		return deps.Playlist.RemovePlaylistEntry(ctx, caller, input)
	})}
	f.routes["resolveYouTube"] = route{port: deps.Library, handler: bind(f, "resolveYouTube", func(ctx context.Context, caller Caller, input apitypes.ResolveYouTubeRequest) (apitypes.Job, error) {
		return deps.Library.ResolveYouTube(ctx, caller, input)
	})}
	f.routes["ripDisc"] = route{port: deps.Platform, handler: bind(f, "ripDisc", func(ctx context.Context, caller Caller, input apitypes.RipDiscRequest) (apitypes.Job, error) {
		return deps.Platform.RipDisc(ctx, caller, input)
	})}
	f.routes["runSync"] = route{port: deps.Sync, handler: bind(f, "runSync", func(ctx context.Context, caller Caller, input apitypes.RunSyncRequest) (apitypes.Job, error) {
		return deps.Sync.RunSync(ctx, caller, input)
	})}
	f.routes["scanLibrary"] = route{port: deps.Library, handler: bind(f, "scanLibrary", func(ctx context.Context, caller Caller, input apitypes.ScanLibraryRequest) (apitypes.Job, error) {
		return deps.Library.ScanLibrary(ctx, caller, input)
	})}
	f.routes["searchDiscMetadata"] = route{port: deps.Platform, handler: bind(f, "searchDiscMetadata", func(ctx context.Context, caller Caller, input apitypes.SearchDiscMetadataRequest) (apitypes.Job, error) {
		return deps.Platform.SearchDiscMetadata(ctx, caller, input)
	})}
	f.routes["selectLocalFiles"] = route{port: deps.Platform, handler: bind(f, "selectLocalFiles", func(ctx context.Context, caller Caller, input apitypes.SelectLocalFilesRequest) (apitypes.FileSelection, error) {
		return deps.Platform.SelectLocalFiles(ctx, caller, input)
	})}
	f.routes["setAlbumArtwork"] = route{port: deps.Library, handler: bind(f, "setAlbumArtwork", func(ctx context.Context, caller Caller, input apitypes.SetAlbumArtworkRequest) (apitypes.Job, error) {
		return deps.Library.SetAlbumArtwork(ctx, caller, input)
	})}
	f.routes["setAlbumTrackOrder"] = route{port: deps.Library, handler: bind(f, "setAlbumTrackOrder", func(ctx context.Context, caller Caller, input apitypes.SetAlbumTrackOrderRequest) (apitypes.Album, error) {
		return deps.Library.SetAlbumTrackOrder(ctx, caller, input)
	})}
	f.routes["setLibraryRoots"] = route{port: deps.Library, handler: bind(f, "setLibraryRoots", func(ctx context.Context, caller Caller, input apitypes.SetLibraryRootsRequest) (apitypes.LibraryRoots, error) {
		return deps.Library.SetLibraryRoots(ctx, caller, input)
	})}
	f.routes["setPlaylistEntryOrder"] = route{port: deps.Playlist, handler: bind(f, "setPlaylistEntryOrder", func(ctx context.Context, caller Caller, input apitypes.SetPlaylistEntryOrderRequest) (apitypes.Playlist, error) {
		return deps.Playlist.SetPlaylistEntryOrder(ctx, caller, input)
	})}
	f.routes["shutdownLocalInstance"] = route{port: deps.Platform, handler: bind(f, "shutdownLocalInstance", func(ctx context.Context, caller Caller, input apitypes.ShutdownLocalInstanceRequest) (apitypes.MutationReceipt, error) {
		return deps.Platform.ShutdownLocalInstance(ctx, caller, input)
	})}
	f.routes["startPairingSession"] = route{port: deps.Pairing, handler: bind(f, "startPairingSession", func(ctx context.Context, caller Caller, input apitypes.StartPairingSessionRequest) (apitypes.PairingSession, error) {
		return deps.Pairing.StartPairingSession(ctx, caller, input)
	})}
	f.routes["transferMtpFiles"] = route{port: deps.Platform, handler: bind(f, "transferMtpFiles", func(ctx context.Context, caller Caller, input apitypes.TransferMtpFilesRequest) (apitypes.Job, error) {
		return deps.Platform.TransferMtpFiles(ctx, caller, input)
	})}
	f.routes["updatePlaylist"] = route{port: deps.Playlist, handler: bind(f, "updatePlaylist", func(ctx context.Context, caller Caller, input apitypes.UpdatePlaylistRequest) (apitypes.Playlist, error) {
		return deps.Playlist.UpdatePlaylist(ctx, caller, input)
	})}
	f.routes["updateSettings"] = route{port: deps.Settings, handler: bind(f, "updateSettings", func(ctx context.Context, caller Caller, input apitypes.UpdateSettingsRequest) (apitypes.Settings, error) {
		return deps.Settings.UpdateSettings(ctx, caller, input)
	})}
	f.routes["updateTrackMetadata"] = route{port: deps.Library, handler: bind(f, "updateTrackMetadata", func(ctx context.Context, caller Caller, input apitypes.UpdateTrackMetadataRequest) (apitypes.Job, error) {
		return deps.Library.UpdateTrackMetadata(ctx, caller, input)
	})}
	f.routes["createOfflinePlaybackPlan"] = route{port: deps.Playback, handler: bind(f, "createOfflinePlaybackPlan", func(ctx context.Context, caller Caller, input apitypes.CreateOfflinePlaybackPlanRequest) (apitypes.Job, error) {
		return deps.Playback.CreateOfflinePlaybackPlan(ctx, caller, input)
	})}
	f.routes["deleteMtpEntry"] = route{port: deps.Platform, handler: bind(f, "deleteMtpEntry", func(ctx context.Context, caller Caller, input apitypes.DeleteMtpEntryRequest) (apitypes.Job, error) {
		return deps.Platform.DeleteMtpEntry(ctx, caller, input)
	})}
	return f
}

func (f *Facade) Limits() apitypes.Limits {
	if f.deps.Limits != nil {
		return *f.deps.Limits
	}
	return apitypes.Limits{MaxInlineTrackIds: 5000, MaxQueueEntries: 5000, MaxPageSize: 200, MaxBatchItems: 200, MaxJsonBytes: 1048576, MaxOfflineBytes: "0"}
}

func (f *Facade) OperationAvailability(id string) (bool, string) {
	if id == "getCapabilities" {
		if f.deps.Repository == nil {
			return false, "missingRepository"
		}
		return true, ""
	}
	route, ok := f.routes[id]
	if !ok {
		return false, "notImplemented"
	}
	port := route.port
	if port == nil {
		return false, "missingService"
	}
	if f.deps.Repository == nil {
		return false, "missingRepository"
	}
	if availability, ok := port.(Availability); ok {
		available, reason := availability.OperationAvailability(id)
		if !available {
			if reason == "" {
				reason = "unavailable"
			}
			return false, reason
		}
	}
	return true, ""
}

func (f *Facade) RegisteredOperations() []string {
	ids := make([]string, 0, len(f.routes)+1)
	ids = append(ids, "getCapabilities")
	for id := range f.routes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// RegisterAll is called during startup, before dispatching requests.
func (f *Facade) RegisterAll(d *apicore.Dispatcher) error {
	handlers := make(map[string]apicore.Handler, len(f.routes)+1)
	for id, route := range f.routes {
		handlers[id] = route.handler
	}
	handlers["getCapabilities"] = func(ctx context.Context, r *apicore.Request) (apicore.Result, error) {
		if _, err := apicore.DecodeInput[struct{}](r); err != nil {
			return apicore.Result{}, apicore.InvalidRequest()
		}
		if available, reason := f.OperationAvailability("getCapabilities"); !available {
			return apicore.Result{}, unavailable(reason)
		}
		snap, err := f.deps.Repository.Snapshot(ctx)
		if err != nil {
			return apicore.Result{}, mapError(err)
		}
		defer snap.Close()
		capabilities := ProjectCapabilities(d, f, snap.Revision(), *r)
		if err := snap.Err(); err != nil {
			return apicore.Result{}, mapError(err)
		}
		op, _ := registry.Lookup("getCapabilities")
		return apicore.Result{Status: op.SuccessStatus, Body: capabilities}, nil
	}
	for _, id := range f.RegisteredOperations() {
		if err := d.Register(id, handlers[id]); err != nil {
			return err
		}
	}
	return nil
}

func bind[I, O any](f *Facade, id string, call func(context.Context, Caller, I) (O, error)) apicore.Handler {
	return func(ctx context.Context, r *apicore.Request) (apicore.Result, error) {
		if available, reason := f.OperationAvailability(id); !available {
			return apicore.Result{}, unavailable(reason)
		}
		input, err := apicore.DecodeInput[I](r)
		if err != nil {
			return apicore.Result{}, apicore.InvalidRequest()
		}
		caller := Caller{Principal: r.Principal, RequestID: r.RequestID, Transport: r.Transport}
		value, err := call(ctx, caller, input)
		if err != nil {
			return apicore.Result{}, mapError(err)
		}
		body, err := f.project(ctx, caller, id, value)
		if err != nil {
			return apicore.Result{}, mapError(err)
		}
		op, _ := registry.Lookup(id)
		return apicore.Result{Status: op.SuccessStatus, Body: body}, nil
	}
}

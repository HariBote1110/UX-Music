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
	f.routes["rejectPairingSession"] = route{port: deps.Pairing, handler: bind(f, "rejectPairingSession", func(ctx context.Context, caller Caller, input apitypes.RejectPairingSessionRequest) (apitypes.PairingSession, error) {
		return deps.Pairing.RejectPairingSession(ctx, caller, input)
	})}
	f.routes["approvePairingSession"] = route{port: deps.Pairing, handler: bind(f, "approvePairingSession", func(ctx context.Context, caller Caller, input apitypes.ApprovePairingSessionRequest) (apitypes.PairingSession, error) {
		return deps.Pairing.ApprovePairingSession(ctx, caller, input)
	})}
	f.routes["listPairingSessions"] = route{port: deps.Pairing, handler: bind(f, "listPairingSessions", func(ctx context.Context, caller Caller, input apitypes.ListPairingSessionsRequest) (apitypes.PairingSessionPage, error) {
		return deps.Pairing.ListPairingSessions(ctx, caller, input)
	})}
	f.routes["listPlaylistRecommendationTracks"] = route{port: deps.Playlist, handler: bind(f, "listPlaylistRecommendationTracks", func(ctx context.Context, caller Caller, input apitypes.ListPlaylistRecommendationTracksRequest) (apitypes.TrackPage, error) {
		return deps.Playlist.ListPlaylistRecommendationTracks(ctx, caller, input)
	})}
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
	f.routes["previewNormalisation"] = route{port: deps.Library, handler: bind(f, "previewNormalisation", func(ctx context.Context, caller Caller, input apitypes.PreviewNormalisationRequest) (apitypes.Job, error) {
		return deps.Library.PreviewNormalisation(ctx, caller, input)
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
	f.routes["grantDroppedFiles"] = route{port: deps.Platform, handler: bind(f, "grantDroppedFiles", func(ctx context.Context, caller Caller, input apitypes.GrantDroppedFilesRequest) (apitypes.FileSelection, error) {
		return deps.Platform.GrantDroppedFiles(ctx, caller, input)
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
	f.routes["deleteMtpEntry"] = route{port: deps.Platform, handler: bind(f, "deleteMtpEntry", func(ctx context.Context, caller Caller, input apitypes.DeleteMtpEntryRequest) (apitypes.Job, error) {
		return deps.Platform.DeleteMtpEntry(ctx, caller, input)
	})}
	f.registerPlaybackRoutes()
	f.registerPhase3Routes()
	return f
}

func extension[T any](port any) T {
	value, _ := port.(T)
	return value
}

func (f *Facade) registerPhase3Routes() {
	library := extension[LibraryService](f.deps.Library)
	pairing := extension[PairingService](f.deps.Pairing)
	device := extension[Phase3DeviceService](f.deps.Device)
	media := extension[Phase3MediaService](f.deps.Media)
	platform := extension[PlatformService](f.deps.Platform)
	sync := extension[Phase3SyncService](f.deps.Sync)
	upload := extension[UploadService](f.deps.Upload)
	relay := extension[RelayService](f.deps.Relay)
	f.routes["ackSyncChanges"] = route{port: sync, handler: bind(f, "ackSyncChanges", func(ctx context.Context, caller Caller, input apitypes.AckSyncChangesRequest) (apitypes.MutationReceipt, error) {
		return sync.AckSyncChanges(ctx, caller, input)
	})}
	f.routes["beginEmbedSession"] = route{port: library, handler: bind(f, "beginEmbedSession", func(ctx context.Context, caller Caller, input apitypes.BeginEmbedSessionRequest) (apitypes.EmbedSessionDescriptor, error) {
		return library.BeginEmbedSession(ctx, caller, input)
	})}
	f.routes["cancelPairingInvitation"] = route{port: pairing, handler: bind(f, "cancelPairingInvitation", func(ctx context.Context, caller Caller, input apitypes.CancelPairingInvitationRequest) (apitypes.PairingInvitation, error) {
		return pairing.CancelPairingInvitation(ctx, caller, input)
	})}
	f.routes["cancelUpload"] = route{port: upload, handler: bind(f, "cancelUpload", func(ctx context.Context, caller Caller, input apitypes.CancelUploadRequest) (apitypes.MutationReceipt, error) {
		return upload.CancelUpload(ctx, caller, input)
	})}
	f.routes["closeMtpSession"] = route{port: platform, handler: bind(f, "closeMtpSession", func(ctx context.Context, caller Caller, input apitypes.CloseMtpSessionRequest) (apitypes.MutationReceipt, error) {
		return platform.CloseMtpSession(ctx, caller, input)
	})}
	f.routes["commitUpload"] = route{port: upload, handler: bind(f, "commitUpload", func(ctx context.Context, caller Caller, input apitypes.CommitUploadRequest) (apitypes.Asset, error) {
		return upload.CommitUpload(ctx, caller, input)
	})}
	f.routes["createMtpDirectory"] = route{port: platform, handler: bind(f, "createMtpDirectory", func(ctx context.Context, caller Caller, input apitypes.CreateMtpDirectoryRequest) (apitypes.MtpEntry, error) {
		return platform.CreateMtpDirectory(ctx, caller, input)
	})}
	f.routes["createRelay"] = route{port: relay, handler: bind(f, "createRelay", func(ctx context.Context, caller Caller, input apitypes.CreateRelayRequest) (apitypes.Relay, error) {
		return relay.CreateRelay(ctx, caller, input)
	})}
	f.routes["createSyncSnapshot"] = route{port: sync, handler: bind(f, "createSyncSnapshot", func(ctx context.Context, caller Caller, input apitypes.CreateSyncSnapshotRequest) (apitypes.SyncSnapshot, error) {
		return sync.CreateSyncSnapshot(ctx, caller, input)
	})}
	f.routes["createUpload"] = route{port: upload, handler: bind(f, "createUpload", func(ctx context.Context, caller Caller, input apitypes.CreateUploadRequest) (apitypes.Upload, error) {
		return upload.CreateUpload(ctx, caller, input)
	})}
	f.routes["ejectDisc"] = route{port: platform, handler: bind(f, "ejectDisc", func(ctx context.Context, caller Caller, input apitypes.EjectDiscRequest) (apitypes.MutationReceipt, error) {
		return platform.EjectDisc(ctx, caller, input)
	})}
	f.routes["ejectMtpDevice"] = route{port: platform, handler: bind(f, "ejectMtpDevice", func(ctx context.Context, caller Caller, input apitypes.EjectMtpDeviceRequest) (apitypes.MutationReceipt, error) {
		return platform.EjectMtpDevice(ctx, caller, input)
	})}
	f.routes["endEmbedSession"] = route{port: library, handler: bind(f, "endEmbedSession", func(ctx context.Context, caller Caller, input apitypes.EndEmbedSessionRequest) (apitypes.MutationReceipt, error) {
		return library.EndEmbedSession(ctx, caller, input)
	})}
	f.routes["getCache"] = route{port: media, handler: bind(f, "getCache", func(ctx context.Context, caller Caller, input apitypes.GetCacheRequest) (apitypes.CacheState, error) {
		return media.GetCache(ctx, caller, input)
	})}
	f.routes["getCollectionPreferences"] = route{port: library, handler: bind(f, "getCollectionPreferences", func(ctx context.Context, caller Caller, input apitypes.GetCollectionPreferencesRequest) (apitypes.CollectionPreferencePage, error) {
		return library.GetCollectionPreferences(ctx, caller, input)
	})}
	f.routes["getDependencies"] = route{port: platform, handler: bind(f, "getDependencies", func(ctx context.Context, caller Caller, input apitypes.GetDependenciesRequest) (apitypes.DependencyStatus, error) {
		return platform.GetDependencies(ctx, caller, input)
	})}
	f.routes["getDiagnostics"] = route{port: platform, handler: bind(f, "getDiagnostics", func(ctx context.Context, caller Caller, input apitypes.GetDiagnosticsRequest) (apitypes.DiagnosticSnapshot, error) {
		return platform.GetDiagnostics(ctx, caller, input)
	})}
	f.routes["getLocalInstanceStatus"] = route{port: platform, handler: bind(f, "getLocalInstanceStatus", func(ctx context.Context, caller Caller, input apitypes.GetLocalInstanceStatusRequest) (apitypes.LocalInstanceStatus, error) {
		return platform.GetLocalInstanceStatus(ctx, caller, input)
	})}
	f.routes["getNetworkStatus"] = route{port: device, handler: bind(f, "getNetworkStatus", func(ctx context.Context, caller Caller, input apitypes.GetNetworkStatusRequest) (apitypes.NetworkStatus, error) {
		return device.GetNetworkStatus(ctx, caller, input)
	})}
	f.routes["getPairingInvitation"] = route{port: pairing, handler: bind(f, "getPairingInvitation", func(ctx context.Context, caller Caller, input apitypes.GetPairingInvitationRequest) (apitypes.PairingInvitation, error) {
		return pairing.GetPairingInvitation(ctx, caller, input)
	})}
	f.routes["getPairingSession"] = route{port: pairing, handler: bind(f, "getPairingSession", func(ctx context.Context, caller Caller, input apitypes.GetPairingSessionRequest) (apitypes.PairingSession, error) {
		return pairing.GetPairingSession(ctx, caller, input)
	})}
	f.routes["getSidecarAssignment"] = route{port: device, handler: bind(f, "getSidecarAssignment", func(ctx context.Context, caller Caller, input apitypes.GetSidecarAssignmentRequest) (apitypes.SidecarAssignment, error) {
		return device.GetSidecarAssignment(ctx, caller, input)
	})}
	f.routes["getSyncPolicy"] = route{port: sync, handler: bind(f, "getSyncPolicy", func(ctx context.Context, caller Caller, input apitypes.GetSyncPolicyRequest) (apitypes.SyncPolicy, error) {
		return sync.GetSyncPolicy(ctx, caller, input)
	})}
	f.routes["getVisualisation"] = route{port: platform, handler: bind(f, "getVisualisation", func(ctx context.Context, caller Caller, input apitypes.GetVisualisationRequest) (apitypes.VisualisationFrame, error) {
		return platform.GetVisualisation(ctx, caller, input)
	})}
	f.routes["importLegacyDevicePreferences"] = route{port: device, handler: bind(f, "importLegacyDevicePreferences", func(ctx context.Context, caller Caller, input apitypes.ImportLegacyDevicePreferencesRequest) (apitypes.MutationReceipt, error) {
		return device.ImportLegacyDevicePreferences(ctx, caller, input)
	})}
	f.routes["importSyncChanges"] = route{port: sync, handler: bind(f, "importSyncChanges", func(ctx context.Context, caller Caller, input apitypes.ImportSyncChangesRequest) (apitypes.SyncImportResult, error) {
		return sync.ImportSyncChanges(ctx, caller, input)
	})}
	f.routes["listDevices"] = route{port: device, handler: bind(f, "listDevices", func(ctx context.Context, caller Caller, input apitypes.ListDevicesRequest) (apitypes.DevicePage, error) {
		return device.ListDevices(ctx, caller, input)
	})}
	f.routes["listDiscs"] = route{port: platform, handler: bind(f, "listDiscs", func(ctx context.Context, caller Caller, input apitypes.ListDiscsRequest) (apitypes.DiscPage, error) {
		return platform.ListDiscs(ctx, caller, input)
	})}
	f.routes["listMtpDevices"] = route{port: platform, handler: bind(f, "listMtpDevices", func(ctx context.Context, caller Caller, input apitypes.ListMtpDevicesRequest) (apitypes.MtpDevicePage, error) {
		return platform.ListMtpDevices(ctx, caller, input)
	})}
	f.routes["listMtpEntries"] = route{port: platform, handler: bind(f, "listMtpEntries", func(ctx context.Context, caller Caller, input apitypes.ListMtpEntriesRequest) (apitypes.MtpEntryPage, error) {
		return platform.ListMtpEntries(ctx, caller, input)
	})}
	f.routes["listMtpStorages"] = route{port: platform, handler: bind(f, "listMtpStorages", func(ctx context.Context, caller Caller, input apitypes.ListMtpStoragesRequest) (apitypes.MtpStoragePage, error) {
		return platform.ListMtpStorages(ctx, caller, input)
	})}
	f.routes["listPairingInvitations"] = route{port: pairing, handler: bind(f, "listPairingInvitations", func(ctx context.Context, caller Caller, input apitypes.ListPairingInvitationsRequest) (apitypes.PairingInvitationPage, error) {
		return pairing.ListPairingInvitations(ctx, caller, input)
	})}
	f.routes["listRelays"] = route{port: relay, handler: bind(f, "listRelays", func(ctx context.Context, caller Caller, input apitypes.ListRelaysRequest) (apitypes.RelayPage, error) {
		return relay.ListRelays(ctx, caller, input)
	})}
	f.routes["listSyncChanges"] = route{port: sync, handler: bind(f, "listSyncChanges", func(ctx context.Context, caller Caller, input apitypes.ListSyncChangesRequest) (apitypes.SyncChangePage, error) {
		return sync.ListSyncChanges(ctx, caller, input)
	})}
	f.routes["openMtpSession"] = route{port: platform, handler: bind(f, "openMtpSession", func(ctx context.Context, caller Caller, input apitypes.OpenMtpSessionRequest) (apitypes.MtpSession, error) {
		return platform.OpenMtpSession(ctx, caller, input)
	})}
	f.routes["planPrefetch"] = route{port: media, handler: bind(f, "planPrefetch", func(ctx context.Context, caller Caller, input apitypes.PlanPrefetchRequest) (apitypes.TransferPlan, error) {
		return media.PlanPrefetch(ctx, caller, input)
	})}
	f.routes["readRelay"] = route{port: relay, handler: bind(f, "readRelay", func(ctx context.Context, caller Caller, input apitypes.ReadRelayRequest) (apitypes.RelayStreamDescriptor, error) {
		return relay.ReadRelay(ctx, caller, input)
	})}
	f.routes["readSyncSnapshot"] = route{port: sync, handler: bind(f, "readSyncSnapshot", func(ctx context.Context, caller Caller, input apitypes.ReadSyncSnapshotRequest) (apitypes.SyncSnapshotPage, error) {
		return sync.ReadSyncSnapshot(ctx, caller, input)
	})}
	f.routes["reportEmbedEngine"] = route{port: library, handler: bind(f, "reportEmbedEngine", func(ctx context.Context, caller Caller, input apitypes.ReportEmbedEngineRequest) (apitypes.ReportAck, error) {
		return library.ReportEmbedEngine(ctx, caller, input)
	})}
	f.routes["revokeDevice"] = route{port: pairing, handler: bind(f, "revokeDevice", func(ctx context.Context, caller Caller, input apitypes.RevokeDeviceRequest) (apitypes.MutationReceipt, error) {
		return pairing.RevokeDevice(ctx, caller, input)
	})}
	f.routes["rotateCredential"] = route{port: pairing, handler: bind(f, "rotateCredential", func(ctx context.Context, caller Caller, input apitypes.RotateCredentialRequest) (apitypes.DeviceCredential, error) {
		return pairing.RotateCredential(ctx, caller, input)
	})}
	f.routes["selectDiscMetadata"] = route{port: platform, handler: bind(f, "selectDiscMetadata", func(ctx context.Context, caller Caller, input apitypes.SelectDiscMetadataRequest) (apitypes.DiscMetadata, error) {
		return platform.SelectDiscMetadata(ctx, caller, input)
	})}
	f.routes["setCachePolicy"] = route{port: media, handler: bind(f, "setCachePolicy", func(ctx context.Context, caller Caller, input apitypes.SetCachePolicyRequest) (apitypes.CacheState, error) {
		return media.SetCachePolicy(ctx, caller, input)
	})}
	f.routes["setCollectionPreferences"] = route{port: library, handler: bind(f, "setCollectionPreferences", func(ctx context.Context, caller Caller, input apitypes.SetCollectionPreferencesRequest) (apitypes.CollectionPreferencePage, error) {
		return library.SetCollectionPreferences(ctx, caller, input)
	})}
	f.routes["setSidecarAssignment"] = route{port: device, handler: bind(f, "setSidecarAssignment", func(ctx context.Context, caller Caller, input apitypes.SetSidecarAssignmentRequest) (apitypes.SidecarAssignment, error) {
		return device.SetSidecarAssignment(ctx, caller, input)
	})}
	f.routes["setSyncPeerAuthorisation"] = route{port: sync, handler: bind(f, "setSyncPeerAuthorisation", func(ctx context.Context, caller Caller, input apitypes.SetSyncPeerAuthorisationRequest) (apitypes.PeerAuthorisation, error) {
		return sync.SetSyncPeerAuthorisation(ctx, caller, input)
	})}
	f.routes["setSyncPolicy"] = route{port: sync, handler: bind(f, "setSyncPolicy", func(ctx context.Context, caller Caller, input apitypes.SetSyncPolicyRequest) (apitypes.SyncPolicy, error) {
		return sync.SetSyncPolicy(ctx, caller, input)
	})}
	f.routes["stopRelay"] = route{port: relay, handler: bind(f, "stopRelay", func(ctx context.Context, caller Caller, input apitypes.StopRelayRequest) (apitypes.MutationReceipt, error) {
		return relay.StopRelay(ctx, caller, input)
	})}
	f.routes["updateDevice"] = route{port: device, handler: bind(f, "updateDevice", func(ctx context.Context, caller Caller, input apitypes.UpdateDeviceRequest) (apitypes.Device, error) {
		return device.UpdateDevice(ctx, caller, input)
	})}
	f.routes["writeUpload"] = route{port: upload, handler: bind(f, "writeUpload", func(ctx context.Context, caller Caller, input apitypes.WriteUploadRequest) (apitypes.UploadOffset, error) {
		return upload.WriteUpload(ctx, caller, input)
	})}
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
	if id == "readMedia" || id == "subscribeEvents" {
		return false, "transportHandlerRequired"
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
	return serviceAvailability(port, id)
}

func serviceAvailability(port any, id string) (bool, string) {
	if port == nil {
		return false, "missingService"
	}
	if availability, ok := port.(Availability); ok {
		available, reason := availability.OperationAvailability(id)
		if !available && reason == "" {
			reason = "unavailable"
		}
		return available, reason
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
		op, known := registry.Lookup("getCapabilities")
		if !known {
			return apicore.Result{}, apicore.InternalError()
		}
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
		// Fail before any side effect if the operation is absent from the
		// registry: without an entry there is no success status to report.
		op, known := registry.Lookup(id)
		if !known {
			return apicore.Result{}, apicore.InternalError()
		}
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
		return apicore.Result{Status: op.SuccessStatus, Body: body}, nil
	}
}

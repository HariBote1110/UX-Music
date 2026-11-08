package phase3adapters

import (
	"context"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
)

type libraryPort struct{ c *Composition }

var _ application.LibraryService = (*libraryPort)(nil)

func (p *libraryPort) OperationAvailability(op string) (bool, string) {
	switch op {
	case "getTrack":
		return availability(p.c.catalog, op)
	case "getAlbum":
		return availability(p.c.catalog, op)
	case "getArtist":
		return availability(p.c.catalog, op)
	case "getLibraryRoots":
		return availability(p.c.catalog, op)
	case "setAlbumTrackOrder":
		return availability(p.c.catalog, op)
	case "setLibraryRoots":
		return availability(p.c.catalog, op)
	case "setCollectionPreferences":
		return availability(p.c.catalog, op)
	case "listTracks":
		return availability(p.c.catalog, op)
	case "listAlbumTracks":
		return availability(p.c.catalog, op)
	case "listAlbums":
		return availability(p.c.catalog, op)
	case "listArtists":
		return availability(p.c.catalog, op)
	case "listLoudness":
		return availability(p.c.catalog, op)
	case "getCollectionPreferences":
		return availability(p.c.catalog, op)
	case "scanLibrary":
		return availability(p.c.libraryJobs, op)
	case "importLocalFiles":
		return availability(p.c.libraryJobs, op)
	case "deleteTracks":
		return availability(p.c.libraryJobs, op)
	case "getTrackMetadata":
		return availability(p.c.metadata, op)
	case "updateTrackMetadata":
		return availability(p.c.metadata, op)
	case "reloadTrackTags":
		return availability(p.c.metadata, op)
	case "setAlbumArtwork":
		return availability(p.c.metadata, op)
	case "analyseLoudness":
		return availability(p.c.loudness, op)
	case "normaliseAudio":
		return availability(p.c.loudness, op)
	case "previewNormalisation":
		return availability(p.c.loudness, op)
	case "getLyrics":
		return availability(p.c.lyrics, op)
	case "putLyrics":
		return availability(p.c.lyrics, op)
	case "exportLyrics":
		return availability(p.c.lyrics, op)
	case "importLyrics":
		return availability(p.c.lyrics, op)
	case "beginEmbedSession":
		return availability(p.c.youtube, op)
	case "endEmbedSession":
		return availability(p.c.youtube, op)
	case "reportEmbedEngine":
		return availability(p.c.youtube, op)
	case "registerYouTube":
		return availability(p.c.youtube, op)
	case "resolveYouTube":
		return availability(p.c.youtube, op)
	case "importYouTubePlaylist":
		return availability(p.c.youtube, op)
	default:
		return false, "notImplemented"
	}
}
func (p *libraryPort) GetTrack(ctx context.Context, c application.Caller, q api.GetTrackRequest) (api.Track, error) {
	return p.c.catalog.GetTrack(ctx, c, q)
}
func (p *libraryPort) GetAlbum(ctx context.Context, c application.Caller, q api.GetAlbumRequest) (api.Album, error) {
	return p.c.catalog.GetAlbum(ctx, c, q)
}
func (p *libraryPort) GetArtist(ctx context.Context, c application.Caller, q api.GetArtistRequest) (api.Artist, error) {
	return p.c.catalog.GetArtist(ctx, c, q)
}
func (p *libraryPort) GetLibraryRoots(ctx context.Context, c application.Caller, q api.GetLibraryRootsRequest) (api.LibraryRoots, error) {
	return p.c.catalog.GetLibraryRoots(ctx, c, q)
}
func (p *libraryPort) SetAlbumTrackOrder(ctx context.Context, c application.Caller, q api.SetAlbumTrackOrderRequest) (api.Album, error) {
	return p.c.catalog.SetAlbumTrackOrder(ctx, c, q)
}
func (p *libraryPort) SetLibraryRoots(ctx context.Context, c application.Caller, q api.SetLibraryRootsRequest) (api.LibraryRoots, error) {
	return p.c.catalog.SetLibraryRoots(ctx, c, q)
}
func (p *libraryPort) SetCollectionPreferences(ctx context.Context, c application.Caller, q api.SetCollectionPreferencesRequest) (api.CollectionPreferencePage, error) {
	return p.c.catalog.SetCollectionPreferences(ctx, c, q)
}
func (p *libraryPort) ListTracks(ctx context.Context, c application.Caller, q api.ListTracksRequest) (api.TrackPage, error) {
	return p.c.catalog.ListTracks(ctx, c, q)
}
func (p *libraryPort) ListAlbumTracks(ctx context.Context, c application.Caller, q api.ListAlbumTracksRequest) (api.AlbumTrackPage, error) {
	return p.c.catalog.ListAlbumTracks(ctx, c, q)
}
func (p *libraryPort) ListAlbums(ctx context.Context, c application.Caller, q api.ListAlbumsRequest) (api.AlbumPage, error) {
	return p.c.catalog.ListAlbums(ctx, c, q)
}
func (p *libraryPort) ListArtists(ctx context.Context, c application.Caller, q api.ListArtistsRequest) (api.ArtistPage, error) {
	return p.c.catalog.ListArtists(ctx, c, q)
}
func (p *libraryPort) ListLoudness(ctx context.Context, c application.Caller, q api.ListLoudnessRequest) (api.LoudnessPage, error) {
	return p.c.catalog.ListLoudness(ctx, c, q)
}
func (p *libraryPort) GetCollectionPreferences(ctx context.Context, c application.Caller, q api.GetCollectionPreferencesRequest) (api.CollectionPreferencePage, error) {
	return p.c.catalog.GetCollectionPreferences(ctx, c, q)
}
func (p *libraryPort) ScanLibrary(ctx context.Context, c application.Caller, q api.ScanLibraryRequest) (api.Job, error) {
	return p.c.libraryJobs.ScanLibrary(ctx, c, q)
}
func (p *libraryPort) DeleteTracks(ctx context.Context, c application.Caller, q api.DeleteTracksRequest) (api.Job, error) {
	return p.c.libraryJobs.DeleteTracks(ctx, c, q)
}
func (p *libraryPort) GetTrackMetadata(ctx context.Context, c application.Caller, q api.GetTrackMetadataRequest) (api.TrackMetadataSnapshot, error) {
	return p.c.metadata.GetTrackMetadata(ctx, c, q)
}
func (p *libraryPort) UpdateTrackMetadata(ctx context.Context, c application.Caller, q api.UpdateTrackMetadataRequest) (api.Job, error) {
	return p.c.metadata.UpdateTrackMetadata(ctx, c, q)
}
func (p *libraryPort) ReloadTrackTags(ctx context.Context, c application.Caller, q api.ReloadTrackTagsRequest) (api.Job, error) {
	return p.c.metadata.ReloadTrackTags(ctx, c, q)
}
func (p *libraryPort) SetAlbumArtwork(ctx context.Context, c application.Caller, q api.SetAlbumArtworkRequest) (api.Job, error) {
	return p.c.metadata.SetAlbumArtwork(ctx, c, q)
}
func (p *libraryPort) AnalyseLoudness(ctx context.Context, c application.Caller, q api.AnalyseLoudnessRequest) (api.Job, error) {
	return p.c.loudness.AnalyseLoudness(ctx, c, q)
}
func (p *libraryPort) NormaliseAudio(ctx context.Context, c application.Caller, q api.NormaliseAudioRequest) (api.Job, error) {
	return p.c.loudness.NormaliseAudio(ctx, c, q)
}
func (p *libraryPort) PreviewNormalisation(ctx context.Context, c application.Caller, q api.PreviewNormalisationRequest) (api.Job, error) {
	return p.c.loudness.PreviewNormalisation(ctx, c, q)
}
func (p *libraryPort) GetLyrics(ctx context.Context, c application.Caller, q api.GetLyricsRequest) (api.LyricsDocument, error) {
	return p.c.lyrics.GetLyrics(ctx, c, q)
}
func (p *libraryPort) PutLyrics(ctx context.Context, c application.Caller, q api.PutLyricsRequest) (api.LyricsDocument, error) {
	return p.c.lyrics.PutLyrics(ctx, c, q)
}
func (p *libraryPort) ExportLyrics(ctx context.Context, c application.Caller, q api.ExportLyricsRequest) (api.TextAssetDescriptor, error) {
	return p.c.lyrics.ExportLyrics(ctx, c, q)
}
func (p *libraryPort) ImportLyrics(ctx context.Context, c application.Caller, q api.ImportLyricsRequest) (api.Job, error) {
	return p.c.lyrics.ImportLyrics(ctx, c, q)
}
func (p *libraryPort) BeginEmbedSession(ctx context.Context, c application.Caller, q api.BeginEmbedSessionRequest) (api.EmbedSessionDescriptor, error) {
	return p.c.youtube.BeginEmbedSession(ctx, c, q)
}
func (p *libraryPort) EndEmbedSession(ctx context.Context, c application.Caller, q api.EndEmbedSessionRequest) (api.MutationReceipt, error) {
	return p.c.youtube.EndEmbedSession(ctx, c, q)
}
func (p *libraryPort) ReportEmbedEngine(ctx context.Context, c application.Caller, q api.ReportEmbedEngineRequest) (api.ReportAck, error) {
	return p.c.youtube.ReportEmbedEngine(ctx, c, q)
}
func (p *libraryPort) RegisterYouTube(ctx context.Context, c application.Caller, q api.RegisterYouTubeRequest) (api.Track, error) {
	return p.c.youtube.RegisterYouTube(ctx, c, q)
}
func (p *libraryPort) ResolveYouTube(ctx context.Context, c application.Caller, q api.ResolveYouTubeRequest) (api.Job, error) {
	return p.c.youtube.ResolveYouTube(ctx, c, q)
}
func (p *libraryPort) ImportYouTubePlaylist(ctx context.Context, c application.Caller, q api.ImportYouTubePlaylistRequest) (api.Job, error) {
	return p.c.youtube.ImportYouTubePlaylist(ctx, c, q)
}

type platformPort struct{ c *Composition }

var _ application.PlatformService = (*platformPort)(nil)

func (p *platformPort) OperationAvailability(op string) (bool, string) {
	switch op {
	case "selectLocalFiles":
		return availability(p.c.platform, op)
	case "grantDroppedFiles":
		return availability(p.c.platform, op)
	case "shutdownLocalInstance":
		return availability(p.c.platform, op)
	case "getDependencies":
		return availability(p.c.platform, op)
	case "getDiagnostics":
		return availability(p.c.platform, op)
	case "getVisualisation":
		return availability(p.c.platform, op)
	case "getLocalInstanceStatus":
		return availability(p.c.platform, op)
	case "openMtpSession":
		return availability(p.c.mtp, op)
	case "closeMtpSession":
		return availability(p.c.mtp, op)
	case "ejectMtpDevice":
		return availability(p.c.mtp, op)
	case "createMtpDirectory":
		return availability(p.c.mtp, op)
	case "planMtpTransfer":
		return availability(p.c.mtp, op)
	case "transferMtpFiles":
		return availability(p.c.mtp, op)
	case "deleteMtpEntry":
		return availability(p.c.mtp, op)
	case "listMtpDevices":
		return availability(p.c.mtp, op)
	case "listMtpStorages":
		return availability(p.c.mtp, op)
	case "listMtpEntries":
		return availability(p.c.mtp, op)
	case "listDiscs":
		return availability(p.c.disc, op)
	case "searchDiscMetadata":
		return availability(p.c.disc, op)
	case "selectDiscMetadata":
		return availability(p.c.disc, op)
	case "ripDisc":
		return availability(p.c.disc, op)
	case "ejectDisc":
		return availability(p.c.disc, op)
	default:
		return false, "notImplemented"
	}
}
func (p *platformPort) SelectLocalFiles(ctx context.Context, c application.Caller, q api.SelectLocalFilesRequest) (api.FileSelection, error) {
	return p.c.platform.SelectLocalFiles(ctx, c, q)
}
func (p *platformPort) GrantDroppedFiles(ctx context.Context, c application.Caller, q api.GrantDroppedFilesRequest) (api.FileSelection, error) {
	return p.c.platform.GrantDroppedFiles(ctx, c, q)
}
func (p *platformPort) ShutdownLocalInstance(ctx context.Context, c application.Caller, q api.ShutdownLocalInstanceRequest) (api.MutationReceipt, error) {
	return p.c.platform.ShutdownLocalInstance(ctx, c, q)
}
func (p *platformPort) GetDependencies(ctx context.Context, c application.Caller, q api.GetDependenciesRequest) (api.DependencyStatus, error) {
	return p.c.platform.GetDependencies(ctx, c, q)
}
func (p *platformPort) GetDiagnostics(ctx context.Context, c application.Caller, q api.GetDiagnosticsRequest) (api.DiagnosticSnapshot, error) {
	return p.c.platform.GetDiagnostics(ctx, c, q)
}
func (p *platformPort) GetVisualisation(ctx context.Context, c application.Caller, q api.GetVisualisationRequest) (api.VisualisationFrame, error) {
	return p.c.platform.GetVisualisation(ctx, c, q)
}
func (p *platformPort) GetLocalInstanceStatus(ctx context.Context, c application.Caller, q api.GetLocalInstanceStatusRequest) (api.LocalInstanceStatus, error) {
	return p.c.platform.GetLocalInstanceStatus(ctx, c, q)
}
func (p *platformPort) OpenMtpSession(ctx context.Context, c application.Caller, q api.OpenMtpSessionRequest) (api.MtpSession, error) {
	return p.c.mtp.OpenMtpSession(ctx, c, q)
}
func (p *platformPort) CloseMtpSession(ctx context.Context, c application.Caller, q api.CloseMtpSessionRequest) (api.MutationReceipt, error) {
	return p.c.mtp.CloseMtpSession(ctx, c, q)
}
func (p *platformPort) EjectMtpDevice(ctx context.Context, c application.Caller, q api.EjectMtpDeviceRequest) (api.MutationReceipt, error) {
	return p.c.mtp.EjectMtpDevice(ctx, c, q)
}
func (p *platformPort) CreateMtpDirectory(ctx context.Context, c application.Caller, q api.CreateMtpDirectoryRequest) (api.MtpEntry, error) {
	return p.c.mtp.CreateMtpDirectory(ctx, c, q)
}
func (p *platformPort) PlanMtpTransfer(ctx context.Context, c application.Caller, q api.PlanMtpTransferRequest) (api.Job, error) {
	return p.c.mtp.PlanMtpTransfer(ctx, c, q)
}
func (p *platformPort) TransferMtpFiles(ctx context.Context, c application.Caller, q api.TransferMtpFilesRequest) (api.Job, error) {
	return p.c.mtp.TransferMtpFiles(ctx, c, q)
}
func (p *platformPort) DeleteMtpEntry(ctx context.Context, c application.Caller, q api.DeleteMtpEntryRequest) (api.Job, error) {
	return p.c.mtp.DeleteMtpEntry(ctx, c, q)
}
func (p *platformPort) ListMtpDevices(ctx context.Context, c application.Caller, q api.ListMtpDevicesRequest) (api.MtpDevicePage, error) {
	return p.c.mtp.ListMtpDevices(ctx, c, q)
}
func (p *platformPort) ListMtpStorages(ctx context.Context, c application.Caller, q api.ListMtpStoragesRequest) (api.MtpStoragePage, error) {
	return p.c.mtp.ListMtpStorages(ctx, c, q)
}
func (p *platformPort) ListMtpEntries(ctx context.Context, c application.Caller, q api.ListMtpEntriesRequest) (api.MtpEntryPage, error) {
	return p.c.mtp.ListMtpEntries(ctx, c, q)
}
func (p *platformPort) ListDiscs(ctx context.Context, c application.Caller, q api.ListDiscsRequest) (api.DiscPage, error) {
	return p.c.disc.ListDiscs(ctx, c, q)
}
func (p *platformPort) SearchDiscMetadata(ctx context.Context, c application.Caller, q api.SearchDiscMetadataRequest) (api.Job, error) {
	return p.c.disc.SearchDiscMetadata(ctx, c, q)
}
func (p *platformPort) SelectDiscMetadata(ctx context.Context, c application.Caller, q api.SelectDiscMetadataRequest) (api.DiscMetadata, error) {
	return p.c.disc.SelectDiscMetadata(ctx, c, q)
}
func (p *platformPort) RipDisc(ctx context.Context, c application.Caller, q api.RipDiscRequest) (api.Job, error) {
	return p.c.disc.RipDisc(ctx, c, q)
}
func (p *platformPort) EjectDisc(ctx context.Context, c application.Caller, q api.EjectDiscRequest) (api.MutationReceipt, error) {
	return p.c.disc.EjectDisc(ctx, c, q)
}

type mediaPort struct{ c *Composition }

var _ application.Phase3MediaService = (*mediaPort)(nil)

func (p *mediaPort) OperationAvailability(op string) (bool, string) {
	switch op {
	case "getCache":
		return availability(p.c.downloads, op)
	case "setCachePolicy":
		return availability(p.c.downloads, op)
	case "evictCache":
		return availability(p.c.downloads, op)
	case "downloadTracks":
		return availability(p.c.downloads, op)
	case "planPrefetch":
		return availability(p.c.downloads, op)
	default:
		return availability(p.c.current().MediaPort, op)
	}
}
func (p *mediaPort) GetCache(ctx context.Context, c application.Caller, q api.GetCacheRequest) (api.CacheState, error) {
	return p.c.downloads.GetCache(ctx, c, q)
}
func (p *mediaPort) SetCachePolicy(ctx context.Context, c application.Caller, q api.SetCachePolicyRequest) (api.CacheState, error) {
	return p.c.downloads.SetCachePolicy(ctx, c, q)
}
func (p *mediaPort) EvictCache(ctx context.Context, c application.Caller, q api.EvictCacheRequest) (api.Job, error) {
	return p.c.downloads.EvictCache(ctx, c, q)
}
func (p *mediaPort) DownloadTracks(ctx context.Context, c application.Caller, q api.DownloadTracksRequest) (api.Job, error) {
	return p.c.downloads.DownloadTracks(ctx, c, q)
}
func (p *mediaPort) PlanPrefetch(ctx context.Context, c application.Caller, q api.PlanPrefetchRequest) (api.TransferPlan, error) {
	return p.c.downloads.PlanPrefetch(ctx, c, q)
}

type devicePort struct{ c *Composition }

var _ application.Phase3DeviceService = (*devicePort)(nil)

func (p *devicePort) OperationAvailability(op string) (bool, string) {
	switch op {
	case "listDevices":
		return availability(p.c.device, op)
	case "updateDevice":
		return availability(p.c.device, op)
	case "getSidecarAssignment":
		return availability(p.c.device, op)
	case "setSidecarAssignment":
		return availability(p.c.device, op)
	case "getNetworkStatus":
		return availability(p.c.device, op)
	case "discoverDevices":
		return availability(p.c.device, op)
	case "pairPeer":
		return availability(p.c.device, op)
	case "getIdentity":
		return true, ""
	case "importLegacyDevicePreferences":
		return true, ""
	default:
		return false, "notImplemented"
	}
}
func (p *devicePort) ListDevices(ctx context.Context, c application.Caller, q api.ListDevicesRequest) (api.DevicePage, error) {
	return p.c.device.ListDevices(ctx, c, q)
}
func (p *devicePort) UpdateDevice(ctx context.Context, c application.Caller, q api.UpdateDeviceRequest) (api.Device, error) {
	return p.c.device.UpdateDevice(ctx, c, q)
}
func (p *devicePort) GetSidecarAssignment(ctx context.Context, c application.Caller, q api.GetSidecarAssignmentRequest) (api.SidecarAssignment, error) {
	return p.c.device.GetSidecarAssignment(ctx, c, q)
}
func (p *devicePort) SetSidecarAssignment(ctx context.Context, c application.Caller, q api.SetSidecarAssignmentRequest) (api.SidecarAssignment, error) {
	return p.c.device.SetSidecarAssignment(ctx, c, q)
}
func (p *devicePort) GetNetworkStatus(ctx context.Context, c application.Caller, q api.GetNetworkStatusRequest) (api.NetworkStatus, error) {
	return p.c.device.GetNetworkStatus(ctx, c, q)
}
func (p *devicePort) DiscoverDevices(ctx context.Context, c application.Caller, q api.DiscoverDevicesRequest) (api.Job, error) {
	return p.c.device.DiscoverDevices(ctx, c, q)
}
func (p *devicePort) PairPeer(ctx context.Context, c application.Caller, q api.PairPeerRequest) (api.Job, error) {
	return p.c.device.PairPeer(ctx, c, q)
}

type syncPort struct{ c *Composition }

var _ application.Phase3SyncService = (*syncPort)(nil)

func (p *syncPort) OperationAvailability(op string) (bool, string) {
	switch op {
	case "listSyncChanges":
		return availability(p.c.protocol, op)
	case "createSyncSnapshot":
		return availability(p.c.protocol, op)
	case "readSyncSnapshot":
		return availability(p.c.protocol, op)
	case "importSyncChanges":
		return availability(p.c.protocol, op)
	case "ackSyncChanges":
		return availability(p.c.protocol, op)
	case "runSync":
		return availability(p.c.runner, op)
	case "proposeSyncMutation":
		return availability(p.c.runner, op)
	case "getSyncPolicy":
		return availability(p.c.runner, op)
	case "setSyncPolicy":
		return availability(p.c.runner, op)
	case "setSyncPeerAuthorisation":
		return availability(p.c.runner, op)
	default:
		return false, "notImplemented"
	}
}
func (p *syncPort) ListSyncChanges(ctx context.Context, c application.Caller, q api.ListSyncChangesRequest) (api.SyncChangePage, error) {
	return p.c.protocol.ListSyncChanges(ctx, c, q)
}
func (p *syncPort) CreateSyncSnapshot(ctx context.Context, c application.Caller, q api.CreateSyncSnapshotRequest) (api.SyncSnapshot, error) {
	return p.c.protocol.CreateSyncSnapshot(ctx, c, q)
}
func (p *syncPort) ReadSyncSnapshot(ctx context.Context, c application.Caller, q api.ReadSyncSnapshotRequest) (api.SyncSnapshotPage, error) {
	return p.c.protocol.ReadSyncSnapshot(ctx, c, q)
}
func (p *syncPort) ImportSyncChanges(ctx context.Context, c application.Caller, q api.ImportSyncChangesRequest) (api.SyncImportResult, error) {
	return p.c.protocol.ImportSyncChanges(ctx, c, q)
}
func (p *syncPort) AckSyncChanges(ctx context.Context, c application.Caller, q api.AckSyncChangesRequest) (api.MutationReceipt, error) {
	return p.c.protocol.AckSyncChanges(ctx, c, q)
}
func (p *syncPort) RunSync(ctx context.Context, c application.Caller, q api.RunSyncRequest) (api.Job, error) {
	return p.c.runner.RunSync(ctx, c, q)
}
func (p *syncPort) ProposeSyncMutation(ctx context.Context, c application.Caller, q api.ProposeSyncMutationRequest) (api.Job, error) {
	return p.c.runner.ProposeSyncMutation(ctx, c, q)
}
func (p *syncPort) GetSyncPolicy(ctx context.Context, c application.Caller, q api.GetSyncPolicyRequest) (api.SyncPolicy, error) {
	return p.c.runner.GetSyncPolicy(ctx, c, q)
}
func (p *syncPort) SetSyncPolicy(ctx context.Context, c application.Caller, q api.SetSyncPolicyRequest) (api.SyncPolicy, error) {
	return p.c.runner.SetSyncPolicy(ctx, c, q)
}
func (p *syncPort) SetSyncPeerAuthorisation(ctx context.Context, c application.Caller, q api.SetSyncPeerAuthorisationRequest) (api.PeerAuthorisation, error) {
	return p.c.runner.SetSyncPeerAuthorisation(ctx, c, q)
}

type pairingPort struct{ c *Composition }

var _ application.PairingService = (*pairingPort)(nil)

func (p *pairingPort) OperationAvailability(op string) (bool, string) {
	switch op {
	case "rotateCredential":
		return availability(p.c.pairing, op)
	case "revokeDevice":
		return availability(p.c.pairing, op)
	case "createPairingInvitation":
		return availability(p.c.pairing, op)
	case "startPairingSession":
		return availability(p.c.pairing, op)
	case "listPairingSessions":
		return availability(p.c.pairing, op)
	case "approvePairingSession":
		return availability(p.c.pairing, op)
	case "rejectPairingSession":
		return availability(p.c.pairing, op)
	case "confirmPairingSession":
		return availability(p.c.pairing, op)
	case "redeemPairingInvitation":
		return availability(p.c.pairing, op)
	case "getPairingInvitation":
		return availability(p.c.pairing, op)
	case "getPairingSession":
		return availability(p.c.pairing, op)
	case "cancelPairingInvitation":
		return availability(p.c.pairing, op)
	case "listPairingInvitations":
		return availability(p.c.pairing, op)
	default:
		return false, "notImplemented"
	}
}
func (p *pairingPort) RevokeDevice(ctx context.Context, c application.Caller, q api.RevokeDeviceRequest) (api.MutationReceipt, error) {
	return p.c.pairing.RevokeDevice(ctx, c, q)
}
func (p *pairingPort) CreatePairingInvitation(ctx context.Context, c application.Caller, q api.CreatePairingInvitationRequest) (api.PairingInvitation, error) {
	return p.c.pairing.CreatePairingInvitation(ctx, c, q)
}
func (p *pairingPort) StartPairingSession(ctx context.Context, c application.Caller, q api.StartPairingSessionRequest) (api.PairingSession, error) {
	return p.c.pairing.StartPairingSession(ctx, c, q)
}
func (p *pairingPort) ConfirmPairingSession(ctx context.Context, c application.Caller, q api.ConfirmPairingSessionRequest) (api.DeviceCredential, error) {
	return p.c.pairing.ConfirmPairingSession(ctx, c, q)
}
func (p *pairingPort) RedeemPairingInvitation(ctx context.Context, c application.Caller, q api.RedeemPairingInvitationRequest) (api.DeviceCredential, error) {
	return p.c.pairing.RedeemPairingInvitation(ctx, c, q)
}
func (p *pairingPort) GetPairingInvitation(ctx context.Context, c application.Caller, q api.GetPairingInvitationRequest) (api.PairingInvitation, error) {
	return p.c.pairing.GetPairingInvitation(ctx, c, q)
}
func (p *pairingPort) GetPairingSession(ctx context.Context, c application.Caller, q api.GetPairingSessionRequest) (api.PairingSession, error) {
	return p.c.pairing.GetPairingSession(ctx, c, q)
}
func (p *pairingPort) CancelPairingInvitation(ctx context.Context, c application.Caller, q api.CancelPairingInvitationRequest) (api.PairingInvitation, error) {
	return p.c.pairing.CancelPairingInvitation(ctx, c, q)
}
func (p *pairingPort) ListPairingInvitations(ctx context.Context, c application.Caller, q api.ListPairingInvitationsRequest) (api.PairingInvitationPage, error) {
	return p.c.pairing.ListPairingInvitations(ctx, c, q)
}

type uploadPort struct{ c *Composition }

var _ application.UploadService = (*uploadPort)(nil)

func (p *uploadPort) OperationAvailability(op string) (bool, string) {
	switch op {
	case "createUpload":
		return availability(p.c.upload, op)
	case "writeUpload":
		return false, "streamBodyRequired"
	case "commitUpload":
		return availability(p.c.upload, op)
	case "cancelUpload":
		return availability(p.c.upload, op)
	default:
		return false, "notImplemented"
	}
}
func (p *uploadPort) CreateUpload(ctx context.Context, c application.Caller, q api.CreateUploadRequest) (api.Upload, error) {
	return p.c.upload.CreateUpload(ctx, c, q)
}
func (p *uploadPort) WriteUpload(ctx context.Context, c application.Caller, q api.WriteUploadRequest) (api.UploadOffset, error) {
	return api.UploadOffset{}, &application.UnavailableError{Reason: "streamBodyRequired"}
}
func (p *uploadPort) CommitUpload(ctx context.Context, c application.Caller, q api.CommitUploadRequest) (api.Asset, error) {
	return p.c.upload.CommitUpload(ctx, c, q)
}
func (p *uploadPort) CancelUpload(ctx context.Context, c application.Caller, q api.CancelUploadRequest) (api.MutationReceipt, error) {
	return p.c.upload.CancelUpload(ctx, c, q)
}

func availability(service any, op string) (bool, string) {
	if service == nil {
		return false, "missingService"
	}
	if a, ok := service.(application.Availability); ok {
		return a.OperationAvailability(op)
	}
	return true, ""
}
func (p *libraryPort) TrackInventory(ctx context.Context, c application.Caller, id api.TrackId, l *api.FileLocator) (application.TrackInventory, error) {
	return p.c.catalog.TrackInventory(ctx, c, id, l)
}
func (p *libraryPort) ImportLocalFiles(ctx context.Context, c application.Caller, q api.ImportLocalFilesRequest) (api.Job, error) {
	switch q.Body.Purpose {
	case "artwork":
		return p.c.metadata.ImportArtwork(ctx, c, q.Body)
	case "lyrics":
		return p.c.lyrics.ImportLyrics(ctx, c, api.ImportLyricsRequest{Body: api.LyricsImport{GrantIds: &q.Body.GrantIds, Mappings: []api.LyricsTrackMapping{}}})
	default:
		return p.c.libraryJobs.ImportLocalFiles(ctx, c, q)
	}
}
func (p *mediaPort) ResolveMedia(ctx context.Context, c application.Caller, q api.ResolveMediaRequest) (api.MediaResolution, error) {
	p.c.mu.Lock()
	if p.c.closed {
		p.c.mu.Unlock()
		return api.MediaResolution{}, apicore.Cancelled()
	}
	subject := c.Principal.DeviceID
	if c.Principal.Kind == apicore.Local {
		subject = p.c.host
	}
	p.c.subjects[subject] = struct{}{}
	p.c.wg.Add(1)
	p.c.mu.Unlock()
	defer p.c.wg.Done()

	port := p.c.current().MediaPort
	if port == nil {
		return api.MediaResolution{}, apicore.DependencyUnavailable()
	}
	return port.ResolveMedia(ctx, c, q)
}
func (p *mediaPort) InspectMedia(ctx context.Context, c application.Caller, q api.InspectMediaRequest) (api.MediaHeaders, error) {
	port := p.c.current().MediaPort
	if port == nil {
		return api.MediaHeaders{}, apicore.DependencyUnavailable()
	}
	return port.InspectMedia(ctx, c, q)
}
func (p *pairingPort) RotateCredential(ctx context.Context, c application.Caller, q api.RotateCredentialRequest) (api.DeviceCredential, error) {
	result, err := p.c.pairing.RotateCredential(ctx, c, q)
	if err == nil {
		p.c.RevokeGeneration(c.Principal.DeviceID, c.Principal.CredentialGeneration)
	}
	return result, err
}

func (p *pairingPort) ListPairingSessions(ctx context.Context, c application.Caller, q api.ListPairingSessionsRequest) (api.PairingSessionPage, error) {
	return p.c.pairing.ListPairingSessions(ctx, c, q)
}

func (p *pairingPort) ApprovePairingSession(ctx context.Context, c application.Caller, q api.ApprovePairingSessionRequest) (api.PairingSession, error) {
	return p.c.pairing.ApprovePairingSession(ctx, c, q)
}

func (p *pairingPort) RejectPairingSession(ctx context.Context, c application.Caller, q api.RejectPairingSessionRequest) (api.PairingSession, error) {
	return p.c.pairing.RejectPairingSession(ctx, c, q)
}

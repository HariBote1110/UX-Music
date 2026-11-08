package application

import (
	"context"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
)

// Caller carries the identity needed for resource ownership and subject checks.
// Services must enforce resource-specific scopes, ownership and idempotency.
type Caller struct {
	Principal apicore.Principal
	RequestID string
	Transport apicore.Transport
}

// Availability may be implemented by any service port. It must be concurrency safe.
type Availability interface{ OperationAvailability(string) (bool, string) }

// TrackInventory describes current facts, never a previously stored availability flag.
// LocalAudio requires an existing, readable file at the supplied locator.
// RemoteDeviceIDs contains only replicas currently available to this caller.
type TrackInventory struct {
	LocalAudio      bool
	RemoteDeviceIDs []apitypes.DeviceId
	AssetID         *apitypes.AssetId
	DownloadJobID   *apitypes.JobId
}

type PlaylistService interface {
	ListPlaylistRecommendationTracks(context.Context, Caller, apitypes.ListPlaylistRecommendationTracksRequest) (apitypes.TrackPage, error)
	AddPlaylistEntries(context.Context, Caller, apitypes.AddPlaylistEntriesRequest) (apitypes.Playlist, error)
	CreatePlaylist(context.Context, Caller, apitypes.CreatePlaylistRequest) (apitypes.Playlist, error)
	DeletePlaylist(context.Context, Caller, apitypes.DeletePlaylistRequest) (apitypes.MutationReceipt, error)
	GetPlaylist(context.Context, Caller, apitypes.GetPlaylistRequest) (apitypes.Playlist, error)
	ListPlaylistEntries(context.Context, Caller, apitypes.ListPlaylistEntriesRequest) (apitypes.PlaylistEntryPage, error)
	ListPlaylistRecommendations(context.Context, Caller, apitypes.ListPlaylistRecommendationsRequest) (apitypes.PlaylistRecommendationPage, error)
	ListPlaylists(context.Context, Caller, apitypes.ListPlaylistsRequest) (apitypes.PlaylistPage, error)
	RemovePlaylistEntry(context.Context, Caller, apitypes.RemovePlaylistEntryRequest) (apitypes.Playlist, error)
	SetPlaylistEntryOrder(context.Context, Caller, apitypes.SetPlaylistEntryOrderRequest) (apitypes.Playlist, error)
	UpdatePlaylist(context.Context, Caller, apitypes.UpdatePlaylistRequest) (apitypes.Playlist, error)
}

type LibraryService interface {
	TrackInventory(context.Context, Caller, apitypes.TrackId, *apitypes.FileLocator) (TrackInventory, error)
	AnalyseLoudness(context.Context, Caller, apitypes.AnalyseLoudnessRequest) (apitypes.Job, error)
	DeleteTracks(context.Context, Caller, apitypes.DeleteTracksRequest) (apitypes.Job, error)
	ExportLyrics(context.Context, Caller, apitypes.ExportLyricsRequest) (apitypes.TextAssetDescriptor, error)
	GetAlbum(context.Context, Caller, apitypes.GetAlbumRequest) (apitypes.Album, error)
	GetArtist(context.Context, Caller, apitypes.GetArtistRequest) (apitypes.Artist, error)
	GetLibraryRoots(context.Context, Caller, apitypes.GetLibraryRootsRequest) (apitypes.LibraryRoots, error)
	GetLyrics(context.Context, Caller, apitypes.GetLyricsRequest) (apitypes.LyricsDocument, error)
	GetTrack(context.Context, Caller, apitypes.GetTrackRequest) (apitypes.Track, error)
	GetTrackMetadata(context.Context, Caller, apitypes.GetTrackMetadataRequest) (apitypes.TrackMetadataSnapshot, error)
	ImportLocalFiles(context.Context, Caller, apitypes.ImportLocalFilesRequest) (apitypes.Job, error)
	ImportLyrics(context.Context, Caller, apitypes.ImportLyricsRequest) (apitypes.Job, error)
	ImportYouTubePlaylist(context.Context, Caller, apitypes.ImportYouTubePlaylistRequest) (apitypes.Job, error)
	ListAlbumTracks(context.Context, Caller, apitypes.ListAlbumTracksRequest) (apitypes.AlbumTrackPage, error)
	ListAlbums(context.Context, Caller, apitypes.ListAlbumsRequest) (apitypes.AlbumPage, error)
	ListArtists(context.Context, Caller, apitypes.ListArtistsRequest) (apitypes.ArtistPage, error)
	ListLoudness(context.Context, Caller, apitypes.ListLoudnessRequest) (apitypes.LoudnessPage, error)
	ListTracks(context.Context, Caller, apitypes.ListTracksRequest) (apitypes.TrackPage, error)
	NormaliseAudio(context.Context, Caller, apitypes.NormaliseAudioRequest) (apitypes.Job, error)
	PreviewNormalisation(context.Context, Caller, apitypes.PreviewNormalisationRequest) (apitypes.Job, error)
	PutLyrics(context.Context, Caller, apitypes.PutLyricsRequest) (apitypes.LyricsDocument, error)
	RegisterYouTube(context.Context, Caller, apitypes.RegisterYouTubeRequest) (apitypes.Track, error)
	ReloadTrackTags(context.Context, Caller, apitypes.ReloadTrackTagsRequest) (apitypes.Job, error)
	ResolveYouTube(context.Context, Caller, apitypes.ResolveYouTubeRequest) (apitypes.Job, error)
	ScanLibrary(context.Context, Caller, apitypes.ScanLibraryRequest) (apitypes.Job, error)
	SetAlbumArtwork(context.Context, Caller, apitypes.SetAlbumArtworkRequest) (apitypes.Job, error)
	SetAlbumTrackOrder(context.Context, Caller, apitypes.SetAlbumTrackOrderRequest) (apitypes.Album, error)
	SetLibraryRoots(context.Context, Caller, apitypes.SetLibraryRootsRequest) (apitypes.LibraryRoots, error)
	UpdateTrackMetadata(context.Context, Caller, apitypes.UpdateTrackMetadataRequest) (apitypes.Job, error)
	BeginEmbedSession(context.Context, Caller, apitypes.BeginEmbedSessionRequest) (apitypes.EmbedSessionDescriptor, error)
	EndEmbedSession(context.Context, Caller, apitypes.EndEmbedSessionRequest) (apitypes.MutationReceipt, error)
	GetCollectionPreferences(context.Context, Caller, apitypes.GetCollectionPreferencesRequest) (apitypes.CollectionPreferencePage, error)
	ReportEmbedEngine(context.Context, Caller, apitypes.ReportEmbedEngineRequest) (apitypes.ReportAck, error)
	SetCollectionPreferences(context.Context, Caller, apitypes.SetCollectionPreferencesRequest) (apitypes.CollectionPreferencePage, error)
}

type JobService interface {
	CancelJob(context.Context, Caller, apitypes.CancelJobRequest) (apitypes.Job, error)
	GetJob(context.Context, Caller, apitypes.GetJobRequest) (apitypes.Job, error)
	ListJobItems(context.Context, Caller, apitypes.ListJobItemsRequest) (apitypes.JobItemPage, error)
	ListJobs(context.Context, Caller, apitypes.ListJobsRequest) (apitypes.JobPage, error)
}

type PairingService interface {
	RejectPairingSession(context.Context, Caller, apitypes.RejectPairingSessionRequest) (apitypes.PairingSession, error)
	ApprovePairingSession(context.Context, Caller, apitypes.ApprovePairingSessionRequest) (apitypes.PairingSession, error)
	ListPairingSessions(context.Context, Caller, apitypes.ListPairingSessionsRequest) (apitypes.PairingSessionPage, error)
	ConfirmPairingSession(context.Context, Caller, apitypes.ConfirmPairingSessionRequest) (apitypes.DeviceCredential, error)
	CreatePairingInvitation(context.Context, Caller, apitypes.CreatePairingInvitationRequest) (apitypes.PairingInvitation, error)
	RedeemPairingInvitation(context.Context, Caller, apitypes.RedeemPairingInvitationRequest) (apitypes.DeviceCredential, error)
	StartPairingSession(context.Context, Caller, apitypes.StartPairingSessionRequest) (apitypes.PairingSession, error)
	CancelPairingInvitation(context.Context, Caller, apitypes.CancelPairingInvitationRequest) (apitypes.PairingInvitation, error)
	GetPairingInvitation(context.Context, Caller, apitypes.GetPairingInvitationRequest) (apitypes.PairingInvitation, error)
	GetPairingSession(context.Context, Caller, apitypes.GetPairingSessionRequest) (apitypes.PairingSession, error)
	ListPairingInvitations(context.Context, Caller, apitypes.ListPairingInvitationsRequest) (apitypes.PairingInvitationPage, error)
	RevokeDevice(context.Context, Caller, apitypes.RevokeDeviceRequest) (apitypes.MutationReceipt, error)
	RotateCredential(context.Context, Caller, apitypes.RotateCredentialRequest) (apitypes.DeviceCredential, error)
}

type DeviceService interface {
	DiscoverDevices(context.Context, Caller, apitypes.DiscoverDevicesRequest) (apitypes.Job, error)
	GetIdentity(context.Context, Caller, apitypes.GetIdentityRequest) (apitypes.Identity, error)
	PairPeer(context.Context, Caller, apitypes.PairPeerRequest) (apitypes.Job, error)
}

type MediaService interface {
	DownloadTracks(context.Context, Caller, apitypes.DownloadTracksRequest) (apitypes.Job, error)
	EvictCache(context.Context, Caller, apitypes.EvictCacheRequest) (apitypes.Job, error)
	ResolveMedia(context.Context, Caller, apitypes.ResolveMediaRequest) (apitypes.MediaResolution, error)
	InspectMedia(context.Context, Caller, apitypes.InspectMediaRequest) (apitypes.MediaHeaders, error)
}

type PlaybackService interface {
	CreatePlaybackSession(context.Context, Caller, apitypes.CreatePlaybackSessionRequest) (apitypes.PlaybackSession, error)
	ListPlaybackSessions(context.Context, Caller, apitypes.ListPlaybackSessionsRequest) (apitypes.PlaybackSessionPage, error)
	GetPlaybackSession(context.Context, Caller, apitypes.GetPlaybackSessionRequest) (apitypes.PlaybackSession, error)
	ClosePlaybackSession(context.Context, Caller, apitypes.ClosePlaybackSessionRequest) (apitypes.PlaybackSession, error)
	CommandPlayback(context.Context, Caller, apitypes.CommandPlaybackRequest) (apitypes.CommandReceipt, error)
	ReplaceQueue(context.Context, Caller, apitypes.ReplaceQueueRequest) (apitypes.QueueSnapshot, error)
	EditQueue(context.Context, Caller, apitypes.EditQueueRequest) (apitypes.QueueSnapshot, error)
	GetQueue(context.Context, Caller, apitypes.GetQueueRequest) (apitypes.QueueEntryPage, error)
	SetQueuePolicy(context.Context, Caller, apitypes.SetQueuePolicyRequest) (apitypes.QueueSnapshot, error)
	SetPlaybackProcessing(context.Context, Caller, apitypes.SetPlaybackProcessingRequest) (apitypes.PlaybackProcessing, error)
	SetPlaybackOutput(context.Context, Caller, apitypes.SetPlaybackOutputRequest) (apitypes.PlaybackSession, error)
	ClaimPlaybackTarget(context.Context, Caller, apitypes.ClaimPlaybackTargetRequest) (apitypes.PlaybackSession, error)
	AttachPlaybackEngine(context.Context, Caller, apitypes.AttachPlaybackEngineRequest) (apitypes.EngineAttachment, error)
	DetachPlaybackEngine(context.Context, Caller, apitypes.DetachPlaybackEngineRequest) (apitypes.MutationReceipt, error)
	ReportPlaybackEngine(context.Context, Caller, apitypes.ReportPlaybackEngineRequest) (apitypes.EngineReportResult, error)
	ListPlaybackDirectives(context.Context, Caller, apitypes.ListPlaybackDirectivesRequest) (apitypes.PlaybackDirectivePage, error)
	AppendPlayObservations(context.Context, Caller, apitypes.AppendPlayObservationsRequest) (apitypes.ObservationAck, error)
	ListPlayHistory(context.Context, Caller, apitypes.ListPlayHistoryRequest) (apitypes.PlayHistoryPage, error)
	ListOutputs(context.Context, Caller, apitypes.ListOutputsRequest) (apitypes.OutputPage, error)
}

// OfflineService owns offline plans and reconciliation of offline and forwarded reports.
type OfflineService interface {
	ReviseOfflinePlaybackPlan(context.Context, Caller, apitypes.ReviseOfflinePlaybackPlanRequest) (apitypes.OfflinePlaybackPlan, error)
	CreateOfflinePlaybackPlan(context.Context, Caller, apitypes.CreateOfflinePlaybackPlanRequest) (apitypes.Job, error)
	GetOfflinePlaybackPlan(context.Context, Caller, apitypes.GetOfflinePlaybackPlanRequest) (apitypes.OfflinePlaybackPlan, error)
	ListOfflinePlanEntries(context.Context, Caller, apitypes.ListOfflinePlanEntriesRequest) (apitypes.OfflineManifestPage, error)
	ListOfflinePlanTransitions(context.Context, Caller, apitypes.ListOfflinePlanTransitionsRequest) (apitypes.OfflineTransitionPage, error)
	AckOfflinePlaybackPlan(context.Context, Caller, apitypes.AckOfflinePlaybackPlanRequest) (apitypes.OfflinePlanTransferState, error)
	ActivateOfflinePlaybackPlan(context.Context, Caller, apitypes.ActivateOfflinePlaybackPlanRequest) (apitypes.CommandReceipt, error)
	RetireOfflinePlaybackPlan(context.Context, Caller, apitypes.RetireOfflinePlaybackPlanRequest) (apitypes.OfflinePlanState, error)
	ReconcileReport(context.Context, Caller, apitypes.ReportPlaybackEngineRequest) (apitypes.EngineReportResult, error)
}

type SettingsService interface {
	GetSettings(context.Context, Caller, apitypes.GetSettingsRequest) (apitypes.Settings, error)
	UpdateSettings(context.Context, Caller, apitypes.UpdateSettingsRequest) (apitypes.Settings, error)
}

type PlatformService interface {
	DeleteMtpEntry(context.Context, Caller, apitypes.DeleteMtpEntryRequest) (apitypes.Job, error)
	PlanMtpTransfer(context.Context, Caller, apitypes.PlanMtpTransferRequest) (apitypes.Job, error)
	RipDisc(context.Context, Caller, apitypes.RipDiscRequest) (apitypes.Job, error)
	SearchDiscMetadata(context.Context, Caller, apitypes.SearchDiscMetadataRequest) (apitypes.Job, error)
	SelectLocalFiles(context.Context, Caller, apitypes.SelectLocalFilesRequest) (apitypes.FileSelection, error)
	GrantDroppedFiles(context.Context, Caller, apitypes.GrantDroppedFilesRequest) (apitypes.FileSelection, error)
	ShutdownLocalInstance(context.Context, Caller, apitypes.ShutdownLocalInstanceRequest) (apitypes.MutationReceipt, error)
	TransferMtpFiles(context.Context, Caller, apitypes.TransferMtpFilesRequest) (apitypes.Job, error)
	CloseMtpSession(context.Context, Caller, apitypes.CloseMtpSessionRequest) (apitypes.MutationReceipt, error)
	CreateMtpDirectory(context.Context, Caller, apitypes.CreateMtpDirectoryRequest) (apitypes.MtpEntry, error)
	EjectDisc(context.Context, Caller, apitypes.EjectDiscRequest) (apitypes.MutationReceipt, error)
	EjectMtpDevice(context.Context, Caller, apitypes.EjectMtpDeviceRequest) (apitypes.MutationReceipt, error)
	GetDependencies(context.Context, Caller, apitypes.GetDependenciesRequest) (apitypes.DependencyStatus, error)
	GetDiagnostics(context.Context, Caller, apitypes.GetDiagnosticsRequest) (apitypes.DiagnosticSnapshot, error)
	GetLocalInstanceStatus(context.Context, Caller, apitypes.GetLocalInstanceStatusRequest) (apitypes.LocalInstanceStatus, error)
	GetVisualisation(context.Context, Caller, apitypes.GetVisualisationRequest) (apitypes.VisualisationFrame, error)
	ListDiscs(context.Context, Caller, apitypes.ListDiscsRequest) (apitypes.DiscPage, error)
	ListMtpDevices(context.Context, Caller, apitypes.ListMtpDevicesRequest) (apitypes.MtpDevicePage, error)
	ListMtpEntries(context.Context, Caller, apitypes.ListMtpEntriesRequest) (apitypes.MtpEntryPage, error)
	ListMtpStorages(context.Context, Caller, apitypes.ListMtpStoragesRequest) (apitypes.MtpStoragePage, error)
	OpenMtpSession(context.Context, Caller, apitypes.OpenMtpSessionRequest) (apitypes.MtpSession, error)
	SelectDiscMetadata(context.Context, Caller, apitypes.SelectDiscMetadataRequest) (apitypes.DiscMetadata, error)
}

type SyncService interface {
	ProposeSyncMutation(context.Context, Caller, apitypes.ProposeSyncMutationRequest) (apitypes.Job, error)
	RunSync(context.Context, Caller, apitypes.RunSyncRequest) (apitypes.Job, error)
}

type EventService interface {
	ReadEventBatch(context.Context, Caller, apitypes.ReadEventBatchRequest) (apitypes.EventBatch, error)
}

// Deps is immutable after New. Ports must be safe for concurrent invocation.
// A nil port leaves its operations registered but unavailable (missingService).
// Configure apicore.Options.Capabilities with the facade for pre-decode gating.
type Deps struct {
	Repository repository.Repository
	Library    LibraryService
	Playlist   PlaylistService
	Playback   PlaybackService
	Offline    OfflineService
	Settings   SettingsService
	Device     DeviceService
	Pairing    PairingService
	Media      MediaService
	Sync       SyncService
	Jobs       JobService
	Events     EventService
	Platform   PlatformService
	Upload     UploadService
	Relay      RelayService
	// Limits overrides operational limits when non-nil; the contract bounds still apply.
	Limits *apitypes.Limits
}

// Phase 3 extensions retain the Phase 2 ports during the runtime cutover.

type Phase3DeviceService interface {
	DeviceService
	GetNetworkStatus(context.Context, Caller, apitypes.GetNetworkStatusRequest) (apitypes.NetworkStatus, error)
	GetSidecarAssignment(context.Context, Caller, apitypes.GetSidecarAssignmentRequest) (apitypes.SidecarAssignment, error)
	ImportLegacyDevicePreferences(context.Context, Caller, apitypes.ImportLegacyDevicePreferencesRequest) (apitypes.MutationReceipt, error)
	ListDevices(context.Context, Caller, apitypes.ListDevicesRequest) (apitypes.DevicePage, error)
	SetSidecarAssignment(context.Context, Caller, apitypes.SetSidecarAssignmentRequest) (apitypes.SidecarAssignment, error)
	UpdateDevice(context.Context, Caller, apitypes.UpdateDeviceRequest) (apitypes.Device, error)
}

type Phase3MediaService interface {
	MediaService
	GetCache(context.Context, Caller, apitypes.GetCacheRequest) (apitypes.CacheState, error)
	PlanPrefetch(context.Context, Caller, apitypes.PlanPrefetchRequest) (apitypes.TransferPlan, error)
	SetCachePolicy(context.Context, Caller, apitypes.SetCachePolicyRequest) (apitypes.CacheState, error)
}

type Phase3SyncService interface {
	SyncService
	AckSyncChanges(context.Context, Caller, apitypes.AckSyncChangesRequest) (apitypes.MutationReceipt, error)
	CreateSyncSnapshot(context.Context, Caller, apitypes.CreateSyncSnapshotRequest) (apitypes.SyncSnapshot, error)
	GetSyncPolicy(context.Context, Caller, apitypes.GetSyncPolicyRequest) (apitypes.SyncPolicy, error)
	ImportSyncChanges(context.Context, Caller, apitypes.ImportSyncChangesRequest) (apitypes.SyncImportResult, error)
	ListSyncChanges(context.Context, Caller, apitypes.ListSyncChangesRequest) (apitypes.SyncChangePage, error)
	ReadSyncSnapshot(context.Context, Caller, apitypes.ReadSyncSnapshotRequest) (apitypes.SyncSnapshotPage, error)
	SetSyncPeerAuthorisation(context.Context, Caller, apitypes.SetSyncPeerAuthorisationRequest) (apitypes.PeerAuthorisation, error)
	SetSyncPolicy(context.Context, Caller, apitypes.SetSyncPolicyRequest) (apitypes.SyncPolicy, error)
}

type UploadService interface {
	CancelUpload(context.Context, Caller, apitypes.CancelUploadRequest) (apitypes.MutationReceipt, error)
	CommitUpload(context.Context, Caller, apitypes.CommitUploadRequest) (apitypes.Asset, error)
	CreateUpload(context.Context, Caller, apitypes.CreateUploadRequest) (apitypes.Upload, error)
	WriteUpload(context.Context, Caller, apitypes.WriteUploadRequest) (apitypes.UploadOffset, error)
}

type RelayService interface {
	CreateRelay(context.Context, Caller, apitypes.CreateRelayRequest) (apitypes.Relay, error)
	ListRelays(context.Context, Caller, apitypes.ListRelaysRequest) (apitypes.RelayPage, error)
	ReadRelay(context.Context, Caller, apitypes.ReadRelayRequest) (apitypes.RelayStreamDescriptor, error)
	StopRelay(context.Context, Caller, apitypes.StopRelayRequest) (apitypes.MutationReceipt, error)
}

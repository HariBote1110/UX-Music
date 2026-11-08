// Package storage fixes the repository layout shared by every Go unit:
// which collection holds which entity, keyed by what, and encoded as which
// contract schema. Values are the JSON encoding of the named schema in
// api/openapi.yaml (public DTO or x-internal storage DTO), produced with the
// generated types in ux-music-sidecar/api/generated/go.
//
// Only the repository is the source of truth. Projections returned to
// transports are built from these values by internal/application.
package storage

// Singleton entities use this ID.
const SingletonID = "local"

// Collection names. The key column states the entity ID used with
// repository.EntityChange.ID.
const (
	Tombstones                = "tombstones"                // collection/entityId → TombstoneRecord (x-internal)
	TlsIdentity               = "tlsIdentity"               // SingletonID → TlsIdentityRecord (x-internal)
	PairingSecrets            = "pairingSecrets"            // InvitationId → PairingSecretRecord (x-internal)
	PeerAuthorisations        = "peerAuthorisations"        // DeviceId → PeerAuthorisationRecord (x-internal)
	SyncPolicy                = "syncPolicy"                // SingletonID → SyncPolicyRecord (x-internal)
	SyncCheckpoints           = "syncCheckpoints"           // peer DeviceId/checkpointId → SyncCheckpointRecord (x-internal; kind identifies snapshot/pullCursor/pushCursor; cursor and direction are explicit)
	SyncAcks                  = "syncAcks"                  // peer DeviceId → SyncAckRecord (x-internal)
	CacheEntries              = "cacheEntries"              // AssetId → CacheEntryRecord (x-internal)
	Uploads                   = "uploads"                   // UploadId → UploadRecord (x-internal)
	SidecarAssignment         = "sidecarAssignment"         // SingletonID → SidecarAssignmentRecord (x-internal)
	Tracks                    = "tracks"                    // TrackId → Track
	Albums                    = "albums"                    // AlbumId → Album
	Artists                   = "artists"                   // ArtistId → Artist
	Playlists                 = "playlists"                 // PlaylistId → Playlist
	Lyrics                    = "lyrics"                    // TrackId → LyricsDocument
	TrackStatistics           = "trackStatistics"           // TrackId → TrackStatistics
	FileLocators              = "fileLocators"              // TrackId → FileLocator (x-internal)
	FileProvenance            = "fileProvenance"            // TrackId → FileProvenance (x-internal)
	ReplicaProvenance         = "replicaProvenance"         // TrackId → ReplicaProvenance (x-internal)
	Devices                   = "devices"                   // DeviceId → Device
	Credentials               = "credentials"               // DeviceId → CredentialRecord (x-internal; secrets via SecretRef only)
	PairingInvites            = "pairingInvitations"        // InvitationId → PairingInvitation
	PlaybackSessions          = "playbackSessions"          // SessionId → PlaybackSession
	PlaybackQueues            = "playbackQueues"            // SessionId → PlaybackQueueRecord (x-internal)
	PlaybackRuntime           = "playbackRuntime"           // SessionId → PlaybackRuntimeRecord (x-internal)
	EngineAttachments         = "engineAttachments"         // AttachmentId → EngineAttachmentRecord (x-internal)
	OfflineManifestPages      = "offlineManifestPages"      // PlanId/20-digit pageIndex → OfflineManifestPageRecord (x-internal)
	OfflineTransitionPages    = "offlineTransitionPages"    // PlanId/20-digit pageIndex → OfflineTransitionPageRecord (x-internal)
	OfflineReconciles         = "offlineReconciles"         // ReconcileId → ReconcileRecord (x-internal)
	ObservationReceipts       = "observationReceipts"       // originDeviceId/20-digit deviceSequence → ObservationReceiptRecord (x-internal)
	OfflinePlanRecords        = "offlinePlanRecords"        // PlanId → OfflinePlanRecord (x-internal)
	OfflinePlans              = "offlinePlans"              // PlanId → OfflinePlaybackPlan
	Settings                  = "settings"                  // SingletonID → Settings
	UiPreferences             = "uiPreferences"             // SingletonID → UiPreferences (x-internal)
	LocalIdentity             = "localIdentity"             // SingletonID → LocalIdentity (x-internal)
	Migrations                = "migrations"                // migrationId → MigrationCommit (x-internal)
	UnresolvedHistory         = "unresolvedHistory"         // record ID → UnresolvedHistoryRecord (x-internal)
	LegacyCountBases          = "legacyCountBases"          // TrackId → LegacyCountBase (x-internal)
	Assets                    = "assets"                    // AssetId → Asset
	ArtworkAssociations       = "artworkAssociations"       // TrackId → ArtworkAssociation
	ArtworkDescriptors        = "artworkDescriptors"        // ArtworkId → ArtworkDescriptor
	RemoteArtworkAvailability = "remoteArtworkAvailability" // ArtworkId → ArtworkAvailability
	SelectionStatistics       = "selectionStatistics"       // TrackId → SelectionStatistic (x-internal)
	Observations              = "observations"              // observation ID → PlayObservation
	LegacyHistory             = "legacyHistory"             // record ID → LegacyHistoryEntry (x-internal)
	LegacyHistoryRefs         = "legacyHistoryReferences"   // record ID → LegacyHistoryReference (x-internal)
	LegacyOriginCountBases    = "legacyOriginCountBases"    // TrackId → LegacyOriginCountBase (x-internal)
	LegacyOriginHistory       = "legacyOriginHistory"       // record ID → LegacyOriginHistoryEntry (x-internal)
	CollectionPreferences     = "collectionPreferences"     // collection key → CollectionPreference
	PlaylistEntries           = "playlistEntries"           // PlaylistEntryId → PlaylistEntry
	LibraryRoots              = "libraryRoots"              // LibraryRootId → LibraryRoot
	LibraryRootLocators       = "libraryRootLocators"       // LibraryRootId → FileLocator (x-internal)
	DevicePlaybackDefaults    = "devicePlaybackDefaults"    // DeviceId → LegacyDevicePreferenceImport
	LegacyDevices             = "legacyDevices"             // DeviceId → LegacyDeviceRecord (x-internal)
	MigrationIDMappings       = "migrationIdMappings"       // migrationId/legacyKey → MigrationIdMapping (x-internal)
	JobItems                  = "jobItems"                  // JobId/20-digit page number → JobItemPage
	JobDefinitions            = "jobDefinitions"            // JobId → JobDefinition (x-internal)
	LoudnessMeasurementCache  = "loudnessMeasurementCache"  // sha256 of content + ":" + metric → LoudnessMeasurementCacheRecord (x-internal)
	Legacy                    = "legacy"                    // legacy store name → raw JSON (internal/store adapter only)
)

// Append-only streams (repository.AppendRecord.Stream).
const (
	HistoryStream = "history" // PlayHistoryEntry, in acceptance order
)

// Schemas maps each collection to the contract schema its values encode.
// Tests use it to validate stored values against api/openapi.yaml.
var Schemas = map[string]string{
	Tombstones:         "TombstoneRecord",
	TlsIdentity:        "TlsIdentityRecord",
	PairingSecrets:     "PairingSecretRecord",
	PeerAuthorisations: "PeerAuthorisationRecord",
	SyncPolicy:         "SyncPolicyRecord",
	SyncCheckpoints:    "SyncCheckpointRecord",
	SyncAcks:           "SyncAckRecord",
	CacheEntries:       "CacheEntryRecord",
	Uploads:            "UploadRecord",
	SidecarAssignment:  "SidecarAssignmentRecord",

	Tracks:                    "Track",
	Albums:                    "Album",
	Artists:                   "Artist",
	Playlists:                 "Playlist",
	Lyrics:                    "LyricsDocument",
	TrackStatistics:           "TrackStatistics",
	FileLocators:              "FileLocator",
	FileProvenance:            "FileProvenance",
	ReplicaProvenance:         "ReplicaProvenance",
	Devices:                   "Device",
	Credentials:               "CredentialRecord",
	PairingInvites:            "PairingInvitation",
	PlaybackSessions:          "PlaybackSession",
	PlaybackQueues:            "PlaybackQueueRecord",
	PlaybackRuntime:           "PlaybackRuntimeRecord",
	EngineAttachments:         "EngineAttachmentRecord",
	OfflineManifestPages:      "OfflineManifestPageRecord",
	OfflineTransitionPages:    "OfflineTransitionPageRecord",
	OfflineReconciles:         "ReconcileRecord",
	ObservationReceipts:       "ObservationReceiptRecord",
	OfflinePlanRecords:        "OfflinePlanRecord",
	OfflinePlans:              "OfflinePlaybackPlan",
	Settings:                  "Settings",
	UiPreferences:             "UiPreferences",
	LocalIdentity:             "LocalIdentity",
	Migrations:                "MigrationCommit",
	UnresolvedHistory:         "UnresolvedHistoryRecord",
	LegacyCountBases:          "LegacyCountBase",
	HistoryStream:             "PlayHistoryEntry",
	Assets:                    "Asset",
	ArtworkAssociations:       "ArtworkAssociation",
	ArtworkDescriptors:        "ArtworkDescriptor",
	RemoteArtworkAvailability: "ArtworkAvailability",
	SelectionStatistics:       "SelectionStatistic",
	Observations:              "PlayObservation",
	LegacyHistory:             "LegacyHistoryEntry",
	LegacyHistoryRefs:         "LegacyHistoryReference",
	LegacyOriginCountBases:    "LegacyOriginCountBase",
	LegacyOriginHistory:       "LegacyOriginHistoryEntry",
	CollectionPreferences:     "CollectionPreference",
	PlaylistEntries:           "PlaylistEntry",
	LibraryRoots:              "LibraryRoot",
	LibraryRootLocators:       "FileLocator",
	DevicePlaybackDefaults:    "LegacyDevicePreferenceImport",
	LegacyDevices:             "LegacyDeviceRecord",
	MigrationIDMappings:       "MigrationIdMapping",
	JobItems:                  "JobItemPage",
	JobDefinitions:            "JobDefinition",
	LoudnessMeasurementCache:  "LoudnessMeasurementCacheRecord",
}

import Foundation

/// The generated client renders a request's path before the transport sees it, but the bridge wants the
/// path parameters as named input. The templates below let the transport take them back out.
/// `ContractTransportTests.routeTemplatesMatchTheContract` checks this table against `api/openapi.yaml`.
struct ContractRoute: Equatable, Sendable {
    let method: String
    let template: String

    /// Path parameter names in template order, e.g. `["id"]` for `/v1/playback-sessions/{id}`.
    var parameterNames: [String] {
        template.split(separator: "/").compactMap { segment in
            segment.hasPrefix("{") && segment.hasSuffix("}") ? String(segment.dropFirst().dropLast()) : nil
        }
    }

    /// The named path parameters of a rendered path (without its query string), or `nil` when it does not fit.
    func parameters(in path: String) -> [String: String]? {
        let templateSegments = template.split(separator: "/", omittingEmptySubsequences: true)
        let pathSegments = path.split(separator: "/", omittingEmptySubsequences: true)
        guard templateSegments.count == pathSegments.count else { return nil }
        var values: [String: String] = [:]
        for (templateSegment, pathSegment) in zip(templateSegments, pathSegments) {
            if templateSegment.hasPrefix("{"), templateSegment.hasSuffix("}") {
                let name = String(templateSegment.dropFirst().dropLast())
                values[name] = String(pathSegment).removingPercentEncoding ?? String(pathSegment)
            } else if templateSegment != pathSegment {
                return nil
            }
        }
        return values
    }
}

enum ContractRoutes {
    private static let table: [String: ContractRoute] = [
        "getIdentity": .init(method: "GET", template: "/v1/identity"),
        "createPlaybackSession": .init(method: "POST", template: "/v1/playback-sessions"),
        "listPlaybackSessions": .init(method: "GET", template: "/v1/playback-sessions"),
        "getPlaybackSession": .init(method: "GET", template: "/v1/playback-sessions/{id}"),
        "closePlaybackSession": .init(method: "DELETE", template: "/v1/playback-sessions/{id}"),
        "commandPlayback": .init(method: "POST", template: "/v1/playback-sessions/{id}/commands"),
        "getQueue": .init(method: "GET", template: "/v1/playback-sessions/{id}/queue"),
        "replaceQueue": .init(method: "PUT", template: "/v1/playback-sessions/{id}/queue"),
        "setQueuePolicy": .init(method: "PATCH", template: "/v1/playback-sessions/{id}/queue-policy"),
        "editQueue": .init(method: "POST", template: "/v1/playback-sessions/{id}/queue-edits"),
        "listPlaybackDirectives": .init(method: "GET", template: "/v1/playback-sessions/{id}/directives"),
        "subscribeEvents": .init(method: "GET", template: "/v1/events"),
        "readEventBatch": .init(method: "GET", template: "/v1/event-batches"),
        "listTracks": .init(method: "GET", template: "/v1/tracks"),
        "getTrack": .init(method: "GET", template: "/v1/tracks/{id}"),
        "getAlbum": .init(method: "GET", template: "/v1/albums/{id}"),
        "listAlbumTracks": .init(method: "GET", template: "/v1/albums/{id}/tracks"),
        "listAlbums": .init(method: "GET", template: "/v1/albums"),
        "listArtists": .init(method: "GET", template: "/v1/artists"),
        "listPlaylists": .init(method: "GET", template: "/v1/playlists"),
        "getPlaylist": .init(method: "GET", template: "/v1/playlists/{id}"),
        "listPlaylistEntries": .init(method: "GET", template: "/v1/playlists/{id}/entries"),
        "listOutputs": .init(method: "GET", template: "/v1/outputs"),
        "setPlaybackOutput": .init(method: "PUT", template: "/v1/playback-sessions/{id}/output"),
        "setPlaybackProcessing": .init(method: "PUT", template: "/v1/playback-sessions/{id}/processing"),
        "getSettings": .init(method: "GET", template: "/v1/local/settings"),
        "updateSettings": .init(method: "PATCH", template: "/v1/local/settings"),
        "beginEmbedSession": .init(method: "POST", template: "/v1/local/embed-sessions"),
        "reportEmbedEngine": .init(method: "POST", template: "/v1/local/embed-sessions/{id}/reports"),
        "endEmbedSession": .init(method: "DELETE", template: "/v1/local/embed-sessions/{id}"),
        "selectLocalFiles": .init(method: "POST", template: "/v1/local/file-selections"),
        "grantDroppedFiles": .init(method: "POST", template: "/v1/local/dropped-files"),
        "getDependencies": .init(method: "GET", template: "/v1/local/dependencies"),
        "previewNormalisation": .init(method: "POST", template: "/v1/local/normalisation-previews"),
        "normaliseAudio": .init(method: "POST", template: "/v1/local/normalisations"),
        "resolveYouTube": .init(method: "POST", template: "/v1/youtube/resolutions"),
        "registerYouTube": .init(method: "POST", template: "/v1/youtube/registrations"),
        "importYouTubePlaylist": .init(method: "POST", template: "/v1/youtube/playlist-imports"),
        "listPlaylistRecommendations": .init(method: "GET", template: "/v1/playlist-recommendations"),
        "listPlaylistRecommendationTracks": .init(method: "GET", template: "/v1/playlist-recommendations/{id}/tracks"),
        "getJob": .init(method: "GET", template: "/v1/jobs/{id}"),
        "listJobItems": .init(method: "GET", template: "/v1/jobs/{id}/items"),
        "cancelJob": .init(method: "POST", template: "/v1/jobs/{id}/cancel"),
        "getLibraryRoots": .init(method: "GET", template: "/v1/local/library-roots"),
        "setLibraryRoots": .init(method: "PUT", template: "/v1/local/library-roots"),
        "scanLibrary": .init(method: "POST", template: "/v1/local/scans"),
        "importLocalFiles": .init(method: "POST", template: "/v1/local/file-imports"),
        "getLyrics": .init(method: "GET", template: "/v1/tracks/{id}/lyrics"),
        "putLyrics": .init(method: "PUT", template: "/v1/tracks/{id}/lyrics"),
        "importLyrics": .init(method: "POST", template: "/v1/lyrics/imports"),
        "deleteTracks": .init(method: "POST", template: "/v1/track-deletions"),
        "createPlaylist": .init(method: "POST", template: "/v1/playlists"),
        "updatePlaylist": .init(method: "PATCH", template: "/v1/playlists/{id}"),
        "deletePlaylist": .init(method: "DELETE", template: "/v1/playlists/{id}"),
        "addPlaylistEntries": .init(method: "POST", template: "/v1/playlists/{id}/entries"),
        "setAlbumArtwork": .init(method: "PUT", template: "/v1/albums/{id}/artwork"),
        "setAlbumTrackOrder": .init(method: "PUT", template: "/v1/albums/{id}/track-order"),
        "getCollectionPreferences": .init(method: "GET", template: "/v1/collection-preferences"),
        "setCollectionPreferences": .init(method: "PUT", template: "/v1/collection-preferences"),
        "resolveMedia": .init(method: "POST", template: "/v1/media-resolutions"),
        "getTrackMetadata": .init(method: "POST", template: "/v1/track-metadata/query"),
        "updateTrackMetadata": .init(method: "POST", template: "/v1/track-metadata/updates"),
        "reloadTrackTags": .init(method: "POST", template: "/v1/local/track-metadata/reloads"),
        "ackOfflinePlaybackPlan": .init(method: "POST", template: "/v1/offline-playback-plans/{id}/acks"),
        "ackSyncChanges": .init(method: "POST", template: "/v1/sync/acks"),
        "activateOfflinePlaybackPlan": .init(method: "POST", template: "/v1/offline-playback-plans/{id}/activations"),
        "analyseLoudness": .init(method: "POST", template: "/v1/local/loudness-analyses"),
        "appendPlayObservations": .init(method: "POST", template: "/v1/play-observations"),
        "approvePairingSession": .init(method: "POST", template: "/v1/local/pairing-sessions/{id}/approve"),
        "attachPlaybackEngine": .init(method: "POST", template: "/v1/playback-engines"),
        "cancelPairingInvitation": .init(method: "DELETE", template: "/v1/local/pairing-invitations/{id}"),
        "cancelUpload": .init(method: "DELETE", template: "/v1/uploads/{id}"),
        "claimPlaybackTarget": .init(method: "POST", template: "/v1/playback-sessions/{id}/target-claims"),
        "closeMtpSession": .init(method: "DELETE", template: "/v1/local/mtp-sessions/{id}"),
        "commitUpload": .init(method: "POST", template: "/v1/uploads/{id}/commit"),
        "confirmPairingSession": .init(method: "POST", template: "/v1/pairing/sessions/{id}/confirm"),
        "createMtpDirectory": .init(method: "POST", template: "/v1/local/mtp-sessions/{id}/directories"),
        "createOfflinePlaybackPlan": .init(method: "POST", template: "/v1/offline-playback-plans"),
        "createPairingInvitation": .init(method: "POST", template: "/v1/local/pairing-invitations"),
        "createRelay": .init(method: "POST", template: "/v1/relays"),
        "createSyncSnapshot": .init(method: "POST", template: "/v1/sync/snapshots"),
        "createUpload": .init(method: "POST", template: "/v1/uploads"),
        "deleteMtpEntry": .init(method: "DELETE", template: "/v1/local/mtp-sessions/{id}/entries/{entryId}"),
        "detachPlaybackEngine": .init(method: "DELETE", template: "/v1/playback-engines/{id}"),
        "discoverDevices": .init(method: "POST", template: "/v1/local/discoveries"),
        "downloadTracks": .init(method: "POST", template: "/v1/downloads"),
        "ejectDisc": .init(method: "POST", template: "/v1/local/discs/{id}/eject"),
        "ejectMtpDevice": .init(method: "POST", template: "/v1/local/mtp-sessions/{id}/eject"),
        "evictCache": .init(method: "POST", template: "/v1/local/cache/evictions"),
        "exportLyrics": .init(method: "GET", template: "/v1/tracks/{id}/lyrics/export"),
        "getArtist": .init(method: "GET", template: "/v1/artists/{id}"),
        "getCache": .init(method: "GET", template: "/v1/local/cache"),
        "getCapabilities": .init(method: "GET", template: "/v1/capabilities"),
        "getDiagnostics": .init(method: "GET", template: "/v1/local/diagnostics"),
        "getLocalInstanceStatus": .init(method: "GET", template: "/v1/local/instance-status"),
        "getNetworkStatus": .init(method: "GET", template: "/v1/local/network-status"),
        "getOfflinePlaybackPlan": .init(method: "GET", template: "/v1/offline-playback-plans/{id}"),
        "getPairingInvitation": .init(method: "GET", template: "/v1/local/pairing-invitations/{id}"),
        "getPairingSession": .init(method: "GET", template: "/v1/pairing/sessions/{id}"),
        "getSidecarAssignment": .init(method: "GET", template: "/v1/sidecar-assignment"),
        "getSyncPolicy": .init(method: "GET", template: "/v1/local/sync/policy"),
        "getVisualisation": .init(method: "GET", template: "/v1/local/visualisation"),
        "importLegacyDevicePreferences": .init(method: "POST", template: "/v1/device-preference-imports"),
        "importSyncChanges": .init(method: "POST", template: "/v1/sync/imports"),
        "inspectMedia": .init(method: "HEAD", template: "/v1/assets/{id}/renditions/{renditionId}"),
        "listDevices": .init(method: "GET", template: "/v1/local/devices"),
        "listDiscs": .init(method: "GET", template: "/v1/local/discs"),
        "listJobs": .init(method: "GET", template: "/v1/jobs"),
        "listLoudness": .init(method: "GET", template: "/v1/loudness"),
        "listMtpDevices": .init(method: "GET", template: "/v1/local/mtp-devices"),
        "listMtpEntries": .init(method: "GET", template: "/v1/local/mtp-sessions/{id}/entries"),
        "listMtpStorages": .init(method: "GET", template: "/v1/local/mtp-sessions/{id}/storages"),
        "listOfflinePlanEntries": .init(method: "GET", template: "/v1/offline-playback-plans/{id}/manifest"),
        "listOfflinePlanTransitions": .init(method: "GET", template: "/v1/offline-playback-plans/{id}/transitions"),
        "listPairingInvitations": .init(method: "GET", template: "/v1/local/pairing-invitations"),
        "listPairingSessions": .init(method: "GET", template: "/v1/local/pairing-sessions"),
        "listPlayHistory": .init(method: "GET", template: "/v1/play-history"),
        "listRelays": .init(method: "GET", template: "/v1/relays"),
        "listSyncChanges": .init(method: "GET", template: "/v1/sync/changes"),
        "openMtpSession": .init(method: "POST", template: "/v1/local/mtp-sessions"),
        "pairPeer": .init(method: "POST", template: "/v1/local/peer-pairings"),
        "planMtpTransfer": .init(method: "POST", template: "/v1/local/mtp-transfer-plans"),
        "planPrefetch": .init(method: "POST", template: "/v1/prefetch-plans"),
        "readMedia": .init(method: "GET", template: "/v1/assets/{id}/renditions/{renditionId}"),
        "readSyncSnapshot": .init(method: "GET", template: "/v1/sync/snapshots/{id}"),
        "rejectPairingSession": .init(method: "POST", template: "/v1/local/pairing-sessions/{id}/reject"),
        "removePlaylistEntry": .init(method: "DELETE", template: "/v1/playlists/{id}/entries/{entryId}"),
        "reportPlaybackEngine": .init(method: "POST", template: "/v1/playback-sessions/{id}/reports"),
        "retireOfflinePlaybackPlan": .init(method: "DELETE", template: "/v1/offline-playback-plans/{id}"),
        "reviseOfflinePlaybackPlan": .init(method: "POST", template: "/v1/offline-playback-plans/{id}/revisions"),
        "revokeDevice": .init(method: "DELETE", template: "/v1/local/devices/{id}"),
        "ripDisc": .init(method: "POST", template: "/v1/local/disc-rips"),
        "runSync": .init(method: "POST", template: "/v1/local/sync/runs"),
        "searchDiscMetadata": .init(method: "POST", template: "/v1/local/disc-metadata/searches"),
        "selectDiscMetadata": .init(method: "POST", template: "/v1/local/disc-metadata/selections"),
        "setCachePolicy": .init(method: "PATCH", template: "/v1/local/cache/policy"),
        "setPlaylistEntryOrder": .init(method: "PUT", template: "/v1/playlists/{id}/entry-order"),
        "setSidecarAssignment": .init(method: "PUT", template: "/v1/local/sidecar-assignment"),
        "setSyncPeerAuthorisation": .init(method: "PUT", template: "/v1/local/sync-peers/{id}/authorisation"),
        "setSyncPolicy": .init(method: "PUT", template: "/v1/local/sync/policy"),
        "shutdownLocalInstance": .init(method: "POST", template: "/v1/local/shutdown"),
        "startPairingSession": .init(method: "POST", template: "/v1/pairing/sessions"),
        "stopRelay": .init(method: "DELETE", template: "/v1/relays/{id}"),
        "transferMtpFiles": .init(method: "POST", template: "/v1/local/mtp-transfers"),
        "updateDevice": .init(method: "PATCH", template: "/v1/local/devices/{id}"),
        "writeUpload": .init(method: "PUT", template: "/v1/uploads/{id}/content"),
    ]

    /// Every operation the table knows (the route test checks each against `api/openapi.yaml`).
    static var operationIDs: [String] { table.keys.sorted() }

    static func route(for operationID: String) -> ContractRoute? { table[operationID] }

    /// Query parameters whose contract type is not a string. Every other query parameter is a string.
    static let integerQueryParameters: Set<String> = ["limit"]
    static let arrayQueryParameters: Set<String> = ["topics"]
}

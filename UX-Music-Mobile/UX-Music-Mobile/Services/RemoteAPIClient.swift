import CFNetwork
import CryptoKit
import Foundation
import UXMAPIClient
import UXMAPITypes

// MARK: - Remote queue models (shared with the TV target)

/// Desktop loop mode; the button cycles off → all → one → off.
enum RemoteLoopMode: String, Equatable {
    case off, all, one

    var next: RemoteLoopMode {
        switch self {
        case .off: return .all
        case .all: return .one
        case .one: return .off
        }
    }
}

struct RemoteQueueItem: Equatable, Identifiable {
    /// The track id (what the library and downloads key on). One track can appear in a queue more
    /// than once; `entryId` is what identifies the position.
    var id: String
    var type: String
    var title: String
    var artist: String
    var album: String
    var artworkId: String
    /// The contract's queue entry id, needed to jump to this position.
    var entryId: String = ""
}

/// The desktop's play queue (`getQueue`) — items are in current play order; `index` -1 means
/// nothing current.
struct RemoteQueue: Equatable {
    var available: Bool
    var shuffled: Bool
    var loopMode: RemoteLoopMode
    var index: Int
    var items: [RemoteQueueItem]

    init(available: Bool, shuffled: Bool, loopMode: RemoteLoopMode, index: Int, items: [RemoteQueueItem]) {
        self.available = available
        self.shuffled = shuffled
        self.loopMode = loopMode
        self.index = index
        self.items = items
    }

    init(from object: [String: Any]) {
        available = object["available"] as? Bool ?? false
        shuffled = object["shuffled"] as? Bool ?? false
        loopMode = RemoteLoopMode(rawValue: object["loopMode"] as? String ?? "") ?? .off
        index = (object["index"] as? NSNumber)?.intValue ?? -1
        items = (object["items"] as? [[String: Any]] ?? []).compactMap { raw in
            guard let id = raw["id"] as? String, !id.isEmpty else { return nil }
            return RemoteQueueItem(
                id: id,
                type: raw["type"] as? String ?? "",
                title: raw["title"] as? String ?? "",
                artist: raw["artist"] as? String ?? "",
                album: raw["album"] as? String ?? "",
                artworkId: raw["artworkId"] as? String ?? ""
            )
        }
    }
}

// MARK: - LAN session (bypass system HTTP proxy / iCloud Private Relay for RFC1918)

enum RemoteLANProxyKeys {
    static let httpEnable = kCFNetworkProxiesHTTPEnable as String
    static let httpsEnable = "HTTPSEnable"
    static let socksEnable = "SOCKSEnable"
    static let proxyAutoConfigEnable = kCFNetworkProxiesProxyAutoConfigEnable as String
}

/// Dedicated sessions for the desktop's LAN HTTPS listener. They bypass system proxies (a relay
/// answers RFC1918 addresses with `502 … unreachable through proxy`) and pin the desktop's SPKI
/// through `LANPinningDelegate`.
enum RemoteLANURLSession {
    /// Fail-closed default: no pin, so every LAN challenge is cancelled. Call sites that talk to a
    /// paired desktop must use `pinned(spkiFingerprint:)` with the saved pin instead.
    static let shared = pinned(spkiFingerprint: nil)

    private static let lock = NSLock()
    private static var pinnedSessions: [String: URLSession] = [:]

    /// Session that accepts only the desktop certificate whose SPKI pin is `spkiFingerprint`.
    /// Sessions are cached per pin, so repeated requests share one connection pool.
    static func pinned(spkiFingerprint: String?) -> URLSession {
        let key = spkiFingerprint ?? ""
        lock.lock()
        defer { lock.unlock() }
        if let existing = pinnedSessions[key] {
            return existing
        }
        let session = URLSession(
            configuration: makeConfiguration(),
            delegate: LANPinningDelegate(expectedSPKIPin: spkiFingerprint),
            delegateQueue: nil
        )
        pinnedSessions[key] = session
        return session
    }

    static func makeConfiguration(
        requestTimeout: TimeInterval = 10,
        resourceTimeout: TimeInterval = 45
    ) -> URLSessionConfiguration {
        let config = URLSessionConfiguration.ephemeral
        config.applyRemoteLANProxyBypass()
        config.timeoutIntervalForRequest = requestTimeout
        config.timeoutIntervalForResource = resourceTimeout
        config.urlCache = nil
        config.requestCachePolicy = .reloadIgnoringLocalAndRemoteCacheData
        config.allowsCellularAccess = false
        config.allowsExpensiveNetworkAccess = false
        config.waitsForConnectivity = false
        #if os(iOS)
        config.multipathServiceType = .none
        #endif
        return config
    }
}

private extension URLSessionConfiguration {
    /// The LAN API talks to the desktop directly and must never be routed through a system relay.
    func applyRemoteLANProxyBypass() {
        connectionProxyDictionary = [
            RemoteLANProxyKeys.httpEnable: 0,
            RemoteLANProxyKeys.httpsEnable: 0,
            RemoteLANProxyKeys.socksEnable: 0,
            RemoteLANProxyKeys.proxyAutoConfigEnable: 0,
        ]
    }
}

enum RemoteAPIError: LocalizedError {
    /// A non-2xx answer that carried no contract `FailureResponse` (a proxy page, a legacy route).
    case httpStatus(Int)
    /// A contract `FailureResponse`: `code` is the contract's error code (`unauthenticated`,
    /// `revision_conflict`, `capability_unavailable`, …).
    case server(code: String, message: String)

    var errorDescription: String? {
        switch self {
        case .httpStatus(let code):
            return "Download failed (HTTP \(code))."
        case .server(_, let message):
            return message
        }
    }

    /// The stored token was rejected (never signed in, expired or revoked): the device must pair again.
    var isAuthenticationFailure: Bool {
        switch self {
        case .httpStatus(let status): return status == 401
        case .server(let code, _): return code == "unauthenticated" || code == "credential_expired"
        }
    }

    var isNotFound: Bool {
        switch self {
        case .httpStatus(let status): return status == 404
        case .server(let code, _): return code == "not_found"
        }
    }
}

/// Typed failures of the queue operations. Any other failure keeps surfacing as `RemoteAPIError`;
/// `ContractMapping.queueError` does the mapping from contract codes.
enum RemoteQueueError: Error, Equatable {
    /// The desktop has no session or cannot play (headless), so there is no queue to show or edit.
    case unavailable
    /// The queue moved on since the list was shown; refetch it.
    case changed
}

/// The desktop identity from `getIdentity` (`displayName` is exposed as `hostname`). The contract
/// roles are `host`, `receiver` and `syncPeer`; `role` is kept only for persisted older values.
struct RemoteServerIdentity: Codable, Equatable, Sendable {
    var deviceId: String
    var hostname: String
    var roles: [String]
    var role: String?

    var reportsDesktopRole: Bool {
        let advertisedRoles = roles + [role ?? ""]
        return advertisedRoles.contains {
            switch $0.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
            case "host", "desktop", "gui", "headless": return true
            default: return false
            }
        }
    }

    private enum CodingKeys: String, CodingKey {
        case deviceId, hostname, roles, role
    }

    init(deviceId: String = "", hostname: String = "", roles: [String] = [], role: String? = nil) {
        self.deviceId = deviceId
        self.hostname = hostname
        self.roles = roles
        self.role = role
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        deviceId = try container.decodeIfPresent(String.self, forKey: .deviceId) ?? ""
        hostname = try container.decodeIfPresent(String.self, forKey: .hostname) ?? ""
        roles = try container.decodeIfPresent([String].self, forKey: .roles) ?? []
        role = try container.decodeIfPresent(String.self, forKey: .role)
    }
}

/// Lyrics for a track (`getLyrics`). `translationContent`/`translationFormat` are optional so
/// older desktops without the 和訳 (Japanese translation) extension keep decoding fine —
/// `decodeIfPresent` (the compiler-synthesised behaviour for `Optional` properties) simply leaves
/// them `nil` when the server omits the keys.
struct RemoteLyricsPayload: Codable, Equatable, Sendable {
    var found: Bool
    var type: String?
    var content: String?
    /// Japanese translation text, mirroring the desktop's `{base}.ja.lrc` / `{base}.ja.txt` sidecar.
    var translationContent: String?
    /// `"lrc"` or `"txt"` — which sidecar format `translationContent` came from.
    var translationFormat: String?
}

/// One row from the "For You" source (LEGACY(P4-B2) `fetchSituationPlaylists`): a server-generated, read-only playlist for
/// "For You" (situational listening — recently added, frequently played, random pick, …). Order in
/// the JSON array is meaningful (最近追加した曲 / よく聴く曲 / ランダムピック) and is preserved as-is.
struct SituationPlaylist: Codable, Equatable, Sendable {
    var name: String
    var songIds: [String]
}

/// One desktop playlist (`listPlaylists` + `listPlaylistEntries`).
struct RemoteDesktopPlaylist: Codable, Equatable, Hashable, Sendable {
    var name: String
    var songIds: [String]
    var pathsNotInLibrary: [String]?
}

/// YouTube video metadata (`resolveYouTube` job result).
struct RemoteYouTubeVideoInfo: Codable, Equatable, Sendable {
    var videoId: String
    var title: String
    var author: String
    var duration: Int
    var thumbnail: String
}

/// Client for the UX Music LAN API (port 8765 by default). Every call goes through the generated
/// contract client (`UXMAPIClient`); the app's own model types are produced by `ContractMapping`.
/// The few calls the contract cannot express yet live in `LegacyRemoteHTTP` and are tagged
/// `LEGACY(P4-B2)`.
struct RemoteAPIClient: Sendable {
    private let baseURLString: String
    /// Device bearer token sent as `Authorization: Bearer <token>`. Empty means "not paired":
    /// requests are sent unauthenticated, which only `getIdentity` and pairing accept.
    private let token: String
    /// This device's contract id (`dev_…`); identifies it as the origin of play observations and
    /// as a relay's receiver.
    let deviceId: String
    private let session: URLSession

    /// The session this client sends through. Its pin (if any) is what a download uses.
    var lanSession: URLSession { session }

    init(
        baseURLString: String,
        token: String = "",
        deviceId: String = DeviceIdentity.deviceId,
        session: URLSession = RemoteLANURLSession.shared
    ) {
        self.baseURLString = baseURLString.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        self.token = token
        self.deviceId = deviceId
        self.session = session
    }

    // MARK: Plumbing

    func call<T>(_ operation: (UXMAPIClient.Client) async throws -> T) async throws -> T {
        let api = try ContractAPI.client(baseURLString: baseURLString, token: token, session: session)
        return try await ContractAPI.run { try await operation(api) }
    }

    private func absoluteURL(_ originRelative: String) throws -> URL {
        guard let url = URL(string: baseURLString + originRelative) else { throw URLError(.badURL) }
        return url
    }

    /// Reads every page of a collection, pinning later pages to the first page's revision.
    func allPages<Item>(
        _ fetch: (_ cursor: String?, _ revision: String?) async throws -> (items: [Item], next: String?, revision: String)
    ) async throws -> [Item] {
        var items: [Item] = []
        var cursor: String?
        var revision: String?
        repeat {
            let page = try await fetch(cursor, revision)
            items += page.items
            revision = revision ?? page.revision
            cursor = page.next
        } while cursor != nil
        return items
    }

    static let pageSize = 200

    // MARK: Identity and reachability

    /// Health check against the public identity operation. Returns the desktop's display name.
    func ping() async throws -> String {
        try await fetchIdentity().hostname
    }

    /// Fetches the desktop identity used to distinguish a paired server from another service on a
    /// candidate port. The optional timeout is applied per request for port recovery probes.
    func fetchIdentity(timeout: TimeInterval? = nil) async throws -> RemoteServerIdentity {
        try await ContractAPI.withDeadline(timeout) {
            try await self.call { api in
                let identity = try await api.getIdentity(.init()).ok.body.json.result
                return ContractMapping.identity(identity)
            }
        }
    }

    /// Proves the stored token is accepted: `getCapabilities` requires authentication but changes
    /// nothing. Throws the contract failure (`unauthenticated`, `credential_expired`, …) otherwise.
    func verifyAuthorised(timeout: TimeInterval? = nil) async throws {
        _ = try await ContractAPI.withDeadline(timeout) {
            try await self.call { api in
                try await api.getCapabilities(.init()).ok.body.json.result
            }
        }
    }

    /// Feature tags derived from `getCapabilities`. `remote.relay.v1` (the YouTube LAN relay, see
    /// `TVRelayCapability`) is present when the desktop offers `createRelay`.
    func fetchIdentityCapabilities() async throws -> [String] {
        let capabilities = try await call { api in
            try await api.getCapabilities(.init()).ok.body.json.result
        }
        let relayAvailable = capabilities.operations.contains { $0.operationId.rawValue == "createRelay" && $0.available }
        return relayAvailable ? ["remote.relay.v1"] : []
    }

    // MARK: Library

    func fetchSongs() async throws -> [Song] {
        async let tracks = fetchTracks()
        async let albums = fetchAlbumInfo()
        let (allTracks, albumInfo) = try await (tracks, albums)
        return allTracks.map { track in
            ContractMapping.song(track, album: track.albumId.flatMap { albumInfo[$0] })
        }
    }

    private func fetchTracks() async throws -> [ContractSchemas.Track] {
        try await allPages { cursor, revision in
            let page = try await self.call { api in
                try await api.listTracks(.init(query: .init(
                    cursor: cursor, limit: Self.pageSize, snapshotRevision: revision
                ))).ok.body.json.result
            }
            return (page.items, page.nextCursor, page.revision)
        }
    }

    private func fetchAlbumInfo() async throws -> [String: ContractMapping.AlbumInfo] {
        let albums = try await allPages { cursor, revision in
            let page = try await self.call { api in
                try await api.listAlbums(.init(query: .init(
                    cursor: cursor, limit: Self.pageSize, snapshotRevision: revision
                ))).ok.body.json.result
            }
            return (page.items, page.nextCursor, page.revision)
        }
        return Dictionary(albums.map { ($0.id, ContractMapping.albumInfo($0)) }) { first, _ in first }
    }

    func fetchLoudness() async throws -> [String: Double] {
        let measurements = try await allPages { cursor, revision in
            let page = try await self.call { api in
                try await api.listLoudness(.init(query: .init(
                    cursor: cursor, limit: Self.pageSize, snapshotRevision: revision
                ))).ok.body.json.result
            }
            return (page.items, page.nextCursor, page.revision)
        }
        return ContractMapping.loudness(measurements)
    }

    func fetchLyrics(songId: String) async throws -> RemoteLyricsPayload {
        try await call { api in
            let document = try await api.getLyrics(.init(path: .init(id: songId))).ok.body.json.result
            return ContractMapping.lyrics(document)
        }
    }

    /// LEGACY(P4-B2): see `LegacyRemoteHTTP.fetchSituationPlaylists`.
    func fetchSituationPlaylists() async throws -> [SituationPlaylist] {
        try await legacy.fetchSituationPlaylists()
    }

    func fetchDesktopPlaylists() async throws -> [RemoteDesktopPlaylist] {
        let playlists = try await allPages { cursor, revision in
            let page = try await self.call { api in
                try await api.listPlaylists(.init(query: .init(
                    cursor: cursor, limit: Self.pageSize, snapshotRevision: revision
                ))).ok.body.json.result
            }
            return (page.items, page.nextCursor, page.revision)
        }
        return try await withThrowingTaskGroup(of: (Int, RemoteDesktopPlaylist).self) { group in
            for (index, playlist) in playlists.enumerated() {
                group.addTask {
                    let entries = try await self.allPages { cursor, revision in
                        let page = try await self.call { api in
                            try await api.listPlaylistEntries(.init(
                                path: .init(id: playlist.id),
                                query: .init(cursor: cursor, limit: Self.pageSize, snapshotRevision: revision)
                            )).ok.body.json.result
                        }
                        return (page.items, page.nextCursor, page.revision)
                    }
                    return (index, ContractMapping.playlist(playlist, entries: entries))
                }
            }
            var rows: [(Int, RemoteDesktopPlaylist)] = []
            for try await row in group { rows.append(row) }
            return rows.sorted { $0.0 < $1.0 }.map(\.1)
        }
    }

    // MARK: YouTube

    /// Resolves a YouTube URL to video metadata. The desktop resolves asynchronously (a job), so
    /// this waits for it to finish.
    func resolveYouTubeVideo(url youtubeURL: String) async throws -> RemoteYouTubeVideoInfo {
        let job = try await finishedResolutionJob(for: youtubeURL)
        guard case .youTubeResolutionResult(let result)? = job.result else {
            throw RemoteAPIError.server(code: "internal_error", message: "The desktop returned no YouTube metadata.")
        }
        return ContractMapping.youTubeInfo(result)
    }

    /// Adds a YouTube video to the desktop library: resolve, then register the resolved job. The
    /// song then appears from `fetchSongs()` like any other track.
    func addYouTubeLink(url youtubeURL: String) async throws {
        let job = try await finishedResolutionJob(for: youtubeURL)
        _ = try await call { api in
            try await api.registerYouTube(.init(body: .json(.init(resolutionJobId: job.jobId)))).ok.body.json.result
        }
    }

    private func finishedResolutionJob(for youtubeURL: String) async throws -> ContractSchemas.Job {
        let accepted = try await call { api in
            try await api.resolveYouTube(.init(body: .json(.init(url: youtubeURL)))).accepted.body.json.result
        }
        return try await finish(accepted)
    }

    /// Polls `getJob` until the job leaves its running states (about 30 seconds at most).
    func finish(_ job: ContractSchemas.Job) async throws -> ContractSchemas.Job {
        var current = job
        for _ in 0 ..< 75 {
            switch current.status {
            case .succeeded, .partiallySucceeded:
                return current
            case .failed, .cancelled, .interrupted:
                throw RemoteAPIError.server(
                    code: current.error?.code.rawValue ?? "internal_error",
                    message: current.error?.message ?? "The desktop could not finish the request."
                )
            case .queued, .waitingForOwner, .running, .cancelling:
                try await Task.sleep(nanoseconds: 400_000_000)
                current = try await call { api in
                    try await api.getJob(.init(path: .init(id: job.jobId))).ok.body.json.result
                }
            }
        }
        throw URLError(.timedOut)
    }

    // MARK: Play history

    /// Reports a completed play (`appendPlayObservations`). Retrying the same `(trackId, playedAt)`
    /// sends the same observation id and device sequence, so a retry cannot double-count.
    func postPlayEvent(trackId: String, playedAt: String, durationPlayedSec: Double?) async throws {
        let occurredAt = ContractMapping.date(fromRFC3339: playedAt) ?? Date()
        let entry = PlayObservationLedger.shared.entry(for: "\(deviceId)|\(trackId)|\(playedAt)")
        let observation = ContractSchemas.PlayObservation(
            observationId: entry.observationId,
            originDeviceId: deviceId,
            deviceSequence: String(entry.sequence),
            trackId: trackId,
            occurredAt: occurredAt,
            elapsedMilliseconds: Int(((durationPlayedSec ?? 0) * 1000).rounded()),
            finishReason: .ended
        )
        _ = try await call { api in
            try await api.appendPlayObservations(.init(body: .json(.init(observations: [observation])))).ok.body.json.result
        }
    }

    // MARK: Media and artwork

    /// Resolves a track's audio to a lease URL that carries its own token, so the download needs no
    /// `Authorization` header and the device token never appears in a URL. `profile` is the
    /// rendition the download quality setting asks for; the host answers with exactly that one.
    func downloadURL(songId: String, profile: ContractSchemas.MediaProfile = .original) async throws -> URL {
        try await mediaURL(for: .track(.init(kind: .track, trackId: songId)), purpose: .download, profile: profile)
    }

    private func mediaURL(
        for resource: ContractSchemas.MediaResource,
        purpose: ContractSchemas.MediaResolve.purposePayload,
        profile: ContractSchemas.MediaProfile = .original
    ) async throws -> URL {
        var resolution = try await resolveMedia(resource, purpose: purpose, profile: profile)
        if case .preparing(let preparing) = resolution {
            let job = try await call { api in
                try await api.getJob(.init(path: .init(id: preparing.jobId))).ok.body.json.result
            }
            _ = try await finish(job)
            resolution = try await resolveMedia(resource, purpose: purpose, profile: profile)
        }
        switch resolution {
        case .ready(let ready):
            return try absoluteURL(ready.lease.url)
        case .preparing:
            throw RemoteAPIError.server(code: "resource_busy", message: "The desktop is still preparing the media.")
        case .unavailable(let unavailable):
            throw RemoteAPIError.server(code: "media_format_unavailable", message: unavailable.reason)
        }
    }

    private func resolveMedia(
        _ resource: ContractSchemas.MediaResource,
        purpose: ContractSchemas.MediaResolve.purposePayload,
        profile: ContractSchemas.MediaProfile = .original
    ) async throws -> ContractSchemas.MediaResolution {
        try await call { api in
            try await api.resolveMedia(.init(body: .json(.init(
                resource: resource, acceptedProfiles: [profile], purpose: purpose
            )))).ok.body.json.result
        }
    }

    /// Writes the `profile` rendition to `destinationURL` (file is replaced if it exists).
    func downloadFile(
        songId: String,
        profile: ContractSchemas.MediaProfile = .original,
        to destinationURL: URL,
        progress: @escaping @Sendable (Int64, Int64) -> Void
    ) async throws {
        let source = try await downloadURL(songId: songId, profile: profile)
        try await ProgressDownloadSession.shared.download(
            from: source,
            to: destinationURL,
            progress: progress,
            spkiFingerprint: (session.delegate as? LANPinningDelegate)?.expectedSPKIPin
        )
    }

    /// Opaque locator for image loaders that only accept a URL string. It carries no host and no
    /// credential: `RemoteArtworkSource` resolves it with the current client when the image loads.
    func artworkURL(artworkId: String) -> String {
        RemoteArtworkLocator.string(for: artworkId)
    }

    /// Decodes the artwork id from a locator made by `artworkURL(artworkId:)`.
    static func artworkId(fromArtworkEndpointURL url: URL) -> String? {
        RemoteArtworkLocator.artworkId(from: url)
    }

    /// Resolves the artwork to a lease and fetches the image bytes (JPEG/PNG/WebP as stored).
    func artworkData(artworkId: String) async throws -> Data {
        let source = try await mediaURL(for: .artwork(.init(kind: .artwork, artworkId: artworkId)), purpose: .artwork)
        let (data, response) = try await session.data(from: source)
        if let http = response as? HTTPURLResponse, !(200 ... 299).contains(http.statusCode) {
            throw ContractMapping.failure(status: http.statusCode, data: data)
        }
        guard !data.isEmpty else { throw URLError(.cannotParseResponse) }
        return data
    }

    func downloadArtwork(artworkId: String, to destinationURL: URL) async throws {
        let data = try await artworkData(artworkId: artworkId)
        let fm = FileManager.default
        try fm.createDirectory(at: destinationURL.deletingLastPathComponent(), withIntermediateDirectories: true)
        // `.atomic` writes to a temp file and renames over the destination, which is already
        // an atomic replacement — deleting the old file first would only open a window where
        // the artwork is missing entirely if the write then fails.
        try data.write(to: destinationURL, options: .atomic)
    }

    // MARK: Relay

    /// Request for the host's YouTube audio relay. `createRelay` returns a lease URL that
    /// authenticates the stream itself, so the request needs no `Authorization` header (the TV
    /// player hands the URL to a loader that cannot add one).
    func relayRequest() async throws -> URLRequest {
        let hostSession = try await hostSession()
        let relay = try await call { api in
            try await api.createRelay(.init(body: .json(.init(
                sessionId: hostSession.sessionId,
                source: .officialEmbed,
                primaryReceiverDeviceId: deviceId
            )))).ok.body.json.result
        }
        return URLRequest(url: try absoluteURL(relay.lease.url))
    }

    // MARK: Remote control of the desktop's playback session

    private var legacy: LegacyRemoteHTTP {
        LegacyRemoteHTTP(baseURLString: baseURLString, token: token, session: session)
    }

    /// LEGACY(P4-B2): see `LegacyRemoteHTTP.fetchState`.
    func fetchState(timeout: TimeInterval? = nil) async throws -> [String: Any] {
        try await legacy.fetchState(timeout: timeout)
    }

    /// LEGACY(P4-B2): see `LegacyRemoteHTTP.songStreamRequest`.
    func songStreamRequest(songId: String) throws -> URLRequest {
        try legacy.songStreamRequest(songId: songId)
    }

    static func songStreamQueryItems(songId: String) -> [URLQueryItem] {
        LegacyRemoteHTTP.songStreamQueryItems(songId: songId)
    }

    /// The desktop's open playback session (the first open one).
    private func hostSession() async throws -> ContractSchemas.PlaybackSession {
        let page = try await call { api in
            try await api.listPlaybackSessions(.init(query: .init(limit: 50))).ok.body.json.result
        }
        guard let open = page.items.first(where: { $0.state == .open }) else {
            throw RemoteAPIError.server(code: "not_found", message: "The desktop has no open playback session.")
        }
        return open
    }

    /// Runs `operation` against the host session, once more with a fresh revision when the session
    /// moved on between listing it and writing to it.
    private func withHostSession<T>(
        _ operation: (ContractSchemas.PlaybackSession) async throws -> T
    ) async throws -> T {
        do {
            return try await operation(try await hostSession())
        } catch RemoteAPIError.server(let code, _) where code == "revision_conflict" {
            return try await operation(try await hostSession())
        }
    }

    private func command(
        _ build: (_ revision: String, _ idempotencyKey: String) -> ContractSchemas.PlaybackCommand,
        on session: ContractSchemas.PlaybackSession
    ) async throws {
        let body = build(session.revision, UUID().uuidString)
        _ = try await call { api in
            try await api.commandPlayback(.init(path: .init(id: session.sessionId), body: .json(body))).ok.body.json.result
        }
    }

    /// Starts playback of `songId` on the host: replaces its queue with that track, then plays.
    /// Opens a session first when the desktop has none.
    func sendPlaySongCommand(songId: String) async throws {
        let session = try await openOrCreateHostSession()
        let snapshot = try await call { api in
            try await api.replaceQueue(.init(
                path: .init(id: session.sessionId),
                body: .json(.init(
                    source: .inlineTrackIds(.init(kind: .inlineTrackIds, trackIds: [songId])),
                    expectedRevision: session.revision,
                    startTrackIndex: 0
                ))
            )).ok.body.json.result
        }
        _ = snapshot
        try await withHostSession { session in
            try await command({ .play(.init(kind: .play, expectedRevision: $0, idempotencyKey: $1)) }, on: session)
        }
    }

    private func openOrCreateHostSession() async throws -> ContractSchemas.PlaybackSession {
        do {
            return try await hostSession()
        } catch RemoteAPIError.server(let code, _) where code == "not_found" {
            let host = try await fetchIdentity()
            return try await call { api in
                try await api.createPlaybackSession(.init(body: .json(.init(targetDeviceId: host.deviceId)))).ok.body.json.result
            }
        }
    }

    /// Transport commands for the desktop: `toggle`, `play`, `pause`, `stop`, `next`, `prev`,
    /// `seek` (seconds) and `volume` (0…1). Returns `true` once the desktop accepted the command.
    func sendCommand(action: String, value: Double?) async throws -> Bool {
        try await withHostSession { session in
            try await command({ revision, key in
                switch action {
                case "play": return .play(.init(kind: .play, expectedRevision: revision, idempotencyKey: key))
                case "pause": return .pause(.init(kind: .pause, expectedRevision: revision, idempotencyKey: key))
                case "stop": return .stop(.init(kind: .stop, expectedRevision: revision, idempotencyKey: key))
                case "next": return .next(.init(kind: .next, expectedRevision: revision, idempotencyKey: key))
                case "prev", "previous": return .previous(.init(kind: .previous, expectedRevision: revision, idempotencyKey: key))
                case "seek":
                    return .seek(.init(kind: .seek, expectedRevision: revision, idempotencyKey: key, positionSeconds: value ?? 0))
                case "volume":
                    return .setVolume(.init(kind: .setVolume, expectedRevision: revision, idempotencyKey: key, volume: value ?? 1))
                default: return .toggle(.init(kind: .toggle, expectedRevision: revision, idempotencyKey: key))
                }
            }, on: session)
            return true
        }
    }

    /// The desktop's play queue in play order. The current position is the session's
    /// `currentEntryId`, so a track that appears twice is told apart by its entry.
    func fetchQueue() async throws -> RemoteQueue {
        do {
            let hostSession = try await hostSession()
            let entries = try await allPages { cursor, revision in
                let page = try await self.call { api in
                    try await api.getQueue(.init(
                        path: .init(id: hostSession.sessionId),
                        query: .init(cursor: cursor, limit: Self.pageSize, snapshotRevision: revision)
                    )).ok.body.json.result
                }
                return (page.items, page.nextCursor, page.revision)
            }
            let tracks = try await tracks(for: Array(Set(entries.map(\.trackId))))
            let items = entries.map { ContractMapping.queueItem(entry: $0, track: tracks[$0.trackId]) }
            let index = hostSession.currentEntryId.flatMap { id in items.firstIndex { $0.entryId == id } } ?? -1
            return RemoteQueue(
                available: true,
                shuffled: hostSession.resolvedPolicy.shuffle,
                loopMode: ContractMapping.loopMode(hostSession.resolvedPolicy._repeat),
                index: index,
                items: items
            )
        } catch {
            throw ContractMapping.queueError(error)
        }
    }

    private func tracks(for ids: [String]) async throws -> [String: ContractSchemas.Track] {
        var out: [String: ContractSchemas.Track] = [:]
        for batch in stride(from: 0, to: ids.count, by: 8).map({ Array(ids[$0 ..< min($0 + 8, ids.count)]) }) {
            try await withThrowingTaskGroup(of: ContractSchemas.Track?.self) { group in
                for id in batch {
                    group.addTask {
                        try? await self.call { api in
                            try await api.getTrack(.init(path: .init(id: id))).ok.body.json.result
                        }
                    }
                }
                for try await track in group {
                    if let track { out[track.id] = track }
                }
            }
        }
        return out
    }

    /// `set-shuffle` (`intValue` 1/0), `set-loop` (`mode` off/all/one) and `queue-jump`
    /// (`entryId` of the queue entry to play). Failures throw: a missing session or capability as
    /// `RemoteQueueError.unavailable`, a stale revision as `RemoteQueueError.changed`.
    func sendQueueCommand(
        action: String,
        intValue: Int? = nil,
        mode: String? = nil,
        songId: String? = nil,
        entryId: String? = nil
    ) async throws {
        do {
            try await withHostSession { session in
                switch action {
                case "set-shuffle":
                    _ = try await self.setQueuePolicy(
                        session: session,
                        shuffle: .set(.init(kind: .set, value: (intValue ?? 0) != 0)),
                        repeatMode: nil
                    )
                case "set-loop":
                    let repeatMode = ContractSchemas.SetPlaybackSettingsDefaultRepeat.valuePayload(rawValue: mode ?? "off") ?? .off
                    _ = try await self.setQueuePolicy(
                        session: session,
                        shuffle: nil,
                        repeatMode: .set(.init(kind: .set, value: repeatMode))
                    )
                case "queue-jump":
                    guard let entryId else {
                        throw RemoteAPIError.server(code: "invalid_request", message: "A queue entry id is required to jump.")
                    }
                    try await self.command({
                        .jump(.init(kind: .jump, expectedRevision: $0, idempotencyKey: $1, entryId: entryId))
                    }, on: session)
                default:
                    throw RemoteAPIError.server(code: "invalid_request", message: "Unknown queue command \(action).")
                }
            }
        } catch {
            throw ContractMapping.queueError(error)
        }
    }

    private func setQueuePolicy(
        session: ContractSchemas.PlaybackSession,
        shuffle: ContractSchemas.BooleanPatch?,
        repeatMode: ContractSchemas.PlaybackSettingsDefaultRepeatPatch?
    ) async throws -> ContractSchemas.QueueSnapshot {
        try await call { api in
            try await api.setQueuePolicy(.init(
                path: .init(id: session.sessionId),
                body: .json(.init(expectedRevision: session.revision, shuffle: shuffle, _repeat: repeatMode))
            )).ok.body.json.result
        }
    }

    // MARK: Pairing

    /// Redeems an invitation (`redeemPairingInvitation`). The device chooses its own bearer token
    /// and registers it; the returned `token` is that value. Not tied to any existing credential.
    static func redeemPairingSecret(
        baseURLString: String,
        invitationId: String,
        secret: String,
        deviceId: String,
        displayName: String,
        session: URLSession = RemoteLANURLSession.shared
    ) async throws -> (deviceId: String, token: String) {
        let trimmedBase = baseURLString.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        let api = try ContractAPI.client(baseURLString: trimmedBase, token: "", session: session)
        let token = DeviceTokenGenerator.make()
        let credential = try await ContractAPI.run {
            try await api.redeemPairingInvitation(.init(body: .json(.init(
                invitationId: invitationId,
                candidate: .init(deviceId: deviceId, displayName: displayName, roles: [.receiver]),
                secret: secret,
                replacementToken: token,
                nonce: UUID().uuidString
            )))).ok.body.json.result
        }
        return (credential.deviceId, token)
    }

    /// Opens a code-mode pairing session (`startPairingSession`). No invitation id is sent: the desktop
    /// binds the session to its single open code invitation. `session` must be pinned to the host's
    /// probed pin, so the candidate only ever travels to that host.
    static func startPairingSession(
        baseURLString: String,
        deviceId: String,
        displayName: String,
        session: URLSession
    ) async throws -> LANPairingSession {
        do {
            let api = try ContractAPI.client(baseURLString: baseURLString, token: "", session: session)
            let pairing = try await ContractAPI.run {
                try await api.startPairingSession(.init(body: .json(.init(
                    candidate: .init(deviceId: deviceId, displayName: displayName, roles: [.receiver]),
                    nonce: UUID().uuidString
                )))).ok.body.json.result
            }
            return LANPairingSession(sessionId: pairing.sessionId, expiresAt: pairing.expiresAt)
        } catch {
            throw LANPairingSessionError.classify(error)
        }
    }

    /// Confirms the code the Mac shows (`confirmPairingSession`) and registers `replacementToken`, the
    /// device-chosen token. Returns the device id the desktop issued. Throws `.busy` while the Mac has
    /// not approved the session yet; the caller retries.
    static func confirmPairingSession(
        baseURLString: String,
        sessionId: String,
        code: String,
        replacementToken: String,
        session: URLSession
    ) async throws -> String {
        do {
            let api = try ContractAPI.client(baseURLString: baseURLString, token: "", session: session)
            let credential = try await ContractAPI.run {
                try await api.confirmPairingSession(.init(
                    path: .init(id: sessionId),
                    body: .json(.init(sessionId: sessionId, code: code, replacementToken: replacementToken))
                )).ok.body.json.result
            }
            return credential.deviceId
        } catch {
            throw LANPairingSessionError.classify(error)
        }
    }
}

/// A code-mode pairing session the desktop opened. No code comes back: the desktop shows it to the person.
struct LANPairingSession: Equatable, Sendable {
    let sessionId: String
    let expiresAt: Date
}

/// Why a code-mode pairing call did not succeed, classified for the flow (iPhone and TV alike).
enum LANPairingSessionError: Error, Equatable, Sendable {
    /// `resource_busy`: another device is pairing (at start), or the Mac has not approved yet (at confirm).
    case busy
    /// `not_found`: no code-mode invitation is open on the Mac, or the session is gone.
    case notFound
    /// The session's expiry passed before the code was approved. Raised by the flow, never by the host.
    case expired
    /// Any other answer from the host, with its message.
    case rejected(String)
    /// A connection problem, with the system description.
    case transport(String)
    /// An answer the client could not read.
    case invalidResponse

    /// What the person reads for this failure.
    var message: String {
        switch self {
        case .busy: return String(localized: "Another device is pairing.")
        case .notFound: return String(localized: "Open the code pairing screen on the Mac.")
        case .expired: return String(localized: "The pairing session has expired.")
        case .rejected(let message), .transport(let message): return message
        case .invalidResponse: return String(localized: "The server sent an invalid response.")
        }
    }

    /// What the person reads while the Mac has not approved the session yet.
    static var awaitingApprovalMessage: String {
        String(localized: "Approve the pairing on the Mac.")
    }

    static func classify(_ error: Error) -> LANPairingSessionError {
        switch error {
        case let error as LANPairingSessionError:
            return error
        case RemoteAPIError.server(let code, let message):
            switch code {
            case "resource_busy": return .busy
            case "not_found": return .notFound
            default: return .rejected(message)
            }
        case RemoteAPIError.httpStatus(let status):
            return .rejected("HTTP \(status)")
        case let error as URLError:
            return .transport(error.localizedDescription)
        default:
            return .invalidResponse
        }
    }
}

/// `uxmartwork:///<percent-encoded artwork id>`: the stable, credential-free handle views pass
/// around instead of a fetchable URL.
enum RemoteArtworkLocator {
    static let scheme = "uxmartwork"

    static func string(for artworkId: String) -> String {
        guard !artworkId.isEmpty else { return "" }
        let allowed = CharacterSet.urlPathAllowed.subtracting(CharacterSet(charactersIn: "/"))
        let encoded = artworkId.addingPercentEncoding(withAllowedCharacters: allowed) ?? artworkId
        return "\(scheme):///\(encoded)"
    }

    static func artworkId(from url: URL) -> String? {
        guard url.scheme == scheme else { return nil }
        let raw = String(url.absoluteString.dropFirst("\(scheme):///".count))
        guard !raw.isEmpty else { return nil }
        return raw.removingPercentEncoding ?? raw
    }
}

/// Hands artwork bytes to image loaders that only know a locator string. The app points it at the
/// current desktop connection whenever that changes.
final class RemoteArtworkSource: @unchecked Sendable {
    static let shared = RemoteArtworkSource()

    private let lock = NSLock()
    private var client: RemoteAPIClient?

    func configure(_ client: RemoteAPIClient?) {
        lock.lock(); defer { lock.unlock() }
        self.client = client
    }

    private var current: RemoteAPIClient? {
        lock.lock(); defer { lock.unlock() }
        return client
    }

    /// Pinned session of the configured desktop, for loaders that fetch artwork URLs directly.
    var session: URLSession { current?.lanSession ?? RemoteLANURLSession.shared }

    func data(artworkId: String) async throws -> Data {
        guard let current else { throw URLError(.notConnectedToInternet) }
        return try await current.artworkData(artworkId: artworkId)
    }
}

/// Per-device, persisted numbering for play observations, plus a memory of recent ones so a retry
/// of the same play reuses its id and sequence (the desktop deduplicates on both).
final class PlayObservationLedger: @unchecked Sendable {
    static let shared = PlayObservationLedger(defaults: .standard)

    struct Entry: Equatable, Sendable {
        var observationId: String
        var sequence: UInt64
    }

    private let defaults: UserDefaults
    private let lock = NSLock()
    private var recent: [String: Entry] = [:]
    private var order: [String] = []
    private static let counterKey = "uxmusic.playObservation.sequence"
    private static let capacity = 256

    init(defaults: UserDefaults) {
        self.defaults = defaults
    }

    /// The next device-wide sequence number, for records the host orders by it (offline plays).
    func allocateSequence() -> UInt64 {
        lock.lock(); defer { lock.unlock() }
        let sequence = UInt64(max(0, defaults.integer(forKey: Self.counterKey))) + 1
        defaults.set(Int(sequence), forKey: Self.counterKey)
        return sequence
    }

    /// Makes the next allocation at least `sequence`; the host tells a plan where its execution
    /// starts and everything the phone numbers afterwards must not fall behind that.
    func ensure(atLeast sequence: UInt64) {
        lock.lock(); defer { lock.unlock() }
        let current = UInt64(max(0, defaults.integer(forKey: Self.counterKey)))
        if current + 1 < sequence { defaults.set(Int(sequence - 1), forKey: Self.counterKey) }
    }

    func entry(for key: String) -> Entry {
        lock.lock(); defer { lock.unlock() }
        if let existing = recent[key] { return existing }
        let sequence = UInt64(max(0, defaults.integer(forKey: Self.counterKey))) + 1
        defaults.set(Int(sequence), forKey: Self.counterKey)
        let digest = SHA256.hash(data: Data(key.utf8)).map { String(format: "%02x", $0) }.joined()
        let entry = Entry(observationId: "obs_" + digest.prefix(32), sequence: sequence)
        recent[key] = entry
        order.append(key)
        if order.count > Self.capacity {
            recent[order.removeFirst()] = nil
        }
        return entry
    }
}

// MARK: - Progress download

final class ProgressDownloadSession: NSObject, URLSessionDownloadDelegate, @unchecked Sendable {
    static let shared = ProgressDownloadSession()

    private let configuration: URLSessionConfiguration
    private lazy var session: URLSession = {
        URLSession(configuration: configuration, delegate: self, delegateQueue: nil)
    }()

    init(configuration: URLSessionConfiguration = RemoteLANURLSession.makeConfiguration(requestTimeout: 30, resourceTimeout: 300)) {
        self.configuration = configuration
        super.init()
    }

    func invalidate() {
        session.invalidateAndCancel()
    }

    private var tasks: [Int: DownloadState] = [:]
    private let lock = NSLock()

    private struct DownloadState {
        let destination: URL
        let continuation: CheckedContinuation<Void, Error>
        let progress: @Sendable (Int64, Int64) -> Void
        /// Pin of the desktop this download belongs to; a challenge is judged against it.
        let spkiFingerprint: String?
    }

    private final class DownloadCancellationHandle: @unchecked Sendable {
        private let lock = NSLock()
        private var isCancelled = false
        private var task: URLSessionDownloadTask?

        /// Attaches `task` unless cancellation already arrived before registration.
        func attachIfNotCancelled(_ task: URLSessionDownloadTask) -> Bool {
            lock.lock()
            defer { lock.unlock() }
            if isCancelled { return false }
            self.task = task
            return true
        }

        func cancel() {
            lock.lock()
            isCancelled = true
            let taskToCancel = task
            task = nil
            lock.unlock()
            taskToCancel?.cancel()
        }
    }

    func download(
        from source: URL,
        to destination: URL,
        progress: @escaping @Sendable (Int64, Int64) -> Void,
        spkiFingerprint: String?
    ) async throws {
        let cancellationHandle = DownloadCancellationHandle()
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (cont: CheckedContinuation<Void, Error>) in
                let task = session.downloadTask(with: source)
                lock.lock()
                tasks[task.taskIdentifier] = DownloadState(
                    destination: destination,
                    continuation: cont,
                    progress: progress,
                    spkiFingerprint: spkiFingerprint
                )
                lock.unlock()

                if cancellationHandle.attachIfNotCancelled(task) {
                    task.resume()
                } else {
                    lock.lock()
                    let state = tasks.removeValue(forKey: task.taskIdentifier)
                    lock.unlock()
                    task.cancel()
                    state?.continuation.resume(throwing: CancellationError())
                }
            }
        } onCancel: {
            cancellationHandle.cancel()
        }
    }

    /// Server-trust challenges are judged per task against that download's pin.
    func urlSession(
        _ session: URLSession,
        task: URLSessionTask,
        didReceive challenge: URLAuthenticationChallenge,
        completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void
    ) {
        lock.lock()
        let pin = tasks[task.taskIdentifier]?.spkiFingerprint
        lock.unlock()
        LANPinningDelegate(expectedSPKIPin: pin).urlSession(session, didReceive: challenge, completionHandler: completionHandler)
    }

    /// Session-level challenges are never expected for these downloads; refuse them.
    func urlSession(
        _ session: URLSession,
        didReceive challenge: URLAuthenticationChallenge,
        completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void
    ) {
        completionHandler(.cancelAuthenticationChallenge, nil)
    }

    func urlSession(
        _ session: URLSession,
        downloadTask: URLSessionDownloadTask,
        didWriteData bytesWritten: Int64,
        totalBytesWritten: Int64,
        totalBytesExpectedToWrite: Int64
    ) {
        lock.lock()
        let state = tasks[downloadTask.taskIdentifier]
        lock.unlock()
        state?.progress(totalBytesWritten, totalBytesExpectedToWrite)
    }

    func urlSession(
        _ session: URLSession,
        downloadTask: URLSessionDownloadTask,
        didFinishDownloadingTo location: URL
    ) {
        lock.lock()
        guard let state = tasks.removeValue(forKey: downloadTask.taskIdentifier) else {
            lock.unlock()
            return
        }
        lock.unlock()

        if let http = downloadTask.response as? HTTPURLResponse,
           !(200...299).contains(http.statusCode) {
            try? FileManager.default.removeItem(at: location)
            state.continuation.resume(throwing: RemoteAPIError.httpStatus(http.statusCode))
            return
        }

        do {
            let fm = FileManager.default
            let dest = state.destination
            try fm.createDirectory(at: dest.deletingLastPathComponent(), withIntermediateDirectories: true)
            if fm.fileExists(atPath: dest.path) {
                // Atomic swap: the previous file stays in place until the new one replaces
                // it (removeItem-then-move would lose the old file if the move failed).
                do {
                    _ = try fm.replaceItemAt(dest, withItemAt: location)
                } catch {
                    // replaceItemAt cannot cross volumes: stage the bytes beside the
                    // destination and swap from there so the replacement stays atomic.
                    let staged = dest.deletingLastPathComponent()
                        .appendingPathComponent(".progress-download-\(UUID().uuidString)")
                    try fm.copyItem(at: location, to: staged)
                    defer { try? fm.removeItem(at: staged) }
                    _ = try fm.replaceItemAt(dest, withItemAt: staged)
                    try? fm.removeItem(at: location)
                }
            } else {
                do {
                    try fm.moveItem(at: location, to: dest)
                } catch {
                    // Temp file may live on a different volume than the Documents container.
                    try fm.copyItem(at: location, to: dest)
                    try? fm.removeItem(at: location)
                }
            }
            state.continuation.resume()
        } catch {
            state.continuation.resume(throwing: error)
        }
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        // On success, `didFinishDownloadingTo` already completed the continuation; this is only for failures.
        guard let error else { return }
        lock.lock()
        guard let state = tasks.removeValue(forKey: task.taskIdentifier) else {
            lock.unlock()
            return
        }
        lock.unlock()
        state.continuation.resume(throwing: error)
    }
}

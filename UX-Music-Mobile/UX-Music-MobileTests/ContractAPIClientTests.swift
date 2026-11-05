import XCTest
@testable import UX_Music_Mobile

// MARK: - URLProtocol stub that answers with contract JSON

/// One canned response of the stubbed desktop.
struct ContractStubResponse {
    var status: Int = 200
    var body: String
    var contentType = "application/json"
}

/// Records every request and answers from `routes`, keyed `"METHOD /path"` (query ignored).
/// Anything not listed answers 404 with a contract `FailureResponse`.
final class ContractStubProtocol: URLProtocol {
    nonisolated(unsafe) static var routes: [String: [ContractStubResponse]] = [:]
    nonisolated(unsafe) static var requests: [URLRequest] = []
    nonisolated(unsafe) static var bodies: [String: [Data]] = [:]
    private static let lock = NSLock()

    static func reset() {
        lock.lock(); defer { lock.unlock() }
        routes = [:]
        requests = []
        bodies = [:]
    }

    static func stub(_ key: String, status: Int = 200, body: String, contentType: String = "application/json") {
        lock.lock(); defer { lock.unlock() }
        routes[key, default: []].append(ContractStubResponse(status: status, body: body, contentType: contentType))
    }

    static func session() -> URLSession {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [ContractStubProtocol.self]
        return URLSession(configuration: configuration)
    }

    static func requests(matching key: String) -> [URLRequest] {
        lock.lock(); defer { lock.unlock() }
        return requests.filter { "\($0.httpMethod ?? "GET") \($0.url?.path ?? "")" == key }
    }

    static func jsonBody(of key: String, at index: Int = 0) throws -> [String: Any] {
        lock.lock(); defer { lock.unlock() }
        let data = try XCTUnwrap(bodies[key]?[index])
        return try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
    }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let key = "\(request.httpMethod ?? "GET") \(request.url?.path ?? "")"
        var body = request.httpBody
        if body == nil, let stream = request.httpBodyStream {
            stream.open()
            var data = Data()
            var buffer = [UInt8](repeating: 0, count: 4096)
            while stream.hasBytesAvailable {
                let n = stream.read(&buffer, maxLength: buffer.count)
                if n <= 0 { break }
                data.append(buffer, count: n)
            }
            stream.close()
            body = data
        }
        Self.lock.lock()
        Self.requests.append(request)
        if let body { Self.bodies[key, default: []].append(body) }
        var queue = Self.routes[key]
        let response: ContractStubResponse
        if var list = queue, !list.isEmpty {
            response = list.count > 1 ? list.removeFirst() : list[0]
            queue = list
            Self.routes[key] = list
        } else {
            response = ContractStubResponse(
                status: 404,
                body: #"{"error":{"code":"not_found","message":"no stub","retryable":false}}"#
            )
        }
        Self.lock.unlock()
        let http = HTTPURLResponse(
            url: request.url!,
            statusCode: response.status,
            httpVersion: nil,
            headerFields: ["Content-Type": response.contentType]
        )!
        client?.urlProtocol(self, didReceive: http, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(response.body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}

/// Contract JSON builders shared by the contract client tests.
enum ContractJSON {
    static func envelope(_ operation: String, result: String) -> String {
        #"{"apiMajor":1,"requestId":"req_1","operation":"\#(operation)","result":\#(result),"snapshotCursor":"snap","eventWatermark":"0"}"#
    }

    static func identity(deviceId: String, displayName: String, roles: [String] = ["host"]) -> String {
        let list = roles.map { "\"\($0)\"" }.joined(separator: ",")
        return envelope(
            "getIdentity",
            result: #"{"deviceId":"\#(deviceId)","displayName":"\#(displayName)","roles":[\#(list)],"apiMajor":1,"contractVersion":"1.0.0","contractFingerprint":"\#(String(repeating: "a", count: 64))"}"#
        )
    }

    static let capabilities = envelope(
        "getCapabilities",
        result: #"{"operations":[],"limits":{"maxQueueEntries":5000,"maxInlineTrackIds":5000,"maxPageSize":200,"maxBatchItems":200,"maxJsonBytes":1048576,"maxOfflineBytes":"0"},"revision":"1"}"#
    )

    static func page(_ items: [String], revision: String = "5", next: String? = nil) -> String {
        let nextPart = next.map { #","nextCursor":"\#($0)""# } ?? ""
        return #"{"items":[\#(items.joined(separator: ","))],"revision":"\#(revision)","snapshotCursor":"snap","eventWatermark":"0"\#(nextPart)}"#
    }

    static func track(
        id: String,
        title: String,
        albumId: String? = "alb_1",
        artworkId: String? = nil,
        source: String = #"{"kind":"file","assetId":"ast_1"}"#,
        localAudio: Bool = true
    ) -> String {
        let album = albumId.map { #""albumId":"\#($0)","# } ?? ""
        let artwork = artworkId.map { #""artworkId":"\#($0)","# } ?? ""
        return """
        {"id":"\(id)","revision":"1","title":"\(title)","artists":[{"artistId":"art_1","name":"Artist A"}],\(album)\(artwork)"durationSeconds":180.5,
        "metadata":{"artistText":"Artist A","albumArtistText":"Album Artist","genreText":"Rock","composerText":"","releaseDate":{"precision":"year","year":2020},"trackNumber":3,"discNumber":2,"genres":["Rock"],"composers":[],"originalTechnicalMetadata":{"format":"flac","formatLabel":"FLAC","byteSize":"12345","sampleRateHz":44100,"bitDepth":16}},
        "source":\(source),
        "availability":{"state":"local","localAudio":\(localAudio),"remoteDeviceIds":[],"playable":true,"revision":"1"},
        "statistics":{"playCount":"4"}}
        """
    }

    static func album(id: String, title: String, artworkId: String? = nil) -> String {
        let artwork = artworkId.map { #","artworkId":"\#($0)""# } ?? ""
        return #"{"id":"\#(id)","revision":"1","title":"\#(title)","artists":[{"artistId":"art_1","name":"Artist A"}],"trackOrder":[],"trackCount":1,"tracksPageRef":{"cursor":"c","resource":"album/\#(id)","snapshotRevision":"1"}\#(artwork)}"#
    }

    static func session(id: String = "sess_1", revision: String = "7", phase: String = "playing", state: String = "open", shuffle: Bool = false, repeatMode: String = "off", currentEntryId: String? = nil) -> String {
        let current = currentEntryId.map { "\"\($0)\"" } ?? "null"
        return """
        {"sessionId":"\(id)","revision":"\(revision)","state":"\(state)","phase":"\(phase)","authorityDeviceId":"dev_host","targetDeviceId":"dev_host","authorityEpoch":"1","bootEpoch":"boot_1","queueRevision":"3","executionMode":"online","directiveWatermark":"0","ackedDirectiveWatermark":"0","pendingDirectiveCount":0,"resolvedPolicy":{"shuffle":\(shuffle),"repeat":"\(repeatMode)","analysed":false},"currentEntryId":\(current),"volume":1,"outputId":null,"positionAnchor":{"anchoredAt":"2026-11-05T00:00:00Z","positionMs":0,"durationMs":null,"playing":false,"rate":1}}
        """
    }

    static let receipt = #"{"commandId":"cmd_1","acceptedRevision":"8","status":"accepted","requestId":"req_1"}"#

    static func queueSnapshot(current: String? = "q_1", shuffle: Bool = false, repeatMode: String = "off") -> String {
        let currentPart = current.map { #""currentEntryId":"\#($0)","# } ?? ""
        return #"{"sessionId":"sess_1","queueRevision":"4",\#(currentPart)"policy":{"shuffle":\#(shuffle),"repeat":"\#(repeatMode)","analysed":false},"totalEntries":2,"firstPageRef":{"cursor":"c","resource":"queue","snapshotRevision":"4"}}"#
    }
}

private func decodeJSON(_ data: Data) throws -> [String: Any] {
    try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
}

// MARK: - Tests

final class ContractAPIClientTests: XCTestCase {
    private let base = "http://desktop.invalid:8765"

    override func setUp() {
        super.setUp()
        ContractStubProtocol.reset()
    }

    private func client(token: String = "device-token") -> RemoteAPIClient {
        RemoteAPIClient(baseURLString: base, token: token, deviceId: "dev_test", session: ContractStubProtocol.session())
    }

    // MARK: identity

    func testFetchIdentityMapsDisplayNameAndRolesAndSendsContractHeaders() async throws {
        ContractStubProtocol.stub("GET /v1/identity", body: ContractJSON.envelope(
            "getIdentity",
            result: #"{"deviceId":"dev_host","displayName":"Mac mini","roles":["host","syncPeer"],"apiMajor":1,"contractVersion":"1.0.0","contractFingerprint":"\#(String(repeating: "a", count: 64))"}"#
        ))

        let identity = try await client().fetchIdentity()

        XCTAssertEqual(identity.deviceId, "dev_host")
        XCTAssertEqual(identity.hostname, "Mac mini")
        XCTAssertEqual(identity.roles, ["host", "syncPeer"])
        XCTAssertTrue(identity.reportsDesktopRole)
        let request = try XCTUnwrap(ContractStubProtocol.requests(matching: "GET /v1/identity").first)
        XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer device-token")
        XCTAssertFalse((request.value(forHTTPHeaderField: "X-Request-Id") ?? "").isEmpty)
        XCTAssertNil(request.url?.query)
    }

    func testPingReturnsDisplayName() async throws {
        ContractStubProtocol.stub("GET /v1/identity", body: ContractJSON.envelope(
            "getIdentity",
            result: #"{"deviceId":"dev_host","displayName":"Mac mini","roles":["host"],"apiMajor":1,"contractVersion":"1.0.0","contractFingerprint":"\#(String(repeating: "a", count: 64))"}"#
        ))
        let name = try await client().ping()
        XCTAssertEqual(name, "Mac mini")
    }

    func testRequestsOmitAuthorizationWhenNoTokenIsConfigured() async throws {
        ContractStubProtocol.stub("GET /v1/identity", body: ContractJSON.envelope(
            "getIdentity",
            result: #"{"deviceId":"dev_host","displayName":"Mac","roles":["host"],"apiMajor":1,"contractVersion":"1.0.0","contractFingerprint":"\#(String(repeating: "a", count: 64))"}"#
        ))
        _ = try await client(token: "").fetchIdentity()
        let request = try XCTUnwrap(ContractStubProtocol.requests(matching: "GET /v1/identity").first)
        XCTAssertNil(request.value(forHTTPHeaderField: "Authorization"))
    }

    func testVerifyAuthorisedCallsAuthenticatedCapabilities() async throws {
        ContractStubProtocol.stub("GET /v1/capabilities", body: ContractJSON.envelope(
            "getCapabilities",
            result: #"{"operations":[],"limits":{"maxQueueEntries":5000,"maxInlineTrackIds":5000,"maxPageSize":200,"maxBatchItems":200,"maxJsonBytes":1048576,"maxOfflineBytes":"0"},"revision":"1"}"#
        ))
        try await client().verifyAuthorised()
        XCTAssertEqual(ContractStubProtocol.requests(matching: "GET /v1/capabilities").count, 1)
    }

    // MARK: failures

    func testFailureResponseBecomesServerErrorWithContractCode() async {
        ContractStubProtocol.stub(
            "GET /v1/capabilities",
            status: 401,
            body: #"{"error":{"code":"unauthenticated","message":"Sign in again.","retryable":false}}"#
        )
        do {
            try await client().verifyAuthorised()
            XCTFail("expected a failure")
        } catch let RemoteAPIError.server(code, message) {
            XCTAssertEqual(code, "unauthenticated")
            XCTAssertEqual(message, "Sign in again.")
        } catch {
            XCTFail("unexpected error \(error)")
        }
    }

    func testUnauthenticatedCodesAreRecognisedAsAuthFailures() {
        XCTAssertTrue(RemoteAPIError.server(code: "unauthenticated", message: "").isAuthenticationFailure)
        XCTAssertTrue(RemoteAPIError.server(code: "credential_expired", message: "").isAuthenticationFailure)
        XCTAssertTrue(RemoteAPIError.httpStatus(401).isAuthenticationFailure)
        XCTAssertFalse(RemoteAPIError.server(code: "not_found", message: "").isAuthenticationFailure)
    }

    func testNetworkFailureStaysAURLErrorSoFailoverStillWorks() async {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [FailingProtocol.self]
        let failing = RemoteAPIClient(baseURLString: base, deviceId: "dev_test", session: URLSession(configuration: configuration))
        do {
            _ = try await failing.fetchIdentity()
            XCTFail("expected a failure")
        } catch is URLError {
            // expected
        } catch {
            XCTFail("expected URLError, got \(error)")
        }
    }

    // MARK: library

    func testFetchSongsFollowsCursorsAndJoinsAlbumTitles() async throws {
        ContractStubProtocol.stub("GET /v1/tracks", body: ContractJSON.envelope("listTracks", result: ContractJSON.page(
            [ContractJSON.track(id: "trk_1", title: "Song A", artworkId: "aw_1")], next: "cursor-2"
        )))
        ContractStubProtocol.stub("GET /v1/tracks", body: ContractJSON.envelope("listTracks", result: ContractJSON.page(
            [ContractJSON.track(id: "trk_2", title: "Song B", albumId: nil)]
        )))
        ContractStubProtocol.stub("GET /v1/albums", body: ContractJSON.envelope("listAlbums", result: ContractJSON.page(
            [ContractJSON.album(id: "alb_1", title: "Album X", artworkId: "aw_album")]
        )))

        let songs = try await client().fetchSongs()

        XCTAssertEqual(songs.map(\.id), ["trk_1", "trk_2"])
        let first = songs[0]
        XCTAssertEqual(first.title, "Song A")
        XCTAssertEqual(first.artist, "Artist A")
        XCTAssertEqual(first.album, "Album X")
        XCTAssertEqual(first.albumArtist, "Album Artist")
        XCTAssertEqual(first.genre, "Rock")
        XCTAssertEqual(first.year, 2020)
        XCTAssertEqual(first.duration, 180.5)
        XCTAssertEqual(first.trackNumber, 3)
        XCTAssertEqual(first.discNumber, 2)
        XCTAssertEqual(first.fileSize, 12345)
        XCTAssertEqual(first.fileType, "flac")
        XCTAssertEqual(first.sampleRate, 44100)
        XCTAssertEqual(first.bitDepth, 16)
        XCTAssertEqual(first.artworkId, "aw_1")
        XCTAssertEqual(first.sourceType, .local)
        XCTAssertEqual(first.hasLocalAudio, true)
        XCTAssertEqual(songs[1].album, "")
        let tracksRequests = ContractStubProtocol.requests(matching: "GET /v1/tracks")
        XCTAssertEqual(tracksRequests.count, 2)
        let secondQuery = URLComponents(url: try XCTUnwrap(tracksRequests[1].url), resolvingAgainstBaseURL: false)?.queryItems ?? []
        XCTAssertEqual(secondQuery.first { $0.name == "cursor" }?.value, "cursor-2")
        XCTAssertEqual(secondQuery.first { $0.name == "snapshotRevision" }?.value, "5")
    }

    func testAlbumArtworkIsUsedWhenTheTrackHasNone() async throws {
        ContractStubProtocol.stub("GET /v1/tracks", body: ContractJSON.envelope("listTracks", result: ContractJSON.page(
            [ContractJSON.track(id: "trk_1", title: "Song A")]
        )))
        ContractStubProtocol.stub("GET /v1/albums", body: ContractJSON.envelope("listAlbums", result: ContractJSON.page(
            [ContractJSON.album(id: "alb_1", title: "Album X", artworkId: "aw_album")]
        )))
        let songs = try await client().fetchSongs()
        XCTAssertEqual(songs.first?.artworkId, "aw_album")
    }

    func testYouTubeTrackMapsToAYouTubeSongWithItsCanonicalURL() async throws {
        let youtube = #"{"kind":"youtube","videoId":"abc123","canonicalUrl":"https://www.youtube.com/watch?v=abc123","presentationHint":"video","playback":"officialEmbed"}"#
        ContractStubProtocol.stub("GET /v1/tracks", body: ContractJSON.envelope("listTracks", result: ContractJSON.page(
            [ContractJSON.track(id: "trk_yt", title: "Clip", albumId: nil, source: youtube, localAudio: false)]
        )))
        ContractStubProtocol.stub("GET /v1/albums", body: ContractJSON.envelope("listAlbums", result: ContractJSON.page([])))

        let songs = try await client().fetchSongs()
        let song = try XCTUnwrap(songs.first)

        XCTAssertTrue(song.isYouTube)
        XCTAssertEqual(song.sourceURL, "https://www.youtube.com/watch?v=abc123")
        XCTAssertEqual(song.hasLocalAudio, false)
    }

    func testFetchLoudnessKeepsIntegratedLufsPerTrack() async throws {
        let hash = String(repeating: "b", count: 64)
        func measurement(_ id: String, _ metric: String, _ value: Double) -> String {
            #"{"trackId":"\#(id)","metric":"\#(metric)","value":\#(value),"algorithmVersion":"1","assetHash":"\#(hash)"}"#
        }
        ContractStubProtocol.stub("GET /v1/loudness", body: ContractJSON.envelope("listLoudness", result: ContractJSON.page([
            measurement("trk_1", "integratedLufs", -24),
            measurement("trk_1", "truePeakDbtp", -2.5),
            measurement("trk_2", "integratedLufs", -12.5),
            measurement("trk_3", "meanDbfs", -20),
        ])))

        let map = try await client().fetchLoudness()

        XCTAssertEqual(map, ["trk_1": -24, "trk_2": -12.5])
    }

    func testFetchLyricsMapsLrcAndTranslation() async throws {
        ContractStubProtocol.stub("GET /v1/tracks/trk_1/lyrics", body: ContractJSON.envelope(
            "getLyrics",
            result: #"{"trackId":"trk_1","revision":"2","available":true,"format":"lrc","text":"[00:01.00]hello","translation":"[00:01.00]こんにちは","cues":[]}"#
        ))

        let payload = try await client().fetchLyrics(songId: "trk_1")

        XCTAssertTrue(payload.found)
        XCTAssertEqual(payload.type, "lrc")
        XCTAssertEqual(payload.content, "[00:01.00]hello")
        XCTAssertEqual(payload.translationContent, "[00:01.00]こんにちは")
        XCTAssertEqual(payload.translationFormat, "lrc")
    }

    func testFetchLyricsMapsUnavailableToNotFound() async throws {
        ContractStubProtocol.stub("GET /v1/tracks/trk_1/lyrics", body: ContractJSON.envelope(
            "getLyrics",
            result: #"{"trackId":"trk_1","revision":"2","available":false,"cues":[]}"#
        ))
        let payload = try await client().fetchLyrics(songId: "trk_1")
        XCTAssertFalse(payload.found)
        XCTAssertNil(payload.content)
    }

    func testFetchDesktopPlaylistsReadsEntriesInPositionOrder() async throws {
        func playlist(_ id: String, _ title: String) -> String {
            #"{"id":"\#(id)","revision":"1","title":"\#(title)","entryCount":2,"entriesPageRef":{"cursor":"c","resource":"playlists/\#(id)/entries","snapshotRevision":"1"}}"#
        }
        func entry(_ id: String, _ track: String, _ position: Int) -> String {
            #"{"entryId":"\#(id)","trackId":"\#(track)","position":\#(position)}"#
        }
        ContractStubProtocol.stub("GET /v1/playlists", body: ContractJSON.envelope("listPlaylists", result: ContractJSON.page([playlist("pl_1", "Morning")])))
        ContractStubProtocol.stub("GET /v1/playlists/pl_1/entries", body: ContractJSON.envelope("listPlaylistEntries", result: ContractJSON.page([
            entry("e2", "trk_b", 1), entry("e1", "trk_a", 0),
        ])))

        let playlists = try await client().fetchDesktopPlaylists()

        XCTAssertEqual(playlists, [RemoteDesktopPlaylist(name: "Morning", songIds: ["trk_a", "trk_b"], pathsNotInLibrary: nil)])
    }

    // MARK: remote control of the host session

    private func stubHostSession(revision: String = "7") {
        ContractStubProtocol.stub("GET /v1/playback-sessions", body: ContractJSON.envelope(
            "listPlaybackSessions",
            result: ContractJSON.page([ContractJSON.session(state: "closed"), ContractJSON.session(revision: revision)])
        ))
        ContractStubProtocol.stub("GET /v1/playback-sessions/sess_1", body: ContractJSON.envelope(
            "getPlaybackSession", result: ContractJSON.session(revision: revision)
        ))
    }

    func testSendCommandToggleTargetsOpenHostSessionWithItsRevision() async throws {
        stubHostSession()
        ContractStubProtocol.stub("POST /v1/playback-sessions/sess_1/commands", body: ContractJSON.envelope("commandPlayback", result: ContractJSON.receipt))

        let accepted = try await client().sendCommand(action: "toggle", value: nil)

        XCTAssertTrue(accepted)
        let body = try ContractStubProtocol.jsonBody(of: "POST /v1/playback-sessions/sess_1/commands")
        XCTAssertEqual(body["kind"] as? String, "toggle")
        XCTAssertEqual(body["expectedRevision"] as? String, "7")
        XCTAssertFalse((body["idempotencyKey"] as? String ?? "").isEmpty)
    }

    func testSendCommandSeekAndPreviousMapToContractKinds() async throws {
        stubHostSession()
        ContractStubProtocol.stub("POST /v1/playback-sessions/sess_1/commands", body: ContractJSON.envelope("commandPlayback", result: ContractJSON.receipt))

        _ = try await client().sendCommand(action: "seek", value: 42.5)
        _ = try await client().sendCommand(action: "prev", value: nil)

        let seek = try ContractStubProtocol.jsonBody(of: "POST /v1/playback-sessions/sess_1/commands", at: 0)
        XCTAssertEqual(seek["kind"] as? String, "seek")
        XCTAssertEqual(seek["positionSeconds"] as? Double, 42.5)
        let previous = try ContractStubProtocol.jsonBody(of: "POST /v1/playback-sessions/sess_1/commands", at: 1)
        XCTAssertEqual(previous["kind"] as? String, "previous")
    }

    func testCommandWithoutAnOpenSessionIsReportedAsUnavailable() async {
        ContractStubProtocol.stub("GET /v1/playback-sessions", body: ContractJSON.envelope(
            "listPlaybackSessions", result: ContractJSON.page([])
        ))
        do {
            _ = try await client().sendCommand(action: "toggle", value: nil)
            XCTFail("expected a failure")
        } catch let RemoteAPIError.server(code, _) {
            XCTAssertEqual(code, "not_found")
        } catch {
            XCTFail("unexpected error \(error)")
        }
    }

    func testSetShuffleSendsQueuePolicyPatch() async throws {
        stubHostSession()
        ContractStubProtocol.stub("PATCH /v1/playback-sessions/sess_1/queue-policy", body: ContractJSON.envelope("setQueuePolicy", result: ContractJSON.queueSnapshot(shuffle: true)))

        try await client().sendQueueCommand(action: "set-shuffle", intValue: 1)

        let body = try ContractStubProtocol.jsonBody(of: "PATCH /v1/playback-sessions/sess_1/queue-policy")
        XCTAssertEqual(body["expectedRevision"] as? String, "7")
        let shuffle = try XCTUnwrap(body["shuffle"] as? [String: Any])
        XCTAssertEqual(shuffle["kind"] as? String, "set")
        XCTAssertEqual(shuffle["value"] as? Bool, true)
    }

    func testSetLoopSendsRepeatPatch() async throws {
        stubHostSession()
        ContractStubProtocol.stub("PATCH /v1/playback-sessions/sess_1/queue-policy", body: ContractJSON.envelope("setQueuePolicy", result: ContractJSON.queueSnapshot(repeatMode: "all")))

        try await client().sendQueueCommand(action: "set-loop", mode: "all")

        let body = try ContractStubProtocol.jsonBody(of: "PATCH /v1/playback-sessions/sess_1/queue-policy")
        let repeatPatch = try XCTUnwrap(body["repeat"] as? [String: Any])
        XCTAssertEqual(repeatPatch["kind"] as? String, "set")
        XCTAssertEqual(repeatPatch["value"] as? String, "all")
    }

    func testQueueJumpSendsJumpCommandWithEntryId() async throws {
        stubHostSession()
        ContractStubProtocol.stub("POST /v1/playback-sessions/sess_1/commands", body: ContractJSON.envelope("commandPlayback", result: ContractJSON.receipt))

        try await client().sendQueueCommand(action: "queue-jump", intValue: 1, songId: "trk_b", entryId: "q_2")

        let body = try ContractStubProtocol.jsonBody(of: "POST /v1/playback-sessions/sess_1/commands")
        XCTAssertEqual(body["kind"] as? String, "jump")
        XCTAssertEqual(body["entryId"] as? String, "q_2")
    }

    func testRevisionConflictOnQueueCommandIsTypedAsChanged() async {
        stubHostSession()
        ContractStubProtocol.stub(
            "POST /v1/playback-sessions/sess_1/commands",
            status: 409,
            body: #"{"error":{"code":"revision_conflict","message":"stale","retryable":false}}"#
        )
        do {
            try await client().sendQueueCommand(action: "queue-jump", intValue: 0, songId: "trk_a", entryId: "q_1")
            XCTFail("expected a failure")
        } catch {
            XCTAssertEqual(error as? RemoteQueueError, .changed)
        }
    }

    func testMissingQueueCapabilityIsTypedAsUnavailable() async {
        stubHostSession()
        ContractStubProtocol.stub(
            "GET /v1/playback-sessions/sess_1/queue",
            status: 409,
            body: #"{"error":{"code":"capability_unavailable","message":"headless","retryable":false}}"#
        )
        do {
            _ = try await client().fetchQueue()
            XCTFail("expected a failure")
        } catch {
            XCTAssertEqual(error as? RemoteQueueError, .unavailable)
        }
    }

    func testFetchQueueMapsEntriesPolicyAndCurrentIndex() async throws {
        ContractStubProtocol.stub("GET /v1/playback-sessions", body: ContractJSON.envelope(
            "listPlaybackSessions",
            result: ContractJSON.page([ContractJSON.session(shuffle: true, repeatMode: "one", currentEntryId: "q_2")])
        ))
        let entries = [
            #"{"entryId":"q_1","trackId":"trk_a","position":0,"playPosition":0}"#,
            #"{"entryId":"q_2","trackId":"trk_b","position":1,"playPosition":1}"#,
        ]
        ContractStubProtocol.stub("GET /v1/playback-sessions/sess_1/queue", body: ContractJSON.envelope(
            "getQueue",
            result: #"{"items":[\#(entries.joined(separator: ","))],"revision":"4","queueRevision":"4","snapshotCursor":"s","eventWatermark":"0"}"#
        ))
        ContractStubProtocol.stub("GET /v1/tracks/trk_a", body: ContractJSON.envelope("getTrack", result: ContractJSON.track(id: "trk_a", title: "A", artworkId: "aw_a")))
        ContractStubProtocol.stub("GET /v1/tracks/trk_b", body: ContractJSON.envelope("getTrack", result: ContractJSON.track(id: "trk_b", title: "B")))

        let queue = try await client().fetchQueue()

        XCTAssertTrue(queue.available)
        XCTAssertTrue(queue.shuffled)
        XCTAssertEqual(queue.loopMode, .one)
        XCTAssertEqual(queue.index, 1)
        XCTAssertEqual(queue.items.map(\.id), ["trk_a", "trk_b"])
        XCTAssertEqual(queue.items.map(\.entryId), ["q_1", "q_2"])
        XCTAssertEqual(queue.items.map(\.title), ["A", "B"])
        XCTAssertEqual(queue.items[0].artworkId, "aw_a")
    }

    func testFetchQueueTakesTheCurrentIndexFromTheSessionsCurrentEntryNotFromLegacyState() async throws {
        ContractStubProtocol.stub("GET /v1/playback-sessions", body: ContractJSON.envelope(
            "listPlaybackSessions",
            result: ContractJSON.page([ContractJSON.session(currentEntryId: "q_1")])
        ))
        // The same track twice: only the entry id tells the positions apart.
        let entries = [
            #"{"entryId":"q_0","trackId":"trk_a","position":0,"playPosition":0}"#,
            #"{"entryId":"q_1","trackId":"trk_a","position":1,"playPosition":1}"#,
        ]
        ContractStubProtocol.stub("GET /v1/playback-sessions/sess_1/queue", body: ContractJSON.envelope(
            "getQueue",
            result: #"{"items":[\#(entries.joined(separator: ","))],"revision":"4","queueRevision":"4","snapshotCursor":"s","eventWatermark":"0"}"#
        ))
        ContractStubProtocol.stub("GET /v1/tracks/trk_a", body: ContractJSON.envelope("getTrack", result: ContractJSON.track(id: "trk_a", title: "A")))

        let queue = try await client().fetchQueue()

        XCTAssertEqual(queue.index, 1)
        XCTAssertTrue(ContractStubProtocol.requests(matching: "GET /v1/remote/state").isEmpty)
    }

    func testFetchQueueWithoutACurrentEntryHasNoIndex() async throws {
        ContractStubProtocol.stub("GET /v1/playback-sessions", body: ContractJSON.envelope(
            "listPlaybackSessions", result: ContractJSON.page([ContractJSON.session()])
        ))
        ContractStubProtocol.stub("GET /v1/playback-sessions/sess_1/queue", body: ContractJSON.envelope(
            "getQueue",
            result: #"{"items":[{"entryId":"q_0","trackId":"trk_a","position":0,"playPosition":0}],"revision":"4","queueRevision":"4","snapshotCursor":"s","eventWatermark":"0"}"#
        ))
        ContractStubProtocol.stub("GET /v1/tracks/trk_a", body: ContractJSON.envelope("getTrack", result: ContractJSON.track(id: "trk_a", title: "A")))

        let queue = try await client().fetchQueue()

        XCTAssertEqual(queue.index, -1)
    }

    func testPlaySongCommandReplacesQueueThenPlays() async throws {
        stubHostSession()
        ContractStubProtocol.stub("PUT /v1/playback-sessions/sess_1/queue", body: ContractJSON.envelope("replaceQueue", result: ContractJSON.queueSnapshot()))
        ContractStubProtocol.stub("POST /v1/playback-sessions/sess_1/commands", body: ContractJSON.envelope("commandPlayback", result: ContractJSON.receipt))

        try await client().sendPlaySongCommand(songId: "trk_a")

        let replace = try ContractStubProtocol.jsonBody(of: "PUT /v1/playback-sessions/sess_1/queue")
        let source = try XCTUnwrap(replace["source"] as? [String: Any])
        XCTAssertEqual(source["kind"] as? String, "inlineTrackIds")
        XCTAssertEqual(source["trackIds"] as? [String], ["trk_a"])
        XCTAssertEqual(replace["expectedRevision"] as? String, "7")
        let play = try ContractStubProtocol.jsonBody(of: "POST /v1/playback-sessions/sess_1/commands")
        XCTAssertEqual(play["kind"] as? String, "play")
    }

    func testPlaySongOnHeadlessHostSurfacesCapabilityUnavailable() async {
        stubHostSession()
        ContractStubProtocol.stub(
            "PUT /v1/playback-sessions/sess_1/queue",
            status: 409,
            body: #"{"error":{"code":"capability_unavailable","message":"headless","retryable":false}}"#
        )
        do {
            try await client().sendPlaySongCommand(songId: "trk_a")
            XCTFail("expected a failure")
        } catch let RemoteAPIError.server(code, _) {
            XCTAssertEqual(code, "capability_unavailable")
        } catch {
            XCTFail("unexpected error \(error)")
        }
    }

    // MARK: play history

    func testPostPlayEventAppendsAStableObservation() async throws {
        let ack = #"{"receipts":[],"durableThrough":"1","missingRanges":[]}"#
        ContractStubProtocol.stub("POST /v1/play-observations", body: ContractJSON.envelope("appendPlayObservations", result: ack))
        let apiClient = client()

        try await apiClient.postPlayEvent(trackId: "trk_a", playedAt: "2026-11-04T10:00:00Z", durationPlayedSec: 180.5)
        try await apiClient.postPlayEvent(trackId: "trk_a", playedAt: "2026-11-04T10:00:00Z", durationPlayedSec: 180.5)

        let first = try observation(index: 0)
        let second = try observation(index: 1)
        XCTAssertEqual(first["trackId"] as? String, "trk_a")
        XCTAssertEqual(first["originDeviceId"] as? String, "dev_test")
        XCTAssertEqual(first["finishReason"] as? String, "ended")
        XCTAssertEqual(first["elapsedMilliseconds"] as? Int, 180_500)
        XCTAssertEqual(first["occurredAt"] as? String, "2026-11-04T10:00:00Z")
        XCTAssertEqual(first["observationId"] as? String, second["observationId"] as? String, "a retry must be idempotent")
        XCTAssertEqual(first["deviceSequence"] as? String, second["deviceSequence"] as? String)
    }

    func testDistinctPlaysGetIncreasingDeviceSequences() async throws {
        let ack = #"{"receipts":[],"durableThrough":"1","missingRanges":[]}"#
        ContractStubProtocol.stub("POST /v1/play-observations", body: ContractJSON.envelope("appendPlayObservations", result: ack))
        let apiClient = client()

        try await apiClient.postPlayEvent(trackId: "trk_a", playedAt: "2026-11-04T10:00:00Z", durationPlayedSec: nil)
        try await apiClient.postPlayEvent(trackId: "trk_b", playedAt: "2026-11-04T10:05:00Z", durationPlayedSec: nil)

        let first = try observation(index: 0)
        let second = try observation(index: 1)
        XCTAssertNotEqual(first["observationId"] as? String, second["observationId"] as? String)
        let a = UInt64(first["deviceSequence"] as? String ?? "") ?? 0
        let b = UInt64(second["deviceSequence"] as? String ?? "") ?? 0
        XCTAssertGreaterThan(b, a)
    }

    private func observation(index: Int) throws -> [String: Any] {
        let body = try ContractStubProtocol.jsonBody(of: "POST /v1/play-observations", at: index)
        let list = try XCTUnwrap(body["observations"] as? [[String: Any]])
        return try XCTUnwrap(list.first)
    }

    // MARK: YouTube

    private func youTubeJob(status: String, withResult: Bool) -> String {
        let result = withResult
            ? #","resultKind":"youTubeResolutionResult","result":{"kind":"youTubeResolutionResult","videoId":"abc123","title":"Clip","canonicalUrl":"https://www.youtube.com/watch?v=abc123","captions":[],"author":"Uploader","durationSeconds":212.4,"thumbnails":[{"url":"https://i.ytimg.com/vi/abc123/hq.jpg","width":480,"height":360}]}"#
            : ""
        return #"{"jobId":"job_1","operationId":"resolveYouTube","ownerDeviceId":"dev_test","status":"\#(status)","revision":"1","progress":{"stage":"resolving","itemsDone":0},"resumeCapability":"none"\#(result)}"#
    }

    func testResolveYouTubeVideoPollsTheJobAndMapsTheResult() async throws {
        ContractStubProtocol.stub("POST /v1/youtube/resolutions", status: 202, body: ContractJSON.envelope("resolveYouTube", result: youTubeJob(status: "queued", withResult: false)))
        ContractStubProtocol.stub("GET /v1/jobs/job_1", body: ContractJSON.envelope("getJob", result: youTubeJob(status: "running", withResult: false)))
        ContractStubProtocol.stub("GET /v1/jobs/job_1", body: ContractJSON.envelope("getJob", result: youTubeJob(status: "succeeded", withResult: true)))

        let info = try await client().resolveYouTubeVideo(url: "https://youtu.be/abc123")

        XCTAssertEqual(info, RemoteYouTubeVideoInfo(
            videoId: "abc123", title: "Clip", author: "Uploader", duration: 212,
            thumbnail: "https://i.ytimg.com/vi/abc123/hq.jpg"
        ))
        let body = try ContractStubProtocol.jsonBody(of: "POST /v1/youtube/resolutions")
        XCTAssertEqual(body["url"] as? String, "https://youtu.be/abc123")
    }

    func testAddYouTubeLinkRegistersTheResolvedJob() async throws {
        ContractStubProtocol.stub("POST /v1/youtube/resolutions", status: 202, body: ContractJSON.envelope("resolveYouTube", result: youTubeJob(status: "succeeded", withResult: true)))
        ContractStubProtocol.stub("POST /v1/youtube/registrations", body: ContractJSON.envelope("registerYouTube", result: ContractJSON.track(id: "trk_yt", title: "Clip")))

        try await client().addYouTubeLink(url: "https://youtu.be/abc123")

        let body = try ContractStubProtocol.jsonBody(of: "POST /v1/youtube/registrations")
        XCTAssertEqual(body["resolutionJobId"] as? String, "job_1")
    }

    // MARK: offline plan revisions

    private func baseBundle(planId: String = "plan_2") -> OfflinePlanBundle {
        var plan = OfflinePlanExecutorTests.makePlan(initial: OfflinePlanExecutorTests.offInitial)
        plan.planId = planId
        return OfflinePlanBundle(plan: plan, entries: [], transitions: [])
    }

    private func k3Revision() throws -> ContractSchemas.OfflinePlaybackPlanRevision {
        try JSONDecoder().decode(ContractSchemas.OfflinePlaybackPlanRevision.self, from: Data(OfflineK3Fixtures.revisionJSON.utf8))
    }

    private func stubRevisedPlan() {
        ContractStubProtocol.stub("POST /v1/offline-playback-plans/plan_2/revisions", body: ContractJSON.envelope(
            "reviseOfflinePlaybackPlan", result: OfflineK3Fixtures.planJSON
        ))
        ContractStubProtocol.stub("GET /v1/offline-playback-plans/plan_6", body: ContractJSON.envelope(
            "getOfflinePlaybackPlan", result: OfflineK3Fixtures.planJSON
        ))
        ContractStubProtocol.stub("GET /v1/offline-playback-plans/plan_6/entries", body: ContractJSON.envelope(
            "listOfflinePlanEntries", result: ContractJSON.page([])
        ))
        ContractStubProtocol.stub("GET /v1/offline-playback-plans/plan_6/transitions", body: ContractJSON.envelope(
            "listOfflinePlanTransitions", result: ContractJSON.page([])
        ))
    }

    func testReviseOfflinePlanPostsTheRevisionAndReadsTheNewPlan() async throws {
        stubRevisedPlan()

        let bundle = try await client().reviseOfflinePlan(baseBundle(), with: k3Revision())

        XCTAssertEqual(bundle.plan.planId, "plan_6")
        XCTAssertEqual(bundle.plan.basePlanId, "plan_2")
        XCTAssertEqual(bundle.plan.previousRestartThresholdMs, 3000)
        let body = try ContractStubProtocol.jsonBody(of: "POST /v1/offline-playback-plans/plan_2/revisions")
        XCTAssertEqual(body["planRevision"] as? String, "1")
        XCTAssertEqual(body["currentEntryId"] as? String, "entry_0")
        XCTAssertEqual(body["currentStateId"] as? String, "o/off/0000")
        XCTAssertEqual(body["positionMs"] as? Int, 4567)
        let edits = try XCTUnwrap(body["edits"] as? [[String: Any]])
        XCTAssertEqual(edits.map { $0["kind"] as? String }, ["insertNext", "append", "move", "remove"])
    }

    func testAMoveToTheEndSendsAnExplicitNullBeforeEntryId() async throws {
        stubRevisedPlan()

        _ = try await client().reviseOfflinePlan(baseBundle(), with: k3Revision())

        let body = try ContractStubProtocol.jsonBody(of: "POST /v1/offline-playback-plans/plan_2/revisions")
        let move = try XCTUnwrap((body["edits"] as? [[String: Any]])?[2])
        XCTAssertTrue(move["beforeEntryId"] is NSNull, "the contract requires the key, null meaning the end")
    }

    func testAMoveBeforeAnEntryKeepsItsId() async throws {
        stubRevisedPlan()
        var revision = try k3Revision()
        revision.edits = [OfflineQueueEdit.move(entryId: "entry_2", before: "entry_0").contractEdit]

        _ = try await client().reviseOfflinePlan(baseBundle(), with: revision)

        let body = try ContractStubProtocol.jsonBody(of: "POST /v1/offline-playback-plans/plan_2/revisions")
        let move = try XCTUnwrap((body["edits"] as? [[String: Any]])?.first)
        XCTAssertEqual(move["beforeEntryId"] as? String, "entry_0")
    }

    func testAStaleBaseIsTypedAsPreconditionFailed() async {
        ContractStubProtocol.stub(
            "POST /v1/offline-playback-plans/plan_2/revisions",
            status: 412,
            body: #"{"error":{"code":"precondition_failed","message":"stale","retryable":false}}"#
        )
        do {
            _ = try await client().reviseOfflinePlan(baseBundle(), with: try k3Revision())
            XCTFail("expected a failure")
        } catch {
            XCTAssertEqual(error as? OfflineRevisionError, .preconditionFailed)
        }
    }

    func testAnInvalidEditIsTypedAsInvalidRequestWithTheHostsMessage() async {
        ContractStubProtocol.stub(
            "POST /v1/offline-playback-plans/plan_2/revisions",
            status: 400,
            body: #"{"error":{"code":"invalid_request","message":"The current entry cannot be removed.","retryable":false}}"#
        )
        do {
            _ = try await client().reviseOfflinePlan(baseBundle(), with: try k3Revision())
            XCTFail("expected a failure")
        } catch {
            XCTAssertEqual(error as? OfflineRevisionError, .invalidRequest("The current entry cannot be removed."))
        }
    }

    func testPlanCreationAsksForTheChosenProfileAndEveryAction() async throws {
        ContractStubProtocol.stub("GET /v1/playback-sessions", body: ContractJSON.envelope(
            "listPlaybackSessions", result: ContractJSON.page([])
        ))
        ContractStubProtocol.stub("POST /v1/playback-sessions", body: ContractJSON.envelope(
            "createPlaybackSession", result: ContractJSON.session()
        ))
        ContractStubProtocol.stub("PUT /v1/playback-sessions/sess_1/queue", body: ContractJSON.envelope("replaceQueue", result: ContractJSON.queueSnapshot()))
        ContractStubProtocol.stub("GET /v1/playback-sessions/sess_1", body: ContractJSON.envelope(
            "getPlaybackSession", result: ContractJSON.session()
        ))
        ContractStubProtocol.stub("PATCH /v1/playback-sessions/sess_1/queue-policy", body: ContractJSON.envelope("setQueuePolicy", result: ContractJSON.queueSnapshot()))
        ContractStubProtocol.stub("POST /v1/offline-playback-plans", status: 202, body: ContractJSON.envelope(
            "createOfflinePlaybackPlan",
            result: #"{"jobId":"job_p","operationId":"createOfflinePlaybackPlan","ownerDeviceId":"dev_test","status":"failed","revision":"1","progress":{"stage":"planning","itemsDone":0},"resumeCapability":"none","error":{"code":"internal_error","message":"stop here","retryable":false}}"#
        ))
        let request = OfflinePlanRequest(
            source: .trackIds(["trk_a"]), startTrackIndex: 0, repeatMode: .off, shuffle: nil, profile: .aac_256
        )

        _ = try? await client().createOfflinePlan(request)

        let body = try ContractStubProtocol.jsonBody(of: "POST /v1/offline-playback-plans")
        let engine = try XCTUnwrap(body["engineProfile"] as? [String: Any])
        XCTAssertEqual(engine["acceptedProfiles"] as? [String], ["aac_256"])
        XCTAssertTrue((engine["supportedActions"] as? [String] ?? []).contains("restart"))
    }

    // MARK: media and artwork

    private func leaseJSON(url: String) -> String {
        #"{"leaseId":"lease_1","expiresAt":"2026-11-04T10:05:00Z","ttlSeconds":300,"url":"\#(url)","renewable":true,"assetId":"ast_1","renditionId":"original","subjectDeviceId":"dev_test","credentialGeneration":"1","etag":"x"}"#
    }

    private func readyMedia(url: String) -> String {
        #"{"kind":"ready","assetId":"ast_1","renditionId":"original","contentType":"audio/flac","byteSize":"12345","sha256":"\#(String(repeating: "c", count: 64))","lease":\#(leaseJSON(url: url)),"etag":"x","profile":"original","seekable":true}"#
    }

    func testDownloadURLResolvesTheTrackToALeaseURLWithoutTheDeviceToken() async throws {
        ContractStubProtocol.stub("POST /v1/media-resolutions", body: ContractJSON.envelope(
            "resolveMedia", result: readyMedia(url: "/v1/assets/ast_1/renditions/original?lease=lease-secret")
        ))

        let url = try await client().downloadURL(songId: "trk_a")

        XCTAssertEqual(url.absoluteString, "http://desktop.invalid:8765/v1/assets/ast_1/renditions/original?lease=lease-secret")
        XCTAssertFalse(url.absoluteString.contains("device-token"))
        let body = try ContractStubProtocol.jsonBody(of: "POST /v1/media-resolutions")
        let resource = try XCTUnwrap(body["resource"] as? [String: Any])
        XCTAssertEqual(resource["kind"] as? String, "track")
        XCTAssertEqual(resource["trackId"] as? String, "trk_a")
        XCTAssertEqual(body["purpose"] as? String, "download")
        XCTAssertEqual(body["acceptedProfiles"] as? [String], ["original"])
    }

    func testDownloadURLAsksForTheChosenProfileOnly() async throws {
        ContractStubProtocol.stub("POST /v1/media-resolutions", body: ContractJSON.envelope(
            "resolveMedia", result: readyMedia(url: "/v1/assets/ast_1/renditions/aac_192?lease=lease-secret")
        ))

        _ = try await client().downloadURL(songId: "trk_a", profile: .aac_192)

        let body = try ContractStubProtocol.jsonBody(of: "POST /v1/media-resolutions")
        XCTAssertEqual(body["acceptedProfiles"] as? [String], ["aac_192"])
        XCTAssertEqual(body["purpose"] as? String, "download")
    }

    func testPrepareDownloadSendsTheProfileOnDownloadCreate() async throws {
        ContractStubProtocol.stub("GET /v1/identity", body: ContractJSON.identity(deviceId: "dev_host", displayName: "Desk"))
        ContractStubProtocol.stub("POST /v1/downloads", status: 202, body: ContractJSON.envelope(
            "downloadTracks",
            result: #"{"jobId":"job_1","operationId":"downloadTracks","ownerDeviceId":"dev_test","status":"succeeded","revision":"1","progress":{"stage":"downloading","itemsDone":1},"resumeCapability":"none"}"#
        ))

        try await client().prepareDownload(trackIds: ["trk_a", "trk_b"], profile: .aac_320)

        let body = try ContractStubProtocol.jsonBody(of: "POST /v1/downloads")
        XCTAssertEqual(body["profile"] as? String, "aac_320")
        XCTAssertEqual(body["trackIds"] as? [String], ["trk_a", "trk_b"])
        XCTAssertEqual(body["targetDeviceId"] as? String, "dev_host")
    }

    func testUnavailableMediaIsReportedAsMediaFormatUnavailable() async {
        ContractStubProtocol.stub("POST /v1/media-resolutions", body: ContractJSON.envelope(
            "resolveMedia", result: #"{"kind":"unavailable","reason":"no audio"}"#
        ))
        do {
            _ = try await client().downloadURL(songId: "trk_a")
            XCTFail("expected a failure")
        } catch let RemoteAPIError.server(code, _) {
            XCTAssertEqual(code, "media_format_unavailable")
        } catch {
            XCTFail("unexpected error \(error)")
        }
    }

    func testArtworkDataResolvesTheArtworkRefAndFetchesTheLeaseWithoutAuthorization() async throws {
        ContractStubProtocol.stub("POST /v1/media-resolutions", body: ContractJSON.envelope(
            "resolveMedia", result: readyMedia(url: "/v1/assets/ast_art/renditions/original?lease=art-secret")
        ))
        ContractStubProtocol.stub("GET /v1/assets/ast_art/renditions/original", body: "IMAGEBYTES", contentType: "image/jpeg")

        let data = try await client().artworkData(artworkId: "aw_1")

        XCTAssertEqual(String(data: data, encoding: .utf8), "IMAGEBYTES")
        let body = try ContractStubProtocol.jsonBody(of: "POST /v1/media-resolutions")
        let resource = try XCTUnwrap(body["resource"] as? [String: Any])
        XCTAssertEqual(resource["kind"] as? String, "artwork")
        XCTAssertEqual(resource["artworkId"] as? String, "aw_1")
        XCTAssertEqual(body["purpose"] as? String, "artwork")
        let lease = try XCTUnwrap(ContractStubProtocol.requests(matching: "GET /v1/assets/ast_art/renditions/original").first)
        XCTAssertNil(lease.value(forHTTPHeaderField: "Authorization"))
        XCTAssertEqual(lease.url?.query, "lease=art-secret")
    }

    func testArtworkURLIsAnOpaqueLocatorThatNeverCarriesTheToken() {
        let url = client().artworkURL(artworkId: "aw 1/x")
        XCTAssertFalse(url.contains("device-token"))
        XCTAssertFalse(url.hasPrefix("http"))
        XCTAssertEqual(RemoteAPIClient.artworkId(fromArtworkEndpointURL: URL(string: url)!), "aw 1/x")
        XCTAssertEqual(client().artworkURL(artworkId: ""), "")
    }

    func testDownloadArtworkWritesTheFetchedBytes() async throws {
        ContractStubProtocol.stub("POST /v1/media-resolutions", body: ContractJSON.envelope(
            "resolveMedia", result: readyMedia(url: "/v1/assets/ast_art/renditions/original?lease=art-secret")
        ))
        ContractStubProtocol.stub("GET /v1/assets/ast_art/renditions/original", body: "IMAGEBYTES", contentType: "image/jpeg")
        let destination = FileManager.default.temporaryDirectory
            .appendingPathComponent("artwork-\(UUID().uuidString)/jacket.img")
        defer { try? FileManager.default.removeItem(at: destination.deletingLastPathComponent()) }

        try await client().downloadArtwork(artworkId: "aw_1", to: destination)

        XCTAssertEqual(try String(contentsOf: destination, encoding: .utf8), "IMAGEBYTES")
    }

    // MARK: relay

    func testRelayRequestUsesTheRelayLeaseURLNotTheDeviceToken() async throws {
        stubHostSession()
        ContractStubProtocol.stub("POST /v1/relays", body: ContractJSON.envelope(
            "createRelay",
            result: #"{"relayId":"rly_1","sessionId":"sess_1","primaryReceiverDeviceId":"dev_test","state":"starting","lease":\#(leaseJSON(url: "/v1/relays/rly_1/stream?lease=relay-secret"))}"#
        ))

        let request = try await client().relayRequest()

        XCTAssertEqual(request.url?.absoluteString, "http://desktop.invalid:8765/v1/relays/rly_1/stream?lease=relay-secret")
        XCTAssertNil(request.value(forHTTPHeaderField: "Authorization"))
        let body = try ContractStubProtocol.jsonBody(of: "POST /v1/relays")
        XCTAssertEqual(body["sessionId"] as? String, "sess_1")
        XCTAssertEqual(body["primaryReceiverDeviceId"] as? String, "dev_test")
        XCTAssertEqual(body["source"] as? String, "officialEmbed")
    }

    func testIdentityCapabilitiesAdvertiseTheRelayWhenCreateRelayIsAvailable() async throws {
        ContractStubProtocol.stub("GET /v1/capabilities", body: ContractJSON.envelope(
            "getCapabilities",
            result: #"{"operations":[{"operationId":"createRelay","available":true},{"operationId":"readRelay","available":true}],"limits":{"maxQueueEntries":5000,"maxInlineTrackIds":5000,"maxPageSize":200,"maxBatchItems":200,"maxJsonBytes":1048576,"maxOfflineBytes":"0"},"revision":"1"}"#
        ))
        let capabilities = try await client().fetchIdentityCapabilities()
        XCTAssertTrue(capabilities.contains("remote.relay.v1"))
    }

    // MARK: pairing

    func testRedeemPairingSecretSendsInvitationCandidateAndADeviceChosenToken() async throws {
        ContractStubProtocol.stub("POST /v1/pairing/redeem", body: ContractJSON.envelope(
            "redeemPairingInvitation",
            result: #"{"deviceId":"dev_phone","scopes":["library.read"],"createdAt":"2026-11-04T10:00:00Z","expiresAt":"2027-11-04T10:00:00Z","credentialGeneration":"1"}"#
        ))

        let result = try await RemoteAPIClient.redeemPairingSecret(
            baseURLString: base,
            invitationId: "invite_abc",
            secret: "one-time",
            deviceId: "dev_phone",
            displayName: "My iPhone",
            session: ContractStubProtocol.session()
        )

        let body = try ContractStubProtocol.jsonBody(of: "POST /v1/pairing/redeem")
        XCTAssertEqual(body["invitationId"] as? String, "invite_abc")
        XCTAssertEqual(body["secret"] as? String, "one-time")
        let candidate = try XCTUnwrap(body["candidate"] as? [String: Any])
        XCTAssertEqual(candidate["deviceId"] as? String, "dev_phone")
        XCTAssertEqual(candidate["displayName"] as? String, "My iPhone")
        XCTAssertEqual(candidate["roles"] as? [String], ["receiver"])
        let token = try XCTUnwrap(body["replacementToken"] as? String)
        XCTAssertGreaterThanOrEqual(token.count, 43)
        XCTAssertNil(token.rangeOfCharacter(from: CharacterSet(charactersIn: "+/=")), "base64url without padding")
        XCTAssertFalse((body["nonce"] as? String ?? "").isEmpty)
        XCTAssertEqual(result.token, token, "the token the device chose is the credential")
        XCTAssertEqual(result.deviceId, "dev_phone")
        let request = try XCTUnwrap(ContractStubProtocol.requests(matching: "POST /v1/pairing/redeem").first)
        XCTAssertNil(request.value(forHTTPHeaderField: "Authorization"))
    }

    func testRedeemPairingSecretSurfacesAnInvalidSecret() async {
        ContractStubProtocol.stub(
            "POST /v1/pairing/redeem",
            status: 404,
            body: #"{"error":{"code":"not_found","message":"Invitation expired.","retryable":false}}"#
        )
        do {
            _ = try await RemoteAPIClient.redeemPairingSecret(
                baseURLString: base, invitationId: "invite_abc", secret: "wrong",
                deviceId: "dev_phone", displayName: "iPhone", session: ContractStubProtocol.session()
            )
            XCTFail("expected a failure")
        } catch let RemoteAPIError.server(code, message) {
            XCTAssertEqual(code, "not_found")
            XCTAssertEqual(message, "Invitation expired.")
        } catch {
            XCTFail("unexpected error \(error)")
        }
    }

    func testDeviceTokenGeneratorProducesContractValidTokens() {
        let tokens = (0..<20).map { _ in DeviceTokenGenerator.make() }
        XCTAssertEqual(Set(tokens).count, tokens.count)
        for token in tokens {
            XCTAssertGreaterThanOrEqual(token.count, 43)
            XCTAssertNil(token.rangeOfCharacter(from: CharacterSet(charactersIn: "+/=")))
        }
    }

    func testDeviceIdentityUsesTheContractDeviceIdPrefix() {
        XCTAssertEqual(DeviceIdentity.contractDeviceId(from: "ABC-123"), "dev_ABC-123")
        XCTAssertEqual(DeviceIdentity.contractDeviceId(from: "dev_already"), "dev_already")
    }
}

private final class FailingProtocol: URLProtocol {
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func startLoading() {
        client?.urlProtocol(self, didFailWithError: URLError(.cannotConnectToHost))
    }
    override func stopLoading() {}
}

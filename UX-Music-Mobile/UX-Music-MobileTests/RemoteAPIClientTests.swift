import AVFoundation
import XCTest
@testable import UX_Music_Mobile

@MainActor
final class LoudnessNormalisationTests: XCTestCase {
    override func tearDown() {
        MockURLProtocol.handler = nil
        super.tearDown()
    }

    /// Answers the contract operations a library refresh calls: `listTracks`, `listAlbums` and
    /// `listLoudness` (one `integratedLufs` measurement per `(trackId, value)` pair).
    private func session(measurements: [(String, Double)], status: Int = 200) -> URLSession {
        let hash = String(repeating: "b", count: 64)
        let items = measurements.map {
            #"{"trackId":"\#($0.0)","metric":"integratedLufs","value":\#($0.1),"algorithmVersion":"1","assetHash":"\#(hash)"}"#
        }
        MockURLProtocol.handler = { request in
            let path = request.url?.path ?? ""
            let body: String
            if status != 200 {
                body = #"{"error":{"code":"unauthenticated","message":"Sign in again.","retryable":false}}"#
            } else if path == "/v1/loudness" {
                body = ContractJSON.envelope("listLoudness", result: ContractJSON.page(items))
            } else {
                body = ContractJSON.envelope(path == "/v1/albums" ? "listAlbums" : "listTracks", result: ContractJSON.page([]))
            }
            let response = HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: ["Content-Type": "application/json"])!
            return (Data(body.utf8), response)
        }
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [MockURLProtocol.self]
        return URLSession(configuration: configuration)
    }

    func testFetchLoudnessReturnsIntegratedLufsKeyedByTrackId() async throws {
        let session = session(measurements: [("trk-1", -24), ("uuid-track", -12.5)])
        defer { session.invalidateAndCancel() }
        let client = RemoteAPIClient(baseURLString: "http://desktop.invalid:8765", deviceId: "dev_test", session: session)

        let map = try await client.fetchLoudness()

        XCTAssertEqual(map, ["trk-1": -24, "uuid-track": -12.5])
    }

    func testFetchLoudnessRejectsAuthFailureInsteadOfReturningAnEmptyMap() async {
        let session = session(measurements: [], status: 401)
        defer { session.invalidateAndCancel() }
        let client = RemoteAPIClient(baseURLString: "http://desktop.invalid:8765", deviceId: "dev_test", session: session)
        do {
            _ = try await client.fetchLoudness()
            XCTFail("Expected an authentication failure")
        } catch let error as RemoteAPIError {
            XCTAssertTrue(error.isAuthenticationFailure, "received \(error)")
        } catch {
            XCTFail("Unexpected error \(error)")
        }
    }

    func testBothRefreshPathsRestoreLoudnessForOfflineDownloadedPlayback() async throws {
        let suiteName = "LoudnessNormalisationTests.\(UUID().uuidString)"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suiteName))
        defer { defaults.removePersistentDomain(forName: suiteName) }
        let originalConfig = UserDefaults.standard.data(forKey: AppConstants.serverConfigKey)
        defer { UserDefaults.standard.set(originalConfig, forKey: AppConstants.serverConfigKey) }
        let session = session(measurements: [("trk-1", -24)])
        defer { session.invalidateAndCancel() }

        for refreshLibrary in [true, false] {
            defaults.removePersistentDomain(forName: suiteName)
            let model = AppModel(loudnessDefaults: defaults)
            model.urlSession = session
            model.serverConfig = ServerConfig(host: "desktop.invalid", port: 8765)
            if refreshLibrary {
                await model.refreshLibrary()
            } else {
                await model.refreshLoudnessOnly()
            }
            XCTAssertEqual(model.player.loudnessMap["trk-1"], -24)

            // Relaunch without any network request; a downloaded file rewrites only the path.
            let restored = AppModel(loudnessDefaults: defaults)
            let song = Song(id: "trk-1", path: "/Music/曲.flac")
                .withPath("/DownloadedTracks/hashed-file.flac")
            restored.player.configureForPreview(song: song, isPlaying: false, positionSeconds: 0, durationSeconds: 1)
            restored.player.refreshVolumeForCurrentSong()

            XCTAssertEqual(restored.loudness[song.id], -24)
            XCTAssertEqual(restored.player.normalisationGainDecibelsForTesting, 6, accuracy: 0.001)
        }
    }

    func testFailedRefreshRetainsPersistedLoudness() async throws {
        let suiteName = "LoudnessNormalisationTests.failure.\(UUID().uuidString)"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suiteName))
        defer { defaults.removePersistentDomain(forName: suiteName) }
        defaults.set(try JSONEncoder().encode(["track": -12.0]), forKey: AppConstants.loudnessCacheKey)
        let session = session(measurements: [], status: 401)
        defer { session.invalidateAndCancel() }
        let model = AppModel(loudnessDefaults: defaults)
        model.urlSession = session

        await model.refreshLoudnessOnly()

        XCTAssertEqual(model.player.loudnessMap["track"], -12)
        XCTAssertEqual(AppModel(loudnessDefaults: defaults).player.loudnessMap["track"], -12)
    }

    func testNativeGainIsIndependentOfMasterVolumeAndEqualiser() {
        let keys = ["uxmusic.equaliser.enabled", "uxmusic.equaliser.preamp", "uxmusic.equaliser.bands", "uxmusic.equaliser.presetName"]
        let saved = keys.map { UserDefaults.standard.object(forKey: $0) }
        defer {
            for (key, value) in zip(keys, saved) { UserDefaults.standard.set(value, forKey: key) }
        }
        let player = MusicPlayerService()
        player.setEqualiserEnabled(false)
        player.targetLoudness = -18
        player.loudnessMap = ["quiet": -24, "loud": -12]
        player.configureForPreview(song: Song(id: "quiet", path: "/DownloadedTracks/hash.flac"), isPlaying: false, positionSeconds: 0, durationSeconds: 1)
        player.refreshVolumeForCurrentSong()

        XCTAssertEqual(player.normalisationGainDecibelsForTesting, 6, accuracy: 0.001)
        player.masterVolume = 0.4
        player.refreshVolumeForCurrentSong()
        XCTAssertEqual(player.masterOutputVolumeForTesting, 0.4, accuracy: 0.001)
        XCTAssertEqual(player.normalisationGainDecibelsForTesting, 6, accuracy: 0.001)
        player.resetEqualiserToFlat()
        XCTAssertEqual(player.normalisationGainDecibelsForTesting, 6, accuracy: 0.001)

        player.configureForPreview(song: Song(id: "loud", path: "/DownloadedTracks/other.flac"), isPlaying: false, positionSeconds: 0, durationSeconds: 1)
        player.refreshVolumeForCurrentSong()
        XCTAssertEqual(player.normalisationGainDecibelsForTesting, -6, accuracy: 0.001)
        player.loudnessMap["loud"] = -9
        XCTAssertEqual(player.normalisationGainDecibelsForTesting, -9, accuracy: 0.001)
        player.targetLoudness = -20
        XCTAssertEqual(player.normalisationGainDecibelsForTesting, -11, accuracy: 0.001)
        player.normaliseEnabled = false
        XCTAssertEqual(player.normalisationGainDecibelsForTesting, 0, accuracy: 0.001)
    }

    func testNativeGainRemainsInSignalPathAfterGraphRebuild() async throws {
        let player = MusicPlayerService()
        defer { player.stop() }
        player.targetLoudness = -18
        player.loudnessMap = ["quiet": -24]
        var files: [URL] = []
        defer { for file in files { try? FileManager.default.removeItem(at: file) } }

        for sampleRate in [44_100.0, 48_000.0] {
            let url = FileManager.default.temporaryDirectory.appendingPathComponent("\(UUID().uuidString).wav")
            files.append(url)
            let format = try XCTUnwrap(AVAudioFormat(standardFormatWithSampleRate: sampleRate, channels: 2))
            let buffer = try XCTUnwrap(AVAudioPCMBuffer(pcmFormat: format, frameCapacity: AVAudioFrameCount(sampleRate)))
            buffer.frameLength = buffer.frameCapacity
            let channels = try XCTUnwrap(buffer.floatChannelData)
            for channel in 0..<Int(format.channelCount) {
                for frame in 0..<Int(buffer.frameLength) { channels[channel][frame] = 0 }
            }
            do {
                let file = try AVAudioFile(forWriting: url, settings: format.settings)
                try file.write(from: buffer)
            }
            let song = Song(id: "quiet", path: url.path)

            await player.play(song, newQueue: [song])

            XCTAssertTrue(player.hasActiveLocalAudioFileForTesting)
            XCTAssertTrue(player.normalisationIsInSignalPathForTesting)
            XCTAssertEqual(player.normalisationGainDecibelsForTesting, 6, accuracy: 0.001)
        }
    }

    func testGainFormulaMissingDataAndExistingBoostLimit() {
        let map = ["quiet": -24.0, "loud": -12, "veryQuiet": -60]
        XCTAssertEqual(LoudnessNormalisation.linearGain(songID: "quiet", map: map, target: -18, enabled: true), pow(10, 6.0 / 20), accuracy: 0.0001)
        XCTAssertEqual(LoudnessNormalisation.linearGain(songID: "loud", map: map, target: -18, enabled: true), pow(10, -6.0 / 20), accuracy: 0.0001)
        XCTAssertEqual(LoudnessNormalisation.linearGain(songID: "veryQuiet", map: map, target: -18, enabled: true), 4)
        XCTAssertEqual(LoudnessNormalisation.linearGain(songID: "quiet", map: map, target: -18, enabled: false), 1)
        XCTAssertEqual(LoudnessNormalisation.linearGain(songID: "missing", map: map, target: -18, enabled: true), 1)
        XCTAssertEqual(LoudnessNormalisation.linearGain(songID: nil, map: map, target: -18, enabled: true), 1)
    }
}

private final class MockURLProtocol: URLProtocol {
    static var handler: ((URLRequest) throws -> (Data, URLResponse))?

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let handler = MockURLProtocol.handler else {
            client?.urlProtocolDidFinishLoading(self)
            return
        }
        do {
            let (data, response) = try handler(request)
            client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: data)
            client?.urlProtocolDidFinishLoading(self)
        } catch {
            client?.urlProtocol(self, didFailWithError: error)
        }
    }

    override func stopLoading() {}
}

final class RemoteAPIClientTests: XCTestCase {
    override func tearDown() {
        MockURLProtocol.handler = nil
        super.tearDown()
    }

    private func sessionWithMock() -> URLSession {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [MockURLProtocol.self]
        return URLSession(configuration: config)
    }

    func testRemoteLANConfigurationBypassesSystemProxyAndCellularFallback() throws {
        let config = RemoteLANURLSession.makeConfiguration()
        let proxies = try XCTUnwrap(config.connectionProxyDictionary)

        XCTAssertEqual(proxies[RemoteLANProxyKeys.httpEnable] as? Int, 0)
        XCTAssertEqual(proxies[RemoteLANProxyKeys.httpsEnable] as? Int, 0)
        XCTAssertEqual(proxies[RemoteLANProxyKeys.socksEnable] as? Int, 0)
        XCTAssertEqual(proxies[RemoteLANProxyKeys.proxyAutoConfigEnable] as? Int, 0)
        XCTAssertFalse(config.allowsCellularAccess)
        XCTAssertFalse(config.allowsExpensiveNetworkAccess)
        XCTAssertFalse(config.waitsForConnectivity)
        XCTAssertNil(config.urlCache)
        XCTAssertEqual(config.requestCachePolicy, .reloadIgnoringLocalAndRemoteCacheData)
        XCTAssertEqual(config.timeoutIntervalForRequest, 10)
        XCTAssertEqual(config.timeoutIntervalForResource, 45)
    }








    // MARK: - RemoteAPIClient.songStreamQueryItems / songStreamRequest (Task A stream-first playback)

    func testSongStreamQueryItemsRequestsAACStream() {
        let items = RemoteAPIClient.songStreamQueryItems(songId: "track-1")
        XCTAssertEqual(items, [
            URLQueryItem(name: "id", value: "track-1"),
            URLQueryItem(name: "stream", value: "aac"),
        ])
    }

    func testSongStreamRequestBuildsFileEndpointWithBearerHeader() throws {
        let client = RemoteAPIClient(baseURLString: "http://192.168.0.5:8765", token: "secret-token")
        let request = try client.songStreamRequest(songId: "track-1")
        XCTAssertEqual(request.url?.path, "/v1/remote/file")
        XCTAssertTrue(request.url?.query?.contains("stream=aac") == true)
        XCTAssertTrue(request.url?.query?.contains("id=track-1") == true)
        XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer secret-token")
    }

    func testDecodeRemoteLyricsPayload() throws {
        let json = Data(#"{"found":true,"type":"lrc","content":"[00:01.00]Hi"}"#.utf8)
        let p = try JSONDecoder().decode(RemoteLyricsPayload.self, from: json)
        XCTAssertTrue(p.found)
        XCTAssertEqual(p.type, "lrc")
        XCTAssertEqual(p.content, "[00:01.00]Hi")
    }


    /// LEGACY(P4-B2): `fetchState` still reads `/v1/remote/state` (no contract read of the current track / position).
    func testFetchStateOmitsAuthorizationHeaderWhenTokenEmpty() async throws {
        MockURLProtocol.handler = { req in
            XCTAssertNil(req.value(forHTTPHeaderField: "Authorization"))
            let data = "{}".data(using: .utf8)!
            let res = HTTPURLResponse(url: req.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
            return (data, res)
        }
        let client = RemoteAPIClient(baseURLString: "http://127.0.0.1:8765", session: sessionWithMock())
        _ = try await client.fetchState()
    }


    func testFetchStateThrowsOnUnauthorized() async throws {
        MockURLProtocol.handler = { req in
            let data = #"{"error":{"code":"unauthorized","message":"Unauthorized"}}"#.data(using: .utf8)!
            let res = HTTPURLResponse(url: req.url!, statusCode: 401, httpVersion: nil, headerFields: nil)!
            return (data, res)
        }
        let client = RemoteAPIClient(baseURLString: "http://127.0.0.1:8765", session: sessionWithMock())
        do {
            _ = try await client.fetchState()
            XCTFail("expected an error")
        } catch RemoteAPIError.server(let code, let message) {
            XCTAssertEqual(code, "unauthorized")
            XCTAssertEqual(message, "Unauthorized")
        }
    }


    func testDecodeRemoteLyricsPayloadWithTranslation() throws {
        let json = Data(
            #"{"found":true,"type":"lrc","content":"[00:01.00]Hi","translationContent":"[00:01.00]やあ","translationFormat":"lrc"}"#.utf8
        )
        let p = try JSONDecoder().decode(RemoteLyricsPayload.self, from: json)
        XCTAssertEqual(p.translationContent, "[00:01.00]やあ")
        XCTAssertEqual(p.translationFormat, "lrc")
    }

    /// Older desktops without the 和訳 extension omit the translation keys entirely — must still decode.
    func testDecodeRemoteLyricsPayloadWithoutTranslationKeysStillDecodes() throws {
        let json = Data(#"{"found":true,"type":"txt","content":"Hi"}"#.utf8)
        let p = try JSONDecoder().decode(RemoteLyricsPayload.self, from: json)
        XCTAssertNil(p.translationContent)
        XCTAssertNil(p.translationFormat)
    }

    func testFetchSituationPlaylistsDecodesOrderedArray() async throws {
        MockURLProtocol.handler = { req in
            XCTAssertTrue(req.url?.path.contains("v1/remote/situation-playlists") ?? false)
            let data = Data(
                #"[{"name":"最近追加した曲","songIds":["a"]},{"name":"よく聴く曲","songIds":["b","c"]},{"name":"ランダムピック","songIds":[]}]"#.utf8
            )
            let res = HTTPURLResponse(url: req.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
            return (data, res)
        }
        let client = RemoteAPIClient(baseURLString: "http://127.0.0.1:8765", session: sessionWithMock())
        let rows = try await client.fetchSituationPlaylists()
        XCTAssertEqual(rows.map(\.name), ["最近追加した曲", "よく聴く曲", "ランダムピック"])
        XCTAssertEqual(rows[1].songIds, ["b", "c"])
    }

    func testFetchSituationPlaylistsThrowsHTTPStatusOn404() async throws {
        MockURLProtocol.handler = { req in
            let res = HTTPURLResponse(url: req.url!, statusCode: 404, httpVersion: nil, headerFields: nil)!
            return (Data(), res)
        }
        let client = RemoteAPIClient(baseURLString: "http://127.0.0.1:8765", session: sessionWithMock())
        do {
            _ = try await client.fetchSituationPlaylists()
            XCTFail("expected an error")
        } catch RemoteAPIError.httpStatus(let code) {
            XCTAssertEqual(code, 404)
        }
    }

    func testDecodeRemoteDesktopPlaylists() throws {
        let json = Data(
            #"[{"name":"Mix","songIds":["a","b"],"pathsNotInLibrary":["/gone.flac"]}]"#.utf8
        )
        let rows = try JSONDecoder().decode([RemoteDesktopPlaylist].self, from: json)
        XCTAssertEqual(rows.count, 1)
        XCTAssertEqual(rows[0].name, "Mix")
        XCTAssertEqual(rows[0].songIds, ["a", "b"])
        XCTAssertEqual(rows[0].pathsNotInLibrary, ["/gone.flac"])
    }




}

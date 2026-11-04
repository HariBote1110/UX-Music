import XCTest
import UXMAPITypes
@testable import UX_Music_Mobile

// MARK: - Fakes

/// The host as the controller sees it. Every call is recorded so the order can be asserted.
final class FakeOfflineHost: OfflinePlanHosting, @unchecked Sendable {
    var calls: [String] = []
    var requests: [OfflinePlanRequest] = []
    var reports: [ContractSchemas.OfflineReconcileBatch] = []
    var bundle: OfflinePlanBundle
    var createError: Error?
    var reachable = true
    var reportError: Error?
    var startingSequence: UInt64 = 1

    init(bundle: OfflinePlanBundle) {
        self.bundle = bundle
    }

    func isReachable() async -> Bool { reachable }

    func createPlan(_ request: OfflinePlanRequest) async throws -> OfflinePlanBundle {
        calls.append("create")
        requests.append(request)
        if let createError { throw createError }
        return bundle
    }

    func acknowledge(_ bundle: OfflinePlanBundle, receipts: [ContractSchemas.AssetReceipt]) async throws {
        calls.append("ack:\(receipts.count)")
    }

    func activate(_ bundle: OfflinePlanBundle) async throws -> UInt64 {
        calls.append("activate")
        return startingSequence
    }

    func report(_ batch: ContractSchemas.OfflineReconcileBatch, sessionId: String) async throws {
        calls.append("report")
        if let reportError { throw reportError }
        reports.append(batch)
    }

    func retire(_ bundle: OfflinePlanBundle) async throws {
        calls.append("retire")
    }
}

@MainActor
final class FakeOfflineAssets: OfflineAssetStoring {
    var failing: Set<String> = []
    private(set) var ensured: [String] = []

    func localSong(trackId: String) -> Song? {
        Song(id: trackId, path: "/nonexistent/\(trackId).m4a", title: trackId)
    }

    func ensureAsset(for entry: ContractSchemas.OfflineManifestEntry) async throws -> ContractSchemas.AssetReceipt {
        ensured.append(entry.entryId)
        if failing.contains(entry.entryId) { throw URLError(.cannotConnectToHost) }
        return .init(assetId: entry.assetId, sha256: entry.sha256, byteSize: entry.byteSize)
    }
}

@MainActor
final class OfflinePlaybackControllerTests: XCTestCase {
    typealias Schemas = ContractSchemas

    private var directory: URL!
    private var sequence: UInt64 = 0

    override func setUp() {
        super.setUp()
        directory = FileManager.default.temporaryDirectory.appendingPathComponent("OfflinePlaybackControllerTests-\(UUID().uuidString)")
        sequence = 0
        UserDefaults.standard.removeObject(forKey: OfflinePlaybackController.repeatChoiceKey)
        UserDefaults.standard.removeObject(forKey: OfflinePlaybackController.shuffleChoiceKey)
    }

    override func tearDown() {
        try? FileManager.default.removeItem(at: directory)
        UserDefaults.standard.removeObject(forKey: OfflinePlaybackController.repeatChoiceKey)
        UserDefaults.standard.removeObject(forKey: OfflinePlaybackController.shuffleChoiceKey)
        super.tearDown()
    }

    private func makeStore() -> OfflinePlanStore {
        OfflinePlanStore(directory: directory, allocateSequence: { [unowned self] in
            self.sequence += 1
            return self.sequence
        })
    }

    private func makeBundle() throws -> OfflinePlanBundle {
        OfflinePlanBundle(
            plan: OfflinePlanExecutorTests.makePlan(initial: OfflinePlanExecutorTests.offInitial),
            entries: try OfflinePlanExecutorTests.fixtureEntries(),
            transitions: try OfflinePlanExecutorTests.fixtureTransitions()
        )
    }

    private struct Rig {
        var controller: OfflinePlaybackController
        var player: MusicPlayerService
        var host: FakeOfflineHost
        var assets: FakeOfflineAssets
        var store: OfflinePlanStore
    }

    private func makeRig(
        host: FakeOfflineHost? = nil,
        store: OfflinePlanStore? = nil,
        shufflePreference: @escaping (PlaybackCollectionRef) -> Bool? = { _ in nil }
    ) throws -> Rig {
        let host = try host ?? FakeOfflineHost(bundle: makeBundle())
        let assets = FakeOfflineAssets()
        let store = store ?? makeStore()
        let player = MusicPlayerService()
        let controller = OfflinePlaybackController(
            player: player, host: host, assets: assets, store: store, deviceId: "dev_phone",
            shufflePreference: shufflePreference
        )
        return Rig(controller: controller, player: player, host: host, assets: assets, store: store)
    }

    private func songs(_ ids: [String]) -> [Song] {
        ids.map { Song(id: $0, path: "/nonexistent/\($0).m4a", title: $0) }
    }

    // MARK: - Starting playback while the host is reachable

    func testPlayCreatesThePlanDownloadsAcknowledgesActivatesThenPlaysGosInitialEntry() async throws {
        let rig = try makeRig()
        let list = songs(["trk_0", "trk_1", "trk_2", "trk_3"])

        await rig.controller.play(list[1], in: list, collection: nil)

        XCTAssertEqual(rig.host.calls, ["create", "ack:4", "activate"])
        XCTAssertEqual(rig.assets.ensured, ["qe_0", "qe_1", "qe_2", "qe_3"])
        XCTAssertEqual(rig.player.currentSong?.id, "trk_1")
        XCTAssertEqual(rig.player.playbackItems.map(\.id), OfflinePlanFixture.manifestOrder)
        XCTAssertEqual(rig.store.activeBundle?.plan.planId, OfflinePlanFixture.planId)
        XCTAssertEqual(rig.controller.phase, .idle)
    }

    func testTheRequestNamesTheTracksInTheOrderTheListShowsThemAndTheTappedPosition() async throws {
        let rig = try makeRig()
        let list = songs(["trk_0", "trk_1", "trk_2"])
        await rig.controller.play(list[2], in: list, collection: nil)
        XCTAssertEqual(rig.host.requests.first?.source, .trackIds(["trk_0", "trk_1", "trk_2"]))
        XCTAssertEqual(rig.host.requests.first?.startTrackIndex, 2)
    }

    func testAStoredShufflePreferenceForTheCollectionTravelsWithTheRequest() async throws {
        let rig = try makeRig(shufflePreference: { $0.key == "alb_9" ? true : nil })
        let list = songs(["trk_0", "trk_1"])
        await rig.controller.play(list[0], in: list, collection: PlaybackCollectionRef(kind: .album, key: "alb_9"))
        XCTAssertEqual(rig.host.requests.first?.shuffle, true)
        await rig.controller.play(list[0], in: list, collection: PlaybackCollectionRef(kind: .album, key: "other"))
        XCTAssertNil(rig.host.requests.last?.shuffle)
    }

    func testAnAssetThatCannotBeVerifiedStopsBeforeAcknowledgingOrActivating() async throws {
        let rig = try makeRig()
        rig.assets.failing = ["qe_2"]
        let list = songs(["trk_0", "trk_1", "trk_2", "trk_3"])

        await rig.controller.play(list[0], in: list, collection: nil)

        XCTAssertEqual(rig.host.calls, ["create"])
        XCTAssertNil(rig.player.currentSong)
        XCTAssertNil(rig.store.activeBundle)
        guard case .failed = rig.controller.phase else { return XCTFail("expected a failure, got \(rig.controller.phase)") }
    }

    func testTheUsersRepeatChoiceTravelsWithTheNextPlanRequest() async throws {
        let rig = try makeRig()
        await rig.controller.setRepeat(.all)
        let list = songs(["trk_0", "trk_1"])
        await rig.controller.play(list[0], in: list, collection: nil)
        XCTAssertEqual(rig.host.requests.first?.repeatMode, .all)
    }

    func testTheLastExplicitShuffleSwitchIsRememberedForTheNextPlan() async throws {
        let rig = try makeRig()
        let list = songs(["trk_0", "trk_1", "trk_2", "trk_3"])
        await rig.controller.play(list[1], in: list, collection: nil)
        XCTAssertNil(rig.host.requests.last?.shuffle)
        await rig.controller.toggleShuffle()
        XCTAssertTrue(rig.player.isShuffleEnabled)
        await rig.controller.play(list[1], in: list, collection: nil)
        XCTAssertEqual(rig.host.requests.last?.shuffle, true)
    }

    func testYouTubeSongsPlayAsASingleSongWithoutAPlan() async throws {
        let rig = try makeRig()
        var youtube = Song(id: "yt_1", path: "https://youtu.be/x", title: "yt")
        youtube.sourceType = .youtube
        await rig.controller.play(youtube, in: [youtube], collection: nil)
        XCTAssertTrue(rig.host.calls.isEmpty)
        XCTAssertEqual(rig.player.playbackItems.map(\.id), ["yt_1"])
    }

    // MARK: - No host

    func testWithTheHostUnreachableASongInTheActivePlanIsSelectedFromThePlan() async throws {
        let first = try makeRig()
        let list = songs(["trk_0", "trk_1", "trk_2", "trk_3"])
        await first.controller.play(list[1], in: list, collection: nil)

        let host = try FakeOfflineHost(bundle: makeBundle())
        host.reachable = false
        let offline = try makeRig(host: host, store: makeStore())
        await offline.controller.restoreSavedPlan()
        await offline.controller.play(list[3], in: list, collection: nil)

        XCTAssertEqual(offline.player.currentSong?.id, "trk_3")
        XCTAssertEqual(offline.controller.phase, .idle)
        XCTAssertEqual(host.calls, [])
    }

    func testWithTheHostUnreachableASongOutsideThePlanReportsTheHostIsNeeded() async throws {
        let host = try FakeOfflineHost(bundle: makeBundle())
        host.reachable = false
        let rig = try makeRig(host: host)
        let list = songs(["trk_9"])

        await rig.controller.play(list[0], in: list, collection: nil)

        XCTAssertNil(rig.player.currentSong)
        XCTAssertEqual(rig.controller.phase, .failed(.hostNeeded))
    }

    func testRestoringASavedPlanFillsTheQueueWithoutStartingPlayback() async throws {
        let first = try makeRig()
        let list = songs(["trk_0", "trk_1", "trk_2", "trk_3"])
        await first.controller.play(list[1], in: list, collection: nil)
        await first.player.next()   // moves to qe_2 and persists the state

        let restored = try makeRig(store: makeStore())
        await restored.controller.restoreSavedPlan()

        XCTAssertEqual(restored.player.playbackItems.map(\.id), OfflinePlanFixture.manifestOrder)
        XCTAssertEqual(restored.player.currentSong?.id, "trk_2")
        XCTAssertFalse(restored.player.isPlaying)
    }

    // MARK: - Reporting what was played

    func testReconnectingReportsThePlaysAndForgetsThemOnSuccess() async throws {
        let rig = try makeRig()
        let list = songs(["trk_0", "trk_1", "trk_2", "trk_3"])
        await rig.controller.play(list[1], in: list, collection: nil)
        await rig.player.next()           // skipping qe_1 is a play worth reporting

        await rig.controller.reportPendingPlays()

        XCTAssertEqual(rig.host.reports.count, 1)
        XCTAssertEqual(rig.host.reports[0].observations.map(\.entryId), ["qe_1"])
        XCTAssertEqual(rig.host.reports[0].observations[0].finishReason, .userSkip)
        XCTAssertTrue(rig.store.journal.isEmpty)
    }

    func testAFailedReportKeepsThePlaysForTheNextAttempt() async throws {
        let rig = try makeRig()
        let list = songs(["trk_0", "trk_1", "trk_2", "trk_3"])
        await rig.controller.play(list[1], in: list, collection: nil)
        await rig.player.next()
        rig.host.reportError = URLError(.timedOut)

        await rig.controller.reportPendingPlays()

        XCTAssertEqual(rig.store.journal.map(\.entryId), ["qe_1"])
        rig.host.reportError = nil
        await rig.controller.reportPendingPlays()
        XCTAssertTrue(rig.store.journal.isEmpty)
    }

    func testStartingANewPlanFirstReportsTheOldOneAsFinal() async throws {
        let rig = try makeRig()
        let list = songs(["trk_0", "trk_1", "trk_2", "trk_3"])
        await rig.controller.play(list[1], in: list, collection: nil)
        await rig.player.next()

        var second = try makeBundle()
        second.plan.planId = "plan_two"
        rig.host.bundle = second
        rig.host.calls = []
        await rig.controller.play(list[0], in: list, collection: nil)

        XCTAssertEqual(rig.host.calls.first, "report")
        XCTAssertEqual(rig.host.reports.last?.isFinal, true)
        XCTAssertEqual(rig.host.reports.last?.planId, OfflinePlanFixture.planId)
        XCTAssertTrue(rig.host.calls.contains("retire"))
        XCTAssertEqual(rig.store.activeBundle?.plan.planId, "plan_two")
    }
}

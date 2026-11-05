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
    /// What `revise` answers; `reviseError` makes it fail instead.
    var revised: OfflinePlanBundle?
    var reviseError: Error?
    var revisions: [ContractSchemas.OfflinePlaybackPlanRevision] = []
    var revisionBases: [String] = []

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

    func revise(_ base: OfflinePlanBundle, with revision: ContractSchemas.OfflinePlaybackPlanRevision) async throws -> OfflinePlanBundle {
        calls.append("revise")
        revisions.append(revision)
        revisionBases.append(base.plan.planId)
        if let reviseError { throw reviseError }
        return revised ?? bundle
    }
}

@MainActor
final class FakeOfflineAssets: OfflineAssetStoring {
    var failing: Set<String> = []
    private(set) var ensured: [String] = []
    /// Runs while an asset is being fetched (a user action during a long download).
    var onEnsure: (@MainActor (String) async -> Void)?

    func resetEnsured() { ensured = [] }

    func localSong(trackId: String) -> Song? {
        Song(id: trackId, path: "/nonexistent/\(trackId).m4a", title: trackId)
    }

    func ensureAsset(for entry: ContractSchemas.OfflineManifestEntry) async throws -> ContractSchemas.AssetReceipt {
        ensured.append(entry.entryId)
        await onEnsure?(entry.entryId)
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
        shufflePreference: @escaping (PlaybackCollectionRef) -> Bool? = { _ in nil },
        downloadProfile: @escaping () -> ContractSchemas.MediaProfile = { .original }
    ) throws -> Rig {
        let host = try host ?? FakeOfflineHost(bundle: makeBundle())
        let assets = FakeOfflineAssets()
        let store = store ?? makeStore()
        let player = MusicPlayerService()
        let controller = OfflinePlaybackController(
            player: player, host: host, assets: assets, store: store, deviceId: "dev_phone",
            shufflePreference: shufflePreference, downloadProfile: downloadProfile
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

    // MARK: - Download quality travels with the plan request

    func testThePlanRequestCarriesTheProfileOfTheDownloadQuality() async throws {
        let rig = try makeRig(downloadProfile: { .aac_192 })
        let list = songs(["trk_0", "trk_1"])
        await rig.controller.play(list[0], in: list, collection: nil)
        XCTAssertEqual(rig.host.requests.first?.profile, .aac_192)
    }

    // MARK: - Queue editing through a plan revision

    /// The base plan already playing, with `qe_1` current, ready for edits.
    private func playing(host: FakeOfflineHost? = nil) async throws -> Rig {
        let rig = try makeRig(host: host)
        let list = songs(["trk_0", "trk_1", "trk_2", "trk_3"])
        await rig.controller.play(list[1], in: list, collection: nil)
        rig.host.calls = []
        return rig
    }

    /// The plan the host would answer a revision with: the fixture entries under a new plan id,
    /// the same current entry, and `qe_2`'s asset still to fetch.
    private func revisedBundle(current entry: String = "qe_1", missing: [String] = ["ast_2"]) throws -> OfflinePlanBundle {
        var bundle = try makeBundle()
        bundle.plan.planId = "plan_rev"
        bundle.plan.basePlanId = OfflinePlanFixture.planId
        bundle.plan.planRevision = "2"
        bundle.plan.executionEpoch = "2"
        bundle.plan.initialState = OfflinePlanExecutorTests.state(entry: entry, position: 12)
        bundle.plan.transferState = .init(planId: "plan_rev", state: .receiving, missingAssetIds: missing, revision: "2")
        return bundle
    }

    func testEditingTheQueueRevisesFetchesMissingAssetsAcknowledgesThenActivates() async throws {
        let rig = try await playing()
        rig.host.revised = try revisedBundle()
        rig.assets.resetEnsured()

        let result = await rig.controller.editQueue([.playNext(trackIds: ["trk_9"])])

        XCTAssertEqual(result, .applied)
        XCTAssertEqual(rig.host.calls, ["revise", "ack:1", "activate"])
        XCTAssertEqual(rig.assets.ensured, ["qe_2"], "only the assets the host lists as missing are fetched")
        XCTAssertEqual(rig.store.activeBundle?.plan.planId, "plan_rev")
        XCTAssertEqual(rig.host.revisionBases, [OfflinePlanFixture.planId])
        XCTAssertFalse(rig.host.calls.contains("retire"), "activating the revision retires its base on the host")
    }

    func testTheRevisionNamesThePlanRevisionTheCurrentEntryAndPosition() async throws {
        let rig = try await playing()
        rig.host.revised = try revisedBundle()

        _ = await rig.controller.editQueue([.playNext(trackIds: ["trk_9"]), .remove(entryId: "qe_3")])

        let revision = try XCTUnwrap(rig.host.revisions.first)
        XCTAssertEqual(revision.planRevision, "1")
        XCTAssertEqual(revision.currentEntryId, "qe_1")
        XCTAssertEqual(revision.positionMs, 0)
        XCTAssertEqual(revision.edits.count, 2)
        XCTAssertNil(revision.currentStateId, "the modes did not change on the device")
    }

    func testTheOldJournalIsReportedAsNotFinalBeforeTheNewPlanIsActivated() async throws {
        let rig = try await playing()
        await rig.player.next()                       // a play worth reporting: qe_1 is left
        rig.host.calls = []
        rig.host.revised = try revisedBundle(current: "qe_2")

        let result = await rig.controller.editQueue([.append(trackIds: ["trk_9"])])

        XCTAssertEqual(result, .applied)
        XCTAssertEqual(rig.host.calls, ["revise", "ack:1", "report", "activate"])
        let batch = try XCTUnwrap(rig.host.reports.last)
        XCTAssertFalse(batch.isFinal, "a revision must not finalise (and so retire) the base plan")
        XCTAssertEqual(batch.planId, OfflinePlanFixture.planId)
        XCTAssertEqual(batch.observations.map(\.entryId), ["qe_1"])
        XCTAssertTrue(rig.store.journal.isEmpty)
        XCTAssertTrue(rig.store.unreportedPlans.isEmpty)
    }

    func testTheNewPlanTakesOverWithoutRestartingTheCurrentSong() async throws {
        let rig = try await playing()
        rig.host.revised = try revisedBundle()
        let before = rig.player.currentSong?.id

        _ = await rig.controller.editQueue([.remove(entryId: "qe_3")])

        XCTAssertEqual(rig.player.currentSong?.id, before)
        XCTAssertEqual(rig.player.currentEntryId, "qe_1")
        XCTAssertEqual(rig.player.playbackItems.map(\.id), OfflinePlanFixture.manifestOrder)
        XCTAssertTrue(rig.player.sequencer is OfflinePlanSequencer)
        XCTAssertEqual((rig.player.sequencer as? OfflinePlanSequencer)?.plan.planId, "plan_rev")
    }

    func testAModeChangedOnTheDeviceIsSentAsTheCurrentStateId() async throws {
        let rig = try await playing()
        await rig.controller.toggleShuffle()          // shuffle: the device is now in a different state
        rig.host.revised = try revisedBundle()
        let state = try XCTUnwrap((rig.player.sequencer as? OfflinePlanSequencer)?.state)

        _ = await rig.controller.editQueue([.append(trackIds: ["trk_9"])])

        XCTAssertEqual(rig.host.revisions.first?.currentStateId, state.stateId)
        XCTAssertTrue(state.shuffle)
    }

    func testWithoutMissingAssetsNothingIsAcknowledged() async throws {
        let rig = try await playing()
        rig.host.revised = try revisedBundle(missing: [])
        rig.assets.resetEnsured()

        let result = await rig.controller.editQueue([.move(entryId: "qe_3", before: nil)])

        XCTAssertEqual(result, .applied)
        XCTAssertEqual(rig.host.calls, ["revise", "activate"])
        XCTAssertTrue(rig.assets.ensured.isEmpty)
    }

    func testWithTheHostUnreachableTheQueueStaysReadOnly() async throws {
        let rig = try await playing()
        rig.host.reachable = false

        await rig.controller.refreshHostReachability()
        let result = await rig.controller.editQueue([.playNext(trackIds: ["trk_9"])])

        XCTAssertFalse(rig.controller.canEditQueue)
        XCTAssertEqual(result, .hostUnreachable)
        XCTAssertTrue(rig.host.calls.isEmpty, "no revision is attempted without the host")
        XCTAssertEqual(rig.store.activeBundle?.plan.planId, OfflinePlanFixture.planId)
    }

    func testEditingIsEnabledOnlyWhileAPlanIsPlayingAndTheHostIsReachable() async throws {
        let rig = try await playing()
        await rig.controller.refreshHostReachability()
        XCTAssertTrue(rig.controller.canEditQueue)
        rig.host.reachable = false
        await rig.controller.refreshHostReachability()
        XCTAssertFalse(rig.controller.canEditQueue)
    }

    func testAStalePlanTellsTheUserTheEditWasNotAppliedAndRecreatesThePlan() async throws {
        let rig = try await playing()
        rig.host.reviseError = OfflineRevisionError.preconditionFailed
        var recreated = try makeBundle()
        recreated.plan.planId = "plan_fresh"
        recreated.plan.initialState = OfflinePlanExecutorTests.state(entry: "qe_1", position: 0)
        recreated.plan.transferState = .init(planId: "plan_fresh", state: .receiving, missingAssetIds: [], revision: "1")
        rig.host.bundle = recreated

        let result = await rig.controller.editQueue([.remove(entryId: "qe_3")])

        XCTAssertEqual(result, .notApplied)
        XCTAssertEqual(rig.host.calls.first, "revise")
        XCTAssertTrue(rig.host.calls.contains("create"), "the plan is created again from the host")
        XCTAssertEqual(rig.host.requests.last?.source, .trackIds(["trk_0", "trk_1", "trk_2", "trk_3"]))
        XCTAssertEqual(rig.host.requests.last?.startTrackIndex, 1)
        XCTAssertEqual(rig.store.activeBundle?.plan.planId, "plan_fresh")
    }

    func testARejectedEditLeavesThePlanAndCarriesTheHostsReason() async throws {
        let rig = try await playing()
        rig.host.reviseError = OfflineRevisionError.invalidRequest("The current entry cannot be removed.")

        let result = await rig.controller.editQueue([.remove(entryId: "qe_1")])

        XCTAssertEqual(result, .rejected("The current entry cannot be removed."))
        XCTAssertEqual(rig.host.calls, ["revise"])
        XCTAssertEqual(rig.store.activeBundle?.plan.planId, OfflinePlanFixture.planId)
    }

    func testAFailedReportOfTheOldPlaysStopsBeforeActivating() async throws {
        let rig = try await playing()
        await rig.player.next()
        rig.host.calls = []
        rig.host.revised = try revisedBundle(current: "qe_2")
        rig.host.reportError = URLError(.timedOut)

        let result = await rig.controller.editQueue([.append(trackIds: ["trk_9"])])

        guard case .failed = result else { return XCTFail("expected a failure, got \(result)") }
        XCTAssertFalse(rig.host.calls.contains("activate"))
        XCTAssertEqual(rig.store.activeBundle?.plan.planId, OfflinePlanFixture.planId)
        XCTAssertEqual(rig.store.journal.map(\.entryId), ["qe_1"], "the plays stay for the next report")
    }

    func testSkippingDuringTheDownloadMeansTheStaleRevisionIsNotActivated() async throws {
        let rig = try await playing()
        rig.host.revised = try revisedBundle()
        rig.assets.onEnsure = { [player = rig.player] _ in await player.next() }

        let result = await rig.controller.editQueue([.append(trackIds: ["trk_9"])])

        XCTAssertEqual(result, .notApplied)
        XCTAssertFalse(rig.host.calls.contains("activate"))
        XCTAssertEqual(rig.store.activeBundle?.plan.planId, OfflinePlanFixture.planId)
    }

    // MARK: - Edits on the wire

    func testTheFourEditKindsEncodeToTheSharedContractFixtures() throws {
        let edits: [OfflineQueueEdit] = [
            .playNext(trackIds: ["track_1"]),
            .append(trackIds: ["track_2"]),
            .move(entryId: "entry_2", before: nil),
            .remove(entryId: "entry_1"),
        ]
        let expected = [
            OfflineK3Fixtures.insertEditJSON, OfflineK3Fixtures.appendEditJSON,
            OfflineK3Fixtures.moveEditJSON, OfflineK3Fixtures.removeEditJSON,
        ]
        for (edit, json) in zip(edits, expected) {
            let encoded = try JSONSerialization.jsonObject(with: JSONEncoder().encode(edit.contractEdit)) as? NSDictionary
            var want = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(json.utf8)) as? [String: Any])
            // A Swift optional omits null; the transport adds the explicit null (see ContractTransport).
            want.removeValue(forKey: "beforeEntryId")
            let got = NSMutableDictionary(dictionary: encoded ?? [:])
            got.removeObject(forKey: "beforeEntryId")
            XCTAssertEqual(got, NSDictionary(dictionary: want), "\(edit)")
        }
    }

    func testMovingBeforeAnEntryNamesIt() throws {
        let edit = OfflineQueueEdit.move(entryId: "qe_3", before: "qe_1").contractEdit
        guard case .move(let move) = edit else { return XCTFail("expected a move") }
        XCTAssertEqual(move.entryId, "qe_3")
        XCTAssertEqual(move.beforeEntryId, "qe_1")
    }

    // MARK: - Turning a list drag into a move

    func testDraggingAnEntryDownNamesTheEntryItLandsBefore() {
        let ids = ["a", "b", "c", "d"]
        // SwiftUI's destination is a gap in the original array: gap 3 is between c and d.
        XCTAssertEqual(OfflineQueueEdit.reorder(entryIds: ids, from: 0, to: 3), .move(entryId: "a", before: "d"))
    }

    func testDraggingAnEntryPastTheLastRowMovesItToTheEnd() {
        XCTAssertEqual(OfflineQueueEdit.reorder(entryIds: ["a", "b", "c"], from: 0, to: 3), .move(entryId: "a", before: nil))
    }

    func testDraggingAnEntryUpNamesTheEntryItLandsBefore() {
        XCTAssertEqual(OfflineQueueEdit.reorder(entryIds: ["a", "b", "c"], from: 2, to: 0), .move(entryId: "c", before: "a"))
    }

    func testDroppingAnEntryWhereItWasIsNoEdit() {
        let ids = ["a", "b", "c"]
        XCTAssertNil(OfflineQueueEdit.reorder(entryIds: ids, from: 1, to: 1))
        XCTAssertNil(OfflineQueueEdit.reorder(entryIds: ids, from: 1, to: 2))
        XCTAssertNil(OfflineQueueEdit.reorder(entryIds: ids, from: 5, to: 0))
    }

    func testEditResultsExplainThemselvesToTheUserExceptSuccess() {
        XCTAssertNil(OfflineQueueEditResult.applied.userMessage)
        for result in [OfflineQueueEditResult.noPlan, .hostUnreachable, .notApplied, .rejected("no"), .failed("no")] {
            XCTAssertNotNil(result.userMessage, "\(result)")
        }
    }
}

import XCTest
import UXMAPITypes
@testable import UX_Music_Mobile

/// The executor only follows the table Go built; these tests feed it Go's real output
/// (`OfflinePlanFixture`) and check that every move comes from a transition row.
final class OfflinePlanExecutorTests: XCTestCase {
    typealias Schemas = ContractSchemas

    static func decode<T: Decodable>(_ json: String) throws -> T {
        try JSONDecoder().decode(T.self, from: Data(json.utf8))
    }

    static func fixtureEntries() throws -> [Schemas.OfflineManifestEntry] {
        try decode(OfflinePlanFixture.entriesJSON)
    }

    static func fixtureTransitions() throws -> [Schemas.OfflineTransition] {
        try decode(OfflinePlanFixture.transitionsJSON)
    }

    static func makePlan(
        initial: Schemas.OfflineState,
        allowed: [Schemas.OfflineAction] = Schemas.OfflineAction.allCases
    ) -> Schemas.OfflinePlaybackPlan {
        Schemas.OfflinePlaybackPlan(
            planId: OfflinePlanFixture.planId,
            planRevision: "1",
            sessionId: "ses_1",
            authorityDeviceId: "dev_host",
            targetDeviceId: "dev_phone",
            targetKind: .iPhone,
            engineProfile: .init(kind: .iPhone, acceptedProfiles: [.original], supportedActions: []),
            authorityEpoch: "1",
            executionEpoch: "1",
            queueRevision: "1",
            entryCount: 4,
            manifestHash: String(repeating: "a", count: 64),
            manifestPageRef: .init(cursor: "c", resource: "/m", snapshotRevision: "1"),
            transitionPageRef: .init(cursor: "c", resource: "/t", snapshotRevision: "1"),
            previousRestartThresholdMs: 3000,
            transferState: .init(planId: OfflinePlanFixture.planId, state: .receiving, missingAssetIds: [], revision: "1"),
            initialState: initial,
            allowedActions: allowed,
            createdAt: Date(timeIntervalSince1970: 0),
            validUntil: Date(timeIntervalSince1970: 1_000_000)
        )
    }

    /// A state of the fixture's table, found by what it describes rather than by its opaque id.
    static func state(
        entry: String,
        shuffle: Bool = false,
        repeatMode: Schemas.OfflineState._repeatPayload = .off,
        position: Double = 0
    ) -> Schemas.OfflineState {
        Schemas.OfflineState(
            stateId: OfflinePlanFixture.stateId(entry: entry, shuffle: shuffle, repeatMode: repeatMode.rawValue),
            entryId: entry, shuffle: shuffle, _repeat: repeatMode, positionSeconds: position
        )
    }

    static let offInitial = state(entry: "qe_1", position: 12)

    func makeExecutor(
        initial: Schemas.OfflineState = OfflinePlanExecutorTests.offInitial,
        allowed: [Schemas.OfflineAction] = Schemas.OfflineAction.allCases
    ) throws -> OfflinePlanExecutor {
        try OfflinePlanExecutor(
            plan: Self.makePlan(initial: initial, allowed: allowed),
            entries: Self.fixtureEntries(),
            transitions: Self.fixtureTransitions()
        )
    }

    // MARK: - P4-K3 contract fixtures decode into the app's types

    private func decodeContract<T: Decodable>(_ json: String) throws -> T {
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        return try decoder.decode(T.self, from: Data(json.utf8))
    }

    func testK3PlanFixtureDecodesWithTheNewRequiredFields() throws {
        let plan: Schemas.OfflinePlaybackPlan = try decodeContract(OfflineK3Fixtures.planJSON)
        XCTAssertEqual(plan.planId, "plan_6")
        XCTAssertEqual(plan.basePlanId, "plan_2")
        XCTAssertEqual(plan.previousRestartThresholdMs, 3000)
        XCTAssertEqual(plan.transferState.missingAssetIds, ["asset_track_0", "asset_track_1", "asset_track_2"])
        XCTAssertEqual(plan.transferState.state, .receiving)
        XCTAssertTrue(plan.allowedActions.contains(.restart))
        XCTAssertEqual(plan.initialState.entryId, "entry_0")
    }

    func testK3StateAndTransitionFixturesCarryTheEntryAndModes() throws {
        let state: Schemas.OfflineState = try decodeContract(OfflineK3Fixtures.stateJSON)
        XCTAssertEqual(state.entryId, "entry_0")
        XCTAssertEqual(state.shuffle, false)
        XCTAssertEqual(state._repeat, .off)
        XCTAssertEqual(state.positionSeconds, 4.567)
        let row: Schemas.OfflineTransition = try decodeContract(OfflineK3Fixtures.transitionJSON)
        XCTAssertEqual(row.entryId, "entry_0")
        XCTAssertEqual(row.shuffle, false)
        XCTAssertEqual(row._repeat, .off)
        XCTAssertEqual(row.action, .play)
    }

    func testRestartIsAnOfflineAction() throws {
        let action: Schemas.OfflineAction = try decodeContract(#""restart""#)
        XCTAssertEqual(action, .restart)
    }

    func testAPlanStoredByAnEarlierBuildFailsToDecode() throws {
        // C1 builds stored plans without the K3 fields; they must not decode (the store then
        // discards them and the plan is created again from the host).
        var object = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(OfflineK3Fixtures.planJSON.utf8)) as? [String: Any])
        object.removeValue(forKey: "previousRestartThresholdMs")
        object.removeValue(forKey: "transferState")
        let data = try JSONSerialization.data(withJSONObject: object)
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        XCTAssertThrowsError(try decoder.decode(Schemas.OfflinePlaybackPlan.self, from: data))
    }

    // MARK: - Fixture sanity

    func testFixtureDecodesFromGoOutput() throws {
        XCTAssertEqual(try Self.fixtureEntries().map(\.entryId), OfflinePlanFixture.manifestOrder)
        XCTAssertEqual(try Self.fixtureTransitions().count, 4 * 6 * 12)
    }

    // MARK: - Initial state

    func testStartsAtThePlansInitialEntryInManifestOrder() throws {
        let executor = try makeExecutor()
        XCTAssertEqual(executor.currentEntry?.entryId, "qe_1")
        XCTAssertEqual(executor.playOrder.map(\.entryId), OfflinePlanFixture.manifestOrder)
        XCTAssertEqual(executor.state.positionSeconds, 12)
    }

    func testStartsInGoShuffledOrderWhenThePlanBeginsShuffled() throws {
        let initial = Self.state(entry: "qe_1", shuffle: true)
        let executor = try makeExecutor(initial: initial)
        XCTAssertEqual(executor.currentEntry?.entryId, "qe_1")
        XCTAssertEqual(executor.playOrder.map(\.entryId), OfflinePlanFixture.shuffledOrder)
    }

    // MARK: - next / previous / ended come from the table

    func testNextFollowsTheTransitionAndResetsPosition() throws {
        var executor = try makeExecutor()
        let step = try executor.apply(.next)
        XCTAssertEqual(step.effect, .play)
        XCTAssertEqual(step.entry?.entryId, "qe_2")
        XCTAssertEqual(executor.currentEntry?.entryId, "qe_2")
        XCTAssertEqual(executor.state.stateId, OfflinePlanFixture.stateId(entry: "qe_2"))
        XCTAssertEqual(executor.state.positionSeconds, 0)
        XCTAssertEqual(executor.state.phase, .playing)
    }

    func testNextAtTheEndWithRepeatOffStopsOnTheLastEntry() throws {
        let initial = Self.state(entry: "qe_3")
        var executor = try makeExecutor(initial: initial)
        let step = try executor.apply(.next)
        XCTAssertEqual(step.effect, .stop)
        XCTAssertEqual(executor.currentEntry?.entryId, "qe_3")
        XCTAssertEqual(executor.state.phase, .stopped)
    }

    func testEndedWithRepeatAllWrapsToTheFirstEntry() throws {
        let initial = Self.state(entry: "qe_3", repeatMode: .all)
        var executor = try makeExecutor(initial: initial)
        let step = try executor.apply(.ended)
        XCTAssertEqual(step.effect, .play)
        XCTAssertEqual(step.entry?.entryId, "qe_0")
    }

    func testEndedWithRepeatOneReplaysTheSameEntry() throws {
        let initial = Self.state(entry: "qe_2", repeatMode: .one)
        var executor = try makeExecutor(initial: initial)
        let step = try executor.apply(.ended)
        XCTAssertEqual(step.effect, .play)
        XCTAssertEqual(step.entry?.entryId, "qe_2")
    }

    func testEndedAtTheEndWithRepeatOffReportsEndedPhase() throws {
        let initial = Self.state(entry: "qe_3")
        var executor = try makeExecutor(initial: initial)
        let step = try executor.apply(.ended)
        XCTAssertEqual(step.effect, .stop)
        XCTAssertEqual(executor.state.phase, .ended)
    }

    func testPreviousMovesBackOneEntry() throws {
        var executor = try makeExecutor()
        let step = try executor.apply(.previous)
        XCTAssertEqual(step.entry?.entryId, "qe_0")
        XCTAssertEqual(step.effect, .play)
    }

    func testPreviousOnTheFirstEntryWithRepeatOffStaysOnItAndPlaysIt() throws {
        let initial = Self.state(entry: "qe_0", position: 40)
        var executor = try makeExecutor(initial: initial)
        let step = try executor.apply(.previous)
        XCTAssertEqual(step.entry?.entryId, "qe_0")
        XCTAssertEqual(step.effect, .play)
        XCTAssertEqual(executor.state.positionSeconds, 0)
    }

    // MARK: - repeat / shuffle

    func testSetRepeatChangesTheModeWithoutChangingTheEntryOrPosition() throws {
        var executor = try makeExecutor()
        let step = try executor.apply(.setRepeatAll)
        XCTAssertEqual(step.effect, .retain)
        XCTAssertEqual(executor.state._repeat, .all)
        XCTAssertEqual(executor.currentEntry?.entryId, "qe_1")
        XCTAssertEqual(executor.state.positionSeconds, 12)
        XCTAssertEqual(executor.state.stateId, OfflinePlanFixture.stateId(entry: "qe_1", repeatMode: "all"))
    }

    func testToggleShuffleKeepsTheCurrentEntryAndSwitchesToGoShuffledOrder() throws {
        var executor = try makeExecutor()
        _ = try executor.apply(.toggleShuffle)
        XCTAssertTrue(executor.state.shuffle)
        XCTAssertEqual(executor.currentEntry?.entryId, "qe_1")
        XCTAssertEqual(executor.playOrder.map(\.entryId), OfflinePlanFixture.shuffledOrder)
        XCTAssertEqual(executor.state.positionSeconds, 12)
    }

    func testNextWhileShuffledWalksGoShuffledOrder() throws {
        var executor = try makeExecutor()
        _ = try executor.apply(.toggleShuffle)
        var visited = [executor.currentEntry!.entryId]
        for _ in 0 ..< 3 {
            visited.append(try executor.apply(.next).entry!.entryId)
        }
        XCTAssertEqual(visited, OfflinePlanFixture.shuffledOrder)
    }

    func testToggleShuffleTwiceReturnsToManifestOrderOnTheSameEntry() throws {
        var executor = try makeExecutor()
        _ = try executor.apply(.toggleShuffle)
        _ = try executor.apply(.next)
        let entry = executor.currentEntry?.entryId
        _ = try executor.apply(.toggleShuffle)
        XCTAssertFalse(executor.state.shuffle)
        XCTAssertEqual(executor.currentEntry?.entryId, entry)
        XCTAssertEqual(executor.playOrder.map(\.entryId), OfflinePlanFixture.manifestOrder)
    }

    // MARK: - select

    func testSelectJumpsToTheChosenEntryKeepingTheModes() throws {
        var executor = try makeExecutor()
        _ = try executor.apply(.setRepeatAll)
        let step = try executor.apply(.select, selecting: "qe_3")
        XCTAssertEqual(step.entry?.entryId, "qe_3")
        XCTAssertEqual(executor.state._repeat, .all)
        XCTAssertEqual(executor.state.stateId, OfflinePlanFixture.stateId(entry: "qe_3", repeatMode: "all"))
    }

    func testSelectWhileShuffledFindsTheEntryInTheShuffledOrder() throws {
        var executor = try makeExecutor()
        _ = try executor.apply(.toggleShuffle)
        let step = try executor.apply(.select, selecting: "qe_0")
        XCTAssertEqual(step.entry?.entryId, "qe_0")
        XCTAssertTrue(executor.state.shuffle)
        // qe_0 is third in Go's shuffled order, so the entry after it is the fourth.
        XCTAssertEqual(try executor.apply(.next).entry?.entryId, OfflinePlanFixture.shuffledOrder[3])
    }

    func testSelectOfAnEntryOutsideThePlanFails() throws {
        var executor = try makeExecutor()
        XCTAssertThrowsError(try executor.apply(.select, selecting: "qe_missing")) {
            XCTAssertEqual($0 as? OfflinePlanError, .unknownEntry("qe_missing"))
        }
    }

    // MARK: - Guard rails

    func testActionsTheGoPlanDoesNotAllowAreRefused() throws {
        var executor = try makeExecutor(allowed: [.play, .pause])
        XCTAssertThrowsError(try executor.apply(.next)) {
            XCTAssertEqual($0 as? OfflinePlanError, .actionNotAllowed(.next))
        }
        XCTAssertEqual(executor.currentEntry?.entryId, "qe_1")
    }

    func testPlayPauseStopKeepTheEntryAndRecordThePhase() throws {
        var executor = try makeExecutor()
        XCTAssertEqual(try executor.apply(.play).effect, .play)
        XCTAssertEqual(executor.state.phase, .playing)
        XCTAssertEqual(try executor.apply(.pause).effect, .pause)
        XCTAssertEqual(executor.state.phase, .paused)
        XCTAssertEqual(try executor.apply(.stop).effect, .stop)
        XCTAssertEqual(executor.state.phase, .stopped)
        XCTAssertEqual(executor.currentEntry?.entryId, "qe_1")
    }

    func testUpdatePositionOnlyChangesThePosition() throws {
        var executor = try makeExecutor()
        executor.updatePosition(87.5)
        XCTAssertEqual(executor.state.positionSeconds, 87.5)
        XCTAssertEqual(executor.state.stateId, OfflinePlanFixture.stateId(entry: "qe_1"))
    }

    func testResumingFromASavedStateRestoresEntryModesAndPosition() throws {
        var first = try makeExecutor()
        _ = try first.apply(.toggleShuffle)
        _ = try first.apply(.next)
        first.updatePosition(33)
        let resumed = try OfflinePlanExecutor(
            plan: Self.makePlan(initial: Self.offInitial),
            entries: Self.fixtureEntries(),
            transitions: Self.fixtureTransitions(),
            resuming: first.state
        )
        XCTAssertEqual(resumed.currentEntry?.entryId, first.currentEntry?.entryId)
        XCTAssertEqual(resumed.state, first.state)
        XCTAssertEqual(resumed.playOrder.map(\.entryId), OfflinePlanFixture.shuffledOrder)
    }

    func testAStateTheTableDoesNotKnowIsRejectedAtConstruction() throws {
        let bogus = Schemas.OfflineState(stateId: "x/off/0001", entryId: "qe_1", shuffle: false, _repeat: .off, positionSeconds: 0)
        XCTAssertThrowsError(try makeExecutor(initial: bogus)) {
            XCTAssertEqual($0 as? OfflinePlanError, .unknownState("x/off/0001"))
        }
    }

    // MARK: - State ids are opaque keys

    func testAStateIdThatLooksLikeTheOldFormatIsJustAnUnknownKey() throws {
        // The old `<o|s>/<repeat>/<index>` id is no longer an address: only the table's rows name states.
        let legacyLooking = Schemas.OfflineState(stateId: "o/off/0001", entryId: "qe_1", shuffle: false, _repeat: .off, positionSeconds: 0)
        XCTAssertThrowsError(try makeExecutor(initial: legacyLooking))
    }

    func testTheCurrentEntryComesFromTheTablesRowNotFromTheCallersState() throws {
        // A saved state whose entryId disagrees with its stateId follows the stateId's row.
        var saved = Self.state(entry: "qe_2")
        saved.entryId = "qe_0"
        let executor = try OfflinePlanExecutor(
            plan: Self.makePlan(initial: Self.offInitial),
            entries: Self.fixtureEntries(),
            transitions: Self.fixtureTransitions(),
            resuming: saved
        )
        XCTAssertEqual(executor.currentEntry?.entryId, "qe_2")
    }

    func testAnOpaqueIdMayBeAnyStringTheRowsAgreeOn() throws {
        var rows = try Self.fixtureTransitions()
        rows = rows.map { row in
            var row = row
            row.stateId = "x:" + row.stateId
            row.nextStateId = "x:" + row.nextStateId
            return row
        }
        var initial = Self.offInitial
        initial.stateId = "x:" + initial.stateId
        var executor = try OfflinePlanExecutor(
            plan: Self.makePlan(initial: initial), entries: Self.fixtureEntries(), transitions: rows
        )
        XCTAssertEqual(try executor.apply(.next).entry?.entryId, "qe_2")
        XCTAssertEqual(executor.state.stateId, "x:" + OfflinePlanFixture.stateId(entry: "qe_2"))
    }

    // MARK: - previous / restart (the plan's threshold)

    func testPreviousActionIsPreviousUpToAndIncludingTheThreshold() throws {
        let executor = try makeExecutor()
        XCTAssertEqual(executor.plan.previousRestartThresholdMs, 3000)
        XCTAssertEqual(executor.previousAction(positionMs: 0), .previous)
        XCTAssertEqual(executor.previousAction(positionMs: 2999), .previous)
        XCTAssertEqual(executor.previousAction(positionMs: 3000), .previous)
    }

    func testPreviousActionIsRestartOnceTheThresholdIsExceeded() throws {
        let executor = try makeExecutor()
        XCTAssertEqual(executor.previousAction(positionMs: 3001), .restart)
        XCTAssertEqual(executor.previousAction(positionMs: 90_000), .restart)
    }

    func testPreviousActionFollowsTheThresholdTheHostDeclared() throws {
        var plan = Self.makePlan(initial: Self.offInitial)
        plan.previousRestartThresholdMs = 500
        let executor = try OfflinePlanExecutor(plan: plan, entries: Self.fixtureEntries(), transitions: Self.fixtureTransitions())
        XCTAssertEqual(executor.previousAction(positionMs: 500), .previous)
        XCTAssertEqual(executor.previousAction(positionMs: 501), .restart)
    }

    func testRestartStaysOnTheEntryAndPlaysFromZero() throws {
        var executor = try makeExecutor()
        executor.updatePosition(40)
        let step = try executor.apply(.restart)
        XCTAssertEqual(step.effect, .play)
        XCTAssertEqual(step.entry?.entryId, "qe_1")
        XCTAssertEqual(executor.state.positionSeconds, 0)
        XCTAssertEqual(executor.state.phase, .playing)
    }

    func testRestartIsRefusedWhenThePlanDoesNotAllowIt() throws {
        var executor = try makeExecutor(allowed: [.play, .previous])
        XCTAssertThrowsError(try executor.apply(.restart)) {
            XCTAssertEqual($0 as? OfflinePlanError, .actionNotAllowed(.restart))
        }
    }

    func testGainComesFromTheEntryAsGoGaveIt() throws {
        let executor = try makeExecutor()
        XCTAssertEqual(executor.currentEntry?.gainDb, -1.5)
    }
}

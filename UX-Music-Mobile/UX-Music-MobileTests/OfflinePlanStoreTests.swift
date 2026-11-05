import XCTest
import UXMAPITypes
@testable import UX_Music_Mobile

@MainActor
final class OfflinePlanStoreTests: XCTestCase {
    typealias Schemas = ContractSchemas

    private var directory: URL!
    private var sequence: UInt64 = 0

    override func setUp() {
        super.setUp()
        directory = FileManager.default.temporaryDirectory.appendingPathComponent("OfflinePlanStoreTests-\(UUID().uuidString)")
        sequence = 0
    }

    override func tearDown() {
        try? FileManager.default.removeItem(at: directory)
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

    private func record(_ entryId: String) -> OfflinePlayRecord {
        OfflinePlayRecord(
            entryId: entryId, trackId: "trk", entryOccurrence: 0,
            occurredAt: Date(timeIntervalSince1970: 100), elapsedMilliseconds: 1000, finishReason: .ended
        )
    }

    func testNothingIsActiveOnAFreshDirectory() {
        let store = makeStore()
        XCTAssertNil(store.activeBundle)
        XCTAssertNil(store.savedState)
        XCTAssertTrue(store.journal.isEmpty)
    }

    func testAnActivatedPlanSurvivesARestart() throws {
        let bundle = try makeBundle()
        makeStore().activate(bundle)
        let reloaded = makeStore()
        XCTAssertEqual(reloaded.activeBundle, bundle)
        XCTAssertEqual(reloaded.savedState, bundle.plan.initialState)
    }

    func testStateAndJournalSurviveARestart() throws {
        let store = makeStore()
        store.activate(try makeBundle())
        let state = OfflinePlanExecutorTests.state(entry: "qe_2", position: 5)
        store.saveState(state)
        store.appendJournal(record("qe_1"))
        let reloaded = makeStore()
        XCTAssertEqual(reloaded.savedState, state)
        XCTAssertEqual(reloaded.journal.map(\.entryId), ["qe_1"])
    }

    func testAppendingAssignsConsecutiveDeviceSequences() throws {
        let store = makeStore()
        store.activate(try makeBundle())
        store.appendJournal(record("qe_1"))
        store.appendJournal(record("qe_2"))
        XCTAssertEqual(store.journal.map(\.deviceSequence), [1, 2])
    }

    func testRemovingThroughASequenceKeepsLaterRecords() throws {
        let store = makeStore()
        store.activate(try makeBundle())
        store.appendJournal(record("qe_1"))
        store.appendJournal(record("qe_2"))
        store.appendJournal(record("qe_3"))
        store.removeJournal(through: 2)
        XCTAssertEqual(store.journal.map(\.entryId), ["qe_3"])
        XCTAssertEqual(makeStore().journal.map(\.entryId), ["qe_3"])
    }

    func testActivatingANewPlanReplacesTheOldOneButKeepsUnreportedPlays() throws {
        let store = makeStore()
        store.activate(try makeBundle())
        store.appendJournal(record("qe_1"))
        var next = try makeBundle()
        next.plan.planId = "plan_two"
        store.activate(next)
        XCTAssertEqual(store.activeBundle?.plan.planId, "plan_two")
        XCTAssertTrue(store.journal.isEmpty)
        XCTAssertEqual(store.unreportedPlans.map(\.bundle.plan.planId), [OfflinePlanFixture.planId])
        XCTAssertEqual(store.unreportedPlans.first?.journal.map(\.entryId), ["qe_1"])
    }

    func testActivatingWithoutKeepingUnreportedDropsTheOldPlaysOfARetiredPlan() throws {
        // A revision's activation retires the old plan, which then refuses reports: whatever it
        // still holds is dropped rather than retried for ever.
        let store = makeStore()
        store.activate(try makeBundle())
        store.appendJournal(record("qe_1"))
        var next = try makeBundle()
        next.plan.planId = "plan_rev"
        store.activate(next, keepingUnreportedPlays: false)
        XCTAssertEqual(store.activeBundle?.plan.planId, "plan_rev")
        XCTAssertTrue(store.journal.isEmpty)
        XCTAssertTrue(store.unreportedPlans.isEmpty)
        XCTAssertTrue(makeStore().unreportedPlans.isEmpty)
    }

    func testAPlanStoredByAnEarlierBuildIsDiscardedAtLaunch() throws {
        // C1 stored plans without previousRestartThresholdMs / transferState and states without
        // entryId. There is no migration: the plan, its state and its journal are dropped.
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        var plan = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(OfflinePlanExecutorTests.makePlan(initial: OfflinePlanExecutorTests.offInitial))) as? [String: Any])
        plan.removeValue(forKey: "previousRestartThresholdMs")
        plan.removeValue(forKey: "transferState")
        let bundle: [String: Any] = ["plan": plan, "entries": [], "transitions": []]
        try JSONSerialization.data(withJSONObject: bundle).write(to: directory.appendingPathComponent("active-bundle.json"))
        try Data(#"{"stateId":"o/off/0001","shuffle":false,"repeat":"off","positionSeconds":3}"#.utf8)
            .write(to: directory.appendingPathComponent("active-state.json"))
        let journal = [record("qe_1")]
        try JSONEncoder().encode(journal).write(to: directory.appendingPathComponent("active-journal.json"))

        let store = makeStore()

        XCTAssertNil(store.activeBundle)
        XCTAssertNil(store.savedState)
        XCTAssertTrue(store.journal.isEmpty)
        XCTAssertTrue(store.unreportedPlans.isEmpty)
        // A fresh plan can then be activated and survives a restart.
        store.activate(try makeBundle())
        XCTAssertEqual(makeStore().activeBundle?.plan.planId, OfflinePlanFixture.planId)
    }

    func testClearingRemovesEverything() throws {
        let store = makeStore()
        store.activate(try makeBundle())
        store.clear()
        XCTAssertNil(makeStore().activeBundle)
    }
}

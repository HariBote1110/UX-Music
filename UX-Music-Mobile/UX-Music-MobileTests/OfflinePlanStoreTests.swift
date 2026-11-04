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
        var state = OfflinePlanExecutorTests.offInitial
        state.stateId = "o/off/0002"
        state.entryId = "qe_2"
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

    func testClearingRemovesEverything() throws {
        let store = makeStore()
        store.activate(try makeBundle())
        store.clear()
        XCTAssertNil(makeStore().activeBundle)
    }
}

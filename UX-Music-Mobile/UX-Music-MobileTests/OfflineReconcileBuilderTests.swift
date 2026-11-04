import XCTest
import UXMAPITypes
@testable import UX_Music_Mobile

final class OfflineReconcileBuilderTests: XCTestCase {
    typealias Schemas = ContractSchemas

    private let plan = OfflinePlanExecutorTests.makePlan(initial: OfflinePlanExecutorTests.offInitial)

    private func record(_ sequence: UInt64, entry: String = "qe_1", occurrence: Int = 0) -> OfflinePlayRecord {
        OfflinePlayRecord(
            entryId: entry, trackId: "trk_" + entry.dropFirst(3), entryOccurrence: occurrence,
            occurredAt: Date(timeIntervalSince1970: 1_700_000_000), elapsedMilliseconds: 2500,
            finishReason: .userSkip, deviceSequence: sequence
        )
    }

    func testOneBatchCarriesTheObservationsWithTheirSequences() {
        let batches = OfflineReconcileBuilder.batches(
            plan: plan, journal: [record(5), record(6, entry: "qe_2")], deviceId: "dev_phone", final: nil
        )
        XCTAssertEqual(batches.count, 1)
        let batch = batches[0]
        XCTAssertEqual(batch.planId, OfflinePlanFixture.planId)
        XCTAssertEqual(batch.executionEpoch, "1")
        XCTAssertEqual(batch.firstSequence, "5")
        XCTAssertEqual(batch.lastSequence, "6")
        XCTAssertFalse(batch.isFinal)
        XCTAssertEqual(batch.observations.map(\.deviceSequence), ["5", "6"])
        XCTAssertEqual(batch.observations.map(\.entryId), ["qe_1", "qe_2"])
        XCTAssertEqual(batch.observations.map(\.trackId), ["trk_1", "trk_2"])
        XCTAssertEqual(batch.observations[0].originDeviceId, "dev_phone")
        XCTAssertEqual(batch.observations[0].planId, OfflinePlanFixture.planId)
        XCTAssertEqual(batch.observations[0].executionEpoch, "1")
        XCTAssertEqual(batch.observations[0].playbackSessionId, "ses_1")
        XCTAssertEqual(batch.observations[0].elapsedMilliseconds, 2500)
        XCTAssertEqual(batch.observations[0].finishReason, .userSkip)
        XCTAssertEqual(batch.observations[0].entryOccurrence, 0)
    }

    func testObservationIdsAreStableSoARetryIsIdempotent() {
        let first = OfflineReconcileBuilder.batches(plan: plan, journal: [record(5)], deviceId: "dev_phone", final: nil)
        let second = OfflineReconcileBuilder.batches(plan: plan, journal: [record(5)], deviceId: "dev_phone", final: nil)
        XCTAssertEqual(first[0].observations[0].observationId, second[0].observations[0].observationId)
        XCTAssertEqual(first[0].reconcileId, second[0].reconcileId)
        XCTAssertTrue(first[0].observations[0].observationId.hasPrefix("obs_"))
    }

    func testDifferentSequencesGetDifferentIds() {
        let batch = OfflineReconcileBuilder.batches(plan: plan, journal: [record(5), record(6)], deviceId: "dev_phone", final: nil)[0]
        XCTAssertNotEqual(batch.observations[0].observationId, batch.observations[1].observationId)
    }

    func testLongJournalsSplitIntoBatchesOfAtMost199SequencesEach() {
        let journal = (1 ... 450).map { record(UInt64($0)) }
        let batches = OfflineReconcileBuilder.batches(plan: plan, journal: journal, deviceId: "dev_phone", final: nil)
        XCTAssertEqual(batches.count, 3)
        for batch in batches {
            let span = UInt64(batch.lastSequence)! - UInt64(batch.firstSequence)!
            XCTAssertLessThan(span, 200)
            XCTAssertLessThanOrEqual(batch.observations.count, 200)
        }
        XCTAssertEqual(batches.flatMap(\.observations).count, 450)
        XCTAssertEqual(Set(batches.map(\.reconcileId)).count, 3)
        XCTAssertFalse(batches.contains(where: \.isFinal))
    }

    func testTheFinalBatchCarriesTheDevicesFinalState() {
        var state = OfflinePlanExecutorTests.offInitial
        state.stateId = "o/off/0003"
        state.entryId = "qe_3"
        state.phase = .ended
        let batches = OfflineReconcileBuilder.batches(
            plan: plan, journal: [record(5), record(6)], deviceId: "dev_phone", final: .init(state: state, boundarySequence: 7)
        )
        XCTAssertEqual(batches.count, 1)
        XCTAssertTrue(batches[0].isFinal)
        XCTAssertEqual(batches[0].finalState, state)
        XCTAssertEqual(batches[0].lastSequence, "7")
    }

    func testAFinalBatchWithoutPlaysStillCoversItsBoundarySequence() {
        let state = OfflinePlanExecutorTests.offInitial
        let batches = OfflineReconcileBuilder.batches(
            plan: plan, journal: [], deviceId: "dev_phone", final: .init(state: state, boundarySequence: 9)
        )
        XCTAssertEqual(batches.count, 1)
        XCTAssertEqual(batches[0].firstSequence, "9")
        XCTAssertEqual(batches[0].lastSequence, "9")
        XCTAssertTrue(batches[0].observations.isEmpty)
        XCTAssertTrue(batches[0].isFinal)
    }

    func testNothingToReportMeansNoBatches() {
        XCTAssertTrue(OfflineReconcileBuilder.batches(plan: plan, journal: [], deviceId: "dev_phone", final: nil).isEmpty)
    }
}

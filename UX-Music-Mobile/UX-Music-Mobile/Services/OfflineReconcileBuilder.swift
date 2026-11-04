import CryptoKit
import Foundation
import UXMAPITypes

/// The device's closing report for a plan: the state it ended in and a sequence number that marks
/// where its execution stopped.
struct OfflineReconcileFinal: Equatable, Sendable {
    var state: ContractSchemas.OfflineState
    var boundarySequence: UInt64
}

/// Turns the journal of plays into the batches `reportPlaybackEngine` accepts. A batch holds at
/// most 200 observations and a sequence span under 200; the ids derive from the plan, the epoch and
/// the sequence, so sending a batch again cannot count a play twice.
enum OfflineReconcileBuilder {
    typealias Schemas = ContractSchemas
    private static let batchSize = 200

    static func batches(
        plan: Schemas.OfflinePlaybackPlan,
        journal: [OfflinePlayRecord],
        deviceId: String,
        final: OfflineReconcileFinal?
    ) -> [Schemas.OfflineReconcileBatch] {
        let ordered = journal.sorted { $0.deviceSequence < $1.deviceSequence }
        var chunks: [[OfflinePlayRecord]] = []
        for record in ordered {
            if let last = chunks.last, last.count < batchSize, record.deviceSequence - last[0].deviceSequence < UInt64(batchSize) {
                chunks[chunks.count - 1].append(record)
            } else {
                chunks.append([record])
            }
        }
        var batches = chunks.map { chunk in
            makeBatch(plan: plan, deviceId: deviceId, records: chunk, first: chunk[0].deviceSequence, last: chunk[chunk.count - 1].deviceSequence)
        }
        if let final {
            if var last = batches.last, final.boundarySequence > UInt64(last.lastSequence) ?? 0,
               final.boundarySequence - (UInt64(last.firstSequence) ?? 0) < UInt64(batchSize) {
                last.lastSequence = String(final.boundarySequence)
                last.isFinal = true
                last.finalState = final.state
                batches[batches.count - 1] = last
            } else {
                var closing = makeBatch(plan: plan, deviceId: deviceId, records: [], first: final.boundarySequence, last: final.boundarySequence)
                closing.isFinal = true
                closing.finalState = final.state
                batches.append(closing)
            }
        }
        return batches
    }

    private static func makeBatch(
        plan: Schemas.OfflinePlaybackPlan,
        deviceId: String,
        records: [OfflinePlayRecord],
        first: UInt64,
        last: UInt64
    ) -> Schemas.OfflineReconcileBatch {
        let observations = records.map { record in
            Schemas.PlayObservation(
                observationId: observationId(plan: plan, deviceId: deviceId, sequence: record.deviceSequence),
                originDeviceId: deviceId,
                deviceSequence: String(record.deviceSequence),
                playbackSessionId: plan.sessionId,
                entryId: record.entryId,
                entryOccurrence: record.entryOccurrence,
                trackId: record.trackId,
                planId: plan.planId,
                executionEpoch: plan.executionEpoch,
                occurredAt: record.occurredAt,
                elapsedMilliseconds: record.elapsedMilliseconds,
                finishReason: record.finishReason
            )
        }
        return Schemas.OfflineReconcileBatch(
            kind: .offline,
            reconcileId: digest("rc|\(plan.planId)|\(plan.executionEpoch)|\(first)|\(last)", prefix: "rc_"),
            planId: plan.planId,
            executionEpoch: plan.executionEpoch,
            firstSequence: String(first),
            lastSequence: String(last),
            reports: [],
            observations: observations,
            isFinal: false
        )
    }

    private static func observationId(plan: Schemas.OfflinePlaybackPlan, deviceId: String, sequence: UInt64) -> String {
        digest("obs|\(deviceId)|\(plan.planId)|\(plan.executionEpoch)|\(sequence)", prefix: "obs_")
    }

    private static func digest(_ key: String, prefix: String) -> String {
        let hex = SHA256.hash(data: Data(key.utf8)).map { String(format: "%02x", $0) }.joined()
        return prefix + hex.prefix(32)
    }
}

import Foundation
import UXMAPITypes

/// One finished play, kept on the device until it can be reported to the host (see
/// `OfflineReconciler`). The fields are what the contract's `PlayObservation` needs.
struct OfflinePlayRecord: Codable, Equatable, Sendable {
    var entryId: String
    var trackId: String
    var entryOccurrence: Int
    var occurredAt: Date
    var elapsedMilliseconds: Int
    var finishReason: ContractSchemas.PlayObservation.finishReasonPayload
    /// Assigned by the store when the record is saved: the device-wide number the host orders by.
    var deviceSequence: UInt64 = 0
}

/// Where the device keeps the active plan's position and its play journal.
@MainActor
protocol OfflineExecutionStoring: AnyObject {
    func saveState(_ state: ContractSchemas.OfflineState)
    func appendJournal(_ record: OfflinePlayRecord)
    var journal: [OfflinePlayRecord] { get }
}

/// Runs the player from Go's offline plan: it answers the player's questions from the plan's
/// transition table (`OfflinePlanExecutor`) and hands over the local song plus the gain the plan
/// carries. It keeps no ordering of its own.
@MainActor
final class OfflinePlanSequencer: PlaybackSequencing {
    typealias Schemas = ContractSchemas

    private var executor: OfflinePlanExecutor
    private let songProvider: (Schemas.OfflineManifestEntry) -> Song?
    private let store: OfflineExecutionStoring
    private var songOverrides: [String: Song] = [:]

    init(
        executor: OfflinePlanExecutor,
        songProvider: @escaping (Schemas.OfflineManifestEntry) -> Song?,
        store: OfflineExecutionStoring
    ) {
        self.executor = executor
        self.songProvider = songProvider
        self.store = store
    }

    var plan: Schemas.OfflinePlaybackPlan { executor.plan }
    var state: Schemas.OfflineState { executor.state }

    private func item(for entry: Schemas.OfflineManifestEntry) -> PlaybackSequenceItem? {
        guard let song = songOverrides[entry.entryId] ?? songProvider(entry) else { return nil }
        return PlaybackSequenceItem(id: entry.entryId, song: song, gainDb: entry.gainDb)
    }

    var items: [PlaybackSequenceItem] {
        executor.playOrder.compactMap(item(for:))
    }

    var currentItem: PlaybackSequenceItem? {
        executor.currentEntry.flatMap(item(for:))
    }

    var repeatMode: PlaybackRepeatMode {
        PlaybackRepeatMode(rawValue: executor.state._repeat.rawValue) ?? .off
    }

    var isShuffled: Bool { executor.state.shuffle }

    /// The back button asks the plan, not a constant: `previous` up to the plan's threshold,
    /// `restart` beyond it. Positions are compared in whole milliseconds.
    func previousAction(positionSeconds: Double) -> PlaybackSequenceAction {
        let positionMs = Int((max(0, positionSeconds) * 1000).rounded())
        return executor.previousAction(positionMs: positionMs) == .restart ? .restart : .previous
    }

    func apply(_ action: PlaybackSequenceAction) throws -> PlaybackSequenceStep {
        let (offlineAction, entryId) = Self.offlineAction(for: action)
        let step: OfflinePlanStep
        do {
            step = try executor.apply(offlineAction, selecting: entryId)
        } catch OfflinePlanError.actionNotAllowed {
            throw PlaybackSequenceError.actionUnavailable
        } catch OfflinePlanError.unknownEntry(let id) {
            throw PlaybackSequenceError.unknownEntry(id)
        }
        store.saveState(executor.state)
        let effect: PlaybackSequenceEffect
        switch step.effect {
        case .play, .selectManifestEntry: effect = .play
        case .pause: effect = .pause
        case .stop: effect = .stop
        case .retain: effect = .retain
        }
        guard let entry = step.entry else { return PlaybackSequenceStep(effect: effect, item: nil) }
        guard let item = item(for: entry) else {
            if effect == .play { throw PlaybackSequenceError.assetMissing(entryId: entry.entryId) }
            return PlaybackSequenceStep(effect: effect, item: nil)
        }
        return PlaybackSequenceStep(effect: effect, item: item)
    }

    private static func offlineAction(for action: PlaybackSequenceAction) -> (Schemas.OfflineAction, String?) {
        switch action {
        case .play: return (.play, nil)
        case .pause: return (.pause, nil)
        case .stop: return (.stop, nil)
        case .next: return (.next, nil)
        case .previous: return (.previous, nil)
        case .restart: return (.restart, nil)
        case .ended: return (.ended, nil)
        case .select(let entryId): return (.select, entryId)
        case .toggleShuffle: return (.toggleShuffle, nil)
        case .setRepeat(let mode):
            switch mode {
            case .off: return (.setRepeatOff, nil)
            case .all: return (.setRepeatAll, nil)
            case .one: return (.setRepeatOne, nil)
            }
        }
    }

    func replaceSong(_ song: Song) {
        for entry in executor.entries where entry.trackId == song.id {
            songOverrides[entry.entryId] = song
        }
    }

    func checkpoint(positionSeconds: Double) {
        executor.updatePosition(positionSeconds)
        store.saveState(executor.state)
    }

    func recordFinish(of item: PlaybackSequenceItem, reason: PlaybackFinishReason, elapsedSeconds: Double) {
        guard let entry = executor.entries.first(where: { $0.entryId == item.id }) else { return }
        let occurrence = store.journal.filter { $0.entryId == entry.entryId }.count
        let contractReason = Schemas.PlayObservation.finishReasonPayload(rawValue: reason.rawValue) ?? .unknown
        store.appendJournal(OfflinePlayRecord(
            entryId: entry.entryId,
            trackId: entry.trackId,
            entryOccurrence: occurrence,
            occurredAt: Date(),
            elapsedMilliseconds: Int((max(0, elapsedSeconds) * 1000).rounded()),
            finishReason: contractReason
        ))
    }
}

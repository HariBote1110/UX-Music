import Foundation
import UXMAPITypes

enum OfflinePlanError: Error, Equatable {
    case actionNotAllowed(ContractSchemas.OfflineAction)
    /// The state id is not a key of the plan's transition table.
    case unknownState(String)
    case noTransition(stateId: String, action: ContractSchemas.OfflineAction)
    case unknownEntry(String)
}

struct OfflinePlanStep: Equatable {
    var effect: ContractSchemas.OfflineTransition.effectPayload
    var entry: ContractSchemas.OfflineManifestEntry?
    var state: ContractSchemas.OfflineState
}

/// Follows an offline playback plan Go prepared. Every move is a row of Go's transition table
/// (`listOfflinePlanTransitions`); the executor looks the row up and applies it. It never orders
/// entries, wraps indexes or picks a random track.
///
/// A state id is an opaque key. What a state means (its entry, shuffle and repeat) is read from the
/// rows that carry it, and the play order of a mode is the order its states appear in the table.
struct OfflinePlanExecutor {
    typealias Schemas = ContractSchemas

    /// What a table row says about the state it starts from.
    private struct Described: Equatable {
        var entryId: String
        var shuffle: Bool
        var repeatMode: Schemas.OfflineState._repeatPayload
    }

    private struct Mode: Hashable {
        var shuffle: Bool
        var repeatMode: Schemas.OfflineState._repeatPayload
    }

    let plan: Schemas.OfflinePlaybackPlan
    let entries: [Schemas.OfflineManifestEntry]
    private let transitions: [String: Schemas.OfflineTransition]
    private let described: [String: Described]
    private let stateByMode: [Mode: [String: String]]
    private let orderByMode: [Mode: [String]]
    private let entryById: [String: Schemas.OfflineManifestEntry]
    private(set) var state: Schemas.OfflineState

    init(
        plan: Schemas.OfflinePlaybackPlan,
        entries: [Schemas.OfflineManifestEntry],
        transitions: [Schemas.OfflineTransition],
        resuming saved: Schemas.OfflineState? = nil
    ) throws {
        self.plan = plan
        self.entries = entries
        entryById = Dictionary(entries.map { ($0.entryId, $0) }) { first, _ in first }

        var table: [String: Schemas.OfflineTransition] = [:]
        var described: [String: Described] = [:]
        var stateByMode: [Mode: [String: String]] = [:]
        var orderByMode: [Mode: [String]] = [:]
        for row in transitions {
            table[Self.key(row.stateId, row.action)] = row
            guard described[row.stateId] == nil else { continue }
            described[row.stateId] = Described(entryId: row.entryId, shuffle: row.shuffle, repeatMode: Self.mode(row._repeat))
            let mode = Mode(shuffle: row.shuffle, repeatMode: Self.mode(row._repeat))
            // The first state seen for an entry in a mode is the one `select` lands on.
            if stateByMode[mode]?[row.entryId] == nil { stateByMode[mode, default: [:]][row.entryId] = row.stateId }
            orderByMode[mode, default: []].append(row.entryId)
        }
        self.transitions = table
        self.described = described
        self.stateByMode = stateByMode
        self.orderByMode = orderByMode

        var start = saved ?? plan.initialState
        guard let known = described[start.stateId] else { throw OfflinePlanError.unknownState(start.stateId) }
        start.entryId = known.entryId
        start.shuffle = known.shuffle
        start._repeat = known.repeatMode
        state = start
    }

    private static func key(_ stateId: String, _ action: Schemas.OfflineAction) -> String {
        stateId + "#" + action.rawValue
    }

    private static func mode(_ repeatMode: Schemas.OfflineTransition._repeatPayload) -> Schemas.OfflineState._repeatPayload {
        Schemas.OfflineState._repeatPayload(rawValue: repeatMode.rawValue) ?? .off
    }

    var currentEntry: Schemas.OfflineManifestEntry? {
        entryById[state.entryId]
    }

    /// The entries in the order the current shuffle and repeat mode play them, as Go's table lays
    /// it out.
    var playOrder: [Schemas.OfflineManifestEntry] {
        (orderByMode[Mode(shuffle: state.shuffle, repeatMode: state._repeat)] ?? []).compactMap { entryById[$0] }
    }

    mutating func updatePosition(_ seconds: Double) {
        state.positionSeconds = max(0, seconds)
    }

    /// The action the back button takes at `positionMs`: `previous` up to and including the plan's
    /// threshold, `restart` beyond it. This only picks the action; the move is the table's row.
    func previousAction(positionMs: Int) -> Schemas.OfflineAction {
        positionMs > plan.previousRestartThresholdMs ? .restart : .previous
    }

    @discardableResult
    mutating func apply(_ action: Schemas.OfflineAction, selecting entryId: String? = nil) throws -> OfflinePlanStep {
        guard plan.allowedActions.contains(action) else { throw OfflinePlanError.actionNotAllowed(action) }
        guard let row = transitions[Self.key(state.stateId, action)] else {
            throw OfflinePlanError.noTransition(stateId: state.stateId, action: action)
        }
        var nextStateId = row.nextStateId
        if action == .select {
            guard let entryId, entryById[entryId] != nil else { throw OfflinePlanError.unknownEntry(entryId ?? "") }
            let mode = Mode(shuffle: state.shuffle, repeatMode: state._repeat)
            guard let target = stateByMode[mode]?[entryId] else { throw OfflinePlanError.unknownEntry(entryId) }
            nextStateId = target
        }
        guard let next = described[nextStateId] else { throw OfflinePlanError.unknownState(nextStateId) }
        let previousEntryId = state.entryId
        state.stateId = nextStateId
        state.entryId = next.entryId
        state.shuffle = next.shuffle
        state._repeat = next.repeatMode
        if state.entryId != previousEntryId || row.effect == .play && action != .play {
            state.positionSeconds = 0
        }
        switch row.effect {
        case .play: state.phase = .playing
        case .pause: state.phase = .paused
        case .stop: state.phase = action == .ended ? .ended : .stopped
        case .retain, .selectManifestEntry: break
        }
        if row.effect == .selectManifestEntry { state.phase = .playing }
        return OfflinePlanStep(effect: row.effect, entry: currentEntry, state: state)
    }
}

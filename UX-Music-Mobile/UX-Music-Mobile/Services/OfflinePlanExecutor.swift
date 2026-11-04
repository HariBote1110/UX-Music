import Foundation
import UXMAPITypes

enum OfflinePlanError: Error, Equatable {
    case actionNotAllowed(ContractSchemas.OfflineAction)
    case malformedStateId(String)
    case noTransition(stateId: String, action: ContractSchemas.OfflineAction)
    case unknownEntry(String)
}

struct OfflinePlanStep: Equatable {
    var effect: ContractSchemas.OfflineTransition.effectPayload
    var entry: ContractSchemas.OfflineManifestEntry?
    var state: ContractSchemas.OfflineState
}

/// Reads where a state sits in Go's table. Go names a state `<o|s>/<off|all|one>/<index>`
/// (`internal/offline/transitions.go`); the contract types the id as an opaque string and gives a
/// state no entry id of its own, so the index is the only link from a state to the manifest. This
/// is the one place that format is read. See REPORT.md (contract gap C1-G1).
struct OfflineStateAddress: Equatable {
    var shuffle: Bool
    var repeatMode: ContractSchemas.OfflineState._repeatPayload
    var index: Int

    init(stateId: String) throws {
        let parts = stateId.split(separator: "/", omittingEmptySubsequences: false)
        guard parts.count == 3,
              parts[0] == "o" || parts[0] == "s",
              let repeatMode = ContractSchemas.OfflineState._repeatPayload(rawValue: String(parts[1])),
              let index = Int(parts[2]), index >= 0
        else { throw OfflinePlanError.malformedStateId(stateId) }
        shuffle = parts[0] == "s"
        self.repeatMode = repeatMode
        self.index = index
    }
}

/// Follows an offline playback plan Go prepared. Every move is a row of Go's transition table
/// (`listOfflinePlanTransitions`); the executor looks the row up and applies it. It never orders
/// entries, wraps indexes or picks a random track.
///
/// A state's entry comes from the manifest position in the unshuffled modes. In the shuffled modes
/// Go's own `toggleShuffle` rows say where each manifest entry went, so the shuffled order is read
/// from the table as well (`toggleShuffle` from `o/<repeat>/<i>` lands on `s/<repeat>/<j>`).
struct OfflinePlanExecutor {
    typealias Schemas = ContractSchemas

    let plan: Schemas.OfflinePlaybackPlan
    let entries: [Schemas.OfflineManifestEntry]
    private let transitions: [String: Schemas.OfflineTransition]
    private let entryByState: [String: String]
    private let stateByEntry: [String: String]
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
        var table: [String: Schemas.OfflineTransition] = [:]
        for row in transitions { table[Self.key(row.stateId, row.action)] = row }
        self.transitions = table
        entryById = Dictionary(entries.map { ($0.entryId, $0) }) { first, _ in first }

        var byState: [String: String] = [:]
        var byEntry: [String: String] = [:]
        for row in transitions {
            let address = try OfflineStateAddress(stateId: row.stateId)
            if !address.shuffle, entries.indices.contains(address.index) {
                let entryId = entries[address.index].entryId
                byState[row.stateId] = entryId
                byEntry[Self.entryKey(address.shuffle, address.repeatMode, entryId)] = row.stateId
            }
        }
        for row in transitions where row.action == .toggleShuffle {
            let address = try OfflineStateAddress(stateId: row.stateId)
            guard !address.shuffle, let entryId = byState[row.stateId] else { continue }
            let target = try OfflineStateAddress(stateId: row.nextStateId)
            byState[row.nextStateId] = entryId
            byEntry[Self.entryKey(target.shuffle, target.repeatMode, entryId)] = row.nextStateId
        }
        entryByState = byState
        stateByEntry = byEntry

        let start = saved ?? plan.initialState
        _ = try OfflineStateAddress(stateId: start.stateId)
        guard byState[start.stateId] != nil else { throw OfflinePlanError.malformedStateId(start.stateId) }
        state = start
        state.entryId = byState[start.stateId]
    }

    private static func key(_ stateId: String, _ action: Schemas.OfflineAction) -> String {
        stateId + "#" + action.rawValue
    }

    private static func entryKey(_ shuffle: Bool, _ repeatMode: Schemas.OfflineState._repeatPayload, _ entryId: String) -> String {
        "\(shuffle ? "s" : "o")/\(repeatMode.rawValue)/\(entryId)"
    }

    var currentEntry: Schemas.OfflineManifestEntry? {
        state.entryId.flatMap { entryById[$0] }
    }

    /// The entries in the order the current shuffle mode plays them, as Go's table lays it out.
    var playOrder: [Schemas.OfflineManifestEntry] {
        let prefix = state.shuffle ? "s/" : "o/"
        let mode = prefix + state._repeat.rawValue + "/"
        return entryByState
            .filter { $0.key.hasPrefix(mode) }
            .compactMap { stateId, entryId -> (Int, Schemas.OfflineManifestEntry)? in
                guard let address = try? OfflineStateAddress(stateId: stateId), let entry = entryById[entryId] else { return nil }
                return (address.index, entry)
            }
            .sorted { $0.0 < $1.0 }
            .map(\.1)
    }

    mutating func updatePosition(_ seconds: Double) {
        state.positionSeconds = max(0, seconds)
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
            let address = try OfflineStateAddress(stateId: state.stateId)
            guard let target = stateByEntry[Self.entryKey(address.shuffle, address.repeatMode, entryId)] else {
                throw OfflinePlanError.unknownEntry(entryId)
            }
            nextStateId = target
        }
        let next = try OfflineStateAddress(stateId: nextStateId)
        let previousEntryId = state.entryId
        state.stateId = nextStateId
        state.entryId = entryByState[nextStateId]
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

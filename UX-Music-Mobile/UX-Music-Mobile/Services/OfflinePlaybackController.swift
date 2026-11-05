import Foundation
import Observation
import UXMAPITypes

/// What the controller asks Go for: a playback plan built from a list of tracks or a collection.
struct OfflinePlanRequest: Equatable, Sendable {
    enum Source: Equatable, Sendable {
        /// The tracks of a list the app shows, in the order it shows them. (The phone's album and
        /// playlist keys are not contract ids, so a `CollectionRef` cannot be sent: contract gap
        /// C1-G2.)
        case trackIds([String])
    }

    var source: Source
    /// The position (in the list or collection as shown) of the track the user tapped.
    var startTrackIndex: Int
    /// The user's explicit repeat choice; Go builds the plan with it.
    var repeatMode: PlaybackRepeatMode
    /// The user's explicit shuffle choice, if any (a stored per-collection preference, else the
    /// last switch they made). `nil` leaves it to Go's policy.
    var shuffle: Bool?
    /// The rendition the plan's files must be: the one the download quality setting fetches, so the
    /// manifest's size and SHA-256 describe the bytes on the device.
    var profile: ContractSchemas.MediaProfile = .original
}

/// A change to the queue the user asked for. The host applies it (`reviseOfflinePlaybackPlan`); the
/// phone only names it.
enum OfflineQueueEdit: Equatable, Sendable {
    /// Play these tracks right after the current entry.
    case playNext(trackIds: [String])
    /// Add these tracks at the end.
    case append(trackIds: [String])
    /// Move an entry before another one; `nil` moves it to the end.
    case move(entryId: String, before: String?)
    case remove(entryId: String)

    /// The move that a list drag stands for. `destination` is the gap index in the original array
    /// (SwiftUI's `onMove` convention); `nil` when the entry would stay where it is. Which entry it
    /// goes before is all the host needs: the order itself is the host's.
    static func reorder(entryIds: [String], from: Int, to destination: Int) -> OfflineQueueEdit? {
        guard entryIds.indices.contains(from), (0 ... entryIds.count).contains(destination) else { return nil }
        guard destination != from, destination != from + 1 else { return nil }
        return .move(entryId: entryIds[from], before: destination < entryIds.count ? entryIds[destination] : nil)
    }

    var contractEdit: ContractSchemas.OfflinePlanEdit {
        func source(_ ids: [String]) -> ContractSchemas.QueueSource {
            .inlineTrackIds(.init(kind: .inlineTrackIds, trackIds: ids))
        }
        switch self {
        case .playNext(let ids): return .insertNext(.init(kind: .insertNext, source: source(ids)))
        case .append(let ids): return .append(.init(kind: .append, source: source(ids)))
        case .move(let entryId, let before): return .move(.init(kind: .move, entryId: entryId, beforeEntryId: before))
        case .remove(let entryId): return .remove(.init(kind: .remove, entryId: entryId))
        }
    }
}

/// The host's refusals of a plan revision that the phone treats differently.
enum OfflineRevisionError: Error, Equatable {
    /// The plan being edited is stale, expired, retired or already revised.
    case preconditionFailed
    /// The edit itself is not allowed (the current entry cannot be removed, an entry is unknown).
    case invalidRequest(String)
}

/// How a queue edit ended.
enum OfflineQueueEditResult: Equatable {
    case applied
    /// There is no plan playing to edit.
    case noPlan
    /// The host cannot be reached: the queue is read-only.
    case hostUnreachable
    /// The plan was out of date or playback moved on while the edit was prepared, so the edit was
    /// not applied. The plan has been refreshed from the host where possible.
    case notApplied
    /// The host refused the edit; the message is its reason.
    case rejected(String)
    case failed(String)

    /// What to tell the user; `nil` when the edit went through.
    var userMessage: String? {
        switch self {
        case .applied: return nil
        case .noPlan: return String(localized: "There is no queue to edit.")
        case .hostUnreachable: return String(localized: "Queue editing needs the desktop. Connect to it to change the queue.")
        case .notApplied: return String(localized: "The queue changed, so your edit was not applied.")
        case .rejected(let reason), .failed(let reason):
            return String(localized: "The queue could not be changed: \(reason)")
        }
    }
}

/// The host side of a plan: everything that needs the network.
protocol OfflinePlanHosting: Sendable {
    func isReachable() async -> Bool
    func createPlan(_ request: OfflinePlanRequest) async throws -> OfflinePlanBundle
    func acknowledge(_ bundle: OfflinePlanBundle, receipts: [ContractSchemas.AssetReceipt]) async throws
    /// Returns the device sequence number the host expects this execution to start from.
    func activate(_ bundle: OfflinePlanBundle) async throws -> UInt64
    func report(_ batch: ContractSchemas.OfflineReconcileBatch, sessionId: String) async throws
    func retire(_ bundle: OfflinePlanBundle) async throws
    /// Applies `revision`'s edits to `base` on the host and returns the new plan.
    func revise(_ base: OfflinePlanBundle, with revision: ContractSchemas.OfflinePlaybackPlanRevision) async throws -> OfflinePlanBundle
}

/// The device side of a plan: the audio files the manifest names.
@MainActor
protocol OfflineAssetStoring: AnyObject {
    func localSong(trackId: String) -> Song?
    /// Makes sure the file for `entry` is on the device and matches the manifest's hash and size.
    func ensureAsset(for entry: ContractSchemas.OfflineManifestEntry) async throws -> ContractSchemas.AssetReceipt
}

private enum OfflineQueueEditError: LocalizedError {
    case reportFailed

    var errorDescription: String? {
        "The plays so far could not be reported to the desktop, so the queue was not changed."
    }
}

/// Starts playback from Go's plans and keeps the active plan so playback keeps working with the
/// host out of reach. It decides nothing about order: it asks Go for a plan, checks the files,
/// activates the plan and hands the player a sequencer that follows it.
@MainActor
@Observable
final class OfflinePlaybackController {
    enum Failure: Equatable {
        /// The host is out of reach and the active plan does not contain the song.
        case hostNeeded
        case message(String)
    }

    enum Phase: Equatable {
        case idle
        case preparing
        case failed(Failure)
    }

    static let repeatChoiceKey = "uxmusic.playback.repeatMode"
    static let shuffleChoiceKey = "uxmusic.playback.shuffleEnabled"

    private(set) var phase: Phase = .idle

    private let player: MusicPlayerService
    private let host: OfflinePlanHosting
    private let assets: OfflineAssetStoring
    private let store: OfflinePlanStore
    private let deviceId: String
    private let alignSequence: (UInt64) -> Void
    private let shufflePreference: (PlaybackCollectionRef) -> Bool?
    private let downloadProfile: () -> ContractSchemas.MediaProfile
    private static let receiptBatchSize = 200

    /// Whether the host answered the last time it was asked. Queue editing needs it.
    private(set) var isHostReachable = false

    init(
        player: MusicPlayerService,
        host: OfflinePlanHosting,
        assets: OfflineAssetStoring,
        store: OfflinePlanStore,
        deviceId: String,
        alignSequence: @escaping (UInt64) -> Void = { _ in },
        shufflePreference: @escaping (PlaybackCollectionRef) -> Bool? = { _ in nil },
        downloadProfile: @escaping () -> ContractSchemas.MediaProfile = { .original }
    ) {
        self.player = player
        self.host = host
        self.assets = assets
        self.store = store
        self.deviceId = deviceId
        self.alignSequence = alignSequence
        self.shufflePreference = shufflePreference
        self.downloadProfile = downloadProfile
    }

    /// The repeat mode the user chose for the next plan (and applies to the current one).
    var repeatChoice: PlaybackRepeatMode {
        UserDefaults.standard.string(forKey: Self.repeatChoiceKey).flatMap(PlaybackRepeatMode.init(rawValue:)) ?? .off
    }

    /// An explicit repeat choice (off / all / one). It changes the plan in progress through Go's
    /// own transition and is sent with the next plan request.
    func setRepeat(_ mode: PlaybackRepeatMode) async {
        UserDefaults.standard.set(mode.rawValue, forKey: Self.repeatChoiceKey)
        await player.setRepeatMode(mode)
    }

    /// The user's last explicit shuffle switch, if they ever made one.
    var shuffleChoice: Bool? {
        UserDefaults.standard.object(forKey: Self.shuffleChoiceKey) as? Bool
    }

    /// Switches shuffle on or off through Go's transition table and remembers the choice for the
    /// next plan.
    func toggleShuffle() async {
        await player.toggleShuffle()
        UserDefaults.standard.set(player.isShuffleEnabled, forKey: Self.shuffleChoiceKey)
    }

    // MARK: Starting playback

    func play(_ song: Song, in list: [Song], collection: PlaybackCollectionRef?) async {
        if song.isYouTube {
            await player.playSingle(song)
            return
        }
        guard await host.isReachable() else {
            await playFromActivePlan(song)
            return
        }
        phase = .preparing
        await finaliseActivePlan()
        do {
            let bundle = try await host.createPlan(request(for: song, in: list, collection: collection))
            var receipts: [ContractSchemas.AssetReceipt] = []
            for entry in bundle.entries {
                receipts.append(try await assets.ensureAsset(for: entry))
            }
            try await acknowledge(bundle, receipts: receipts)
            let startingSequence = try await host.activate(bundle)
            alignSequence(startingSequence)
            let previous = store.activeBundle
            store.activate(bundle)
            let sequencer = try makeSequencer(for: bundle, resuming: nil)
            phase = .idle
            await player.begin(sequencer)
            if let previous { try? await host.retire(previous) }
        } catch {
            phase = .failed(.message(error.localizedDescription))
        }
    }

    /// Tells the host which asset files the phone holds, in batches the contract accepts.
    private func acknowledge(_ bundle: OfflinePlanBundle, receipts: [ContractSchemas.AssetReceipt]) async throws {
        for start in stride(from: 0, to: receipts.count, by: Self.receiptBatchSize) {
            try await host.acknowledge(bundle, receipts: Array(receipts[start ..< min(start + Self.receiptBatchSize, receipts.count)]))
        }
    }

    private func request(for song: Song, in list: [Song], collection: PlaybackCollectionRef?) -> OfflinePlanRequest {
        let shuffle = collection.flatMap(shufflePreference) ?? shuffleChoice
        // The phone's album and playlist keys are not contract ids, so Go gets the list as shown.
        if let index = list.firstIndex(where: { $0.id == song.id }) {
            return OfflinePlanRequest(
                source: .trackIds(list.map(\.id)), startTrackIndex: index, repeatMode: repeatChoice, shuffle: shuffle,
                profile: downloadProfile()
            )
        }
        return OfflinePlanRequest(
            source: .trackIds([song.id] + list.map(\.id)), startTrackIndex: 0, repeatMode: repeatChoice, shuffle: shuffle,
            profile: downloadProfile()
        )
    }

    private func makeSequencer(for bundle: OfflinePlanBundle, resuming state: ContractSchemas.OfflineState?) throws -> OfflinePlanSequencer {
        let executor = try OfflinePlanExecutor(
            plan: bundle.plan, entries: bundle.entries, transitions: bundle.transitions, resuming: state
        )
        return OfflinePlanSequencer(
            executor: executor,
            songProvider: { [weak assets] entry in assets?.localSong(trackId: entry.trackId) },
            store: store
        )
    }

    // MARK: Editing the queue

    /// Queue editing is on while a plan is playing and the host answered.
    var canEditQueue: Bool {
        isHostReachable && store.activeBundle != nil && player.sequencer is OfflinePlanSequencer
    }

    func refreshHostReachability() async {
        isHostReachable = await host.isReachable()
    }

    /// Asks the host to apply `edits` to the plan in progress. The host builds the new plan; the
    /// phone fetches what the new plan lacks, reports the plays so far (not final: that would
    /// retire the base the revision stands on), activates it and swaps it in under the song that is
    /// playing. Without the host nothing is attempted.
    func editQueue(_ edits: [OfflineQueueEdit]) async -> OfflineQueueEditResult {
        guard let active = store.activeBundle,
              let sequencer = player.sequencer as? OfflinePlanSequencer,
              let currentEntryId = player.currentEntryId
        else { return .noPlan }
        await refreshHostReachability()
        guard isHostReachable else { return .hostUnreachable }

        let state = sequencer.state
        let modesChanged = state.shuffle != active.plan.initialState.shuffle || state._repeat != active.plan.initialState._repeat
        let revision = ContractSchemas.OfflinePlaybackPlanRevision(
            planRevision: active.plan.planRevision,
            currentStateId: modesChanged ? state.stateId : nil,
            currentEntryId: currentEntryId,
            positionMs: Int((max(0, player.positionSeconds) * 1000).rounded()),
            edits: edits.map(\.contractEdit)
        )
        do {
            let revised = try await host.revise(active, with: revision)
            let applied = try await switchPlan(to: revised, from: active) { [player] in player.currentEntryId == currentEntryId }
            return applied ? .applied : .notApplied
        } catch OfflineRevisionError.preconditionFailed {
            // The plan is stale, expired, retired or already revised: the edit was not applied.
            // Start again from a plan the host just made of the queue as it stands.
            await recreatePlan()
            return .notApplied
        } catch OfflineRevisionError.invalidRequest(let reason) {
            return .rejected(reason)
        } catch {
            return .failed(error.localizedDescription)
        }
    }

    /// Replaces a plan the host no longer accepts edits for with a new one for the same queue,
    /// without interrupting playback. Best effort: if it fails the old plan keeps playing.
    private func recreatePlan() async {
        guard let active = store.activeBundle,
              player.sequencer is OfflinePlanSequencer,
              let current = player.playbackItems.first(where: { $0.id == player.currentEntryId })
        else { return }
        let order = player.playbackItems
        let request = OfflinePlanRequest(
            source: .trackIds(order.map(\.song.id)),
            startTrackIndex: order.firstIndex(where: { $0.id == current.id }) ?? 0,
            repeatMode: player.repeatMode,
            shuffle: player.isShuffleEnabled,
            profile: downloadProfile()
        )
        do {
            let fresh = try await host.createPlan(request)
            _ = try await switchPlan(to: fresh, from: active) { [player] in player.currentSong?.id == current.song.id }
        } catch {
            NSLog("UXMusic: could not create the offline plan again: %@", String(describing: error))
        }
    }

    /// Fetches the assets `next` lacks, acknowledges them, reports the plays of `old` so far
    /// (`isFinal` false), activates `next` and puts it under the playing song. Returns `false`,
    /// activating nothing, when `stillCurrent` says playback moved on while this was going on.
    private func switchPlan(
        to next: OfflinePlanBundle,
        from old: OfflinePlanBundle,
        stillCurrent: () -> Bool
    ) async throws -> Bool {
        let missing = Set(next.plan.transferState.missingAssetIds)
        var receipts: [ContractSchemas.AssetReceipt] = []
        for entry in next.entries where missing.contains(entry.assetId) {
            receipts.append(try await assets.ensureAsset(for: entry))
        }
        try await acknowledge(next, receipts: receipts)
        guard stillCurrent() else { return false }

        // The old plan is retired by the activation below and refuses reports from then on, so its
        // plays go first. Not final: finalising would retire the base before the new plan exists.
        let journal = store.journal
        if !journal.isEmpty {
            guard await send(plan: old.plan, journal: journal, final: nil) else {
                throw OfflineQueueEditError.reportFailed
            }
            if let last = journal.map(\.deviceSequence).max() { store.removeJournal(through: last) }
        }
        let startingSequence = try await host.activate(next)
        alignSequence(startingSequence)
        store.activate(next, keepingUnreportedPlays: false)
        let sequencer = try makeSequencer(for: next, resuming: nil)
        if !player.adopt(sequencer) { player.load(sequencer) }
        sequencer.checkpoint(positionSeconds: player.positionSeconds)
        return true
    }

    // MARK: Without the host

    /// Brings the saved plan back at launch: the queue is filled, nothing starts playing.
    func restoreSavedPlan() async {
        guard let bundle = store.activeBundle else { return }
        do {
            player.load(try makeSequencer(for: bundle, resuming: store.savedState))
        } catch {
            phase = .failed(.message(error.localizedDescription))
        }
    }

    private func playFromActivePlan(_ song: Song) async {
        if !(player.sequencer is OfflinePlanSequencer) { await restoreSavedPlan() }
        guard let item = player.playbackItems.first(where: { $0.song.id == song.id }) else {
            phase = .failed(.hostNeeded)
            return
        }
        phase = .idle
        await player.playQueueItem(entryId: item.id)
    }

    // MARK: Telling the host what was played

    /// Sends the plays kept on the device. A play leaves the journal only once the host took it.
    func reportPendingPlays() async {
        guard !store.journal.isEmpty || !store.unreportedPlans.isEmpty else { return }
        for pending in store.unreportedPlans {
            if await send(plan: pending.bundle.plan, journal: pending.journal, final: pending.finalState.map(finalRecord)) {
                store.removeUnreported(planId: pending.bundle.plan.planId)
            }
        }
        if let active = store.activeBundle, !store.journal.isEmpty {
            let journal = store.journal
            if await send(plan: active.plan, journal: journal, final: nil), let last = journal.map(\.deviceSequence).max() {
                store.removeJournal(through: last)
            }
        }
    }

    private func finalRecord(_ state: ContractSchemas.OfflineState) -> OfflineReconcileFinal {
        OfflineReconcileFinal(state: state, boundarySequence: store.allocateBoundarySequence())
    }

    /// Closes the plan in progress before a new one replaces it.
    private func finaliseActivePlan() async {
        guard let active = store.activeBundle else { return }
        let state = store.savedState ?? active.plan.initialState
        let journal = store.journal
        if await send(plan: active.plan, journal: journal, final: finalRecord(state)) {
            if let last = journal.map(\.deviceSequence).max() { store.removeJournal(through: last) }
        }
    }

    private func send(plan: ContractSchemas.OfflinePlaybackPlan, journal: [OfflinePlayRecord], final: OfflineReconcileFinal?) async -> Bool {
        let batches = OfflineReconcileBuilder.batches(plan: plan, journal: journal, deviceId: deviceId, final: final)
        for batch in batches {
            do {
                try await host.report(batch, sessionId: plan.sessionId)
            } catch {
                return false
            }
        }
        return true
    }
}

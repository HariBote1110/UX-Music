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
}

/// The device side of a plan: the audio files the manifest names.
@MainActor
protocol OfflineAssetStoring: AnyObject {
    func localSong(trackId: String) -> Song?
    /// Makes sure the file for `entry` is on the device and matches the manifest's hash and size.
    func ensureAsset(for entry: ContractSchemas.OfflineManifestEntry) async throws -> ContractSchemas.AssetReceipt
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
    private static let receiptBatchSize = 200

    init(
        player: MusicPlayerService,
        host: OfflinePlanHosting,
        assets: OfflineAssetStoring,
        store: OfflinePlanStore,
        deviceId: String,
        alignSequence: @escaping (UInt64) -> Void = { _ in },
        shufflePreference: @escaping (PlaybackCollectionRef) -> Bool? = { _ in nil }
    ) {
        self.player = player
        self.host = host
        self.assets = assets
        self.store = store
        self.deviceId = deviceId
        self.alignSequence = alignSequence
        self.shufflePreference = shufflePreference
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
            for start in stride(from: 0, to: receipts.count, by: Self.receiptBatchSize) {
                try await host.acknowledge(bundle, receipts: Array(receipts[start ..< min(start + Self.receiptBatchSize, receipts.count)]))
            }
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

    private func request(for song: Song, in list: [Song], collection: PlaybackCollectionRef?) -> OfflinePlanRequest {
        let shuffle = collection.flatMap(shufflePreference) ?? shuffleChoice
        // The phone's album and playlist keys are not contract ids, so Go gets the list as shown.
        if let index = list.firstIndex(where: { $0.id == song.id }) {
            return OfflinePlanRequest(source: .trackIds(list.map(\.id)), startTrackIndex: index, repeatMode: repeatChoice, shuffle: shuffle)
        }
        return OfflinePlanRequest(source: .trackIds([song.id] + list.map(\.id)), startTrackIndex: 0, repeatMode: repeatChoice, shuffle: shuffle)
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

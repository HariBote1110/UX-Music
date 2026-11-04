import Foundation
import Observation

enum PlayerStoreError: LocalizedError {
    case notConnected
    case engineUnavailable
    var errorDescription: String? {
        switch self {
        case .notConnected: "Go コアに接続されていません"
        case .engineUnavailable: "ホストの音声エンジンが接続されていません"
        }
    }
}

/// Mirrors Go's playback session (phase, policy, queue entries, the current entry) and the playback clock.
/// Every control is a contract operation; Go decides what it does and the store only shows what Go reports.
@MainActor
@Observable
final class PlayerStore {
    private(set) var queue: QueueState?
    private(set) var isPlaying = false
    private(set) var isPaused = false
    /// Changes whenever Go publishes a new timeline (seek, stop, new track). Paused views observe it
    /// so they redraw after a seek even though their timeline is not ticking.
    private(set) var generation: UInt64 = 0
    /// Bumped when a seek starts and ends, for the same reason.
    private(set) var seekRevision = 0
    private(set) var volume: Double = 1
    private(set) var lastError: String?
    /// Called with the message of every failed control, so the window can show it as a toast.
    @ObservationIgnored var errorReporter: (@MainActor (String) -> Void)?
    /// Called when the current item changes (lyrics, fullscreen and the embed follow it).
    @ObservationIgnored var onCurrentItemChanged: (@MainActor () -> Void)?
    /// Persists the master volume as the contract's `defaultVolume` setting.
    @ObservationIgnored var volumeSaver: @MainActor (Double) -> Void = { level in
        guard let settings = UXCore.shared.playbackAPI as? any PlaybackProcessingAPI else { return }
        Task { try? await settings.setDefaultVolume(level) }
    }
    /// Finds the contract collection behind an album or playlist so Go applies its own shuffle preference.
    @ObservationIgnored var collectionResolver: (any CollectionResolving)?

    @ObservationIgnored private let clock = PlaybackClock()
    @ObservationIgnored private var positionFilter = PlaybackPositionFilter()
    @ObservationIgnored private var api: (any PlaybackAPI)?
    @ObservationIgnored var itemResolver: @MainActor (String) -> QueueItem
    @ObservationIgnored private let makeKey: () -> String
    @ObservationIgnored private let engineWait: Duration
    @ObservationIgnored private let enginePoll: Duration
    @ObservationIgnored private var session: PlaybackSessionState?
    @ObservationIgnored private var entries: [QueueEntryRef] = []
    @ObservationIgnored private var currentEntryID: String?
    @ObservationIgnored private var tail: Task<Void, Never>?
    @ObservationIgnored private var eventTask: Task<Void, Never>?
    @ObservationIgnored private var pendingVolume: Double?
    @ObservationIgnored private var volumeJobQueued = false
    @ObservationIgnored private var notifiedItemID: String?

    init(itemResolver: @escaping @MainActor (String) -> QueueItem = PlayerStore.unresolvedItem,
         idempotencyKey: @escaping () -> String = { UUID().uuidString },
         engineWait: Duration = .seconds(3), enginePoll: Duration = .milliseconds(50)) {
        self.itemResolver = itemResolver
        self.makeKey = idempotencyKey
        self.engineWait = engineWait
        self.enginePoll = enginePoll
    }

    static func unresolvedItem(_ trackID: String) -> QueueItem {
        QueueItem(id: trackID, type: "local", path: "", title: trackID, artist: "", album: "", artworkId: "")
    }

    var currentItem: QueueItem? { QueueRows.currentItem(in: queue) }
    var rows: [QueueRow] { QueueRows.rows(from: queue) }
    var loopMode: QueueLoopMode { queue?.loopMode ?? .off }
    var isShuffled: Bool { queue?.shuffled ?? false }

    // MARK: - Connection

    func connect(api: any PlaybackAPI, events: AsyncStream<PlaybackEvent>) {
        self.api = api
        eventTask?.cancel()
        eventTask = Task { @MainActor [weak self] in
            for await event in events { await self?.handle(event) }
        }
    }

    func loadInitialState() {
        refreshClock()
    }

    /// Adopts the host session that already exists, so the current track, queue, policy and volume show after a
    /// reconnect without waiting for the next `playback.transitioned`.
    func restoreSession() async {
        guard let api, let existing = try? await api.hostSession() else { return }
        adopt(existing)
        try? await reloadEntries()
    }

    /// The library may finish loading after the queue was built; resolve the items again.
    func rebuildQueueItems() { rebuildQueue() }

    /// Waits until every queued control has finished.
    func settle() async {
        var current = tail
        while let task = current {
            await task.value
            if tail == task { break }
            current = tail
        }
    }

    /// Position and duration for the current frame, with stale pre-seek positions filtered out.
    func timing() -> (position: Double, duration: Double) {
        guard let snapshot = clock.read() else { return (0, 0) }
        return (positionFilter.position(for: snapshot), snapshot.duration)
    }

    /// Low-rate poll of the clock for the timeline generation; writes on change.
    func runClockPolling() async {
        while !Task.isCancelled {
            refreshClock()
            try? await Task.sleep(for: .milliseconds(200))
        }
    }

    private func refreshClock() {
        guard let snapshot = clock.read() else { return }
        if snapshot.generation != generation { generation = snapshot.generation }
    }

    // MARK: - Controls

    /// Starts playback from a list. With a `collection` Go builds the queue from the album or playlist itself (so the
    /// collection's shuffle preference applies); when Go does not know it, the listed tracks are sent instead.
    func play(songIDs: [String], startIndex: Int, collection: CollectionRef? = nil) {
        guard !songIDs.isEmpty else { return }
        enqueue { store in
            let id = try await store.readySession().sessionID
            let source = await store.source(for: songIDs, collection: collection)
            try await store.mutate(id) { revision, api in
                try await api.replaceQueue(sessionID: id, expectedRevision: revision, source: source, startIndex: startIndex)
            }
            try await store.reloadEntries()
            try await store.command(.play)
        }
    }

    /// Go decides what a toggle does in the current phase.
    func requestPlayPause() { enqueue { try await $0.command(.toggle) } }
    func next() { enqueue { try await $0.command(.next) } }
    func previous() { enqueue { try await $0.command(.previous) } }

    func jump(to index: Int) {
        guard entries.indices.contains(index) else { return }
        let entryID = entries[index].entryID
        enqueue { try await $0.command(.jump(entryID: entryID)) }
    }

    /// The shuffle state the user chose.
    func setShuffle(_ enabled: Bool) { enqueue { try await $0.applyPolicy(shuffle: enabled, repeatMode: nil) } }
    /// The repeat mode the user chose.
    func setRepeat(_ mode: QueueLoopMode) { enqueue { try await $0.applyPolicy(shuffle: nil, repeatMode: mode) } }

    func seek(to seconds: Double) {
        let before = clock.read()?.generation ?? generation
        positionFilter.beginSeek(to: seconds, currentGeneration: before)
        seekRevision += 1
        enqueue({ store in
            try await store.command(.seek(seconds: seconds))
            store.finishSeek(fallbackGeneration: before)
        }, onError: { [weak self] in self?.finishSeek(fallbackGeneration: before) })
    }

    private func finishSeek(fallbackGeneration: UInt64) {
        positionFilter.finishSeek(currentGeneration: clock.read()?.generation ?? fallbackGeneration)
        seekRevision += 1
        refreshClock()
    }

    /// Applies the slider's value immediately; the latest value wins while a send is in flight. `commit` also saves it.
    func setVolume(_ value: Double, commit: Bool) {
        volume = min(1, max(0, value))
        pendingVolume = volume
        if commit { volumeSaver(volume) }
        guard !volumeJobQueued else { return }
        volumeJobQueued = true
        enqueue { store in
            store.volumeJobQueued = false
            guard let level = store.pendingVolume else { return }
            store.pendingVolume = nil
            try await store.command(.setVolume(level))
        }
    }

    private func source(for songIDs: [String], collection: CollectionRef?) async -> PlaybackSource {
        guard let collection, let resolver = collectionResolver,
              let resolved = try? await resolver.collection(for: collection, firstTrackID: songIDs.first) else { return .tracks(songIDs) }
        return .collection(resolved)
    }

    // MARK: - Outputs and processing

    func listOutputs() async throws -> [OutputDevice] {
        guard let processing = api as? any PlaybackProcessingAPI else { throw PlayerStoreError.notConnected }
        return try await processing.listOutputs()
    }

    /// Switches the session's output to the one Go listed under `outputID`.
    func setOutput(_ outputID: String) async throws {
        try await perform { store in
            guard let processing = store.api as? any PlaybackProcessingAPI else { throw PlayerStoreError.notConnected }
            let id = try await store.readySession().sessionID
            try await store.mutate(id) { revision, _ in
                try await processing.setOutput(sessionID: id, expectedRevision: revision, outputID: outputID)
            }
        }
    }

    func setEqualiser(_ payload: EqualiserBackendPayload) async throws {
        try await perform { store in
            guard let processing = store.api as? any PlaybackProcessingAPI else { throw PlayerStoreError.notConnected }
            let id = try await store.readySession().sessionID
            try await store.mutate(id) { revision, _ in
                try await processing.setEqualiser(sessionID: id, expectedRevision: revision, payload: payload)
            }
        }
    }

    /// Runs `work` after everything queued so far and hands its error to the caller.
    private func perform(_ work: @escaping @MainActor (PlayerStore) async throws -> Void) async throws {
        let previous = tail
        let task = Task { @MainActor [weak self] () throws -> Void in
            await previous?.value
            guard let self else { return }
            try await work(self)
            await refreshSession()
        }
        tail = Task { _ = try? await task.value }
        try await task.value
    }

    // MARK: - Serial execution

    private func enqueue(_ work: @escaping @MainActor (PlayerStore) async throws -> Void, onError: (@MainActor () -> Void)? = nil) {
        let previous = tail
        tail = Task { @MainActor [weak self] in
            await previous?.value
            guard let self else { return }
            do {
                try await work(self)
                lastError = nil
                await refreshSession()
            } catch where ContractError.isCancellation(error) {
            } catch {
                lastError = error.localizedDescription
                errorReporter?(error.localizedDescription)
                onError?()
            }
            refreshClock()
        }
    }

    // MARK: - Session

    private func connectedAPI() throws -> any PlaybackAPI {
        guard let api else { throw PlayerStoreError.notConnected }
        return api
    }

    /// The host session, created on first use, once the host audio engine has claimed it.
    private func readySession() async throws -> PlaybackSessionState {
        let api = try connectedAPI()
        var current: PlaybackSessionState
        if let session {
            current = session
        } else {
            let device = try await api.hostDeviceID()
            current = try await api.createSession(targetDeviceID: device)
            adopt(current)
        }
        if !current.engineAttached {
            let deadline = ContinuousClock.now + engineWait
            while !current.engineAttached {
                if ContinuousClock.now >= deadline { throw PlayerStoreError.engineUnavailable }
                try await Task.sleep(for: enginePoll)
                current = try await api.session(id: current.sessionID)
                adopt(current)
            }
        }
        return current
    }

    /// Runs `call` with the session's current revision, once more with a fresh one after a revision conflict.
    private func mutate(_ id: String, _ call: (String, any PlaybackAPI) async throws -> Void) async throws {
        let api = try connectedAPI()
        var retried = false
        while true {
            let fresh = try await api.session(id: id)
            adopt(fresh)
            do {
                try await call(fresh.revision, api)
                return
            } catch {
                guard !retried, ContractError.failure(in: error)?.isRevisionConflict == true else { throw error }
                retried = true
            }
        }
    }

    private func mutateCommand(_ control: PlaybackControl, sessionID: String, key: String) async throws {
        try await mutate(sessionID) { revision, api in
            try await api.send(control, sessionID: sessionID, expectedRevision: revision, idempotencyKey: key)
        }
    }

    private func command(_ control: PlaybackControl) async throws {
        let id = try await readySession().sessionID
        try await mutateCommand(control, sessionID: id, key: makeKey())
    }

    private func applyPolicy(shuffle: Bool?, repeatMode: QueueLoopMode?) async throws {
        let id = try await readySession().sessionID
        try await mutate(id) { revision, api in
            try await api.setPolicy(sessionID: id, expectedRevision: revision, shuffle: shuffle, repeatMode: repeatMode)
        }
    }

    private func refreshSession() async {
        guard let api, let id = session?.sessionID, let fresh = try? await api.session(id: id) else { return }
        adopt(fresh)
    }

    private func reloadEntries() async throws {
        guard let api, let id = session?.sessionID else { return }
        entries = try await api.queueEntries(sessionID: id)
        rebuildQueue()
    }

    private func adopt(_ state: PlaybackSessionState) {
        session = state
        // A reported current entry wins; "nothing current" arrives as a `playback.transitioned` with no entry.
        if let entry = state.currentEntryID { currentEntryID = entry }
        // The slider keeps what the user is dragging; otherwise the volume is Go's.
        if let level = state.volume, pendingVolume == nil, !volumeJobQueued, level != volume { volume = level }
        let playing = state.phase == .playing || state.phase == .preparing
        if playing != isPlaying { isPlaying = playing }
        let paused = state.phase == .paused
        if paused != isPaused { isPaused = paused }
        rebuildQueue()
    }

    private func rebuildQueue() {
        guard let session else { queue = nil; return }
        let items = entries.map { itemResolver($0.trackID) }
        let index = entries.firstIndex { $0.entryID == currentEntryID } ?? -1
        let state = QueueState(items: items, index: index, shuffled: session.shuffle, loopMode: session.repeatMode,
                               active: session.phase == .playing || session.phase == .paused || session.phase == .preparing)
        queue = state
        let itemID = currentItem?.id
        if itemID != notifiedItemID {
            notifiedItemID = itemID
            onCurrentItemChanged?()
        }
    }

    // MARK: - Events

    private func handle(_ event: PlaybackEvent) async {
        switch event {
        case .transitioned(let sessionID, let entryID, _):
            guard sessionID == session?.sessionID else { return }
            currentEntryID = entryID
            rebuildQueue()
            await refreshSession()
        case .queueChanged(let sessionID, _, _):
            guard sessionID == session?.sessionID else { return }
            try? await reloadEntries()
        case .resync:
            guard session != nil else { return }
            await refreshSession()
            try? await reloadEntries()
        }
    }
}

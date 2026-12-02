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
    /// Bumped each time a re-read session differs from the last one (a `playback.transitioned` for pause, resume, seek,
    /// rate or anchor change, with or without a new entry), so paused views redraw without polling.
    private(set) var timelineRevision = 0
    /// Bumped when a seek starts and ends, for the same reason.
    private(set) var seekRevision = 0
    /// The logical output the session is claimed on (`PlaybackSession.outputId`); nil while it has none.
    private(set) var outputID: String?
    private(set) var volume: Double = 1
    private(set) var lastError: String?
    /// Called with the message of every failed control, so the window can show it as a toast.
    @ObservationIgnored var errorReporter: (@MainActor (String) -> Void)?
    /// Called when the current item changes (lyrics, fullscreen and the embed follow it).
    @ObservationIgnored var onCurrentItemChanged: (@MainActor () -> Void)?
    /// Called after every `playback.transitioned` of the session has been re-read, whether or not the current item changed
    /// (the embed begins again when the same YouTube entry is made current once more, as repeat-one does).
    @ObservationIgnored var onTransitioned: (@MainActor () -> Void)?
    /// Called on every `outputs.changed` from Go, whatever the session state (the device list is listed again).
    @ObservationIgnored var onOutputsChanged: (@MainActor () -> Void)?
    /// Persists the master volume as the contract's `defaultVolume` setting.
    @ObservationIgnored var volumeSaver: @MainActor (Double) -> Void = { level in
        guard let settings = UXCore.shared.playbackAPI as? any PlaybackProcessingAPI else { return }
        Task { try? await settings.setDefaultVolume(level) }
    }
    /// Finds the contract collection behind an album or playlist so Go applies its own shuffle preference.
    @ObservationIgnored var collectionResolver: (any CollectionResolving)?

    @ObservationIgnored private let clock: @MainActor () -> ClockSample?
    @ObservationIgnored private let nowNanos: () -> Int64
    @ObservationIgnored private var positionFilter = PlaybackPositionFilter()
    @ObservationIgnored private var api: (any PlaybackAPI)?
    @ObservationIgnored var itemResolver: @MainActor (String) -> QueueItem
    @ObservationIgnored private let makeKey: () -> String
    @ObservationIgnored private let engineWait: Duration
    @ObservationIgnored private let enginePoll: Duration
    @ObservationIgnored private var session: PlaybackSessionState?
    @ObservationIgnored private var entries: [QueueEntryRef] = []
    /// Bumped by every entries reload, so only the latest one's answer is kept.
    @ObservationIgnored private var entriesReload = 0
    @ObservationIgnored private var currentEntryID: String?
    @ObservationIgnored private var tail: Task<Void, Never>?
    @ObservationIgnored private var eventTask: Task<Void, Never>?
    @ObservationIgnored private var pendingVolume: Double?
    @ObservationIgnored private var volumeJobQueued = false
    /// True from the first drag tick until the release's command has been sent.
    @ObservationIgnored private var volumeDragging = false
    /// True while a volume command is being sent.
    @ObservationIgnored private var volumeSending = false
    @ObservationIgnored private var notifiedItemID: String?

    init(itemResolver: @escaping @MainActor (String) -> QueueItem = PlayerStore.unresolvedItem,
         idempotencyKey: @escaping () -> String = { UUID().uuidString },
         engineWait: Duration = .seconds(3), enginePoll: Duration = .milliseconds(50),
         clock: @escaping @MainActor () -> ClockSample? = { NativeClock.read() },
         nowNanos: @escaping () -> Int64 = { NativeClock.nowUnixNanos() }) {
        self.clock = clock
        self.nowNanos = nowNanos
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

    /// The playback session and queue entry the current item plays on, for the embed to attach to.
    var currentPlay: (sessionID: String, entryID: String)? {
        guard let session, let currentEntryID else { return nil }
        return (session.sessionID, currentEntryID)
    }

    /// Adopts the host session that already exists, so the current track, queue, policy and volume show after a
    /// reconnect without waiting for the next `playback.transitioned`. It runs on the serial tail like a
    /// control, so it cannot adopt over a session a queued control has just moved to (or be overwritten by one
    /// that was queued before it).
    func restoreSession() async {
        try? await perform { store in
            guard let api = store.api, let existing = try? await api.hostSession() else { return }
            store.adopt(existing, clearEntryWhenIdle: true)
            try? await store.reloadEntries()
        }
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

    /// Position and duration for the current frame, with stale pre-seek positions filtered out. The position is the host
    /// clock carried forward to now; the length is the position anchor's, and only when Go reports none the track's own.
    func timing() -> (position: Double, duration: Double) {
        let duration = session?.durationSeconds ?? currentItem?.duration ?? 0
        guard let sample = clock() else { return (0, duration) }
        let snapshot = PlaybackSnapshot(position: sample.position(atUnixNanos: nowNanos()), duration: duration, generation: sample.generation)
        return (positionFilter.position(for: snapshot), duration)
    }

    private func refreshClock() {
        guard let sample = clock() else { return }
        if sample.generation != generation { generation = sample.generation }
    }

    // MARK: - Controls

    /// Starts playback from a list. With a `collection` Go builds the queue from the album or playlist itself (so the
    /// collection's shuffle preference applies); when Go does not know it, the listed tracks are sent instead.
    func play(songIDs: [String], startIndex: Int, collection: CollectionRef? = nil) {
        play(songIDs: songIDs, startIndex: startIndex) { store in await store.source(for: songIDs, collection: collection) }
    }

    /// Starts a For You card. Go builds the queue from the recommendation at the selection version the card showed,
    /// so the queue is the card's own selection even when a random card would pick differently now.
    func play(songIDs: [String], startIndex: Int, recommendation: PlaybackCollection) {
        play(songIDs: songIDs, startIndex: startIndex) { _ in .collection(recommendation) }
    }

    private func play(songIDs: [String], startIndex: Int, resolve: @escaping (PlayerStore) async -> PlaybackSource) {
        guard !songIDs.isEmpty else { return }
        enqueue { store in
            let id = try await store.readySession().sessionID
            let source = await resolve(store)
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
    /// The loop button's click: the next mode in off → all → one → off.
    func cycleLoopMode() { setRepeat(loopMode.next) }

    func seek(to seconds: Double) {
        let before = clock()?.generation ?? generation
        positionFilter.beginSeek(to: seconds, currentGeneration: before)
        seekRevision += 1
        enqueue({ store in
            try await store.command(.seek(seconds: seconds))
            store.finishSeek(fallbackGeneration: before)
        }, onError: { [weak self] in self?.finishSeek(fallbackGeneration: before) })
    }

    private func finishSeek(fallbackGeneration: UInt64) {
        positionFilter.finishSeek(currentGeneration: clock()?.generation ?? fallbackGeneration)
        seekRevision += 1
        refreshClock()
    }

    /// Applies the slider's value immediately; the latest value wins while a send is in flight. `commit` also saves it.
    func setVolume(_ value: Double, commit: Bool) {
        volume = min(1, max(0, value))
        pendingVolume = volume
        if commit {
            volumeDragging = false
            volumeSaver(volume)
        } else {
            volumeDragging = true
        }
        guard !volumeJobQueued else { return }
        volumeJobQueued = true
        enqueue { store in
            store.volumeJobQueued = false
            guard let level = store.pendingVolume else { return }
            store.pendingVolume = nil
            store.volumeSending = true
            defer { store.volumeSending = false }
            do {
                try await store.command(.setVolume(level))
            } catch where ContractError.failure(in: error)?.isRevisionConflict == true {
                // Go moved on under this send; the refresh that follows shows the level Go holds, without a toast.
            }
        }
    }

    /// Whether the user's slider value must win over Go's report: while dragging, while a send is in flight, or while a
    /// newer value is waiting to be sent.
    private var volumeHeld: Bool { volumeDragging || volumeSending || volumeJobQueued || pendingVolume != nil }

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

    /// The equaliser the contract's Settings hold.
    func loadEqualiser() async throws -> EqualiserBackendPayload {
        guard let processing = api as? any PlaybackProcessingAPI else { throw PlayerStoreError.notConnected }
        return try await processing.loadEqualiser()
    }

    func saveEqualiser(_ payload: EqualiserBackendPayload) async throws {
        guard let processing = api as? any PlaybackProcessingAPI else { throw PlayerStoreError.notConnected }
        try await processing.saveEqualiser(payload)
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

    private func refreshSession(clearEntryWhenIdle: Bool = false) async {
        guard let api, let id = session?.sessionID, let fresh = try? await api.session(id: id) else { return }
        // The read was of the session that was current when it started; if another one has been adopted
        // since, this answer is stale and must not replace it.
        guard session?.sessionID == id else { return }
        adopt(fresh, clearEntryWhenIdle: clearEntryWhenIdle)
        refreshClock()
    }

    private func reloadEntries() async throws {
        guard let api, let id = session?.sessionID else { return }
        entriesReload += 1
        let mine = entriesReload
        let read = try await api.queueEntries(sessionID: id)
        // Another session, or a newer reload of this one, owns the entries now.
        guard session?.sessionID == id, mine == entriesReload else { return }
        entries = read
        rebuildQueue()
    }

    private func adopt(_ state: PlaybackSessionState, clearEntryWhenIdle: Bool = false) {
        let previousPhase = session?.phase
        if state != session { timelineRevision += 1 }
        session = state
        if state.outputID != outputID { outputID = state.outputID }
        // A reported current entry wins; in stopped phase, when transitioning back to idle, or when
        // resyncing/restoring an idle session with no entry, explicitly clear any stale `currentEntryID`.
        if let entry = state.currentEntryID {
            currentEntryID = entry
        } else if state.phase == .stopped || (state.phase == .idle && (clearEntryWhenIdle || (previousPhase != nil && previousPhase != .idle))) {
            currentEntryID = nil
        }
        // The slider keeps what the user is dragging or sending; otherwise the volume is Go's.
        if let level = state.volume, !volumeHeld, level != volume { volume = level }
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
            onTransitioned?()
        case .queueChanged(let sessionID, _, _):
            guard sessionID == session?.sessionID else { return }
            try? await reloadEntries()
        case .outputsChanged:
            onOutputsChanged?()
        case .resync:
            onOutputsChanged?() // an outputs.changed may have been missed while the stream was down
            guard session != nil else { return }
            await refreshSession(clearEntryWhenIdle: true)
            try? await reloadEntries()
        }
    }
}

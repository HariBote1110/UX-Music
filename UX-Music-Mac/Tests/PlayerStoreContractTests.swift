import Foundation
import Testing
@testable import UX_Music

/// An in-memory stand-in for Go's playback core: it records every call and answers like the contract does.
/// It makes no playback decisions of its own beyond what a test scripts.
actor FakePlaybackAPI: PlaybackAPI {
    private(set) var calls: [String] = []
    private(set) var sends: [(control: PlaybackControl, revision: String, key: String)] = []
    private(set) var policies: [(shuffle: Bool?, repeatMode: QueueLoopMode?, revision: String)] = []
    private(set) var queueRequests: [(ids: [String], start: Int, revision: String)] = []
    private(set) var sources: [PlaybackSource] = []
    var failures: [ContractFailure] = []
    /// The tracks Go would resolve a collection id to.
    var collectionTracks: [String: [String]] = [:]
    /// Number of `session` polls that still report no attached engine.
    var pollsUntilEngine = 0
    var state = PlaybackSessionState(sessionID: "s1", revision: "1", phase: .idle, queueRevision: "0", shuffle: false, repeatMode: .off, engineAttached: false)
    var entries: [QueueEntryRef] = []
    /// When set, `queueEntries` returns this order whatever was requested (Go owns the order).
    var goOrder: [String]?
    var deviceID = "dev"
    /// What `hostSession` answers (a session that already exists when the app connects).
    var existing: PlaybackSessionState?
    /// Number of `setVolume` sends that are currently suspended by `holdVolumeSends()`.
    private(set) var heldVolumeSends = 0
    private var holdsVolume = false
    private var volumeWaiters: [CheckedContinuation<Void, Never>] = []
    /// A one-shot hold on the next `session` read: it answers the state captured when it started, after
    /// `releaseSessionReads()` — a slow answer about a session the store may have moved on from.
    private var sessionHoldArmed = false
    private var sessionWaiters: [CheckedContinuation<Void, Never>] = []
    private(set) var heldSessionReads = 0
    /// The same one-shot hold for `queueEntries`.
    private var entriesHoldArmed = false
    private var entriesWaiters: [CheckedContinuation<Void, Never>] = []
    private(set) var heldEntriesReads = 0

    func holdNextSessionRead() { sessionHoldArmed = true }
    func releaseSessionReads() {
        let waiters = sessionWaiters
        sessionWaiters = []
        for waiter in waiters { waiter.resume() }
    }
    func holdNextEntriesRead() { entriesHoldArmed = true }
    func releaseEntriesReads() {
        let waiters = entriesWaiters
        entriesWaiters = []
        for waiter in waiters { waiter.resume() }
    }

    func script(failures: [ContractFailure]) { self.failures = failures }
    /// Makes every `setVolume` send wait until `releaseVolumeSends()`, as a slow Go core would.
    func holdVolumeSends() { holdsVolume = true }
    func releaseVolumeSends() {
        holdsVolume = false
        let waiters = volumeWaiters
        volumeWaiters = []
        for waiter in waiters { waiter.resume() }
    }
    func script(collectionTracks: [String: [String]]) { self.collectionTracks = collectionTracks }
    func script(pollsUntilEngine: Int) { self.pollsUntilEngine = pollsUntilEngine }
    func script(goOrder: [String]?) { self.goOrder = goOrder }
    func script(existing: PlaybackSessionState?, entries: [QueueEntryRef]) {
        self.existing = existing
        self.entries = entries
        if let existing { state = existing }
    }
    func script(currentEntryID: String?, volume: Double?) {
        state.currentEntryID = currentEntryID
        state.volume = volume
        bump()
    }
    func script(outputID: String?, durationSeconds: Double?) {
        state.outputID = outputID
        state.durationSeconds = durationSeconds
        bump()
    }
    func script(phase: PlaybackPhase, shuffle: Bool? = nil, repeatMode: QueueLoopMode? = nil) {
        state.phase = phase
        if let shuffle { state.shuffle = shuffle }
        if let repeatMode { state.repeatMode = repeatMode }
        bump()
    }

    private func bump() { state.revision = String((Int(state.revision) ?? 0) + 1) }
    private func failIfScripted() throws {
        if !failures.isEmpty { throw failures.removeFirst() }
    }

    func hostDeviceID() async throws -> String {
        calls.append("hostDeviceID")
        return deviceID
    }

    func createSession(targetDeviceID: String) async throws -> PlaybackSessionState {
        calls.append("createSession:\(targetDeviceID)")
        try failIfScripted()
        state.engineAttached = pollsUntilEngine == 0
        return state
    }

    func session(id: String) async throws -> PlaybackSessionState {
        calls.append("session:\(id)")
        if pollsUntilEngine > 0 {
            pollsUntilEngine -= 1
            if pollsUntilEngine == 0 { state.engineAttached = true }
        }
        if sessionHoldArmed {
            sessionHoldArmed = false
            heldSessionReads += 1
            let captured = state
            await withCheckedContinuation { sessionWaiters.append($0) }
            return captured
        }
        return state
    }

    func hostSession() async throws -> PlaybackSessionState? {
        calls.append("hostSession")
        return existing
    }

    func replaceQueue(sessionID: String, expectedRevision: String, source: PlaybackSource, startIndex: Int) async throws {
        let trackIDs: [String]
        switch source {
        case .tracks(let ids): trackIDs = ids
        case .collection(let collection): trackIDs = collectionTracks[collection.id] ?? []
        }
        calls.append("replaceQueue:\(trackIDs.joined(separator: ","))@\(startIndex)")
        try failIfScripted()
        sources.append(source)
        queueRequests.append((trackIDs, startIndex, expectedRevision))
        let order = goOrder ?? trackIDs
        entries = order.enumerated().map { QueueEntryRef(entryID: "e\($0.offset)", trackID: $0.element) }
        state.queueRevision = String((Int(state.queueRevision) ?? 0) + 1)
        bump()
    }

    func send(_ control: PlaybackControl, sessionID: String, expectedRevision: String, idempotencyKey: String) async throws {
        calls.append("send:\(control.label)")
        sends.append((control, expectedRevision, idempotencyKey))
        if case .setVolume = control, holdsVolume {
            heldVolumeSends += 1
            await withCheckedContinuation { volumeWaiters.append($0) }
        }
        try failIfScripted()
        if case .setVolume(let level) = control { state.volume = level }
        bump()
    }

    func setPolicy(sessionID: String, expectedRevision: String, shuffle: Bool?, repeatMode: QueueLoopMode?) async throws {
        calls.append("setPolicy")
        policies.append((shuffle, repeatMode, expectedRevision))
        try failIfScripted()
        if let shuffle { state.shuffle = shuffle }
        if let repeatMode { state.repeatMode = repeatMode }
        bump()
    }

    func queueEntries(sessionID: String) async throws -> [QueueEntryRef] {
        calls.append("queueEntries")
        if entriesHoldArmed {
            entriesHoldArmed = false
            heldEntriesReads += 1
            let captured = entries
            await withCheckedContinuation { entriesWaiters.append($0) }
            return captured
        }
        return entries
    }
}

extension PlaybackControl {
    var label: String {
        switch self {
        case .play: "play"
        case .pause: "pause"
        case .stop: "stop"
        case .toggle: "toggle"
        case .next: "next"
        case .previous: "previous"
        case .jump(let entryID): "jump:\(entryID)"
        case .seek(let seconds): "seek:\(seconds)"
        case .setVolume(let volume): "setVolume:\(volume)"
        }
    }
}

/// Stands in for the library lookups that turn an album or playlist of the Mac into a contract collection.
final class FakeCollectionResolver: CollectionResolving, @unchecked Sendable {
    var answers: [String: PlaybackCollection] = [:]
    var failure: (any Error)?
    private(set) var asked: [String] = []

    func collection(for ref: CollectionRef, firstTrackID: String?) async throws -> PlaybackCollection? {
        asked.append(ref.key)
        if let failure { throw failure }
        return answers[ref.key]
    }
}

private func item(_ id: String) -> QueueItem {
    QueueItem(id: id, type: "local", path: "/music/\(id).flac", title: "Title \(id)", artist: "Artist", album: "Album", artworkId: "art-\(id)")
}

/// Polls a main-actor condition; the stores react to events asynchronously.
@MainActor private func waitUntil(_ description: String = "", _ condition: @MainActor () -> Bool) async {
    for _ in 0..<400 where !condition() { try? await Task.sleep(for: .milliseconds(5)) }
    #expect(condition(), "timed out waiting for \(description)")
}

/// Waits until the fake has a `setVolume` send suspended in flight.
private func waitForHeldVolumeSend(_ api: FakePlaybackAPI) async {
    for _ in 0..<400 {
        if await api.heldVolumeSends > 0 { return }
        try? await Task.sleep(for: .milliseconds(5))
    }
    #expect(await api.heldVolumeSends > 0, "timed out waiting for a volume send in flight")
}

/// A flag a test's callback sets on the main actor.
private final class Flag: @unchecked Sendable {
    var isSet = false
}

@MainActor
private struct Harness {
    let store: PlayerStore
    let api: FakePlaybackAPI
    let events: AsyncStream<PlaybackEvent>.Continuation
    var errors: ErrorLog
    var keyCounter: KeyCounter
    var resolver: FakeCollectionResolver

    final class ErrorLog: @unchecked Sendable { var messages: [String] = [] }
    final class KeyCounter: @unchecked Sendable {
        private var value = 0
        func next() -> String { value += 1; return "key-\(value)" }
    }

    /// `clock` stands in for the host clock (`uxm_read_clock`); `trackDuration` is the library's length of every track.
    init(clock: ClockSample? = nil, nowNanos: Int64 = 0, trackDuration: Double? = nil) {
        let errors = ErrorLog()
        let keys = KeyCounter()
        let store = PlayerStore(itemResolver: { id in
            var resolved = item(id)
            resolved.duration = trackDuration
            return resolved
        }, idempotencyKey: { keys.next() }, engineWait: .milliseconds(500), enginePoll: .milliseconds(2),
                                clock: { clock }, nowNanos: { nowNanos })
        store.errorReporter = { errors.messages.append($0) }
        store.volumeSaver = { _ in }
        let resolver = FakeCollectionResolver()
        store.collectionResolver = resolver
        let api = FakePlaybackAPI()
        var continuation: AsyncStream<PlaybackEvent>.Continuation!
        let stream = AsyncStream<PlaybackEvent> { continuation = $0 }
        store.connect(api: api, events: stream)
        self.store = store
        self.api = api
        self.events = continuation
        self.errors = errors
        self.keyCounter = keys
        self.resolver = resolver
    }
}

@MainActor
struct PlayerStorePlayFromListTests {
    @Test func creatingTheSessionTargetsTheHostDeviceThenReplacesTheQueueAndPlays() async {
        let h = Harness()
        h.store.play(songIDs: ["a", "b", "c"], startIndex: 1)
        await h.store.settle()
        let calls = await h.api.calls
        let names = calls.filter { !$0.hasPrefix("queueEntries") }
        #expect(names.starts(with: ["hostDeviceID", "createSession:dev", "session:s1", "replaceQueue:a,b,c@1", "session:s1", "send:play"]))
        let request = await h.api.queueRequests.first
        #expect(request?.start == 1)
        #expect(request?.ids == ["a", "b", "c"])
    }

    @Test func commandsCarryTheFreshSessionRevisionAndAFreshIdempotencyKey() async {
        let h = Harness()
        h.store.play(songIDs: ["a", "b"], startIndex: 0)
        await h.store.settle()
        h.store.next()
        await h.store.settle()
        let sends = await h.api.sends
        let state = await h.api.state
        #expect(sends.count == 2)
        #expect(sends[0].key != sends[1].key)
        // The revision sent is the one the core reported just before the call, not a Swift-side counter.
        #expect(sends[1].revision == String((Int(state.revision) ?? 0) - 1))
    }

    @Test func theSecondPlayReusesTheSession() async {
        let h = Harness()
        h.store.play(songIDs: ["a"], startIndex: 0)
        await h.store.settle()
        h.store.play(songIDs: ["b", "c"], startIndex: 0)
        await h.store.settle()
        let calls = await h.api.calls
        #expect(calls.filter { $0.hasPrefix("createSession") }.count == 1)
        #expect(calls.filter { $0.hasPrefix("replaceQueue") }.count == 2)
    }

    @Test func waitsForTheHostEngineToClaimTheSessionBeforeQueueing() async {
        let h = Harness()
        await h.api.script(pollsUntilEngine: 3)
        h.store.play(songIDs: ["a"], startIndex: 0)
        await h.store.settle()
        let calls = await h.api.calls
        let firstReplace = calls.firstIndex { $0.hasPrefix("replaceQueue") }
        let polls = calls.prefix(upTo: firstReplace ?? calls.count).filter { $0.hasPrefix("session:") }.count
        #expect(polls >= 3)
        #expect(firstReplace != nil)
    }

    @Test func anEngineThatNeverAttachesIsReportedAndNothingIsQueued() async {
        let h = Harness()
        await h.api.script(pollsUntilEngine: 100_000)
        h.store.play(songIDs: ["a"], startIndex: 0)
        await h.store.settle()
        #expect(!h.errors.messages.isEmpty)
        let calls = await h.api.calls
        #expect(!calls.contains { $0.hasPrefix("replaceQueue") })
    }

    @Test func anEmptyListDoesNothing() async {
        let h = Harness()
        h.store.play(songIDs: [], startIndex: 0)
        await h.store.settle()
        #expect(await h.api.calls.isEmpty)
    }

    @Test func theQueueKeepsExactlyTheOrderGoReturns() async {
        let h = Harness()
        await h.api.script(goOrder: ["c", "a", "b"])
        h.store.play(songIDs: ["a", "b", "c"], startIndex: 0)
        await h.store.settle()
        #expect(h.store.queue?.items.map(\.id) == ["c", "a", "b"])
        #expect(h.store.rows.map(\.item.id) == ["c", "a", "b"])
    }
}

@MainActor
struct PlayerStoreControlTests {
    private func started() async -> Harness {
        let h = Harness()
        h.store.play(songIDs: ["a", "b", "c"], startIndex: 0)
        await h.store.settle()
        return h
    }

    @Test func playPauseAlwaysAsksGoToToggle() async {
        let h = await started()
        h.store.requestPlayPause()
        await h.store.settle()
        #expect((await h.api.sends).last?.control == .toggle)
        // Even while nothing plays and a queue exists, there is no Swift-side "jump to queue.index".
        let calls = await h.api.calls
        #expect(!calls.contains { $0.hasPrefix("send:jump") })
    }

    @Test func playPauseWithoutASessionStillOnlySendsToggle() async {
        let h = Harness()
        h.store.requestPlayPause()
        await h.store.settle()
        let sends = await h.api.sends.map(\.control)
        #expect(sends == [.toggle])
    }

    @Test func nextAndPreviousAreCommands() async {
        let h = await started()
        h.store.next()
        h.store.previous()
        await h.store.settle()
        let sends = await h.api.sends.map(\.control)
        #expect(sends.suffix(2) == [.next, .previous])
    }

    @Test func jumpUsesTheEntryIDOfTheRow() async {
        let h = await started()
        h.store.jump(to: 2)
        await h.store.settle()
        #expect((await h.api.sends).last?.control == .jump(entryID: "e2"))
    }

    @Test func jumpOutsideTheQueueIsIgnored() async {
        let h = await started()
        let before = await h.api.sends.count
        h.store.jump(to: 9)
        await h.store.settle()
        #expect(await h.api.sends.count == before)
    }

    @Test func shuffleSendsTheTargetTheUserChoseWithoutNegatingAnything() async {
        let h = await started()
        h.store.setShuffle(true)
        await h.store.settle()
        h.store.setShuffle(true)
        await h.store.settle()
        let policies = await h.api.policies
        #expect(policies.map(\.shuffle) == [true, true])
        #expect(policies.allSatisfy { $0.repeatMode == nil })
        #expect(h.store.isShuffled)
    }

    @Test func repeatButtonCyclesOffAllOneOffLikeTheWebUI() async {
        let h = await started()
        h.store.cycleLoopMode()
        await h.store.settle()
        #expect((await h.api.policies).last?.repeatMode == .all)
        #expect(h.store.loopMode == .all)
        h.store.cycleLoopMode()
        await h.store.settle()
        #expect((await h.api.policies).last?.repeatMode == .one)
        #expect(h.store.loopMode == .one)
        h.store.cycleLoopMode()
        await h.store.settle()
        #expect((await h.api.policies).last?.repeatMode == .off)
        #expect(h.store.loopMode == .off)
    }

    @Test func repeatSendsTheChosenMode() async {
        let h = await started()
        h.store.setRepeat(.one)
        await h.store.settle()
        let policies = await h.api.policies
        #expect(policies.last?.repeatMode == .one)
        #expect(policies.last?.shuffle == nil)
        #expect(h.store.loopMode == .one)
    }

    @Test func seekIsACommandInSeconds() async {
        let h = await started()
        h.store.seek(to: 30.5)
        await h.store.settle()
        #expect((await h.api.sends).last?.control == .seek(seconds: 30.5))
    }

    @Test func volumeIsACommandAndTheLatestValueWins() async {
        let h = await started()
        h.store.setVolume(0.2, commit: false)
        h.store.setVolume(0.5, commit: false)
        h.store.setVolume(0.9, commit: true)
        await h.store.settle()
        let volumes = await h.api.sends.compactMap { send -> Double? in
            if case .setVolume(let value) = send.control { return value }
            return nil
        }
        #expect(volumes.last == 0.9)
        #expect(volumes.count <= 3)
        #expect(h.store.volume == 0.9)
    }

    @Test func volumeIsClampedBeforeItIsSent() async {
        let h = await started()
        h.store.setVolume(3, commit: false)
        await h.store.settle()
        #expect((await h.api.sends).last?.control == .setVolume(1))
    }

    @Test func aRevisionConflictIsRetriedOnceWithAFreshRevisionAndTheSameKey() async {
        let h = await started()
        await h.api.script(failures: [ContractFailure(code: "revision_conflict", message: "stale", retryable: true, currentRevision: "99")])
        h.store.next()
        await h.store.settle()
        let sends = await h.api.sends
        let nexts = sends.filter { $0.control == .next }
        #expect(nexts.count == 2)
        #expect(nexts[0].key == nexts[1].key)
        #expect(h.errors.messages.isEmpty)
    }

    @Test func aVolumeRevisionMismatchIsRetriedAndShowsNoToast() async {
        let h = await started()
        await h.api.script(failures: [ContractFailure(code: "precondition_failed", message: "revision mismatch", retryable: false, reason: "revision_mismatch")])
        h.store.setVolume(0.4, commit: true)
        await h.store.settle()
        let volumes = await h.api.sends.compactMap { send -> Double? in
            if case .setVolume(let value) = send.control { return value }
            return nil
        }
        let state = await h.api.state
        #expect(volumes == [0.4, 0.4])
        #expect(state.volume == 0.4)
        #expect(h.store.volume == 0.4)
        #expect(h.errors.messages.isEmpty)
        #expect(h.store.lastError == nil)
    }

    @Test func aServerReportDuringAVolumeSendDoesNotMoveTheSlider() async {
        let h = await started()
        let transitioned = Flag()
        h.store.onTransitioned = { transitioned.isSet = true }
        await h.api.holdVolumeSends()
        h.store.setVolume(0.8, commit: true)
        await waitForHeldVolumeSend(h.api)
        // Go reports an older level while the user's value is still on its way.
        await h.api.script(currentEntryID: nil, volume: 0.3)
        h.events.yield(.transitioned(sessionID: "s1", entryID: "e0", reason: "volume"))
        await waitUntil("transition re-read") { transitioned.isSet }
        #expect(h.store.volume == 0.8)

        await h.api.releaseVolumeSends()
        await h.store.settle()
        #expect(h.store.volume == 0.8)

        // Once the send has completed, Go's own level is adopted again.
        transitioned.isSet = false
        await h.api.script(currentEntryID: nil, volume: 0.5)
        h.events.yield(.transitioned(sessionID: "s1", entryID: "e0", reason: "volume"))
        await waitUntil("second transition re-read") { transitioned.isSet }
        #expect(h.store.volume == 0.5)
    }

    @Test func aPreconditionFailureForAnotherReasonIsNotRetried() async {
        let h = await started()
        await h.api.script(failures: [ContractFailure(code: "precondition_failed", message: "closed", retryable: false, reason: "session_closed")])
        h.store.next()
        await h.store.settle()
        let nexts = (await h.api.sends).filter { $0.control == .next }
        #expect(nexts.count == 1)
        #expect(h.errors.messages == ["closed"])
    }

    @Test func aFailureIsReportedWithGosMessage() async {
        let h = await started()
        await h.api.script(failures: [ContractFailure(code: "permission_denied", message: "not allowed", retryable: false)])
        h.store.next()
        await h.store.settle()
        #expect(h.errors.messages == ["not allowed"])
        #expect(h.store.lastError == "not allowed")
    }
}

@MainActor
struct PlayerStoreEventTests {
    private func started() async -> Harness {
        let h = Harness()
        h.store.play(songIDs: ["a", "b", "c"], startIndex: 0)
        await h.store.settle()
        return h
    }

    @Test func aTransitionMakesTheEntryCurrent() async {
        let h = await started()
        h.events.yield(.transitioned(sessionID: "s1", entryID: "e1", reason: "play"))
        await waitUntil("current item") { h.store.currentItem?.id == "b" }
        #expect(h.store.queue?.index == 1)
    }

    @Test func goAdvancingAtTheEndOfATrackIsFollowedNotDecided() async {
        let h = await started()
        h.events.yield(.transitioned(sessionID: "s1", entryID: "e0", reason: "play"))
        await waitUntil("first track") { h.store.currentItem?.id == "a" }
        let sendsBefore = await h.api.sends.count
        h.events.yield(.transitioned(sessionID: "s1", entryID: "e1", reason: "ended"))
        await waitUntil("next track") { h.store.currentItem?.id == "b" }
        #expect(await h.api.sends.count == sendsBefore)
    }

    @Test func aTransitionRefreshesThePhaseAndPolicyFromTheSession() async {
        let h = await started()
        await h.api.script(phase: .playing, shuffle: true, repeatMode: .all)
        h.events.yield(.transitioned(sessionID: "s1", entryID: "e0", reason: "play"))
        await waitUntil("playing") { h.store.isPlaying }
        #expect(h.store.isShuffled)
        #expect(h.store.loopMode == .all)
        await h.api.script(phase: .paused)
        h.events.yield(.transitioned(sessionID: "s1", entryID: "e0", reason: "pause"))
        await waitUntil("paused") { h.store.isPaused && !h.store.isPlaying }
    }

    @Test func aQueueChangeReloadsTheEntries() async {
        let h = await started()
        await h.api.script(goOrder: ["b", "a"])
        // The fake only reorders on replace; a second replace stands in for an external edit.
        h.store.play(songIDs: ["a", "b"], startIndex: 0)
        await h.store.settle()
        h.events.yield(.queueChanged(sessionID: "s1", queueRevision: "9", totalEntries: 2))
        await waitUntil("reloaded queue") { h.store.queue?.items.map(\.id) == ["b", "a"] }
    }

    @Test func aResyncRefetchesEverything() async {
        let h = await started()
        await h.api.script(phase: .playing)
        h.events.yield(.resync)
        await waitUntil("playing after resync") { h.store.isPlaying }
    }

    @Test func eventsForAnotherSessionAreIgnored() async {
        let h = await started()
        h.events.yield(.transitioned(sessionID: "other", entryID: "e2", reason: "play"))
        h.events.yield(.transitioned(sessionID: "s1", entryID: "e1", reason: "play"))
        await waitUntil("own session") { h.store.currentItem?.id == "b" }
    }

    @Test func rebuildingItemsPicksUpALibraryThatLoadedLate() async {
        var titles: [String: String] = [:]
        let store = PlayerStore(itemResolver: { id in
            QueueItem(id: id, type: "local", path: "", title: titles[id] ?? id, artist: "", album: "", artworkId: "")
        }, idempotencyKey: { UUID().uuidString }, engineWait: .milliseconds(200), enginePoll: .milliseconds(2))
        store.volumeSaver = { _ in }
        let api = FakePlaybackAPI()
        store.connect(api: api, events: AsyncStream { _ in })
        store.play(songIDs: ["a"], startIndex: 0)
        await store.settle()
        #expect(store.queue?.items.first?.title == "a")
        titles["a"] = "Real title"
        store.rebuildQueueItems()
        #expect(store.queue?.items.first?.title == "Real title")
    }
}

@MainActor
struct PlayerStoreCollectionTests {
    @Test func anAlbumIsPlayedFromItsCollectionSoGosShufflePreferenceApplies() async {
        let h = Harness()
        h.resolver.answers["Abbey"] = PlaybackCollection(kind: .album, id: "alb1", revision: "7")
        await h.api.script(collectionTracks: ["alb1": ["a", "b", "c"]])
        h.store.play(songIDs: ["a", "b", "c"], startIndex: 1, collection: CollectionRef(kind: .album, key: "Abbey"))
        await h.store.settle()
        let sources = await h.api.sources
        #expect(sources == [.collection(PlaybackCollection(kind: .album, id: "alb1", revision: "7"))])
        #expect((await h.api.queueRequests).first?.start == 1)
    }

    @Test func aPlaylistIsPlayedFromItsCollection() async {
        let h = Harness()
        h.resolver.answers["Mix"] = PlaybackCollection(kind: .playlist, id: "pl1", revision: "2")
        await h.api.script(collectionTracks: ["pl1": ["a"]])
        h.store.play(songIDs: ["a"], startIndex: 0, collection: CollectionRef(kind: .playlist, key: "Mix"))
        await h.store.settle()
        #expect((await h.api.sources).first == .collection(PlaybackCollection(kind: .playlist, id: "pl1", revision: "2")))
    }

    @Test func aCollectionGoDoesNotKnowFallsBackToTheListedTracks() async {
        let h = Harness()
        h.store.play(songIDs: ["a", "b"], startIndex: 1, collection: CollectionRef(kind: .album, key: "Unknown"))
        await h.store.settle()
        #expect((await h.api.sources).first == .tracks(["a", "b"]))
        #expect(h.errors.messages.isEmpty)
    }

    @Test func aFailingLookupStillPlaysTheListedTracks() async {
        let h = Harness()
        h.resolver.failure = ContractFailure(code: "internal_error", message: "boom", retryable: false)
        h.store.play(songIDs: ["a"], startIndex: 0, collection: CollectionRef(kind: .album, key: "X"))
        await h.store.settle()
        #expect((await h.api.sources).first == .tracks(["a"]))
    }

    @Test func playingASongListSendsInlineTracks() async {
        let h = Harness()
        h.store.play(songIDs: ["a", "b"], startIndex: 0)
        await h.store.settle()
        #expect((await h.api.sources).first == .tracks(["a", "b"]))
        #expect(h.resolver.asked.isEmpty)
    }
}

@MainActor
struct PlayerStoreRestoreTests {
    private func existing(current: String?) -> (PlaybackSessionState, [QueueEntryRef]) {
        var state = PlaybackSessionState(sessionID: "s1", revision: "5", phase: .playing, queueRevision: "2", shuffle: true, repeatMode: .all, engineAttached: true)
        state.currentEntryID = current
        state.volume = 0.3
        return (state, [QueueEntryRef(entryID: "e2", trackID: "c"), QueueEntryRef(entryID: "e0", trackID: "a"), QueueEntryRef(entryID: "e1", trackID: "b")])
    }

    @Test func theCurrentTrackAndQueueShowAfterReconnectWithoutWaitingForATransition() async {
        let h = Harness()
        let (state, entries) = existing(current: "e0")
        await h.api.script(existing: state, entries: entries)
        await h.store.restoreSession()
        #expect(h.store.currentItem?.id == "a")
        #expect(h.store.isPlaying)
        #expect(h.store.isShuffled)
        #expect(h.store.volume == 0.3)
    }

    @Test func theRestoredQueueIsInGosPlayOrder() async {
        let h = Harness()
        let (state, entries) = existing(current: "e0")
        await h.api.script(existing: state, entries: entries)
        await h.store.restoreSession()
        #expect(h.store.rows.map(\.item.id) == ["c", "a", "b"])
        #expect(h.store.queue?.index == 1)
    }

    @Test func noExistingSessionLeavesTheStoreEmpty() async {
        let h = Harness()
        await h.store.restoreSession()
        #expect(h.store.queue == nil)
        #expect(!(await h.api.calls.contains { $0.hasPrefix("createSession") }))
    }

    @Test func aSessionWithNothingCurrentShowsNoCurrentTrack() async {
        let h = Harness()
        let (state, entries) = existing(current: nil)
        await h.api.script(existing: state, entries: entries)
        await h.store.restoreSession()
        #expect(h.store.currentItem == nil)
        #expect(h.store.rows.count == 3)
    }

    @Test func theSessionsCurrentEntryFollowsEveryRefreshWithoutAnEvent() async {
        let h = Harness()
        h.store.play(songIDs: ["a", "b", "c"], startIndex: 0)
        await h.store.settle()
        await h.api.script(currentEntryID: "e2", volume: nil)
        h.store.next()
        await h.store.settle()
        #expect(h.store.currentItem?.id == "c")
    }

    @Test func theMasterVolumeFollowsTheSession() async {
        let h = Harness()
        h.store.play(songIDs: ["a"], startIndex: 0)
        await h.store.settle()
        await h.api.script(currentEntryID: nil, volume: 0.65)
        h.store.next()
        await h.store.settle()
        #expect(h.store.volume == 0.65)
    }

    /// F121: a restore runs behind the controls already queued, so it cannot adopt over a session they
    /// are moving to (nor publish the old session's entries over theirs).
    @Test func restoreSessionWaitsForQueuedControls() async {
        let h = Harness()
        h.store.play(songIDs: ["a"], startIndex: 0)
        await h.store.settle()
        await h.api.holdVolumeSends()
        h.store.setVolume(0.5, commit: false)
        await waitForHeldVolumeSend(h.api)
        let restore = Task { await h.store.restoreSession() }
        try? await Task.sleep(for: .milliseconds(100))
        #expect(!(await h.api.calls.contains("hostSession")))
        await h.api.releaseVolumeSends()
        await restore.value
        #expect(await h.api.calls.contains("hostSession"))
    }

    /// F117: a session read that returns after another session was adopted describes the old one; the
    /// refresh must drop it instead of replacing the newer session.
    @Test func aRefreshThatReturnsAfterANewerSessionWasAdoptedIsDropped() async {
        let h = Harness()
        h.store.play(songIDs: ["a", "b", "c"], startIndex: 0)
        await h.store.settle()
        await h.api.script(phase: .paused)
        await h.api.holdNextSessionRead()
        h.events.yield(.resync)
        for _ in 0..<400 where await h.api.heldSessionReads == 0 { try? await Task.sleep(for: .milliseconds(5)) }
        #expect(await h.api.heldSessionReads == 1)
        var other = PlaybackSessionState(sessionID: "s2", revision: "5", phase: .playing, queueRevision: "2",
                                         shuffle: false, repeatMode: .off, engineAttached: true)
        other.currentEntryID = "e0"
        other.volume = 0.3
        await h.api.script(existing: other, entries: [QueueEntryRef(entryID: "e0", trackID: "a")])
        await h.store.restoreSession()
        #expect(h.store.currentPlay?.sessionID == "s2")
        await h.api.releaseSessionReads()
        try? await Task.sleep(for: .milliseconds(100))
        #expect(h.store.currentPlay?.sessionID == "s2")
        #expect(h.store.isPlaying)
        #expect(!h.store.isPaused)
    }

    /// F118: two entries reloads of one session finishing out of order keep the newer answer.
    @Test func anEntriesReloadThatFinishesAfterANewerOneIsDropped() async {
        let h = Harness()
        h.store.play(songIDs: ["a", "b", "c"], startIndex: 0)
        await h.store.settle()
        #expect(h.store.rows.map(\.item.id) == ["a", "b", "c"])
        await h.api.holdNextEntriesRead()
        h.events.yield(.queueChanged(sessionID: "s1", queueRevision: "9", totalEntries: 3))
        for _ in 0..<400 where await h.api.heldEntriesReads == 0 { try? await Task.sleep(for: .milliseconds(5)) }
        #expect(await h.api.heldEntriesReads == 1)
        let (state, _) = existing(current: "e1")
        await h.api.script(existing: state, entries: [QueueEntryRef(entryID: "e1", trackID: "b"), QueueEntryRef(entryID: "e0", trackID: "a")])
        await h.store.restoreSession()
        #expect(h.store.rows.map(\.item.id) == ["b", "a"])
        await h.api.releaseEntriesReads()
        try? await Task.sleep(for: .milliseconds(100))
        #expect(h.store.rows.map(\.item.id) == ["b", "a"])
    }
}

@MainActor
struct PlayerStoreTimingTests {
    private func started(_ h: Harness) async {
        h.store.play(songIDs: ["a"], startIndex: 0)
        await h.store.settle()
    }

    private func sample(position: Double = 10, rate: Double = 1) -> ClockSample {
        ClockSample(position: position, rate: rate, generation: 3, observedAtUnixNanos: 1_000_000_000)
    }

    @Test func theTrackLengthIsTheAnchorsDuration() async {
        let h = Harness(clock: sample(), nowNanos: 1_000_000_000, trackDuration: 999)
        await h.api.script(outputID: "hostAudio", durationSeconds: 240)
        await started(h)
        #expect(h.store.timing().duration == 240)
    }

    @Test func aNullAnchorDurationFallsBackToTheTracksOwnLength() async {
        let h = Harness(clock: sample(), nowNanos: 1_000_000_000, trackDuration: 200)
        await h.api.script(currentEntryID: "e0", volume: nil)
        await h.api.script(outputID: nil, durationSeconds: nil)
        await started(h)
        #expect(h.store.timing().duration == 200)
    }

    @Test func noLengthFromEitherSourceReadsZero() async {
        let h = Harness(clock: sample(), nowNanos: 1_000_000_000)
        await h.api.script(outputID: nil, durationSeconds: nil)
        await started(h)
        #expect(h.store.timing().duration == 0)
    }

    @Test func thePositionIsTheHostClocksAdvancedByTheTimeSinceItWasObserved() async {
        let h = Harness(clock: sample(position: 10, rate: 1), nowNanos: 3_500_000_000)
        await h.api.script(outputID: nil, durationSeconds: 240)
        await started(h)
        #expect(h.store.timing().position == 12.5)
    }

    @Test func withoutAPublishedClockThereIsNoPosition() async {
        let h = Harness(clock: nil)
        await h.api.script(outputID: nil, durationSeconds: 240)
        await started(h)
        #expect(h.store.timing().position == 0)
    }

    @Test func theOutputIsWhatTheSessionReports() async {
        let h = Harness()
        await h.api.script(outputID: "hostAudio", durationSeconds: nil)
        await started(h)
        #expect(h.store.outputID == "hostAudio")
        await h.api.script(outputID: nil, durationSeconds: nil)
        h.events.yield(.transitioned(sessionID: "s1", entryID: "e0", reason: "output"))
        await waitUntil("output cleared") { h.store.outputID == nil }
    }

    @Test func aTransitionWithTheSameEntryRereadsTheSessionOnceAndNothingPolls() async throws {
        let h = Harness()
        await started(h)
        let readsBefore = await h.api.calls.filter { $0 == "session:s1" }.count
        let revisionBefore = h.store.timelineRevision
        await h.api.script(phase: .paused)
        h.events.yield(.transitioned(sessionID: "s1", entryID: "e0", reason: "pause"))
        await waitUntil("paused") { h.store.isPaused }
        #expect(h.store.timelineRevision != revisionBefore)
        let readsAfterEvent = await h.api.calls.filter { $0 == "session:s1" }.count
        #expect(readsAfterEvent == readsBefore + 1)
        try await Task.sleep(for: .milliseconds(600))
        #expect(await h.api.calls.filter { $0 == "session:s1" }.count == readsAfterEvent)
    }

    @Test func aSeekTransitionRefreshesTheAnchorsLength() async {
        let h = Harness()
        await started(h)
        await h.api.script(outputID: nil, durationSeconds: 123)
        h.events.yield(.transitioned(sessionID: "s1", entryID: "e0", reason: "seek"))
        await waitUntil("length from the new anchor") { h.store.timing().duration == 123 }
    }

    @Test func everyTransitionTellsTheEmbedAfterTheSessionWasReReadEvenForTheSameEntry() async {
        let h = Harness()
        await started(h)
        var seen: [Bool] = []
        h.store.onTransitioned = { seen.append(h.store.isPlaying) }
        await h.api.script(phase: .playing)
        h.events.yield(.transitioned(sessionID: "s1", entryID: "e0", reason: "ended"))
        await waitUntil("callback") { seen.count == 1 }
        #expect(seen == [true])
        h.events.yield(.transitioned(sessionID: "other", entryID: "e0", reason: "ended"))
        try? await Task.sleep(for: .milliseconds(60))
        #expect(seen.count == 1)
    }
}

@MainActor
struct OutputsChangedTests {
    @Test func anOutputsChangeIsPassedOnToTheDeviceList() async {
        let h = Harness()
        var seen = 0
        h.store.onOutputsChanged = { seen += 1 }
        h.events.yield(.outputsChanged)
        for _ in 0..<400 where seen == 0 { try? await Task.sleep(for: .milliseconds(5)) }
        #expect(seen == 1)
    }

    @Test func aResyncAlsoRefreshesTheDeviceList() async {
        let h = Harness()
        var seen = 0
        h.store.onOutputsChanged = { seen += 1 }
        h.events.yield(.resync)
        for _ in 0..<400 where seen == 0 { try? await Task.sleep(for: .milliseconds(5)) }
        #expect(seen == 1)
    }

    /// N-11: when Go moves to idle/stopped with no current entry and the store adopts via resync,
    /// the stale `currentEntryID` must be cleared.
    @Test func resyncToStoppedWithNoCurrentEntryClearsCurrentEntry() async {
        let h = Harness()
        h.store.play(songIDs: ["a", "b"], startIndex: 0)
        await h.store.settle()
        await h.api.script(currentEntryID: "e0", volume: nil)
        await h.api.script(phase: .playing)
        h.events.yield(.resync)
        for _ in 0..<400 where h.store.currentPlay == nil { try? await Task.sleep(for: .milliseconds(5)) }
        #expect(h.store.currentPlay?.entryID == "e0")

        await h.api.script(currentEntryID: nil, volume: nil)
        await h.api.script(phase: .stopped)
        h.events.yield(.resync)
        for _ in 0..<400 where h.store.isPlaying { try? await Task.sleep(for: .milliseconds(5)) }
        #expect(h.store.currentPlay == nil)
        #expect(h.store.currentItem == nil)
    }
}

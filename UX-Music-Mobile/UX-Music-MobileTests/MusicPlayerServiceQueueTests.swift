import AVFoundation
import XCTest
@testable import UX_Music_Mobile

/// Covers `MusicPlayerService`'s queue/shuffle/repeat surface using songs whose `path` does not
/// exist on disk — `loadAndPlay`/`loadActive` no-op cleanly on a missing file (see
/// `MusicPlayerService.loadAndPlay`'s `FileManager.default.fileExists` guard), so `play(_:newQueue:)`
/// exercises the queue bookkeeping without needing a real audio file or engine playback.
@MainActor
final class MusicPlayerServiceQueueTests: XCTestCase {
    private func song(_ id: String) -> Song {
        Song(id: id, path: "/nonexistent/\(id).m4a", title: id)
    }

    private func songs(_ ids: [String]) -> [Song] {
        ids.map(song)
    }

    // MARK: - Position timer

    func testFreshServiceHasNoRunningPositionTimer() {
        XCTAssertFalse(MusicPlayerService().isPositionTimerRunningForTesting)
    }

    func testPositionTimerRunsOnlyWhilePlaying() {
        let player = MusicPlayerService()
        player.beginExternalPlayback(song: song("a"), durationSeconds: 100)
        XCTAssertTrue(player.isPositionTimerRunningForTesting)
        player.setExternalPlaybackIsPlaying(false)
        XCTAssertFalse(player.isPositionTimerRunningForTesting)
        player.setExternalPlaybackIsPlaying(true)
        XCTAssertTrue(player.isPositionTimerRunningForTesting)
    }

    func testExternalPausePublishesNowPlayingAsPaused() async throws {
        let player = MusicPlayerService()
        player.beginExternalPlayback(song: song("a"), durationSeconds: 100)
        player.setExternalPlaybackIsPlaying(false)
        try await Task.sleep(nanoseconds: 100_000_000)
        XCTAssertFalse(player.isPositionTimerRunningForTesting)
        XCTAssertEqual(player.lastNowPlayingPublicationIsPlayingForTesting, false)
    }

    // MARK: - The player asks the sequencer; it decides nothing itself

    func testAFreshPlayerHasNothingQueuedAndRepeatOff() {
        let player = MusicPlayerService()
        XCTAssertTrue(player.playbackItems.isEmpty)
        XCTAssertNil(player.currentEntryId)
        XCTAssertEqual(player.repeatMode, .off)
        XCTAssertFalse(player.isShuffleEnabled)
    }

    func testBeginPlaysTheSequencersCurrentItem() async {
        let player = MusicPlayerService()
        let sequencer = StubSequencer(items: songs(["A", "B", "C"]), current: 1)
        await player.begin(sequencer)
        XCTAssertEqual(player.currentSong?.id, "B")
        XCTAssertEqual(player.currentEntryId, "B")
        XCTAssertEqual(player.playbackItems.map(\.id), ["A", "B", "C"])
    }

    func testNextAndPreviousForwardTheActionAndFollowTheAnswer() async {
        let player = MusicPlayerService()
        let sequencer = StubSequencer(items: songs(["A", "B", "C"]), current: 0)
        await player.begin(sequencer)

        await player.next()
        XCTAssertEqual(sequencer.actions, [.next])
        XCTAssertEqual(player.currentSong?.id, "B")

        await player.previous()
        XCTAssertEqual(sequencer.actions, [.next, .previous])
        XCTAssertEqual(player.currentSong?.id, "A")
    }

    func testPreviousAsksTheSequencerWhichBackActionToTakeAtTheCurrentPosition() async {
        let player = MusicPlayerService()
        let sequencer = StubSequencer(items: songs(["A", "B", "C"]), current: 1)
        sequencer.backAction = .restart
        await player.begin(sequencer)

        await player.previous()

        XCTAssertEqual(sequencer.actions, [.restart])
        XCTAssertEqual(sequencer.backActionPositions, [player.positionSeconds])
        XCTAssertEqual(player.currentSong?.id, "B", "restart stays on the same song")
        XCTAssertEqual(sequencer.finishes.map(\.reason), [.userSkip])
    }

    func testAdoptingASequencerKeepsTheCurrentSongAndSwapsTheQueue() async {
        let player = MusicPlayerService()
        await player.begin(StubSequencer(items: songs(["A", "B", "C"]), current: 1))
        let revised = StubSequencer(items: songs(["A", "B", "X", "C"]), current: 1)

        let adopted = player.adopt(revised)

        XCTAssertTrue(adopted)
        XCTAssertEqual(player.currentEntryId, "B")
        XCTAssertEqual(player.playbackItems.map(\.id), ["A", "B", "X", "C"])
        XCTAssertTrue(revised.actions.isEmpty, "adopting must not ask the new sequencer to play anything")
    }

    func testAdoptingASequencerOnAnotherItemIsRefused() async {
        let player = MusicPlayerService()
        await player.begin(StubSequencer(items: songs(["A", "B", "C"]), current: 1))

        let adopted = player.adopt(StubSequencer(items: songs(["A", "B", "C"]), current: 2))

        XCTAssertFalse(adopted)
        XCTAssertEqual(player.currentEntryId, "B")
    }

    func testAStopAnswerLeavesTheCurrentSongInPlace() async {
        let player = MusicPlayerService()
        let sequencer = StubSequencer(items: songs(["A", "B"]), current: 1)
        sequencer.stopAtEnd = true
        await player.begin(sequencer)
        await player.next()
        XCTAssertEqual(player.currentSong?.id, "B")
        XCTAssertFalse(player.isPlaying)
    }

    func testRepeatAndShuffleAreForwardedAsExplicitActions() async {
        let player = MusicPlayerService()
        let sequencer = StubSequencer(items: songs(["A", "B"]), current: 0)
        await player.begin(sequencer)

        await player.setRepeatMode(.one)
        await player.toggleShuffle()

        XCTAssertEqual(sequencer.actions, [.setRepeat(.one), .toggleShuffle])
        XCTAssertEqual(player.repeatMode, .one)
        XCTAssertTrue(player.isShuffleEnabled)
    }

    func testPlayQueueItemSelectsByEntryId() async {
        let player = MusicPlayerService()
        let sequencer = StubSequencer(items: songs(["A", "B", "C"]), current: 0)
        await player.begin(sequencer)
        await player.playQueueItem(entryId: "C")
        XCTAssertEqual(sequencer.actions, [.select(entryId: "C")])
        XCTAssertEqual(player.currentSong?.id, "C")
    }

    func testARefusedActionKeepsTheCurrentSongAndReportsTheError() async {
        let player = MusicPlayerService()
        let sequencer = StubSequencer(items: songs(["A", "B"]), current: 0)
        sequencer.failure = .actionUnavailable
        await player.begin(sequencer)
        await player.next()
        XCTAssertEqual(player.currentSong?.id, "A")
        XCTAssertEqual(player.sequenceError as? PlaybackSequenceError, .actionUnavailable)
    }

    func testSkippingRecordsAUserSkipFinishForTheItemLeft() async {
        let player = MusicPlayerService()
        let sequencer = StubSequencer(items: songs(["A", "B"]), current: 0)
        await player.begin(sequencer)
        await player.next()
        XCTAssertEqual(sequencer.finishes.map(\.itemId), ["A"])
        XCTAssertEqual(sequencer.finishes.map(\.reason), [.userSkip])
    }

    func testPlayingSingleSongNeedsNoQueue() async {
        let player = MusicPlayerService()
        await player.playSingle(song("solo"))
        XCTAssertEqual(player.playbackItems.map(\.id), ["solo"])
        XCTAssertEqual(player.currentSong?.id, "solo")
    }

    func testStopClearsTheSequence() async {
        let player = MusicPlayerService()
        await player.begin(StubSequencer(items: songs(["A", "B"]), current: 0))
        player.stop()
        XCTAssertTrue(player.playbackItems.isEmpty)
        XCTAssertNil(player.currentSong)
    }

    // MARK: - Gain comes from the item, as given

    func testTheItemsGainDbIsAppliedAsGivenAndTheSwitchTurnsItOff() async {
        let player = MusicPlayerService()
        var quiet = PlaybackSequenceItem(id: "q", song: song("q"), gainDb: 6)
        quiet.gainDb = 6
        let loud = PlaybackSequenceItem(id: "l", song: song("l"), gainDb: -6)
        let sequencer = StubSequencer(rows: [quiet, loud], current: 0)
        await player.begin(sequencer)
        XCTAssertEqual(player.normalisationGainDecibelsForTesting, 6, accuracy: 0.001)

        await player.next()
        XCTAssertEqual(player.normalisationGainDecibelsForTesting, -6, accuracy: 0.001)

        player.normaliseEnabled = false
        XCTAssertEqual(player.normalisationGainDecibelsForTesting, 0, accuracy: 0.001)
        player.normaliseEnabled = true
        XCTAssertEqual(player.normalisationGainDecibelsForTesting, -6, accuracy: 0.001)
    }

    func testAnItemWithoutGainPlaysAtZeroDecibels() async {
        let player = MusicPlayerService()
        await player.begin(StubSequencer(items: songs(["A"]), current: 0))
        XCTAssertEqual(player.normalisationGainDecibelsForTesting, 0, accuracy: 0.001)
    }

    // MARK: - localFileResolver

    /// Writes a trivial-but-real file so `AVAudioFile(forReading:)` inside `loadAndPlay` can at
    /// least attempt to open it — the resolver contract only promises a *readable path*, not a
    /// decodable one, so `loadAndPlay` may still bail out after that point. What this covers is
    /// the part before that: the resolver gets invoked, and its returned path is written back
    /// into `currentSong`/the queue entry.
    private func makeTempFile(_ id: String) -> URL {
        let url = FileManager.default.temporaryDirectory.appendingPathComponent("\(id)-\(UUID().uuidString).m4a")
        FileManager.default.createFile(atPath: url.path, contents: Data([0, 1, 2, 3]))
        return url
    }

    func testNextInvokesResolverAndRewritesCurrentSongPathWhenFileIsMissing() async {
        let player = MusicPlayerService()
        let queue = songs(["A", "B"])
        await player.begin(StubSequencer(items: queue, current: 0))

        let resolvedURL = makeTempFile("B")
        var resolverCalls: [String] = []
        player.localFileResolver = { song in
            resolverCalls.append(song.id)
            var resolved = song
            resolved.path = resolvedURL.path
            return resolved
        }

        await player.next()

        XCTAssertEqual(resolverCalls, ["B"])
        XCTAssertEqual(player.currentSong?.id, "B")
        XCTAssertEqual(player.currentSong?.path, resolvedURL.path)
        XCTAssertEqual(player.playbackItems.first { $0.id == "B" }?.song.path, resolvedURL.path)

        try? FileManager.default.removeItem(at: resolvedURL)
    }

    func testNextLeavesPathUnchangedWhenResolverReturnsNil() async {
        let player = MusicPlayerService()
        let queue = songs(["A", "B"])
        await player.begin(StubSequencer(items: queue, current: 0))

        player.localFileResolver = { _ in nil }

        await player.next()

        XCTAssertEqual(player.currentSong?.id, "B")
        XCTAssertEqual(player.currentSong?.path, "/nonexistent/B.m4a")
    }

    func testNextSkipsResolverWhenFileAlreadyExists() async {
        let player = MusicPlayerService()
        let existingURL = makeTempFile("B")
        let queue = [song("A"), Song(id: "B", path: existingURL.path, title: "B")]
        await player.begin(StubSequencer(items: queue, current: 0))

        var resolverCalled = false
        player.localFileResolver = { _ in
            resolverCalled = true
            return nil
        }

        await player.next() // advances to B, whose path already exists on disk

        XCTAssertFalse(resolverCalled)
        XCTAssertEqual(player.currentSong?.id, "B")
        XCTAssertEqual(player.currentSong?.path, existingURL.path)

        try? FileManager.default.removeItem(at: existingURL)
    }

    // MARK: - Failed loads settle into a stopped state

    /// Writes a real, decodable WAV (2 s of silence) so `loadAndPlay` can open it, wire the
    /// graph and set `currentAudioFile`/`durationSeconds` — exactly the state a failed
    /// subsequent load must not leave behind under the new song.
    private func makePlayableWavFile() throws -> URL {
        let url = FileManager.default.temporaryDirectory
            .appendingPathComponent("playable-\(UUID().uuidString).wav")
        let format = AVAudioFormat(standardFormatWithSampleRate: 44_100, channels: 1)!
        let file = try AVAudioFile(forWriting: url, settings: format.settings)
        let buffer = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: 88_200)!
        buffer.frameLength = 88_200
        try file.write(from: buffer)
        return url
    }

    func testFailedLoadAfterSuccessfulLoadSettlesStopped() async throws {
        let wavURL = try makePlayableWavFile()
        defer { try? FileManager.default.removeItem(at: wavURL) }

        let player = MusicPlayerService()
        await player.playSingle(Song(id: "good", path: wavURL.path, title: "good"))
        XCTAssertTrue(player.hasActiveLocalAudioFileForTesting)
        XCTAssertGreaterThan(player.durationSeconds, 0)

        await player.playSingle(song("missing"))

        XCTAssertEqual(player.currentSong?.id, "missing")
        XCTAssertFalse(player.isPlaying)
        XCTAssertFalse(player.hasActiveLocalAudioFileForTesting)
        XCTAssertEqual(player.durationSeconds, 0)
        XCTAssertEqual(player.lastNowPlayingPublicationIsPlayingForTesting, false)
    }

    // MARK: - Remote togglePlayPauseCommand & deinit cleanup (M-16)

    func testRemoteTogglePlayPauseCommandReturnsSuccessWhenSongLoadedWithoutAudioFile() {
        let player = MusicPlayerService()
        player.load(StubSequencer(items: songs(["A"]), current: 0))
        XCTAssertEqual(player.handleRemoteTogglePlayPauseCommand(), .success)
    }

    func testDeinitInvalidatesPositionTimerAndRemovesNotificationObservers() {
        final class WeakBox {
            weak var value: AnyObject?
            init(_ value: AnyObject) { self.value = value }
        }

        weak var timer: Timer?
        var weakObservers: [WeakBox] = []
        autoreleasepool {
            let player = MusicPlayerService()
            player.beginExternalPlayback(song: song("a"), durationSeconds: 100)
            timer = player.positionTimerForTesting
            weakObservers = player.notificationObserversForTesting.map(WeakBox.init)
            XCTAssertNotNil(timer)
            XCTAssertTrue(timer?.isValid == true)
            XCTAssertFalse(weakObservers.isEmpty)
        }

        XCTAssertFalse(timer?.isValid == true)
        for box in weakObservers {
            XCTAssertNil(box.value)
        }
    }
}

/// A sequencer that records what the player asks and answers from a fixed list. It orders nothing
/// beyond "the next row", which is all the player-level tests need.
@MainActor
final class StubSequencer: PlaybackSequencing {
    struct Finish: Equatable { var itemId: String; var reason: PlaybackFinishReason }

    private var rows: [PlaybackSequenceItem]
    private var index: Int
    private(set) var actions: [PlaybackSequenceAction] = []
    private(set) var finishes: [Finish] = []
    private var repeatChoice: PlaybackRepeatMode = .off
    private var shuffled = false
    var failure: PlaybackSequenceError?
    var stopAtEnd = false
    /// What `previousAction` answers, and the positions it was asked about.
    var backAction: PlaybackSequenceAction = .previous
    private(set) var backActionPositions: [Double] = []

    func previousAction(positionSeconds: Double) -> PlaybackSequenceAction {
        backActionPositions.append(positionSeconds)
        return backAction
    }

    init(items songs: [Song], current: Int) {
        rows = songs.map { PlaybackSequenceItem(id: $0.id, song: $0, gainDb: nil) }
        index = current
    }

    init(rows: [PlaybackSequenceItem], current: Int) {
        self.rows = rows
        index = current
    }

    var items: [PlaybackSequenceItem] { rows }
    var currentItem: PlaybackSequenceItem? { rows.indices.contains(index) ? rows[index] : nil }
    var repeatMode: PlaybackRepeatMode { repeatChoice }
    var isShuffled: Bool { shuffled }

    func apply(_ action: PlaybackSequenceAction) throws -> PlaybackSequenceStep {
        if let failure { throw failure }
        actions.append(action)
        switch action {
        case .next:
            if stopAtEnd, index == rows.count - 1 { return PlaybackSequenceStep(effect: .stop, item: currentItem) }
            index = min(index + 1, rows.count - 1)
            return PlaybackSequenceStep(effect: .play, item: currentItem)
        case .previous:
            index = max(index - 1, 0)
            return PlaybackSequenceStep(effect: .play, item: currentItem)
        case .restart:
            return PlaybackSequenceStep(effect: .play, item: currentItem)
        case .select(let entryId):
            index = rows.firstIndex { $0.id == entryId } ?? index
            return PlaybackSequenceStep(effect: .play, item: currentItem)
        case .setRepeat(let mode):
            repeatChoice = mode
            return PlaybackSequenceStep(effect: .retain, item: currentItem)
        case .toggleShuffle:
            shuffled.toggle()
            return PlaybackSequenceStep(effect: .retain, item: currentItem)
        default:
            return PlaybackSequenceStep(effect: .retain, item: currentItem)
        }
    }

    func replaceSong(_ song: Song) {
        if let found = rows.firstIndex(where: { $0.song.id == song.id }) { rows[found].song = song }
    }

    func recordFinish(of item: PlaybackSequenceItem, reason: PlaybackFinishReason, elapsedSeconds: Double) {
        finishes.append(Finish(itemId: item.id, reason: reason))
    }
}

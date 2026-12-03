import MediaPlayer
import XCTest
@testable import UX_Music_Mobile

final class WatchPlaybackLogicTests: XCTestCase {

    // MARK: - WatchQueueNavigation

    func testNextIndexWrapsToStart() {
        XCTAssertEqual(WatchQueueNavigation.nextIndex(current: 2, count: 3), 0)
    }

    func testNextIndexAdvancesByOne() {
        XCTAssertEqual(WatchQueueNavigation.nextIndex(current: 0, count: 3), 1)
    }

    func testNextIndexIsZeroForEmptyQueue() {
        XCTAssertEqual(WatchQueueNavigation.nextIndex(current: 0, count: 0), 0)
    }

    func testPreviousIndexWrapsToEnd() {
        XCTAssertEqual(WatchQueueNavigation.previousIndex(current: 0, count: 3), 2)
    }

    func testPreviousIndexGoesBackByOne() {
        XCTAssertEqual(WatchQueueNavigation.previousIndex(current: 2, count: 3), 1)
    }

    func testPreviousIndexIsZeroForEmptyQueue() {
        XCTAssertEqual(WatchQueueNavigation.previousIndex(current: 0, count: 0), 0)
    }

    func testShouldRestartOnPreviousIsFalseNearStart() {
        XCTAssertFalse(WatchQueueNavigation.shouldRestartOnPrevious(position: 1))
    }

    func testShouldRestartOnPreviousIsTrueAfterThreshold() {
        XCTAssertTrue(WatchQueueNavigation.shouldRestartOnPrevious(position: 4))
    }

    func testShouldRestartOnPreviousRespectsCustomThreshold() {
        XCTAssertFalse(WatchQueueNavigation.shouldRestartOnPrevious(position: 4, threshold: 5))
    }

    // MARK: - WatchSeekLogic

    func testClampedPositionClampsBelowZero() {
        XCTAssertEqual(WatchSeekLogic.clampedPosition(-10, duration: 120), 0)
    }

    func testClampedPositionClampsAboveDuration() {
        XCTAssertEqual(WatchSeekLogic.clampedPosition(200, duration: 120), 120)
    }

    func testClampedPositionPassesThroughValueInRange() {
        XCTAssertEqual(WatchSeekLogic.clampedPosition(45, duration: 120), 45)
    }

    func testClampedPositionIsZeroForNonPositiveDuration() {
        XCTAssertEqual(WatchSeekLogic.clampedPosition(50, duration: 0), 0)
    }

    // MARK: - WatchNowPlayingInfoBuilder

    private func sampleSong() -> WatchTransferMeta {
        WatchTransferMeta(id: "1", title: "Song", artist: "Artist", album: "Album", duration: 123.4, fileType: "m4a")
    }

    func testBuildInfoReturnsEmptyDictionaryWhenNoSong() {
        XCTAssertTrue(WatchNowPlayingInfoBuilder.buildInfo(for: nil, isPlaying: false, position: 0).isEmpty)
    }

    func testBuildInfoContainsExpectedFields() {
        let info = WatchNowPlayingInfoBuilder.buildInfo(for: sampleSong(), isPlaying: true, position: 12.5)
        XCTAssertEqual(info[MPMediaItemPropertyTitle] as? String, "Song")
        XCTAssertEqual(info[MPMediaItemPropertyArtist] as? String, "Artist")
        XCTAssertEqual(info[MPMediaItemPropertyAlbumTitle] as? String, "Album")
        XCTAssertEqual(info[MPMediaItemPropertyPlaybackDuration] as? Double, 123.4)
        XCTAssertEqual(info[MPNowPlayingInfoPropertyElapsedPlaybackTime] as? Double, 12.5)
        XCTAssertEqual(info[MPNowPlayingInfoPropertyPlaybackRate] as? Double, 1.0)
    }

    func testBuildInfoPlaybackRateIsZeroWhenPaused() {
        let info = WatchNowPlayingInfoBuilder.buildInfo(for: sampleSong(), isPlaying: false, position: 0)
        XCTAssertEqual(info[MPNowPlayingInfoPropertyPlaybackRate] as? Double, 0.0)
    }

    // MARK: - WatchRepeatMode

    func testRepeatModeCyclesOffToAllToOneToOff() {
        XCTAssertEqual(WatchRepeatMode.off.next(), .all)
        XCTAssertEqual(WatchRepeatMode.all.next(), .one)
        XCTAssertEqual(WatchRepeatMode.one.next(), .off)
    }

    // MARK: - WatchQueueNavigation.autoAdvance

    func testAutoAdvanceStopsAtEndWhenRepeatOff() {
        XCTAssertEqual(WatchQueueNavigation.autoAdvance(current: 2, count: 3, repeatMode: .off), .stop)
    }

    func testAutoAdvanceMovesToNextWhenRepeatOffAndNotAtEnd() {
        XCTAssertEqual(WatchQueueNavigation.autoAdvance(current: 0, count: 3, repeatMode: .off), .index(1))
    }

    func testAutoAdvanceWrapsWhenRepeatAll() {
        XCTAssertEqual(WatchQueueNavigation.autoAdvance(current: 2, count: 3, repeatMode: .all), .index(0))
    }

    func testAutoAdvanceStaysOnSameTrackWhenRepeatOne() {
        XCTAssertEqual(WatchQueueNavigation.autoAdvance(current: 1, count: 3, repeatMode: .one), .index(1))
    }

    func testAutoAdvanceStopsForEmptyQueue() {
        XCTAssertEqual(WatchQueueNavigation.autoAdvance(current: 0, count: 0, repeatMode: .all), .stop)
    }

    // MARK: - WatchShuffleLogic

    private func makeSongs(_ ids: [String]) -> [WatchTransferMeta] {
        ids.map { WatchTransferMeta(id: $0, title: $0, artist: "A", album: "Al", duration: 100, fileType: "m4a") }
    }

    func testApplyShuffleReordersAndMovesCurrentToFront() {
        let queue = makeSongs(["A", "B", "C", "D"])
        // permutation: D, B, A, C
        let result = WatchShuffleLogic.applyShuffle(queue: queue, shuffledIndices: [3, 1, 0, 2], currentId: "C")
        XCTAssertEqual(result.map(\.id), ["C", "D", "B", "A"])
    }

    func testApplyShuffleReturnsUnchangedQueueWhenIndicesMismatch() {
        let queue = makeSongs(["A", "B"])
        let result = WatchShuffleLogic.applyShuffle(queue: queue, shuffledIndices: [0], currentId: "A")
        XCTAssertEqual(result.map(\.id), ["A", "B"])
    }

    func testApplyShuffleReturnsShuffledOrderWhenNoCurrentId() {
        let queue = makeSongs(["A", "B", "C"])
        let result = WatchShuffleLogic.applyShuffle(queue: queue, shuffledIndices: [2, 0, 1], currentId: nil)
        XCTAssertEqual(result.map(\.id), ["C", "A", "B"])
    }

    func testApplyShuffleReturnsUnchangedQueueWhenIndicesContainDuplicates() {
        let queue = makeSongs(["A", "B", "C"])
        let result = WatchShuffleLogic.applyShuffle(queue: queue, shuffledIndices: [0, 0, 1], currentId: "B")
        XCTAssertEqual(result.map(\.id), ["A", "B", "C"])
    }

    func testApplyShuffleReturnsUnchangedQueueWhenIndicesContainOutOfBounds() {
        let queue = makeSongs(["A", "B", "C"])
        let result = WatchShuffleLogic.applyShuffle(queue: queue, shuffledIndices: [0, 1, 3], currentId: "A")
        XCTAssertEqual(result.map(\.id), ["A", "B", "C"])
    }

    func testApplyShuffleReturnsUnchangedQueueWhenIndicesContainNegative() {
        let queue = makeSongs(["A", "B", "C"])
        let result = WatchShuffleLogic.applyShuffle(queue: queue, shuffledIndices: [-1, 0, 1], currentId: "A")
        XCTAssertEqual(result.map(\.id), ["A", "B", "C"])
    }

    // MARK: - WatchResumeLogic

    func testResolveSongsPreservesOrderAndDropsMissing() {
        let library = makeSongs(["A", "B", "C"])
        let resolved = WatchResumeLogic.resolveSongs(ids: ["C", "X", "A"], librarySongs: library)
        XCTAssertEqual(resolved.map(\.id), ["C", "A"])
    }

    func testResumeIndexFindsMatchingSong() {
        let queue = makeSongs(["A", "B", "C"])
        XCTAssertEqual(WatchResumeLogic.resumeIndex(songId: "B", queue: queue), 1)
    }

    func testResumeIndexIsNilWhenSongMissing() {
        let queue = makeSongs(["A", "B"])
        XCTAssertNil(WatchResumeLogic.resumeIndex(songId: "Z", queue: queue))
    }

    func testResumeStateRoundTripsThroughJSON() throws {
        let state = WatchPlaybackResumeState(
            songId: "B",
            position: 42.5,
            queueSongIds: ["A", "B", "C"],
            originalQueueSongIds: ["A", "B", "C"],
            currentIndex: 1,
            repeatMode: .all,
            isShuffled: true
        )
        let data = try JSONEncoder().encode(state)
        let decoded = try JSONDecoder().decode(WatchPlaybackResumeState.self, from: data)
        XCTAssertEqual(decoded, state)
    }

    func testFinitePositionReplacesNonFiniteValuesWithZeroAndEncodesResumeState() throws {
        XCTAssertEqual(WatchResumeLogic.finitePosition(.nan), 0)
        XCTAssertEqual(WatchResumeLogic.finitePosition(.infinity), 0)
        XCTAssertEqual(WatchResumeLogic.finitePosition(-.infinity), 0)
        XCTAssertEqual(WatchResumeLogic.finitePosition(-12.5), 0)
        XCTAssertEqual(WatchResumeLogic.finitePosition(18.25), 18.25)

        let state = WatchPlaybackResumeState(
            songId: "A",
            position: WatchResumeLogic.finitePosition(.nan),
            queueSongIds: ["A"],
            originalQueueSongIds: ["A"],
            currentIndex: 0,
            repeatMode: .off,
            isShuffled: false
        )
        let data = try JSONEncoder().encode(state)
        let decoded = try JSONDecoder().decode(WatchPlaybackResumeState.self, from: data)
        XCTAssertEqual(decoded.position, 0)
    }

    // MARK: - WatchAlbumGrouping

    private func makeAlbumSong(_ id: String, album: String) -> WatchTransferMeta {
        WatchTransferMeta(id: id, title: id, artist: "A", album: album, duration: 100, fileType: "m4a")
    }

    func testAlbumsGroupsSongsByAlbumPreservingTrackOrder() {
        let songs = [
            makeAlbumSong("1", album: "Beta"),
            makeAlbumSong("2", album: "Alpha"),
            makeAlbumSong("3", album: "Beta"),
            makeAlbumSong("4", album: "Alpha")
        ]
        let albums = WatchAlbumGrouping.albums(from: songs)
        XCTAssertEqual(albums.map(\.album), ["Alpha", "Beta"])
        XCTAssertEqual(albums[0].songs.map(\.id), ["2", "4"])
        XCTAssertEqual(albums[1].songs.map(\.id), ["1", "3"])
    }

    func testAlbumsUsesUnknownAlbumForBlankAlbumField() {
        let songs = [WatchTransferMeta(id: "1", title: "T", artist: "A", album: "", duration: 10, fileType: "m4a")]
        let albums = WatchAlbumGrouping.albums(from: songs)
        XCTAssertEqual(albums.map(\.album), ["Unknown Album"])
    }

    func testAlbumsReturnsEmptyForEmptySongs() {
        XCTAssertEqual(WatchAlbumGrouping.albums(from: []), [])
    }

    func testAlbumArtworkSongIsFirstSongInAlbum() {
        let songs = [makeAlbumSong("1", album: "Alpha"), makeAlbumSong("2", album: "Alpha")]
        let albums = WatchAlbumGrouping.albums(from: songs)
        XCTAssertEqual(albums[0].artworkSong?.id, "1")
    }

    // MARK: - WatchAlbumGrouping — within-album sort by track/disc number
    //
    // On-device transcoding (`WatchTransferBridge.performTransfer`) used to send songs to the Watch
    // in transcode-completion order, not the order they were enqueued in — short songs finish first,
    // so an album's tracks could arrive scrambled. `WatchTransferMeta` now carries optional
    // trackNumber/discNumber, and each album bucket sorts by (discNumber, trackNumber), falling back
    // to arrival order when a song has no number so old transfers (predating this fix) still display
    // sensibly.

    private func makeTrackSong(_ id: String, album: String, track: Int? = nil, disc: Int? = nil) -> WatchTransferMeta {
        var meta = WatchTransferMeta(id: id, title: id, artist: "A", album: album, duration: 100, fileType: "m4a")
        meta.trackNumber = track
        meta.discNumber = disc
        return meta
    }

    func testAlbumsSortsShuffledArrivalByTrackNumber() {
        let songs = [
            makeTrackSong("3", album: "Alpha", track: 3),
            makeTrackSong("1", album: "Alpha", track: 1),
            makeTrackSong("2", album: "Alpha", track: 2)
        ]
        let albums = WatchAlbumGrouping.albums(from: songs)
        XCTAssertEqual(albums[0].songs.map(\.id), ["1", "2", "3"])
    }

    func testAlbumsPreservesArrivalOrderWhenNoTrackNumbers() {
        let songs = [
            makeTrackSong("3", album: "Alpha"),
            makeTrackSong("1", album: "Alpha"),
            makeTrackSong("2", album: "Alpha")
        ]
        let albums = WatchAlbumGrouping.albums(from: songs)
        XCTAssertEqual(albums[0].songs.map(\.id), ["3", "1", "2"])
    }

    func testAlbumsSortsNumberedSongsBeforeUnnumberedOnesWhichKeepArrivalOrder() {
        let songs = [
            makeTrackSong("unnumbered-a", album: "Alpha"),
            makeTrackSong("2", album: "Alpha", track: 2),
            makeTrackSong("unnumbered-b", album: "Alpha"),
            makeTrackSong("1", album: "Alpha", track: 1)
        ]
        let albums = WatchAlbumGrouping.albums(from: songs)
        XCTAssertEqual(albums[0].songs.map(\.id), ["1", "2", "unnumbered-a", "unnumbered-b"])
    }

    func testAlbumsSortsDiscTwoTrackOneAfterDiscOneTrackNine() {
        let songs = [
            makeTrackSong("d2t1", album: "Alpha", track: 1, disc: 2),
            makeTrackSong("d1t9", album: "Alpha", track: 9, disc: 1)
        ]
        let albums = WatchAlbumGrouping.albums(from: songs)
        XCTAssertEqual(albums[0].songs.map(\.id), ["d1t9", "d2t1"])
    }

    // MARK: - WatchAlbumGrouping.songsSortedByAlbum
    //
    // Flattens the flat "Songs" list into album order (mirroring the iOS default,
    // `Song.libraryFlatDisplayOrderAscending`, minus the disc/track fields `WatchTransferMeta`
    // does not carry) so consecutive same-album rows actually form runs for
    // `AlbumGrouping.positions(forAlbumKeys:)` to detect — see `WatchSongListView.songList(_:)`.

    func testSongsSortedByAlbumGroupsAlbumsAlphabeticallyPreservingTrackOrder() {
        let songs = [
            makeAlbumSong("1", album: "Beta"),
            makeAlbumSong("2", album: "Alpha"),
            makeAlbumSong("3", album: "Beta"),
            makeAlbumSong("4", album: "Alpha"),
        ]
        let sorted = WatchAlbumGrouping.songsSortedByAlbum(songs)
        XCTAssertEqual(sorted.map(\.id), ["2", "4", "1", "3"])
    }

    func testSongsSortedByAlbumReturnsEmptyForEmptySongs() {
        XCTAssertEqual(WatchAlbumGrouping.songsSortedByAlbum([]), [])
    }

    /// Ties the two new pure entry points together: once the flat list is in album order, the
    /// connector run-detection actually finds runs.
    func testSongsSortedByAlbumFormsConsecutiveRunsForAlbumGroupPositions() {
        let songs = [
            makeAlbumSong("1", album: "Beta"),
            makeAlbumSong("2", album: "Alpha"),
            makeAlbumSong("3", album: "Beta"),
        ]
        let sorted = WatchAlbumGrouping.songsSortedByAlbum(songs)
        let positions = AlbumGrouping.positions(forAlbumKeys: sorted.map(\.displayAlbum))
        XCTAssertEqual(positions, [.single, .first, .last])
    }

    // MARK: - WatchFlatSongOrder
    //
    // `WatchLocalLibrary` caches this once per actual change to `songs` (see its `setSongs(_:)`)
    // instead of `WatchSongListView.songList` recomputing `songsSortedByAlbum` +
    // `positions(forAlbumKeys:)` inline in the view body, which reran on every body evaluation
    // (including ones with no library change) — see `progress/watch-ui-redesign.md`.

    func testFlatSongOrderComputedMatchesSeparatelyCalledFunctions() {
        let songs = [
            makeAlbumSong("1", album: "Beta"),
            makeAlbumSong("2", album: "Alpha"),
            makeAlbumSong("3", album: "Beta"),
            makeAlbumSong("4", album: "Alpha"),
        ]
        let order = WatchFlatSongOrder.computed(from: songs)
        let expectedSongs = WatchAlbumGrouping.songsSortedByAlbum(songs)
        let expectedPositions = AlbumGrouping.positions(forAlbumKeys: expectedSongs.map(\.displayAlbum))
        XCTAssertEqual(order.songs.map(\.id), expectedSongs.map(\.id))
        XCTAssertEqual(order.groupPositions, expectedPositions)
    }

    /// The two arrays are consumed together by index (`WatchSongListView.songList`), so they must
    /// always have equal counts -- an off-by-one here would crash a row lookup, not just look wrong.
    func testFlatSongOrderSongsAndGroupPositionsHaveEqualCount() {
        let songs = [
            makeAlbumSong("1", album: "Beta"),
            makeAlbumSong("2", album: "Alpha"),
            makeAlbumSong("3", album: "Beta"),
        ]
        let order = WatchFlatSongOrder.computed(from: songs)
        XCTAssertEqual(order.songs.count, order.groupPositions.count)
    }

    func testFlatSongOrderEmptyIsComputedFromEmptySongs() {
        XCTAssertEqual(WatchFlatSongOrder.empty, WatchFlatSongOrder.computed(from: []))
    }

    func testFlatSongOrderComputedIsDeterministic() {
        let songs = [
            makeAlbumSong("1", album: "Beta"),
            makeAlbumSong("2", album: "Alpha"),
        ]
        XCTAssertEqual(WatchFlatSongOrder.computed(from: songs), WatchFlatSongOrder.computed(from: songs))
    }

    // MARK: - WatchReloadCoalescer (M-14)

    /// Suspends its work until the test releases it, so overlap can be arranged deterministically.
    @MainActor
    private final class ReloadGate {
        private var continuation: CheckedContinuation<Void, Never>?
        private(set) var runCount = 0
        private(set) var didFinish = false
        private var released = false

        func work() async {
            runCount += 1
            if !released {
                await withCheckedContinuation { continuation = $0 }
            }
            didFinish = true
        }

        var isWaiting: Bool { continuation != nil }

        func release() {
            released = true
            continuation?.resume()
            continuation = nil
        }
    }

    @MainActor
    func testReloadCoalescerOverlappingRunsExecuteWorkOnce() async {
        let coalescer = WatchReloadCoalescer()
        let gate = ReloadGate()

        let first = Task { @MainActor in
            await coalescer.run { await gate.work() }
            return gate.didFinish
        }
        while !gate.isWaiting { await Task.yield() }
        XCTAssertTrue(coalescer.isRunning)

        let second = Task { @MainActor in
            await coalescer.run { await gate.work() }
            return gate.didFinish
        }
        for _ in 0..<50 { await Task.yield() }
        XCTAssertEqual(gate.runCount, 1, "A second overlapping run must join the in-flight reload, not start one")

        gate.release()
        let firstFinished = await first.value
        let secondFinished = await second.value

        XCTAssertTrue(firstFinished, "First caller must return only after the work finished")
        XCTAssertTrue(secondFinished, "Joining caller must return only after the work finished")
        XCTAssertEqual(gate.runCount, 1)
    }

    @MainActor
    func testReloadCoalescerSequentialRunsExecuteWorkEachTime() async {
        let coalescer = WatchReloadCoalescer()
        let gate = ReloadGate()
        gate.release()

        await coalescer.run { await gate.work() }
        await coalescer.run { await gate.work() }

        XCTAssertEqual(gate.runCount, 2)
    }

    @MainActor
    func testReloadCoalescerIsNotRunningAfterCompletion() async {
        let coalescer = WatchReloadCoalescer()
        let gate = ReloadGate()
        XCTAssertFalse(coalescer.isRunning)

        let task = Task { @MainActor in
            await coalescer.run { await gate.work() }
        }
        while !gate.isWaiting { await Task.yield() }
        XCTAssertTrue(coalescer.isRunning)

        gate.release()
        await task.value
        XCTAssertFalse(coalescer.isRunning)
    }
}

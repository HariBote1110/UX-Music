import XCTest
import UXMAPITypes
@testable import UX_Music_Mobile

/// The sequencer is the seam between the player and Go's offline plan: it resolves manifest
/// entries to local songs and passes Go's gain through, but never orders anything itself.
@MainActor
final class OfflinePlanSequencerTests: XCTestCase {
    typealias Schemas = ContractSchemas

    private func song(for entry: Schemas.OfflineManifestEntry) -> Song? {
        Song(id: entry.trackId, path: "/local/\(entry.trackId).m4a", title: entry.trackId)
    }

    private func makeSequencer(
        initial: Schemas.OfflineState = OfflinePlanExecutorTests.offInitial,
        songs: @escaping (Schemas.OfflineManifestEntry) -> Song? = { _ in nil },
        store: OfflineExecutionStoring? = nil
    ) throws -> OfflinePlanSequencer {
        let executor = try OfflinePlanExecutor(
            plan: OfflinePlanExecutorTests.makePlan(initial: initial),
            entries: OfflinePlanExecutorTests.fixtureEntries(),
            transitions: OfflinePlanExecutorTests.fixtureTransitions()
        )
        return OfflinePlanSequencer(executor: executor, songProvider: songs, store: store ?? InMemoryOfflineExecutionStore())
    }

    func testItemsAreTheSongsInGoPlayOrderWithTheEntryIdAsIdentity() throws {
        let sequencer = try makeSequencer(songs: { self.song(for: $0) })
        XCTAssertEqual(sequencer.items.map(\.id), OfflinePlanFixture.manifestOrder)
        XCTAssertEqual(sequencer.items.map(\.song.id), ["trk_0", "trk_1", "trk_2", "trk_3"])
        XCTAssertEqual(sequencer.currentItem?.id, "qe_1")
    }

    func testGainDbIsPassedThroughFromTheManifestEntry() throws {
        let sequencer = try makeSequencer(songs: { self.song(for: $0) })
        XCTAssertEqual(sequencer.currentItem?.gainDb, -1.5)
    }

    func testNextReturnsTheNextItemAndAPlayEffect() throws {
        let sequencer = try makeSequencer(songs: { self.song(for: $0) })
        let step = try sequencer.apply(.next)
        XCTAssertEqual(step.effect, .play)
        XCTAssertEqual(step.item?.id, "qe_2")
        XCTAssertEqual(sequencer.currentItem?.id, "qe_2")
    }

    // MARK: previous vs restart (the plan's threshold decides, the sequencer only picks the action)

    func testPreviousWithinTheThresholdMovesToThePreviousItem() throws {
        let sequencer = try makeSequencer(songs: { self.song(for: $0) })
        for position in [0, 2.999, 3.0] {
            XCTAssertEqual(sequencer.previousAction(positionSeconds: position), .previous, "at \(position) s")
        }
    }

    func testPreviousPastTheThresholdRestartsTheCurrentItem() throws {
        let sequencer = try makeSequencer(songs: { self.song(for: $0) })
        XCTAssertEqual(sequencer.previousAction(positionSeconds: 3.001), .restart)
        XCTAssertEqual(sequencer.previousAction(positionSeconds: 120), .restart)
    }

    func testPositionsAreComparedInWholeMillisecondsSoTheBoundaryIsExact() throws {
        let sequencer = try makeSequencer(songs: { self.song(for: $0) })
        // 2999.6 ms rounds to 3000 ms (previous); 3000.6 ms rounds to 3001 ms (restart).
        XCTAssertEqual(sequencer.previousAction(positionSeconds: 2.9996), .previous)
        XCTAssertEqual(sequencer.previousAction(positionSeconds: 3.0006), .restart)
    }

    func testRestartKeepsTheSameItemAndPlaysIt() throws {
        let sequencer = try makeSequencer(songs: { self.song(for: $0) })
        sequencer.checkpoint(positionSeconds: 40)
        let step = try sequencer.apply(.restart)
        XCTAssertEqual(step.effect, .play)
        XCTAssertEqual(step.item?.id, "qe_1")
        XCTAssertEqual(sequencer.state.positionSeconds, 0)
    }

    func testPreviousFollowsTheTableRowToTheEarlierItem() throws {
        let sequencer = try makeSequencer(songs: { self.song(for: $0) })
        let step = try sequencer.apply(.previous)
        XCTAssertEqual(step.item?.id, "qe_0")
    }

    func testOtherSequencersAlwaysAnswerPreviousForTheBackButton() {
        XCTAssertEqual(IdleSequencer().previousAction(positionSeconds: 99), .previous)
        XCTAssertEqual(SingleSongSequencer(song: Song(id: "yt", path: "", title: "yt")).previousAction(positionSeconds: 99), .previous)
    }

    func testSelectPlaysTheChosenEntry() throws {
        let sequencer = try makeSequencer(songs: { self.song(for: $0) })
        let step = try sequencer.apply(.select(entryId: "qe_3"))
        XCTAssertEqual(step.effect, .play)
        XCTAssertEqual(step.item?.id, "qe_3")
    }

    func testRepeatAndShuffleAreExplicitChoicesReflectedInTheAccessors() throws {
        let sequencer = try makeSequencer(songs: { self.song(for: $0) })
        XCTAssertEqual(sequencer.repeatMode, .off)
        _ = try sequencer.apply(.setRepeat(.one))
        XCTAssertEqual(sequencer.repeatMode, .one)
        _ = try sequencer.apply(.setRepeat(.all))
        XCTAssertEqual(sequencer.repeatMode, .all)
        XCTAssertFalse(sequencer.isShuffled)
        _ = try sequencer.apply(.toggleShuffle)
        XCTAssertTrue(sequencer.isShuffled)
        XCTAssertEqual(sequencer.items.map(\.id), OfflinePlanFixture.shuffledOrder)
    }

    func testAnEntryWithoutADownloadedSongIsReportedAsMissing() throws {
        let sequencer = try makeSequencer(songs: { $0.entryId == "qe_2" ? nil : self.song(for: $0) })
        XCTAssertThrowsError(try sequencer.apply(.next)) {
            XCTAssertEqual($0 as? PlaybackSequenceError, .assetMissing(entryId: "qe_2"))
        }
    }

    func testEveryStepIsPersistedSoPlaybackResumesAfterARestart() throws {
        let store = InMemoryOfflineExecutionStore()
        let sequencer = try makeSequencer(songs: { self.song(for: $0) }, store: store)
        _ = try sequencer.apply(.next)
        sequencer.checkpoint(positionSeconds: 41)
        XCTAssertEqual(store.savedState?.entryId, "qe_2")
        XCTAssertEqual(store.savedState?.positionSeconds, 41)
    }

    func testFinishedPlaysAreJournalledWithTheEntryAndReason() throws {
        let store = InMemoryOfflineExecutionStore()
        let sequencer = try makeSequencer(songs: { self.song(for: $0) }, store: store)
        sequencer.recordFinish(of: sequencer.currentItem!, reason: .userSkip, elapsedSeconds: 7.5)
        XCTAssertEqual(store.journal.count, 1)
        XCTAssertEqual(store.journal[0].entryId, "qe_1")
        XCTAssertEqual(store.journal[0].trackId, "trk_1")
        XCTAssertEqual(store.journal[0].finishReason, .userSkip)
        XCTAssertEqual(store.journal[0].elapsedMilliseconds, 7500)
        XCTAssertEqual(store.journal[0].entryOccurrence, 0)
    }

    func testReplayingTheSameEntryIncrementsItsOccurrence() throws {
        let store = InMemoryOfflineExecutionStore()
        let sequencer = try makeSequencer(songs: { self.song(for: $0) }, store: store)
        let item = sequencer.currentItem!
        sequencer.recordFinish(of: item, reason: .ended, elapsedSeconds: 100)
        sequencer.recordFinish(of: item, reason: .ended, elapsedSeconds: 100)
        XCTAssertEqual(store.journal.map(\.entryOccurrence), [0, 1])
    }

    func testReplacingASongKeepsTheItemButUsesTheNewPath() throws {
        let sequencer = try makeSequencer(songs: { self.song(for: $0) })
        var moved = sequencer.currentItem!.song
        moved.path = "/elsewhere/trk_1.m4a"
        sequencer.replaceSong(moved)
        XCTAssertEqual(sequencer.currentItem?.song.path, "/elsewhere/trk_1.m4a")
    }

    func testIdleSequencerHasNothingToPlay() throws {
        let idle = IdleSequencer()
        XCTAssertTrue(idle.items.isEmpty)
        XCTAssertNil(idle.currentItem)
        XCTAssertEqual(try idle.apply(.next).effect, .retain)
    }

    func testSingleSongSequencerStopsAfterItEnds() throws {
        let single = SingleSongSequencer(song: Song(id: "yt", path: "", title: "yt"))
        XCTAssertEqual(single.items.map(\.id), ["yt"])
        XCTAssertEqual(try single.apply(.ended).effect, .stop)
        XCTAssertEqual(try single.apply(.next).effect, .retain)
    }
}

/// Test double for the on-disk execution store.
final class InMemoryOfflineExecutionStore: OfflineExecutionStoring {
    private(set) var savedState: ContractSchemas.OfflineState?
    private(set) var journal: [OfflinePlayRecord] = []

    func saveState(_ state: ContractSchemas.OfflineState) {
        savedState = state
    }

    func appendJournal(_ record: OfflinePlayRecord) {
        journal.append(record)
    }
}

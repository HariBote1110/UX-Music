import Testing
@testable import UX_Music

struct EmbedSessionMachineTests {
    private func info(_ songID: String = "song-a", videoID: String = "AAAAAAAAAAA", hasVideo: Bool = true) -> EmbedSessionInfo {
        EmbedSessionInfo(songId: songID, videoId: videoID, url: "http://127.0.0.1:1/embed/\(videoID)", hasVideo: hasVideo)
    }

    /// A machine with `song-a` begun and its page loaded and ready.
    private func started(hasVideo: Bool = true) -> EmbedSessionMachine {
        var machine = EmbedSessionMachine()
        _ = machine.embedQueued(songID: "song-a")
        _ = machine.beginSucceeded(info(hasVideo: hasVideo))
        _ = machine.pageMessage(.ready, pageVideoID: nil)
        return machine
    }

    @Test func nothingCountsBeforeTheNewPageIsReady() {
        var machine = EmbedSessionMachine()
        _ = machine.embedQueued(songID: "song-a")
        _ = machine.beginSucceeded(info())
        #expect(machine.pageMessage(.time(position: 99, duration: 100, state: 1), pageVideoID: nil) == [])
        #expect(machine.pageMessage(.state(0), pageVideoID: nil) == [])
        #expect(machine.pageMessage(.ready, pageVideoID: nil) == [])
        #expect(machine.pageMessage(.time(position: 1, duration: 100, state: 2), pageVideoID: nil)
                == [.report(.paused(position: 1)), .report(.position(1))])
    }

    // MARK: Begin

    @Test func queuedEmbedAsksGoToBegin() {
        var machine = EmbedSessionMachine()
        #expect(machine.embedQueued(songID: "song-a") == [.begin(songID: "song-a")])
        #expect(machine.pendingSongID == "song-a")
        #expect(machine.session == nil)
    }

    @Test func beginSuccessLoadsTheUrl() {
        var machine = EmbedSessionMachine()
        _ = machine.embedQueued(songID: "song-a")
        #expect(machine.beginSucceeded(info()) == [.load(url: "http://127.0.0.1:1/embed/AAAAAAAAAAA")])
        #expect(machine.session?.songID == "song-a")
        #expect(machine.session?.hasVideo == true)
        #expect(machine.pendingSongID == nil)
    }

    @Test func aLateBeginResultForAnEarlierSongIsIgnored() {
        var machine = EmbedSessionMachine()
        _ = machine.embedQueued(songID: "song-a")
        _ = machine.embedQueued(songID: "song-b")
        #expect(machine.beginSucceeded(info("song-a")) == [])
        #expect(machine.session == nil)
        #expect(machine.beginSucceeded(info("song-b", videoID: "BBBBBBBBBBB")) == [.load(url: "http://127.0.0.1:1/embed/BBBBBBBBBBB")])
    }

    @Test func aNewEmbedEndsTheOldSessionBeforeBeginningTheNewOne() {
        var machine = started()
        // The old page is paused as well as ended at Go: it stays loaded until the new page
        // replaces it, and an unmuted page left playing would leak its audio.
        #expect(machine.embedQueued(songID: "song-b") == [.endSession(songID: "song-a"), .script(.pause), .begin(songID: "song-b")])
        #expect(machine.session == nil)
    }

    @Test func beginFailureShowsAToast() {
        var machine = EmbedSessionMachine()
        _ = machine.embedQueued(songID: "song-a")
        #expect(machine.beginFailed(songID: "song-a", message: "not current") == [.toast("not current")])
        #expect(machine.pendingSongID == nil)
    }

    @Test func aStaleBeginFailureIsSilent() {
        var machine = EmbedSessionMachine()
        _ = machine.embedQueued(songID: "song-a")
        _ = machine.embedQueued(songID: "song-b")
        #expect(machine.beginFailed(songID: "song-a", message: "x") == [])
        #expect(machine.pendingSongID == "song-b")
    }

    // MARK: Page messages

    @Test func theFirstPlayingStateRequestsTheTapOnce() {
        var machine = started()
        #expect(machine.pageMessage(.state(-1), pageVideoID: nil) == [])
        #expect(machine.pageMessage(.state(3), pageVideoID: nil) == [])
        #expect(machine.pageMessage(.state(1), pageVideoID: nil) == [.report(.started(position: 0)), .startTap(songID: "song-a")])
        #expect(machine.pageMessage(.state(2), pageVideoID: nil) == [.report(.paused(position: 0))])
        // Playing again after a pause is reported, but the tap is requested once per session.
        #expect(machine.pageMessage(.state(1), pageVideoID: nil) == [.report(.started(position: 0))])
    }

    @Test func aPlayingStateSeenOnATimeMessageAlsoRequestsTheTap() {
        var machine = started()
        let actions = machine.pageMessage(.time(position: 0.5, duration: 200, state: 1), pageVideoID: nil)
        #expect(actions == [.report(.started(position: 0.5)), .startTap(songID: "song-a"), .report(.position(0.5))])
        // Position reports are paced: less than a second of progress is not worth another call.
        #expect(machine.pageMessage(.time(position: 0.75, duration: 200, state: 1), pageVideoID: nil) == [])
    }

    @Test func positionIsReportedOnceASecondOfProgressHasPassed() {
        var machine = started()
        _ = machine.pageMessage(.state(2), pageVideoID: nil)
        #expect(machine.pageMessage(.time(position: 5, duration: 100, state: nil), pageVideoID: nil) == [.report(.position(5))])
        #expect(machine.pageMessage(.time(position: 5.25, duration: 100, state: nil), pageVideoID: nil) == [])
        #expect(machine.pageMessage(.time(position: 6, duration: 100, state: 2), pageVideoID: nil) == [.report(.position(6))])
    }

    @Test func aSeekBackwardsIsReportedAtOnce() {
        var machine = started()
        _ = machine.pageMessage(.time(position: 50, duration: 100, state: 2), pageVideoID: nil)
        #expect(machine.pageMessage(.time(position: 10, duration: 100, state: 2), pageVideoID: nil) == [.report(.position(10))])
    }

    @Test func endedIsReportedOnceAndStopsTheTimeReports() {
        var machine = started()
        _ = machine.pageMessage(.time(position: 199.5, duration: 200, state: 2), pageVideoID: nil)
        #expect(machine.pageMessage(.state(0), pageVideoID: nil) == [.report(.ended(position: 199.5))])
        #expect(machine.pageMessage(.state(0), pageVideoID: nil) == [])
        #expect(machine.pageMessage(.time(position: 200, duration: 200, state: 0), pageVideoID: nil) == [])
    }

    @Test func errorIsReportedOnceAndStopsTheTimeReports() {
        var machine = started()
        #expect(machine.pageMessage(.error(150), pageVideoID: nil) == [.report(.failed(code: 150))])
        #expect(machine.pageMessage(.error(101), pageVideoID: nil) == [])
        #expect(machine.pageMessage(.time(position: 0, duration: 0, state: -1), pageVideoID: nil) == [])
    }

    @Test func messagesFromAnotherVideoAreIgnored() {
        var machine = started()
        #expect(machine.pageMessage(.state(1), pageVideoID: "ZZZZZZZZZZZ") == [])
        #expect(machine.pageMessage(.state(0), pageVideoID: "ZZZZZZZZZZZ") == [])
        #expect(machine.pageMessage(.state(1), pageVideoID: "AAAAAAAAAAA") == [.report(.started(position: 0)), .startTap(songID: "song-a")])
    }

    @Test func messagesWithoutASessionAreIgnored() {
        var machine = EmbedSessionMachine()
        #expect(machine.pageMessage(.state(1), pageVideoID: nil) == [])
        #expect(machine.pageMessage(.time(position: 1, duration: 2, state: 1), pageVideoID: nil) == [])
    }

    // MARK: Unmute guard

    @Test func unmutesOnlyWhenTheTapIsEstablished() {
        var machine = started()
        _ = machine.pageMessage(.state(1), pageVideoID: nil)
        #expect(machine.tapResult(songID: "song-a", established: true) == [.script(.unmute)])
        #expect(machine.session?.unmuted == true)
        #expect(machine.tapResult(songID: "song-a", established: true) == [])
    }

    @Test func neverUnmutesWhenTheTapFailed() {
        var machine = started()
        _ = machine.pageMessage(.state(1), pageVideoID: nil)
        #expect(machine.tapResult(songID: "song-a", established: false) == [])
        #expect(machine.session?.unmuted == false)
    }

    @Test func neverUnmutesForAnotherSongOrBeforeTheTapWasRequested() {
        var machine = started()
        #expect(machine.tapResult(songID: "song-a", established: true) == [])
        _ = machine.pageMessage(.state(1), pageVideoID: nil)
        #expect(machine.tapResult(songID: "song-b", established: true) == [])
        #expect(machine.session?.unmuted == false)
    }

    // MARK: Go commands

    @Test func goCommandsBecomePageScripts() {
        var machine = started()
        #expect(machine.goCommand(.init(action: "pause", value: 0, songId: "song-a")) == [.script(.pause)])
        #expect(machine.goCommand(.init(action: "play", value: 0, songId: "song-a")) == [.script(.play)])
        #expect(machine.goCommand(.init(action: "seek", value: 42.5, songId: "song-a")) == [.script(.seek(42.5))])
        #expect(machine.goCommand(.init(action: "dance", value: 0, songId: "song-a")) == [])
    }

    @Test func commandsForAnotherSongAreIgnored() {
        var machine = started()
        #expect(machine.goCommand(.init(action: "pause", value: 0, songId: "song-b")) == [])
        #expect(machine.goCommand(.init(action: "stop", value: 0, songId: "song-b")) == [])
        #expect(machine.session != nil)
    }

    @Test func stopPausesAndTearsDownWithoutCallingGoBack() {
        var machine = started()
        #expect(machine.goCommand(.init(action: "stop", value: 0, songId: "song-a")) == [.endSession(songID: "song-a"), .script(.pause), .teardown])
        #expect(machine.session == nil)
        #expect(machine.pageMessage(.time(position: 1, duration: 2, state: 1), pageVideoID: nil) == [])
    }

    // MARK: Leaving

    @Test func aLocalSongTearsTheSessionDown() {
        var machine = started()
        #expect(machine.currentItemChanged(id: "song-a", isEmbed: true) == [])
        #expect(machine.currentItemChanged(id: "song-c", isEmbed: true) == [])
        #expect(machine.session != nil)
        #expect(machine.currentItemChanged(id: "local-1", isEmbed: false) == [.endSession(songID: "song-a"), .script(.pause), .teardown])
        #expect(machine.session == nil)
    }

    @Test func aStoppedQueueTearsTheSessionDown() {
        var machine = started()
        #expect(machine.currentItemChanged(id: nil, isEmbed: false) == [.endSession(songID: "song-a"), .script(.pause), .teardown])
    }

    @Test func nothingToTearDownIsSilent() {
        var machine = EmbedSessionMachine()
        #expect(machine.currentItemChanged(id: "local-1", isEmbed: false) == [])
        #expect(machine.abandon() == [])
        #expect(machine.contentProcessTerminated() == [])
    }

    @Test func aTerminatedWebContentProcessEndsTheSessionWithAToast() {
        var machine = started()
        let actions = machine.contentProcessTerminated()
        #expect(actions.first == .endSession(songID: "song-a"))
        #expect(actions.contains(.teardown))
        #expect(actions.contains { if case .toast = $0 { true } else { false } })
        #expect(machine.session == nil)
    }

    @Test func abandoningEndsTheSessionQuietly() {
        var machine = started()
        #expect(machine.abandon() == [.endSession(songID: "song-a"), .script(.pause), .teardown])
        #expect(machine.session == nil)
    }

    // MARK: Silent tap

    @Test func muteCommandMutesThePage() {
        var machine = started()
        #expect(machine.goCommand(.init(action: "mute", value: 0, songId: "song-a")) == [.script(.mute)])
    }

    @Test func muteForAnotherSongIsIgnored() {
        var machine = started()
        #expect(machine.goCommand(.init(action: "mute", value: 0, songId: "song-b")) == [])
    }

    @Test func aMutedSessionIsNeverUnmutedAgain() {
        var machine = started()
        _ = machine.pageMessage(.state(1), pageVideoID: nil)
        _ = machine.goCommand(.init(action: "mute", value: 0, songId: "song-a"))
        #expect(machine.tapResult(songID: "song-a", established: true) == [])
        #expect(machine.session?.unmuted == false)
    }

    @Test func muteAfterUnmuteTakesTheUnmuteBack() {
        var machine = started()
        _ = machine.pageMessage(.state(1), pageVideoID: nil)
        _ = machine.tapResult(songID: "song-a", established: true)
        _ = machine.goCommand(.init(action: "mute", value: 0, songId: "song-a"))
        #expect(machine.session?.unmuted == false)
        #expect(machine.tapResult(songID: "song-a", established: true) == [])
    }

    @Test func aNewSessionMayUnmuteAfterItsOwnEstablishedTap() {
        var machine = started()
        _ = machine.goCommand(.init(action: "mute", value: 0, songId: "song-a"))
        _ = machine.embedQueued(songID: "song-b")
        _ = machine.beginSucceeded(info("song-b", videoID: "BBBBBBBBBBB"))
        _ = machine.pageMessage(.ready, pageVideoID: nil)
        _ = machine.pageMessage(.state(1), pageVideoID: nil)
        #expect(machine.tapResult(songID: "song-b", established: true) == [.script(.unmute)])
    }


    // MARK: Stop while a begin is pending, tap guards

    @Test func stopForASongWhoseBeginIsStillPendingCancelsTheBegin() {
        var machine = EmbedSessionMachine()
        _ = machine.embedQueued(songID: "song-a")
        #expect(machine.goCommand(.init(action: "stop", value: nil, songId: "song-a")) == [])
        #expect(machine.pendingSongID == nil)
        // Go's begin answer arrives after all: nothing is pending, so no page is loaded.
        #expect(machine.beginSucceeded(info()) == [])
        #expect(machine.session == nil)
    }

    @Test func otherCommandsForAPendingSongChangeNothing() {
        var machine = EmbedSessionMachine()
        _ = machine.embedQueued(songID: "song-a")
        #expect(machine.goCommand(.init(action: "pause", value: nil, songId: "song-a")) == [])
        #expect(machine.goCommand(.init(action: "stop", value: nil, songId: "song-b")) == [])
        #expect(machine.pendingSongID == "song-a")
    }

    @Test func aSeekWithoutAValueIsDropped() {
        var machine = started()
        #expect(machine.goCommand(.init(action: "seek", value: nil, songId: "song-a")) == [])
    }

    @Test func aPlayingStateAfterAnErrorDoesNotRequestTheTap() {
        var machine = started()
        #expect(machine.pageMessage(.error(150), pageVideoID: nil) == [.report(.failed(code: 150))])
        let actions = machine.pageMessage(.state(1), pageVideoID: nil)
        #expect(!actions.contains(.startTap(songID: "song-a")))
        #expect(machine.session?.tapRequested == false)
    }

    @Test func aTapResultAfterTheVideoEndedDoesNotUnmute() {
        var machine = started()
        _ = machine.pageMessage(.state(1), pageVideoID: nil)
        _ = machine.pageMessage(.state(0), pageVideoID: nil)
        #expect(machine.tapResult(songID: "song-a", established: true) == [])
        #expect(machine.session?.unmuted == false)
    }

    @Test func aTapResultAfterAnErrorDoesNotUnmute() {
        var machine = started()
        _ = machine.pageMessage(.state(1), pageVideoID: nil)
        _ = machine.pageMessage(.error(150), pageVideoID: nil)
        #expect(machine.tapResult(songID: "song-a", established: true) == [])
        #expect(machine.session?.unmuted == false)
    }

    // MARK: A new transition makes the same entry current again

    @Test func aTransitionAfterTheSessionEndedBeginsASessionForTheSameSongAgain() {
        var machine = started()
        _ = machine.pageMessage(.state(0), pageVideoID: nil)
        #expect(machine.session?.endedReported == true)
        #expect(machine.transitioned(id: "song-a", isEmbed: true, playing: true) == [.endSession(songID: "song-a"), .script(.pause), .begin(songID: "song-a")])
        #expect(machine.pendingSongID == "song-a")
        #expect(machine.session == nil)
    }

    @Test func aTransitionWhileTheSessionIsStillPlayingChangesNothing() {
        var machine = started()
        #expect(machine.transitioned(id: "song-a", isEmbed: true, playing: true) == [])
        #expect(machine.session != nil)
    }

    @Test func aTransitionThatLeavesPlaybackNotPlayingDoesNotBegin() {
        var machine = started()
        _ = machine.pageMessage(.state(0), pageVideoID: nil)
        #expect(machine.transitioned(id: "song-a", isEmbed: true, playing: false) == [])
    }

    @Test func aTransitionWhileABeginIsPendingDoesNotBeginTwice() {
        var machine = EmbedSessionMachine()
        _ = machine.embedQueued(songID: "song-a")
        #expect(machine.transitioned(id: "song-a", isEmbed: true, playing: true) == [])
    }

    @Test func aTransitionAfterGoStoppedTheSessionBeginsAgain() {
        var machine = started()
        _ = machine.goCommand(.init(action: "stop", value: 0, songId: "song-a"))
        #expect(machine.session == nil)
        #expect(machine.transitioned(id: "song-a", isEmbed: true, playing: true) == [.begin(songID: "song-a")])
    }

    @Test func aTransitionOntoALocalSongOrNothingIsNotAnEmbedBegin() {
        var machine = EmbedSessionMachine()
        #expect(machine.transitioned(id: "local-1", isEmbed: false, playing: true) == [])
        #expect(machine.transitioned(id: nil, isEmbed: false, playing: true) == [])
    }
}

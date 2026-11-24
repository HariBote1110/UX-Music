import Foundation
import Testing
@testable import UX_Music

struct RemoteSongModelTests {
    private func decode(_ literal: String) throws -> Song { try JSONDecoder().decode(Song.self, from: Data(literal.utf8)) }

    @Test func songsFromAnOlderGoDecodeWithoutTheSyncFields() throws {
        let song = try decode(#"{"id":"a","title":"A","path":"/a.flac"}"#)
        #expect(song.syncAvailability == nil)
        #expect(song.syncSourceDeviceId == nil)
        #expect(song.syncPlayCount == nil)
        #expect(!song.isRemote)
    }

    @Test func aRemoteCatalogueSongCarriesItsSource() throws {
        let song = try decode("""
        {"id":"remote:d1:t1","title":"R","artist":"X","album":"Y","artworkId":"","hasLocalAudio":false,"syncAvailability":"remote",
         "syncSourceDeviceId":"d1","syncSourcePeerName":"iPhone","syncSourceTrackId":"t1","syncPlayCount":{"count":7,"history":["x"]}}
        """)
        #expect(song.isRemote)
        #expect(song.path == nil)
        #expect(song.hasLocalAudio == false)
        #expect(song.syncSourceDeviceId == "d1")
        #expect(song.syncSourcePeerName == "iPhone")
        #expect(song.syncSourceTrackId == "t1")
        #expect(song.syncPlayCount?.count == 7)
    }

    @Test func aLocalSongIsMarkedLocal() throws {
        let song = try decode(#"{"id":"a","path":"/a.flac","syncAvailability":"local"}"#)
        #expect(song.syncAvailability == "local")
        #expect(!song.isRemote)
    }

    @Test func aFractionalOrBrokenPlayCountDoesNotSpoilTheWholeSong() throws {
        #expect(try decode(#"{"id":"a","syncPlayCount":{"count":3.0}}"#).syncPlayCount?.count == 3)
        #expect(try decode(#"{"id":"a","syncPlayCount":{"history":[]}}"#).syncPlayCount?.count == nil)
        #expect(try decode(#"{"id":"a","syncPlayCount":null}"#).syncPlayCount == nil)
    }

    @Test func anOutOfRangePlayCountReadsAsNoCount() throws {
        // Finite but outside Int's range: converting it would trap, so it reads as no count.
        #expect(try decode(#"{"id":"a","syncPlayCount":{"count":1e300}}"#).syncPlayCount?.count == nil)
        #expect(try decode(#"{"id":"a","syncPlayCount":{"count":-1e300}}"#).syncPlayCount?.count == nil)
        #expect(try decode(#"{"id":"a","syncPlayCount":{"count":3.9}}"#).syncPlayCount?.count == 3)
    }

    @Test func anUnknownSourceTypeDoesNotFailTheLibrary() throws {
        #expect(try decode(#"{"id":"a","type":"remote"}"#).sourceType == .local)
        #expect(try decode(#"{"id":"a","type":"youtube"}"#).sourceType == .youtube)
    }
}

struct RemoteSongPresentationTests {
    private func song(_ literal: String) -> Song {
        // swiftlint:disable:next force_try
        try! JSONDecoder().decode(Song.self, from: Data(literal.utf8))
    }

    @Test func onlyRemoteSongsGetTheDownloadBadge() {
        #expect(RemoteSongPresentation.badgeText(for: song(#"{"id":"r","syncAvailability":"remote"}"#)) == "DL可能")
        #expect(RemoteSongPresentation.badgeText(for: song(#"{"id":"l","syncAvailability":"local"}"#)) == nil)
        #expect(RemoteSongPresentation.badgeText(for: song(#"{"id":"l"}"#)) == nil)
    }

    @Test func aSongBeingDownloadedSaysSo() {
        let remote = song(#"{"id":"r","syncAvailability":"remote"}"#)
        #expect(RemoteSongPresentation.badgeText(for: remote, isDownloading: true) == "取得中")
        #expect(RemoteSongPresentation.badgeText(for: song(#"{"id":"l"}"#), isDownloading: true) == nil)
    }

    @Test func remoteSongsNeverAskForArtwork() {
        #expect(RemoteSongPresentation.artworkID(for: song(#"{"id":"r","artworkId":"abc","syncAvailability":"remote"}"#)) == nil)
        #expect(RemoteSongPresentation.artworkID(for: song(#"{"id":"l","artworkId":"abc"}"#)) == "abc")
    }

    @Test func thePlayCountPrefersTheLocalEntryThenTheSyncedOne() {
        let remote = song(#"{"id":"r","syncAvailability":"remote","syncPlayCount":{"count":4}}"#)
        #expect(PlayCounts.value(for: remote, in: [:]) == 4)
        let local = song(#"{"id":"l","path":"/l.flac","syncPlayCount":{"count":9}}"#)
        #expect(PlayCounts.value(for: local, in: ["l": 2]) == 2)
        #expect(PlayCounts.value(for: local, in: ["l": 0]) == 0) // an explicit local zero is still the local value
        #expect(PlayCounts.value(for: local, in: [:]) == 9)
        #expect(PlayCounts.value(for: song(#"{"id":"n"}"#), in: [:]) == 0)
    }
}

struct SyncTrackDownloadTests {
    private func event(_ literal: String) -> SyncTrackDownload? {
        CoreEvent(name: "sync-track-download", data: Data(literal.utf8)).syncTrackDownload()
    }

    @Test func theEventDecodesItsStates() {
        let started = event(#"{"songId":"s","title":"T","state":"started"}"#)
        #expect(started == SyncTrackDownload(songId: "s", title: "T", state: .started, localSongId: nil, error: nil))
        #expect(event(#"{"songId":"s","title":"T","state":"done","localSongId":"l"}"#)?.localSongId == "l")
        #expect(event(#"{"songId":"s","title":"T","state":"failed","error":"disk full"}"#)?.error == "disk full")
        #expect(event(#"{"songId":"s","state":"paused"}"#) == nil)
        #expect(event(#"{"state":"started"}"#) == nil)
        #expect(CoreEvent(name: "other", data: Data(#"{"songId":"s","state":"started"}"#.utf8)).syncTrackDownload() == nil)
    }

    @Test func theTrackerFollowsADownloadFromStartToDone() {
        var tracker = SyncDownloadTracker()
        let start = SyncTrackDownload(songId: "s", title: "T", state: .started, localSongId: nil, error: nil)
        #expect(tracker.apply(start) == .showProgress("ダウンロード中: T"))
        #expect(tracker.isDownloading("s"))
        #expect(tracker.downloadingIDs == ["s"])
        let done = SyncTrackDownload(songId: "s", title: "T", state: .done, localSongId: "l", error: nil)
        #expect(tracker.apply(done) == .showDone("ダウンロードしました: T"))
        #expect(!tracker.isDownloading("s"))
    }

    @Test func aFailureOnlyWithdrawsTheProgressNotice() {
        var tracker = SyncDownloadTracker()
        _ = tracker.apply(SyncTrackDownload(songId: "s", title: "", state: .started, localSongId: nil, error: nil))
        #expect(tracker.apply(SyncTrackDownload(songId: "s", title: "", state: .failed, localSongId: nil, error: "x")) == .withdrawProgress)
        #expect(tracker.downloadingIDs.isEmpty)
    }

    @Test func aBlankTitleReadsAsASong() {
        var tracker = SyncDownloadTracker()
        #expect(tracker.apply(SyncTrackDownload(songId: "s", title: "  ", state: .started, localSongId: nil, error: nil)) == .showProgress("ダウンロード中: 曲"))
    }
}

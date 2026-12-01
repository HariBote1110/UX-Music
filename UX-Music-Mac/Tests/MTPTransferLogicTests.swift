import Foundation
import Testing
@testable import UX_Music

struct MTPByteFormatTests {
    @Test func matchesTheWebsFormatBytes() {
        #expect(MTPByteFormat.string(0) == "0 Bytes")
        #expect(MTPByteFormat.string(1023) == "1023 Bytes")
        #expect(MTPByteFormat.string(1024) == "1 KB")
        #expect(MTPByteFormat.string(1536) == "1.5 KB")
        #expect(MTPByteFormat.string(123_456_789) == "117.74 MB")
        #expect(MTPByteFormat.string(64 * 1024 * 1024 * 1024) == "64 GB")
        #expect(MTPByteFormat.string(-5) == "N/A")
    }
}

struct MTPStorageUsageTests {
    private let gib: Int64 = 1024 * 1024 * 1024

    @Test func theBarShowsTheUsedShare() {
        let usage = MTPStorageUsage(storage: MTPStorage(id: 1, free: 25 * gib, total: 100 * gib, description: ""))
        #expect(usage.usedFraction == 0.75)
        #expect(usage.popupLabel == "25 GB 空き (75 GB / 100 GB)")
        #expect(usage.headerLabel == "25 GB 空き / 100 GB (75.0% 使用中)")
    }

    @Test func noStorageOrAnEmptyOneShowsAnEmptyBar() {
        let none = MTPStorageUsage(storage: nil)
        #expect(none.usedFraction == 0)
        #expect(none.popupLabel == "ストレージ情報なし")
        #expect(none.headerLabel == "ストレージ情報なし")
        let empty = MTPStorageUsage(storage: MTPStorage(id: 1, free: 0, total: 0, description: ""))
        #expect(empty.usedFraction == 0)
    }

    @Test func aStorageFreeSpaceLargerThanTheTotalNeverOverflowsTheBar() {
        #expect(MTPStorageUsage(storage: MTPStorage(id: 1, free: 10, total: 5, description: "")).usedFraction == 0)
        #expect(MTPStorageUsage(storage: MTPStorage(id: 1, free: -5, total: 5, description: "")).usedFraction == 1)
    }
}

struct MTPTransferPlanTests {
    private func song(_ path: String, artist: String? = "A", album: String? = "B", title: String? = nil) -> MTPTransferSong {
        MTPTransferSong(id: nil, path: path, title: title, artist: artist, album: album, reason: "")
    }

    @Test func destinationsAreMusicArtistAlbum() {
        #expect(MTPTransferPlan.destination(artist: "Artist", album: "Album") == "/Music/Artist/Album/")
    }

    @Test func forbiddenCharactersBecomeUnderscores() {
        #expect(MTPTransferPlan.destination(artist: #"AC/DC"#, album: #"What? "Live": <1>|2*"#) == "/Music/AC_DC/What_ _Live__ _1__2_/")
        #expect(MTPTransferPlan.destination(artist: #"a\b"#, album: "c") == "/Music/a_b/c/")
    }

    @Test func dotNamesCannotEscapeTheMusicFolder() {
        #expect(MTPTransferPlan.destination(artist: "..", album: "..") == "/Music/Unknown Artist/Unknown Album/")
        #expect(MTPTransferPlan.destination(artist: ".", album: "Album") == "/Music/Unknown Artist/Album/")
        #expect(MTPTransferPlan.destination(artist: "...", album: "Album") == "/Music/.../Album/")
    }

    @Test func missingNamesFallBack() {
        #expect(MTPTransferPlan.destination(artist: nil, album: nil) == "/Music/Unknown Artist/Unknown Album/")
        #expect(MTPTransferPlan.destination(artist: "", album: "") == "/Music/Unknown Artist/Unknown Album/")
    }

    @Test func theTransferListGroupsSongsByDestinationInFirstSeenOrder() {
        let list = MTPTransferPlan.items(for: [
            song("/1.flac", artist: "X", album: "One"),
            song("/2.flac", artist: "Y", album: "Two"),
            song("/3.flac", artist: "X", album: "One")
        ])
        #expect(list == [
            MTPTransferItem(source: "/1.flac", destination: "/Music/X/One/"),
            MTPTransferItem(source: "/3.flac", destination: "/Music/X/One/"),
            MTPTransferItem(source: "/2.flac", destination: "/Music/Y/Two/")
        ])
        #expect(MTPTransferPlan.destinationCount(of: list) == 2)
    }

    @Test func noSongsMeansNoItems() {
        #expect(MTPTransferPlan.items(for: []).isEmpty)
    }

    @Test func localBytesSumsRealFilesAndCountsUnreadableOnesAsZero() throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        let a = dir.appendingPathComponent("a.flac")
        let b = dir.appendingPathComponent("b.flac")
        try Data(count: 100).write(to: a)
        try Data(count: 250).write(to: b)
        #expect(MTPTransferPlan.localBytes(of: [song(a.path), song(b.path), song("/no/such/file.flac")]) == 350)
        #expect(MTPTransferPlan.localBytes(of: []) == 0)
    }
}

struct MTPLibrarySelectionTests {
    private func songs(_ literal: String) throws -> [Song] { try JSONDecoder().decode([Song].self, from: Data(literal.utf8)) }

    @Test func remoteYouTubeAndFilelessSongsAreNotOffered() throws {
        let all = try songs("""
        [{"id":"a","path":"/a.flac","title":"A","artist":"X","album":"Y"},
         {"id":"r","syncAvailability":"remote","title":"R"},
         {"id":"r2","path":"/r2.flac","syncAvailability":"remote"},
         {"id":"y","path":"https://youtu.be/x","type":"youtube"},
         {"id":"n","title":"No path"},
         {"id":"e","path":""},
         {"id":"x","hasLocalAudio":false,"title":"Gone"},
         {"id":"l","path":"/l.flac","syncAvailability":"local","type":"local"}]
        """)
        let offered = MTPTransferPlan.librarySongs(from: all)
        // Pathless local songs ARE offered: the contract library has no paths, and Go resolves
        // them from the track id at scan time. Only remote, YouTube and no-local-audio songs stay out.
        #expect(offered.map(\.id) == ["a", "n", "e", "l"])
        #expect(offered[0].title == "A")
        #expect(offered[0].path == "/a.flac")
        #expect(offered[1].path == "")
    }

    @Test func theQueueContributesItsLocalSongsOnceInOrder() throws {
        let library = LibraryIndex(
            songs: try songs(#"[{"id":"a","path":"/a.flac"},{"id":"b","path":"/b.flac"},{"id":"r","syncAvailability":"remote"}]"#),
            collections: LibraryCollections(albums: [], artists: []), playlists: [])
        let queue = ["b", "r", "a", "b", "gone"].map { QueueItem(id: $0, type: "local", path: "", title: "", artist: "", album: "", artworkId: "") }
        #expect(MTPTransferPlan.queueSongs(items: queue, in: library).map(\.id) == ["b", "a"])
    }
}

struct MTPTransferWordingTests {
    @Test func statusFollowsTheScan() {
        #expect(MTPTransferWording.status(phase: .idle, untransferredCount: 0) == "")
        #expect(MTPTransferWording.status(phase: .scanning, untransferredCount: 0) == "未転送の曲を確認中...")
        #expect(MTPTransferWording.status(phase: .loaded, untransferredCount: 0) == "すべての曲が転送済みです 🎉")
        #expect(MTPTransferWording.status(phase: .loaded, untransferredCount: 12) == "未転送の曲: 12曲")
        #expect(MTPTransferWording.status(phase: .failed("boom"), untransferredCount: 0) == "未転送曲の確認に失敗しました: boom")
    }

    @Test func deviceFileLines() {
        let file = MTPDeviceFile(name: "A.flac", normalizedName: "a.flac", size: 2560, path: "/Music/A.flac")
        #expect(MTPTransferWording.deviceFileDetail(file) == "正規化: \"a.flac\" (3 KB)")
        #expect(MTPTransferWording.deviceCount(4) == "デバイス上のファイル: 4件")
    }
}

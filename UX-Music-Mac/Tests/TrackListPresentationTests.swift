import Foundation
import Testing
@testable import UX_Music

/// Builds a `Song` the way Go delivers it: from JSON.
private func song(_ id: String, album: String = "", disc: Int? = nil, track: Int? = nil, customOrder: Int? = nil,
                  artwork: String? = nil, fileType: String? = nil, sampleRate: Int? = nil, bitDepth: Int? = nil,
                  isHiRes: Bool? = nil) -> Song {
    var object: [String: Any] = ["id": id, "album": album]
    if let disc { object["discNumber"] = disc }
    if let track { object["trackNumber"] = track }
    if let customOrder { object["customOrder"] = customOrder }
    if let artwork { object["artworkId"] = artwork }
    if let fileType { object["fileType"] = fileType }
    if let sampleRate { object["sampleRate"] = sampleRate }
    if let bitDepth { object["bitDepth"] = bitDepth }
    if let isHiRes { object["isHiRes"] = isHiRes }
    // swiftlint:disable:next force_try
    return try! JSONDecoder().decode(Song.self, from: JSONSerialization.data(withJSONObject: object))
}

struct TrackListOrderingTests {
    @Test func albumsKeepTheirFirstAppearanceOrder() {
        let songs = [song("a1", album: "A", track: 2), song("b1", album: "B", track: 1), song("a2", album: "A", track: 1)]
        let keys = ["a1": "A", "b1": "B", "a2": "A"]
        let ordered = TrackListOrdering.ordered(songs) { keys[$0.id] ?? "" }
        #expect(ordered.map(\.id) == ["a2", "a1", "b1"])
    }

    @Test func discThenTrackWithinAnAlbum() {
        let songs = [song("d2t1", album: "A", disc: 2, track: 1), song("d1t2", album: "A", disc: 1, track: 2), song("d1t1", album: "A", disc: 1, track: 1)]
        let ordered = TrackListOrdering.ordered(songs) { _ in "A" }
        #expect(ordered.map(\.id) == ["d1t1", "d1t2", "d2t1"])
    }

    @Test func missingNumbersCountAsZero() {
        let songs = [song("t1", track: 1), song("none")]
        let ordered = TrackListOrdering.ordered(songs) { _ in "A" }
        #expect(ordered.map(\.id) == ["none", "t1"])
    }

    @Test func customOrderWinsWhenAnySongHasIt() {
        let songs = [song("x", track: 1, customOrder: 2), song("y", track: 2, customOrder: 1), song("z", track: 3)]
        let ordered = TrackListOrdering.ordered(songs) { _ in "A" }
        // `z` has no custom order, so it sorts as 9999 (after the numbered ones).
        #expect(ordered.map(\.id) == ["y", "x", "z"])
    }

    @Test func customOrderOfZeroDoesNotCount() {
        let songs = [song("x", track: 2, customOrder: 0), song("y", track: 1, customOrder: 0)]
        let ordered = TrackListOrdering.ordered(songs) { _ in "A" }
        #expect(ordered.map(\.id) == ["y", "x"])
    }

    @Test func songsWithoutAlbumKeyShareOneGroup() {
        let songs = [song("p", track: 2), song("q", album: "Q"), song("r", track: 1)]
        let keys = ["p": "", "q": "Q", "r": ""]
        let ordered = TrackListOrdering.ordered(songs) { keys[$0.id] ?? "" }
        #expect(ordered.map(\.id) == ["r", "p", "q"])
    }
}

struct AlbumRunTests {
    @Test func firstRowKeepsItsArtworkAndFollowersGetTheBracket() {
        let positions = AlbumRun.positions(forAlbumKeys: ["A", "A", "A", "B", "B", "C"])
        #expect(positions == [.leader, .middle, .last, .leader, .last, .leader])
    }

    @Test func emptyKeysNeverGroup() {
        #expect(AlbumRun.positions(forAlbumKeys: ["", "", "A"]) == [.leader, .leader, .leader])
    }

    @Test func emptyInput() {
        #expect(AlbumRun.positions(forAlbumKeys: []).isEmpty)
    }

    @Test func onlyContinuationRowsHideTheirArtwork() {
        #expect(AlbumRun.Position.leader.showsArtwork)
        #expect(!AlbumRun.Position.middle.showsArtwork)
        #expect(!AlbumRun.Position.last.showsArtwork)
    }
}

struct HiResRuleTests {
    @Test func theLibraryFlagWins() {
        #expect(HiResRule.isHiRes(song("a", isHiRes: true)))
        #expect(!HiResRule.isHiRes(song("b", fileType: ".flac", sampleRate: 96000, isHiRes: false)))
    }

    @Test func derivesFromLosslessFormatWhenTheFlagIsAbsent() {
        #expect(HiResRule.isHiRes(song("a", fileType: ".flac", sampleRate: 96000)))
        #expect(HiResRule.isHiRes(song("b", fileType: ".wav", sampleRate: 44100, bitDepth: 24)))
        #expect(HiResRule.isHiRes(song("c", fileType: "FLAC", sampleRate: 88200)))
    }

    @Test func standardQualityIsNotHiRes() {
        #expect(!HiResRule.isHiRes(song("a", fileType: ".flac", sampleRate: 44100, bitDepth: 16)))
        #expect(!HiResRule.isHiRes(song("b", fileType: ".flac", sampleRate: 48000)))
        #expect(!HiResRule.isHiRes(song("c")))
    }

    @Test func lossyFormatsAreExcludedEvenAtHighRates() {
        #expect(!HiResRule.isHiRes(song("a", fileType: ".mp3", sampleRate: 96000, bitDepth: 32)))
        #expect(!HiResRule.isHiRes(song("b", fileType: ".m4a", sampleRate: 96000)))
    }
}

struct PlaylistCollageTests {
    @Test func noArtworkFallsBackToTheDefault() {
        #expect(PlaylistCollage.layout(for: [song("a"), song("b", artwork: "")]) == .none)
    }

    @Test func fewerThanFourDistinctArtworksShowOnlyTheFirst() {
        let songs = [song("a", album: "A", artwork: "x"), song("b", album: "B", artwork: "y")]
        #expect(PlaylistCollage.layout(for: songs) == .single("x"))
    }

    @Test func fourDistinctAlbumsMakeATwoByTwoGrid() {
        let songs = ["w", "x", "y", "z", "extra"].enumerated().map { song("s\($0.offset)", album: "Album\($0.offset)", artwork: $0.element) }
        #expect(PlaylistCollage.layout(for: songs) == .grid(["w", "x", "y", "z"]))
    }

    @Test func duplicateArtworksAndRepeatedAlbumsAreSkipped() {
        let songs = [
            song("a", album: "A", artwork: "x"),
            song("b", album: "A", artwork: "y"),
            song("c", album: "C", artwork: "x"),
            song("d", album: " ", artwork: "p"),
            song("e", album: "", artwork: "q"),
            song("f", album: "F", artwork: "r"),
        ]
        // b is the same album as a, c repeats artwork x; blank albums never dedupe by album.
        #expect(PlaylistCollage.layout(for: songs) == .grid(["x", "p", "q", "r"]))
    }
}

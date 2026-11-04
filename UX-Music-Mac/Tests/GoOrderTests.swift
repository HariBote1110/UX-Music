import Foundation
import Testing
@testable import UX_Music

private func song(_ id: String, album: String? = nil, track: Int? = nil) -> Song {
    Song(id: id, path: "/m/\(id).flac", title: id, artist: nil, album: album, albumArtist: nil, year: nil, genre: nil, duration: 1,
         trackNumber: track, discNumber: nil, fileSize: nil, fileType: nil, sampleRate: nil, bitDepth: nil, artworkId: nil,
         sourceType: .local, sourceURL: nil, hasLocalAudio: true, customOrder: nil, isHiRes: nil)
}

/// The song list is shown in the order Go returned. There is no sorting, grouping or tie-breaking left in Swift.
struct GoOrderTests {
    @Test func songsFollowGosOrderWhateverTheirTagsSay() {
        let songs = [song("a", album: "X", track: 1), song("b", album: "X", track: 2), song("c", album: "Y", track: 1)]
        #expect(GoOrder.apply(["c", "b", "a"], to: songs).map(\.id) == ["c", "b", "a"])
    }

    @Test func songsGoDidNotReturnKeepTheirOwnOrderAfterTheOnesItDid() {
        let songs = [song("a"), song("b"), song("c"), song("d")]
        #expect(GoOrder.apply(["c", "a"], to: songs).map(\.id) == ["c", "a", "b", "d"])
    }

    @Test func idsGoReturnedThatTheLibraryLacksAreSkipped() {
        #expect(GoOrder.apply(["z", "b"], to: [song("a"), song("b")]).map(\.id) == ["b", "a"])
    }

    @Test func anEmptyOrderLeavesTheListAsItIs() {
        let songs = [song("b"), song("a")]
        #expect(GoOrder.apply([], to: songs).map(\.id) == ["b", "a"])
    }

    @Test func aRepeatedIdIsShownOnce() {
        #expect(GoOrder.apply(["a", "a", "b"], to: [song("a"), song("b")]).map(\.id) == ["a", "b"])
    }
}

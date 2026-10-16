import Foundation
import Testing
@testable import UX_Music

struct SituationPlaylistsTests {
    private func parse(_ json: String) -> [SituationPlaylist] { SituationPlaylists.parse(Data(json.utf8)) }

    @Test func emptyResultMeansTheEmptyStateCard() {
        #expect(parse("{}").isEmpty)
        #expect(parse("null").isEmpty)
        #expect(parse("not json").isEmpty)
    }

    @Test func cardsKeepGosKeyOrderWhichIsAlphabetical() {
        // encoding/json writes map keys sorted, and the web UI shows them in that order.
        let json = """
        {"recently_added": {"name": "最近追加した曲", "songs": []},
         "most_played": {"name": "よく聴く曲", "songs": []},
         "artist_spotlight": {"name": "X の特集", "songs": []},
         "random_pick": {"name": "ランダムピック", "songs": []}}
        """
        #expect(parse(json).map(\.key) == ["artist_spotlight", "most_played", "random_pick", "recently_added"])
        #expect(parse(json).map(\.title) == ["X の特集", "よく聴く曲", "ランダムピック", "最近追加した曲"])
    }

    @Test func titleComesFromTitleThenNameAndTheDescriptionIsOptional() {
        let json = """
        {"a": {"name": "旧形式", "description": "説明です", "songs": [{"id": "s1"}, {"id": "s2", "title": "t"}]},
         "b": {"title": "新形式", "name": "無視される", "description": "", "songs": [{"title": "idなし"}, {"id": "s3"}]},
         "c": {"songs": null}}
        """
        let cards = parse(json)
        #expect(cards[0].title == "旧形式")
        #expect(cards[0].description == "説明です")
        #expect(cards[0].songIDs == ["s1", "s2"])
        #expect(cards[1].title == "新形式")
        #expect(cards[1].description == nil) // an empty description prints nothing
        #expect(cards[1].songIDs == ["s3"]) // songs without an id cannot be played
        #expect(cards[2].title == "")
        #expect(cards[2].songIDs.isEmpty)
    }
}

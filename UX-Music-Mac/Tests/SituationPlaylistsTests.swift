import Foundation
import Testing
@testable import UX_Music

// P4-K6-M7: a For You card keeps the title, description and selection version Go gave.

struct SituationPlaylistsTests {
    @Test func aCardsIDIsItsKeyAndItsDescriptionIsOptional() {
        let card = SituationPlaylist(key: "rb", title: "X の特集", description: nil, songIDs: ["t1"], revision: "v1")
        #expect(card.id == "rb")
        #expect(card.description == nil)
        #expect(card.revision == "v1")
    }
}

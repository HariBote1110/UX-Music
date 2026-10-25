import Testing
@testable import UX_Music

struct ScrollAnchorStoreTests {
    @Test func remembersIndependentPagesAndForgetsMissingItems() {
        var store = ScrollAnchorStore()
        #expect(store.recall("songs") == nil)
        store.remember("song-b", for: "songs")
        store.remember("album-c", for: "albums")
        #expect(store.recall("songs") == "song-b")
        #expect(store.recall("albums") == "album-c")
        store.validate("songs", itemIDs: ["song-a", "song-b"])
        #expect(store.recall("songs") == "song-b")
        store.validate("songs", itemIDs: ["song-a"])
        #expect(store.recall("songs") == nil)
        #expect(store.recall("albums") == "album-c")
    }

    @Test func detailKeysSeparateKindsAndPreserveNames() {
        #expect(ScrollAnchorStore.page(kind: "", key: "") == "songs")
        #expect(ScrollAnchorStore.page(kind: "album", key: "a:b") != ScrollAnchorStore.page(kind: "playlist", key: "a:b"))
        #expect(ScrollAnchorStore.page(kind: "situation", key: "朝") != ScrollAnchorStore.page(kind: "playlist", key: "朝"))
    }
}

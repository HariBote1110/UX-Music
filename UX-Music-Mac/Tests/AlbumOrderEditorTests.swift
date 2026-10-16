import Foundation
import Testing
@testable import UX_Music

private func song(_ id: String, customOrder: Int? = nil) -> Song {
    var object: [String: Any] = ["id": id, "title": id.uppercased(), "artist": "Art", "duration": 61]
    if let customOrder { object["customOrder"] = customOrder }
    // swiftlint:disable:next force_try
    return try! JSONDecoder().decode(Song.self, from: JSONSerialization.data(withJSONObject: object))
}

/// `album-order-editor.ts`.
struct AlbumOrderEditorTests {
    @Test func startsFromTheSavedOrderOrFromThePosition() {
        let editor = AlbumOrderEditor(songs: [song("a", customOrder: 3), song("b"), song("c", customOrder: 1)])
        #expect(editor.rows.map(\.order) == [3, 2, 1])
        #expect(editor.rows.map(\.id) == ["a", "b", "c"])
    }

    @Test func confirmedIDsAreSortedByTheNumbers() {
        var editor = AlbumOrderEditor(songs: [song("a"), song("b"), song("c")])
        editor.setOrder("3", for: "a")
        editor.setOrder("1", for: "c")
        #expect(editor.orderedIDs == ["c", "b", "a"])
    }

    @Test func equalNumbersKeepTheirListOrder() {
        var editor = AlbumOrderEditor(songs: [song("a"), song("b"), song("c")])
        editor.setOrder("2", for: "a") // a and b both 2
        #expect(editor.orderedIDs == ["a", "b", "c"])
    }

    @Test func invalidInputIsIgnored() {
        var editor = AlbumOrderEditor(songs: [song("a"), song("b")])
        editor.setOrder("", for: "a")
        editor.setOrder("0", for: "a")
        editor.setOrder("-3", for: "a")
        editor.setOrder("abc", for: "a")
        editor.setOrder("1.5", for: "a")
        #expect(editor.rows.map(\.order) == [1, 2])
        editor.setOrder(" 7 ", for: "a")
        #expect(editor.rows.map(\.order) == [7, 2])
    }

    @Test func resetNumbersByPosition() {
        var editor = AlbumOrderEditor(songs: [song("a", customOrder: 9), song("b", customOrder: 4)])
        editor.reset()
        #expect(editor.rows.map(\.order) == [1, 2])
    }

    @Test func rowsCarryTheTextShownInTheList() {
        let editor = AlbumOrderEditor(songs: [song("a")])
        #expect(editor.rows[0].title == "A")
        #expect(editor.rows[0].subtitle == "Art · 1:01")
    }
}

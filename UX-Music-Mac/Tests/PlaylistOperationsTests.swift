import Foundation
import Testing
@testable import UX_Music

private func song(_ id: String, path: String? = nil, title: String? = nil, artist: String? = nil, duration: Double? = nil) -> Song {
    var object: [String: Any] = ["id": id]
    if let path { object["path"] = path }
    if let title { object["title"] = title }
    if let artist { object["artist"] = artist }
    if let duration { object["duration"] = duration }
    // swiftlint:disable:next force_try
    return try! JSONDecoder().decode(Song.self, from: JSONSerialization.data(withJSONObject: object))
}

/// `playlistAddPayloadForSongs`（list-renderer.ts）: Go の `AddSongsToPlaylist` は全項目を必須とする。
struct PlaylistAddPayloadTests {
    @Test func keepsPathDurationArtistAndTitle() throws {
        let payload = PlaylistAddPayload(playlistName: "好き", songs: [song("a", path: "/m/a.flac", title: "T", artist: "A", duration: 12.5)])
        #expect(payload.playlistName == "好き")
        #expect(payload.songs == [.init(path: "/m/a.flac", duration: 12.5, artist: "A", title: "T")])
    }

    @Test func fillsMissingFieldsAndDropsSongsWithoutAPath() {
        let payload = PlaylistAddPayload(playlistName: "x", songs: [song("a", path: "/m/a.flac"), song("b"), song("c", path: "")])
        #expect(payload.songs == [.init(path: "/m/a.flac", duration: 0, artist: "", title: "")])
        #expect(PlaylistAddPayload(playlistName: "x", songs: [song("b")]).isEmpty)
    }

    @Test func encodesTheKeysGoReads() throws {
        let payload = PlaylistAddPayload(playlistName: "p", songs: [song("a", path: "/m/a.flac")])
        let object = try #require(JSONSerialization.jsonObject(with: JSONEncoder().encode(payload)) as? [String: Any])
        #expect(object["playlistName"] as? String == "p")
        let first = try #require((object["songs"] as? [[String: Any]])?.first)
        #expect(Set(first.keys) == ["path", "duration", "artist", "title"])
    }

    @Test func theAlbumPayloadUsesSongPaths() throws {
        let payload = AlbumAddPayload(playlistName: "p", songs: [song("a", path: "/m/a.flac"), song("b")])
        #expect(payload.songPaths == ["/m/a.flac"])
        let object = try #require(JSONSerialization.jsonObject(with: JSONEncoder().encode(payload)) as? [String: Any])
        #expect(Set(object.keys) == ["playlistName", "songPaths"])
    }
}

struct PlaylistAddMessageTests {
    @Test func songsMessages() {
        #expect(PlaylistAddMessage.songs(added: 3, playlist: "好き") == "3曲をプレイリスト「好き」に追加しました。")
        #expect(PlaylistAddMessage.songs(added: 0, playlist: "好き") == "すべての曲が既にプレイリストに存在します。")
        #expect(PlaylistAddMessage.nothingToAdd == "プレイリストへ追加できる曲がありません。")
        #expect(PlaylistAddMessage.failure(detail: "boom") == "プレイリストへの追加に失敗しました: boom")
    }

    @Test func albumMessages() {
        #expect(PlaylistAddMessage.album(title: "Alb", added: 5, playlist: "好き") == "「Alb」の 5 曲をプレイリスト「好き」に追加しました。")
        #expect(PlaylistAddMessage.album(title: "Alb", added: 0, playlist: "好き") == "すべての曲が既にプレイリストに存在します。")
        #expect(PlaylistAddMessage.albumFailure == "プレイリストへの追加に失敗しました。")
    }
}

/// `grid-renderer.ts` のモーダルの onOk: 作成は空でなければそのまま、名前変更は空白だけ・同名を除く。
struct PlaylistNamingTests {
    @Test func creationNeedsSomeInputButIsNotTrimmed() {
        #expect(PlaylistNaming.newName(from: "") == nil)
        #expect(PlaylistNaming.newName(from: "夜") == "夜")
        #expect(PlaylistNaming.newName(from: " 夜 ") == " 夜 ")
    }

    @Test func renamingIgnoresBlankAndUnchangedNames() {
        #expect(PlaylistNaming.renamedName(old: "夜", input: "") == nil)
        #expect(PlaylistNaming.renamedName(old: "夜", input: "   ") == nil)
        #expect(PlaylistNaming.renamedName(old: "夜", input: "夜") == nil)
        #expect(PlaylistNaming.renamedName(old: "夜", input: "朝") == "朝")
    }

    @Test func deleteConfirmationWording() {
        #expect(PlaylistNaming.deleteMessage(name: "夜") == "プレイリスト「夜」を削除しますか？\nこの操作は元に戻せません。")
    }
}

/// ⌘V (`init-listeners.ts`): コピー済みの曲があり、プレイリスト詳細を開いているときだけ貼り付ける。
struct SongPasteTests {
    @Test func pastesOnlyIntoAnOpenPlaylist() {
        #expect(SongPaste.targetPlaylist(copied: ["a"], route: .playlist(name: "夜")) == "夜")
        #expect(SongPaste.targetPlaylist(copied: [], route: .playlist(name: "夜")) == nil)
        #expect(SongPaste.targetPlaylist(copied: ["a"], route: .album(key: "k")) == nil)
        #expect(SongPaste.targetPlaylist(copied: ["a"], route: .section(.playlists)) == nil)
    }
}

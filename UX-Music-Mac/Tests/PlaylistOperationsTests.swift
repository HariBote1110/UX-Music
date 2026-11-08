import Foundation
import Testing
@testable import UX_Music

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
        #expect(SongPaste.targetPlaylist(copied: ["a"], route: .playlist(id: "夜")) == "夜")
        #expect(SongPaste.targetPlaylist(copied: [], route: .playlist(id: "夜")) == nil)
        #expect(SongPaste.targetPlaylist(copied: ["a"], route: .album(key: "k")) == nil)
        #expect(SongPaste.targetPlaylist(copied: ["a"], route: .section(.playlists)) == nil)
    }
}

import Foundation
import Testing
@testable import UX_Music

private func song(_ id: String, path: String? = nil) -> Song {
    var object: [String: Any] = ["id": id]
    if let path { object["path"] = path }
    // swiftlint:disable:next force_try
    return try! JSONDecoder().decode(Song.self, from: JSONSerialization.data(withJSONObject: object))
}

/// `list-renderer.ts` の contextmenu: 選択に含まれる行を右クリックしたら選択全体、含まれなければその行だけ。
struct SongActionTargetsTests {
    private let list = [song("a", path: "/m/a.flac"), song("b", path: "/m/b.flac"), song("c", path: "/m/c.flac")]

    @Test func clickingASelectedRowTargetsTheWholeSelectionInListOrder() {
        let targets = SongActionTargets.songs(clicked: list[2], selection: ["c", "a"], in: list)
        #expect(targets.map(\.id) == ["a", "c"])
    }

    @Test func clickingAnUnselectedRowTargetsOnlyThatRow() {
        let targets = SongActionTargets.songs(clicked: list[1], selection: ["a", "c"], in: list)
        #expect(targets.map(\.id) == ["b"])
    }

    @Test func withNoSelectionTheClickedRowIsTheTarget() {
        #expect(SongActionTargets.songs(clicked: list[0], selection: [], in: list).map(\.id) == ["a"])
    }

    @Test func selectedSongsFollowTheListOrderAndSkipUnknownIDs() {
        #expect(SongActionTargets.selectedSongs(selection: ["c", "zzz", "a"], in: list).map(\.id) == ["a", "c"])
    }

    @Test func pathsDropSongsWithoutAFile() {
        let songs = [song("a", path: "/m/a.flac"), song("y"), song("e", path: "")]
        #expect(SongActionTargets.paths(of: songs) == ["/m/a.flac"])
    }

    @Test func theDeleteMenuLabelShowsTheCountOnlyForSeveralSongs() {
        #expect(SongActionTargets.deleteMenuTitle(count: 1) == "ライブラリから削除")
        #expect(SongActionTargets.deleteMenuTitle(count: 3) == "ライブラリから削除 (3曲)")
    }
}

/// 確認ダイアログの文言（Web の `deleteSongsFromLibrary` と `deleteSelectedSongs`）。
struct SongDeletionPromptTests {
    @Test func theContextMenuModalWording() {
        #expect(SongDeletionPrompt.title == "曲を削除")
        #expect(SongDeletionPrompt.okText == "削除")
        #expect(SongDeletionPrompt.contextMenuMessage(count: 1) == "選択した1曲をライブラリから削除します。")
        #expect(SongDeletionPrompt.contextMenuMessage(count: 4) == "選択した4曲をライブラリから削除します。")
    }

    @Test func theKeyboardConfirmWording() {
        #expect(SongDeletionPrompt.keyboardMessage(count: 1) == "選択した1曲をライブラリから削除しますか？")
        #expect(SongDeletionPrompt.keyboardMessage(count: 4) == "選択した4曲をライブラリから削除しますか？")
    }

    /// Web は `DeleteSongs(paths, false)`: ライブラリから外すだけで、ファイルは消さない。
    @Test func neverDeletesTheFilesOnDisk() {
        #expect(SongDeletionPrompt.deleteFiles == false)
    }
}

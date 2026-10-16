import Foundation

/// Which songs a context action or the Delete key applies to (`list-renderer.ts`): the whole
/// selection when the clicked row is part of it, otherwise only the clicked row.
enum SongActionTargets {
    static func songs(clicked: Song, selection: Set<String>, in list: [Song]) -> [Song] {
        guard selection.contains(clicked.id) else { return [clicked] }
        return selectedSongs(selection: selection, in: list)
    }

    /// The selected songs in list order; ids that are not in the list are skipped.
    static func selectedSongs(selection: Set<String>, in list: [Song]) -> [Song] {
        list.filter { selection.contains($0.id) }
    }

    /// File paths Go needs; songs without a local file are left out.
    static func paths(of songs: [Song]) -> [String] {
        songs.compactMap { $0.path }.filter { !$0.isEmpty }
    }

    static func deleteMenuTitle(count: Int) -> String {
        count > 1 ? "ライブラリから削除 (\(count)曲)" : "ライブラリから削除"
    }
}

/// Wording and scope of the deletion confirmation. The web UI removes songs from the library only
/// (`DeleteSongs(paths, false)`), never the files.
enum SongDeletionPrompt {
    static let title = "曲を削除"
    static let okText = "削除"
    static let deleteFiles = false

    /// `showModalAdvanced` message of the context menu action.
    static func contextMenuMessage(count: Int) -> String {
        count == 1 ? "選択した1曲をライブラリから削除します。" : "選択した\(count)曲をライブラリから削除します。"
    }

    /// `window.confirm` text of the Delete / Backspace key.
    static func keyboardMessage(count: Int) -> String {
        count == 1 ? "選択した1曲をライブラリから削除しますか？" : "選択した\(count)曲をライブラリから削除しますか？"
    }
}

import AppKit
import Foundation

/// The lyrics actions of the web UI: the editor, the translation prompt and paste, dropped lyrics files.
extension AppModel {
    /// 「同期歌詞の作成/編集」: opens the editor for the playing song.
    func openLrcEditor() {
        guard let item = player.currentItem else { return }
        lrcEditor = LrcEditorStore(song: item, app: self)
    }

    func closeLrcEditor() { lrcEditor = nil }
}

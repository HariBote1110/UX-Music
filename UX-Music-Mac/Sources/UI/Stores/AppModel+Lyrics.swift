import AppKit
import Foundation

/// The lyrics actions of the web UI: the context menu's items, the translation prompt and paste, the editor.
extension AppModel {
    private var client: CoreClient { CoreClient() }

    /// 「同期歌詞の作成/編集」: opens the editor for the playing song.
    func openLrcEditor() {
        guard let item = player.currentItem else { return }
        lrcEditor = LrcEditorStore(song: item, app: self)
    }

    func closeLrcEditor() { lrcEditor = nil }

    /// 「和訳用プロンプトをコピー」.
    func copyTranslationPrompt() {
        guard let item = player.currentItem else { return }
        let prompt = LyricsTranslation.buildPrompt(title: item.title, artist: item.artist, lines: lyrics.context.promptLines)
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(prompt, forType: .string)
    }

    /// 「和訳の貼り付けで保存...」: opens the paste modal.
    func presentTranslationPaste() {
        let count = lyrics.context.expectedTranslationCount
        guard count > 0, lyrics.context.kind != nil else { return }
        modals.present(TranslationPasteRequest(expectedCount: count))
    }

    /// 「保存して再読み込み」. Returns the text for the modal's hint line when the paste cannot be used; nil
    /// means the modal is done (saved) or a toast already said why it stays.
    func saveTranslation(pasted: String) async -> String? {
        let context = lyrics.context
        switch LyricsTranslation.parseNumberedLines(pasted, expectedCount: context.expectedTranslationCount) {
        case .failure(let reason):
            return reason
        case .lines(let translated):
            let base = context.fileBase.isEmpty
                ? LyricsTranslation.deriveFileBase(path: player.currentItem?.path, title: player.currentItem?.title)
                : context.fileBase
            guard !base.isEmpty else {
                toasts.show("歌詞ファイル名を決められません（曲のパスまたはタイトルが必要です）")
                return nil
            }
            let fileName: String, content: String
            if context.kind == .lrc, !context.timedLines.isEmpty {
                fileName = "\(base).ja.lrc"
                content = LyricsTranslation.buildJaLrcFileContent(english: context.timedLines, jaLines: translated)
            } else if context.kind == .txt {
                fileName = "\(base).ja.txt"
                content = LyricsTranslation.buildJaTxtFileContent(jaLines: translated, englishLines: context.promptLines)
            } else {
                toasts.show("歌詞の種類を判定できません")
                return nil
            }
            do {
                try await client.saveLrcFile(fileName: fileName, content: content)
            } catch {
                toasts.show(error.localizedDescription.isEmpty ? "和訳の保存に失敗しました" : error.localizedDescription)
                return nil
            }
            toasts.show("和訳を保存し、再読み込みしました")
            modals.closeTranslationPaste()
            lyrics.reload()
            return nil
        }
    }

    /// Lyrics files (.lrc / .txt) dropped on the window (`handleLyricsDrop`); Go copies them into the
    /// `Lyrics` folder and tells how many through `lyrics-added-notification`.
    func importLyricsFiles(_ paths: [String]) {
        guard !paths.isEmpty else { return }
        Task {
            do { try await client.handleLyricsDrop(paths) }
            catch { toasts.show("歌詞ファイルを追加できませんでした: \(error.localizedDescription)", duration: 4) }
        }
    }
}

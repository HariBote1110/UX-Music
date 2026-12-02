import AppKit
import Foundation

/// The lyrics actions of the web UI: the context menu's items, the translation prompt and paste, the editor.
extension AppModel {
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
        guard count > 0, lyrics.context.kind != nil, let songID = lyrics.songID, let current = lyrics.current else { return }
        // The modal is saved against the lyrics it was opened for; the song and its revision are remembered
        // here and checked again at save time, so a paste cannot land on a song that started playing meanwhile.
        translationPasteTarget = (songID: songID, revision: current.revision)
        modals.present(TranslationPasteRequest(expectedCount: count))
    }

    /// 「保存して再読み込み」. Returns the text for the modal's hint line when the paste cannot be used; nil
    /// means the modal is done (saved) or a toast already said why it stays.
    func saveTranslation(pasted: String) async -> String? {
        guard !isSavingTranslation else { return nil }
        guard let target = translationPasteTarget, lyrics.songID == target.songID,
              lyrics.current?.revision == target.revision else {
            toasts.show("曲または歌詞が変わったため、貼り付けた和訳を保存できませんでした")
            return nil
        }
        isSavingTranslation = true
        defer { isSavingTranslation = false }
        let context = lyrics.context
        switch LyricsTranslation.parseNumberedLines(pasted, expectedCount: context.expectedTranslationCount) {
        case .failure(let reason):
            return reason
        case .lines(let translated):
            // A timed translation pairs by timestamp (`lrc`); plain text pairs by line (`plain`).
            let text: String, format: String
            if context.kind == .lrc, !context.timedLines.isEmpty {
                format = "lrc"
                text = LyricsTranslation.buildJaLrcFileContent(english: context.timedLines, jaLines: translated)
            } else if context.kind == .txt {
                format = "plain"
                text = LyricsTranslation.buildJaTxtFileContent(jaLines: translated, englishLines: context.promptLines)
            } else {
                toasts.show("歌詞の種類を判定できません")
                return nil
            }
            do {
                try await lyrics.saveTranslation(text: text, format: format)
            } catch {
                // A conflict is not retried: the lyrics changed under the paste, so the user reloads and pastes again.
                if ContractError.failure(in: error)?.isRevisionConflict == true {
                    toasts.show("歌詞が別の場所で更新されました。再読み込みしてからもう一度お試しください。")
                } else {
                    toasts.show(error.localizedDescription.isEmpty ? "和訳の保存に失敗しました" : error.localizedDescription)
                }
                return nil
            }
            modals.closeTranslationPaste()
            if lyrics.songID == target.songID {
                toasts.show("和訳を保存し、再読み込みしました")
                lyrics.reload()
            } else {
                toasts.show("和訳を保存しました")
            }
            return nil
        }
    }
}

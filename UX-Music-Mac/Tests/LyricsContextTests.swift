import Foundation
import Testing
@testable import UX_Music

/// `lyrics-manager.ts`: what the loaded lyrics allow (menu items, the lines a translation must match) and
/// the texts shown when there are none.
struct LyricsContextTests {
    private func lyrics(type: String, content: String, translation: String? = nil, format: String? = nil) -> SongLyrics {
        SongLyrics(revision: "1", found: true, type: type, format: type == "lrc" ? "lrc" : "plain",
                   content: content, translationContent: translation, translationFormat: format)
    }

    @Test func nothingFoundLeavesNoKindAndNoLines() {
        let context = LyricsContext(lyrics: SongLyrics(revision: "1", found: false))
        #expect(context == .none)
        #expect(context.expectedTranslationCount == 0)
        #expect(LyricsContext(lyrics: nil) == .none)
    }

    @Test func syncedLyricsExposeTheTimedLinesAndTheirTexts() {
        let context = LyricsContext(lyrics: lyrics(type: "lrc", content: "[ti:x]\n[00:02.00]Two\n[00:01.00]One\n[00:03.00]"))
        #expect(context.kind == .lrc)
        #expect(context.timedLines.map(\.text) == ["One", "Two", " "])
        #expect(context.promptLines == ["One", "Two", " "])
        #expect(context.expectedTranslationCount == 3)
    }

    @Test func aSyncedFileWithoutAnyTagCountsAsNoLyrics() {
        let context = LyricsContext(lyrics: lyrics(type: "lrc", content: "plain words\nno tags"))
        #expect(context == .none)
    }

    @Test func plainLyricsUseTheirLinesAndKeepTrailingBlankLines() {
        let context = LyricsContext(lyrics: lyrics(type: "txt", content: "One\n\nThree\n"))
        #expect(context.kind == .txt)
        #expect(context.timedLines.isEmpty)
        #expect(context.promptLines == ["One", "", "Three", ""])
        #expect(context.expectedTranslationCount == 4)
    }

    @Test func plainLyricsWithATranslationUseTheMergedRows() {
        let context = LyricsContext(lyrics: lyrics(type: "txt", content: "One\n\nThree", translation: "いち\nに\nさん\nよん", format: "plain"))
        #expect(context.promptLines == ["One", " ", "Three", " "])
        #expect(context.expectedTranslationCount == 4)
    }

    @Test func menuForSyncedLyricsOffersEditPromptAndPaste() {
        let context = LyricsContext(lyrics: lyrics(type: "lrc", content: "[00:01.00]One"))
        let items = LyricsMenu.items(context: context, hasSong: true)
        #expect(items.map(\.label) == ["同期歌詞を編集...", "和訳用プロンプトをコピー", "和訳の貼り付けで保存..."])
        #expect(items.map(\.separatorBefore) == [false, true, false])
        #expect(items.map(\.action) == [.openEditor, .copyPrompt, .pasteTranslation])
    }

    @Test func menuForPlainLyricsOffersCreateInsteadOfEdit() {
        let context = LyricsContext(lyrics: lyrics(type: "txt", content: "One"))
        #expect(LyricsMenu.items(context: context, hasSong: true).first?.label == "同期歌詞を作成...")
    }

    @Test func menuWithoutLyricsOffersOnlyCreate() {
        let items = LyricsMenu.items(context: .none, hasSong: true)
        #expect(items.map(\.label) == ["同期歌詞を作成..."])
        #expect(items.map(\.action) == [.openEditor])
    }

    @Test func menuWithoutASongIsEmpty() {
        #expect(LyricsMenu.items(context: .none, hasSong: false).isEmpty)
    }

    @Test func guidanceTextsAreTheWebs() {
        #expect(LyricsGuidance.noLyricsLines == ["曲名と同じ名前の", ".lrc または .txt ファイルが見つかりませんでした。"])
        #expect(LyricsGuidance.noSong == "歌詞はありません")
    }
}

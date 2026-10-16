import Foundation
import Testing
@testable import UX_Music

/// `lyrics-manager.ts`: what the loaded lyrics allow (menu items, the lines a translation must match) and
/// the texts shown when there are none.
struct LyricsContextTests {
    private func lyrics(type: String, content: String, translation: String? = nil, format: String? = nil, base: String? = nil) -> SongLyrics {
        SongLyrics(found: true, type: type, content: content, translationContent: translation, translationFormat: format, lyricsFileBase: base)
    }

    @Test func nothingFoundLeavesNoKindAndNoLines() {
        let context = LyricsContext(lyrics: SongLyrics(found: false, type: nil, content: nil, translationContent: nil, translationFormat: nil, lyricsFileBase: nil),
                                    path: "/m/a.flac", title: "a")
        #expect(context == .none)
        #expect(context.expectedTranslationCount == 0)
        #expect(LyricsContext(lyrics: nil, path: nil, title: nil) == .none)
    }

    @Test func syncedLyricsExposeTheTimedLinesAndTheirTexts() {
        let context = LyricsContext(lyrics: lyrics(type: "lrc", content: "[ti:x]\n[00:02.00]Two\n[00:01.00]One\n[00:03.00]", base: "a_b"),
                                    path: "/m/a_b.flac", title: "a_b")
        #expect(context.kind == .lrc)
        #expect(context.timedLines.map(\.text) == ["One", "Two", " "])
        #expect(context.promptLines == ["One", "Two", " "])
        #expect(context.expectedTranslationCount == 3)
        #expect(context.fileBase == "a b")
    }

    @Test func aSyncedFileWithoutAnyTagCountsAsNoLyrics() {
        let context = LyricsContext(lyrics: lyrics(type: "lrc", content: "plain words\nno tags"), path: "/m/a.flac", title: "a")
        #expect(context == .none)
    }

    @Test func plainLyricsUseTheirLinesAndKeepTrailingBlankLines() {
        let context = LyricsContext(lyrics: lyrics(type: "txt", content: "One\n\nThree\n"), path: "/m/song.flac", title: "song")
        #expect(context.kind == .txt)
        #expect(context.timedLines.isEmpty)
        #expect(context.promptLines == ["One", "", "Three", ""])
        #expect(context.expectedTranslationCount == 4)
        #expect(context.fileBase == "song")
    }

    @Test func plainLyricsWithATranslationUseTheMergedRows() {
        let context = LyricsContext(lyrics: lyrics(type: "txt", content: "One\n\nThree", translation: "いち\nに\nさん\nよん", format: "txt"),
                                    path: "/m/s.flac", title: "s")
        #expect(context.promptLines == ["One", " ", "Three", " "])
        #expect(context.expectedTranslationCount == 4)
    }

    @Test func menuForSyncedLyricsOffersEditPromptAndPaste() {
        let context = LyricsContext(lyrics: lyrics(type: "lrc", content: "[00:01.00]One"), path: "/m/a.flac", title: "a")
        let items = LyricsMenu.items(context: context, hasSong: true)
        #expect(items.map(\.label) == ["同期歌詞を編集...", "和訳用プロンプトをコピー", "和訳の貼り付けで保存..."])
        #expect(items.map(\.separatorBefore) == [false, true, false])
        #expect(items.map(\.action) == [.openEditor, .copyPrompt, .pasteTranslation])
    }

    @Test func menuForPlainLyricsOffersCreateInsteadOfEdit() {
        let context = LyricsContext(lyrics: lyrics(type: "txt", content: "One"), path: "/m/a.flac", title: "a")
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

    @Test func dropFeedbackNamesTheCount() {
        #expect(LyricsDropFeedback.message(count: 3) == "3個の歌詞ファイルが追加されました。")
        #expect(LyricsDropFeedback.count(from: Data("2".utf8)) == 2)
        #expect(LyricsDropFeedback.count(from: Data("\"x\"".utf8)) == nil)
    }
}

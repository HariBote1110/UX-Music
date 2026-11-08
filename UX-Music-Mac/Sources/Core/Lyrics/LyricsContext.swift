import Foundation

// The state `lyrics-manager.ts` keeps about the loaded lyrics (`currentLyricsType`, `currentLyrics`,
// `cachedTranslationPromptLines`) and the context menu built from it.

/// One track's lyrics as the contract returns them (`LyricsDocument`), shaped for the views.
struct SongLyrics: Equatable, Sendable {
    /// The revision a save quotes. Go refuses the save when the lyrics changed since.
    var revision: String
    /// `available`: whether the track has lyrics.
    var found: Bool
    /// `lrc` for a synced document, `txt` for the others (srt and vtt show as plain text); nil when not found.
    var type: String? = nil
    /// The stored format as the contract names it (`plain`, `lrc`, `srt` or `vtt`). A save sends it back.
    var format: String? = nil
    var content: String? = nil
    var translationContent: String? = nil
    /// `lrc` or `plain`: how the translation lines up with the main text.
    var translationFormat: String? = nil
}

/// What the lyrics of the playing song allow: the kind, the timed lines and the lines of the translation prompt.
struct LyricsContext: Equatable {
    enum Kind: Equatable { case lrc, txt }

    var kind: Kind?
    /// `state.currentLyrics` for a synced lyric (strict web parse, see `LyricsTranslation.parseLRC`).
    var timedLines: [WebLrcLine] = []
    /// `cachedTranslationPromptLines`: the English lines the prompt numbers.
    var promptLines: [String] = []

    static let none = LyricsContext()

    init() {}

    /// `loadLyricsForSong`: a synced file that yields no timed line counts as no lyrics at all.
    init(lyrics: SongLyrics?) {
        guard let lyrics, lyrics.found, let content = lyrics.content else { return }
        let translation = lyrics.translationContent?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        switch lyrics.type {
        case "lrc":
            let parsed = LyricsTranslation.parseLRC(content)
            guard !parsed.isEmpty else { return }
            kind = .lrc
            timedLines = parsed
            promptLines = parsed.map(\.text)
        case "txt":
            kind = .txt
            promptLines = translation.isEmpty
                ? content.components(separatedBy: "\n")
                : LyricsTranslationMerger.mergePlainWithJaTxt(primaryText: content, translationText: translation).map(\.text)
        default:
            return
        }
    }

    /// `getExpectedTranslationLineCount`: how many lines a pasted translation must have.
    var expectedTranslationCount: Int {
        switch kind {
        case .lrc: timedLines.count
        case .txt: promptLines.count
        case nil: 0
        }
    }
}

/// The lyrics context menu (`handleLyricsContextMenu`): items the state does not allow are left out, not greyed.
struct LyricsMenuItem: Equatable {
    enum Action: Equatable { case openEditor, copyPrompt, pasteTranslation }
    let action: Action
    let label: String
    let separatorBefore: Bool
}

enum LyricsMenu {
    static func items(context: LyricsContext, hasSong: Bool) -> [LyricsMenuItem] {
        guard hasSong else { return [] }
        var items = [LyricsMenuItem(action: .openEditor, label: context.kind == .lrc ? "同期歌詞を編集..." : "同期歌詞を作成...", separatorBefore: false)]
        if context.kind != nil, !context.promptLines.isEmpty {
            items.append(LyricsMenuItem(action: .copyPrompt, label: "和訳用プロンプトをコピー", separatorBefore: true))
        }
        if context.kind != nil, context.expectedTranslationCount > 0 {
            items.append(LyricsMenuItem(action: .pasteTranslation, label: "和訳の貼り付けで保存...", separatorBefore: false))
        }
        return items
    }
}

/// Texts of the lyrics pane and the fullscreen view when there is nothing to show.
enum LyricsGuidance {
    /// `displayNoLyrics` (`<br>` after the first line).
    static let noLyricsLines = ["曲名と同じ名前の", ".lrc または .txt ファイルが見つかりませんでした。"]
    /// `#lyrics-view` before a song is loaded, and the fullscreen view's `.fs-no-lyrics`.
    static let noSong = "歌詞はありません"
}

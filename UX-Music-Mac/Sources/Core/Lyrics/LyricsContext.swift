import Foundation

// The state `lyrics-manager.ts` keeps about the loaded lyrics (`currentLyricsType`, `currentLyrics`,
// `cachedTranslationPromptLines`, `cachedLyricsFileBase`) and the context menu built from it.

/// What the lyrics of the playing song allow: the kind, the timed lines and the lines of the
/// translation prompt, the base name the lyrics files are saved under.
struct LyricsContext: Equatable {
    enum Kind: Equatable { case lrc, txt }

    var kind: Kind?
    /// `state.currentLyrics` for a synced lyric (strict web parse, see `LyricsTranslation.parseLRC`).
    var timedLines: [WebLrcLine] = []
    /// `cachedTranslationPromptLines`: the English lines the prompt numbers.
    var promptLines: [String] = []
    var fileBase = ""

    static let none = LyricsContext()

    init() {}

    /// Red-phase stub.
    init(lyrics: SongLyrics?, path: String?, title: String?) {}

    /// `getExpectedTranslationLineCount`: how many lines a pasted translation must have.
    var expectedTranslationCount: Int { 0 }
}

/// The lyrics context menu (`handleLyricsContextMenu`): items the state does not allow are left out, not greyed.
struct LyricsMenuItem: Equatable {
    enum Action: Equatable { case openEditor, copyPrompt, pasteTranslation }
    let action: Action
    let label: String
    let separatorBefore: Bool
}

enum LyricsMenu {
    static func items(context: LyricsContext, hasSong: Bool) -> [LyricsMenuItem] { [] }
}

/// Texts of the lyrics pane and the fullscreen view when there is nothing to show.
enum LyricsGuidance {
    /// `displayNoLyrics` (`<br>` after the first line).
    static let noLyricsLines = ["", ""]
    /// `#lyrics-view` before a song is loaded, and the fullscreen view's `.fs-no-lyrics`.
    static let noSong = ""
}

/// Feedback for lyrics files dropped on the window (`lyrics-added-notification`).
enum LyricsDropFeedback {
    static func message(count: Int) -> String { "" }
    /// The event's payload is the number of files copied.
    static func count(from payload: Data) -> Int? { nil }
}

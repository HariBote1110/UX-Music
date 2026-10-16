import Foundation

// Ported from src/renderer/js/features/lyrics-translation.ts (the desktop renderer). Go and the renderer
// are the source of truth: the prompt text, the `.ja.lrc` / `.ja.txt` bodies and the paste parser must
// stay byte-for-byte what the web UI writes, because the files are shared between both apps.

/// One entry of the web's `parseLRC`: strict `[mm:ss.xx]` tags only, every tag on a line becomes an entry.
struct WebLrcLine: Equatable, Sendable {
    var time: Double
    var text: String
    var sourceLine: Int
}

enum LyricsTranslation {
    /// Red-phase stub.
    static func parseLRC(_ content: String) -> [WebLrcLine] { [] }

    /// `[mm:ss.xx]`, the prefix of a `.ja.lrc` line.
    static func formatTimestamp(_ seconds: Double) -> String { "" }

    /// Shown in the prompt in place of an empty English line.
    static let interludePlaceholder = ""

    static func buildPrompt(title: String, artist: String, lines: [String]) -> String { "" }

    static func buildJaLrcFileContent(english: [WebLrcLine], jaLines: [String]) -> String { "" }

    static func buildJaTxtFileContent(jaLines: [String], englishLines: [String]?) -> String { "" }

    enum PasteResult: Equatable {
        case lines([String])
        case failure(String)
    }

    static func parseNumberedLines(_ pasted: String, expectedCount: Int) -> PasteResult { .failure("") }

    /// The file stem of the song with `_` read as a space, as Go's `FindLyrics` looks it up.
    static func deriveFileBase(path: String?, title: String?) -> String { "" }

    /// Go's `SanitizeFileName`: characters that are invalid in file names become `_`.
    static func sanitiseFileName(_ name: String) -> String { name }

    /// The base name of the lyrics files: Go's candidate (underscores read as spaces, then sanitised) or,
    /// without one, the name derived from the song.
    static func fileBase(goBase: String?, path: String?, title: String?) -> String { "" }
}

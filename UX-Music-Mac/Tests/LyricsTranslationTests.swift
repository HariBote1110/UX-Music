import Foundation
import Testing
@testable import UX_Music

/// Mirrors `lyrics-translation.test.ts` of the desktop renderer, plus the file-name rules of Go's `FindLyrics`.
struct WebLrcParseTests {
    @Test func preservesTimeOrder() {
        let lines = LyricsTranslation.parseLRC("[00:02.00]Second\n[00:01.00]First\n")
        #expect(lines[0].text == "First")
        #expect(lines[0].time == 1)
        #expect(lines[1].time == 2)
    }

    @Test func forcesStrictlyIncreasingTimesWhenTagsDuplicate() {
        let lines = LyricsTranslation.parseLRC("[01:00.00]A\n[01:00.00]B\n[01:00.00]C")
        #expect(lines[0].time == 60)
        #expect(lines[1].time > lines[0].time)
        #expect(lines[2].time > lines[1].time)
    }

    @Test func everyTagOnALineBecomesAnEntryAndKeepsTheSourceLine() {
        let lines = LyricsTranslation.parseLRC("[00:01.00][00:05.50]Chorus\n[00:03.00]Verse")
        #expect(lines.map(\.text) == ["Chorus", "Verse", "Chorus"])
        #expect(lines.map(\.sourceLine) == [0, 1, 0])
        #expect(lines[2].time == 5.5)
    }

    @Test func blankTextBecomesASingleSpaceAndThreeDigitFractionsAreMilliseconds() {
        let lines = LyricsTranslation.parseLRC("[00:01.50]\n[00:02.345]x")
        #expect(lines[0].text == " ")
        #expect(lines[0].time == 1.5)
        #expect(abs(lines[1].time - 2.345) < 1e-9)
    }

    @Test func linesWithoutATagAreDropped() {
        #expect(LyricsTranslation.parseLRC("[ti:Title]\nplain\n[00:01.00]A").map(\.text) == ["A"])
    }
}

struct TranslationPromptTests {
    @Test func includesTitleAndNumberedLines() {
        let prompt = LyricsTranslation.buildPrompt(title: "Test", artist: "Unit", lines: ["Hello", "World"])
        #expect(prompt.contains("Title: Test"))
        #expect(prompt.contains("Artist: Unit"))
        #expect(prompt.contains("1. Hello"))
        #expect(prompt.contains("2. World"))
        #expect(prompt.contains("exactly 2 lines"))
    }

    @Test func usesTheInterludePlaceholderForBlankLines() {
        let prompt = LyricsTranslation.buildPrompt(title: "T", artist: "A", lines: ["a", "", "c"])
        #expect(prompt.contains("3. c"))
        #expect(prompt.contains("2. [INTERLUDE:"))
    }

    @Test func treatsInterludeMarkersAsInterludes() {
        let prompt = LyricsTranslation.buildPrompt(title: "T", artist: "A", lines: ["a", "[間奏]", "c"])
        #expect(prompt.contains("2. [INTERLUDE:"))
        #expect(!prompt.contains("2. [間奏]"))
    }

    @Test func fallsBackToPlaceholdersForMissingTitleAndArtist() {
        let prompt = LyricsTranslation.buildPrompt(title: "  ", artist: "", lines: ["a"])
        #expect(prompt.contains("Title: (untitled)"))
        #expect(prompt.contains("Artist: (unknown artist)"))
    }

    @Test func hasTheExactWebLayout() {
        let prompt = LyricsTranslation.buildPrompt(title: "T", artist: "A", lines: ["Hi", "", "Bye"])
        let expected = [
            "The following is song lyrics in English. Translate into natural Japanese so that numbered item N in your output corresponds to line N of the list below (same count, no skipping).",
            "There are exactly 3 lines. You must return exactly 3 numbered items (1. … through 3. …). No extra commentary before the list.",
            "If a line is an interlude (marked with [INTERLUDE: …]), keep the same number in your list, but you may leave the text after the number empty. The app hides Japanese on blank English lines. Never renumber or merge a later line into the interlude’s number.",
            "Output format: a numbered list in Japanese only. No titles or explanations before 1.",
            "",
            "Title: T",
            "Artist: A",
            "",
            "English lines (one list item = one LRC/line slot; do not change numbering):",
            "1. Hi",
            "2. \(LyricsTranslation.interludePlaceholder)",
            "3. Bye"
        ].joined(separator: "\n")
        #expect(prompt == expected)
        #expect(LyricsTranslation.interludePlaceholder.hasPrefix("[INTERLUDE: no English line on this line"))
        #expect(LyricsTranslation.interludePlaceholder.hasSuffix("do NOT move the next verse up into this number]"))
    }
}

struct TranslationFileContentTests {
    @Test func formatsTimestampsWithCentiseconds() {
        #expect(LyricsTranslation.formatTimestamp(65.5) == "[01:05.50]")
        #expect(LyricsTranslation.formatTimestamp(0) == "[00:00.00]")
        #expect(LyricsTranslation.formatTimestamp(.nan) == "[00:00.00]")
    }

    @Test func centisecondsNeverReachOneHundred() {
        #expect(LyricsTranslation.formatTimestamp(59.999) == "[00:59.99]")
    }

    @Test func addsOneJapaneseLinePerEnglishTimedLine() {
        let english = LyricsTranslation.parseLRC("[00:00.00]A\n[00:01.00]B")
        let text = LyricsTranslation.buildJaLrcFileContent(english: english, jaLines: ["あ", "い"])
        #expect(text == "[00:00.00] あ\n[00:01.00] い\n")
    }

    @Test func writesTheTimestampOnlyForBlankEnglishLines() {
        let english = LyricsTranslation.parseLRC("[00:00.00]A\n[00:01.00]\n[00:02.00]C")
        let text = LyricsTranslation.buildJaLrcFileContent(english: english, jaLines: ["あ", "間奏", "う"])
        #expect(text == "[00:00.00] あ\n[00:01.00]\n[00:02.00] う\n")
        #expect(!text.contains("間奏"))
    }

    @Test func aMissingJapaneseLineBecomesASpace() {
        let english = LyricsTranslation.parseLRC("[00:00.00]A\n[00:01.00]B")
        #expect(LyricsTranslation.buildJaLrcFileContent(english: english, jaLines: ["あ", "  "]) == "[00:00.00] あ\n[00:01.00]  \n")
    }

    @Test func noEnglishLinesGiveAnEmptyFile() {
        #expect(LyricsTranslation.buildJaLrcFileContent(english: [], jaLines: ["あ"]) == "")
    }

    @Test func clearsSavedTextForBlankEnglishRowsOfAJaTxt() {
        let text = LyricsTranslation.buildJaTxtFileContent(jaLines: ["いち", "間奏", "さん"], englishLines: ["One", "", "Three"])
        #expect(text == "いち\n\nさん\n")
    }

    @Test func jaTxtTrimsTrailingWhitespaceOnly() {
        #expect(LyricsTranslation.buildJaTxtFileContent(jaLines: ["  い  ", "ろ"], englishLines: nil) == "  い\nろ\n")
    }
}

struct PastedTranslationParseTests {
    @Test func parsesANumberedList() {
        #expect(LyricsTranslation.parseNumberedLines("1. 一\n2. 二\n", expectedCount: 2) == .lines(["一", "二"]))
    }

    @Test func acceptsFullwidthDigitsAndOtherSeparators() {
        #expect(LyricsTranslation.parseNumberedLines("１. 一\n２) 二\n3、三\n4：四", expectedCount: 4) == .lines(["一", "二", "三", "四"]))
    }

    @Test func missingNumbersBecomeEmptyLines() {
        #expect(LyricsTranslation.parseNumberedLines("1. 一\n3. 三", expectedCount: 3) == .lines(["一", "", "三"]))
    }

    @Test func numbersBeyondTheExpectedCountAreIgnored() {
        #expect(LyricsTranslation.parseNumberedLines("1. 一\n2. 二\n9. 九", expectedCount: 2) == .lines(["一", "二"]))
    }

    @Test func acceptsUnnumberedLinesWhenTheCountMatches() {
        #expect(LyricsTranslation.parseNumberedLines("一\n\n二", expectedCount: 2) == .lines(["一", "二"]))
    }

    @Test func rejectsEmptyInputAndNoLines() {
        #expect(LyricsTranslation.parseNumberedLines("   \n", expectedCount: 2) == .failure("貼り付け内容が空です"))
        #expect(LyricsTranslation.parseNumberedLines("x", expectedCount: 0) == .failure("歌詞行がありません"))
    }

    @Test func reportsTheLineCountMismatch() {
        #expect(LyricsTranslation.parseNumberedLines("一\n二\n三", expectedCount: 2)
            == .failure("行数が一致しません（英語歌詞 2 行に対し、空行除く 3 行）。1. 2. … の番号付き形式で貼り付けてください。"))
    }
}

struct LyricsFileBaseTests {
    @Test func usesTheFileStemWithUnderscoresAsSpaces() {
        #expect(LyricsTranslation.deriveFileBase(path: "/M/a/foo_bar.mp3", title: nil) == "foo bar")
    }

    @Test func fallsBackToTheTitleWithoutAPath() {
        #expect(LyricsTranslation.deriveFileBase(path: nil, title: " my_title ") == "my title")
        #expect(LyricsTranslation.deriveFileBase(path: "  ", title: "T") == "T")
        #expect(LyricsTranslation.deriveFileBase(path: nil, title: nil) == "")
    }

    @Test func keepsDotsInsideTheStem() {
        #expect(LyricsTranslation.deriveFileBase(path: "/M/01. Intro.flac", title: nil) == "01. Intro")
        #expect(LyricsTranslation.deriveFileBase(path: "C:\\M\\x.y.mp3", title: nil) == "x.y")
    }

    @Test func sanitisesLikeGo() {
        #expect(LyricsTranslation.sanitiseFileName("a<b>c:d\"e/f\\g|h?i*j") == "a_b_c_d_e_f_g_h_i_j")
    }

    @Test func goBaseWinsAndIsReadLikeFindLyrics() {
        #expect(LyricsTranslation.fileBase(goBase: " a_b ", path: "/x/other.mp3", title: "t") == "a b")
        #expect(LyricsTranslation.fileBase(goBase: "a:b", path: nil, title: nil) == "a_b")
        #expect(LyricsTranslation.fileBase(goBase: nil, path: "/x/c_d.mp3", title: "t") == "c d")
        #expect(LyricsTranslation.fileBase(goBase: "  ", path: "/x/c_d.mp3", title: "t") == "c d")
    }
}

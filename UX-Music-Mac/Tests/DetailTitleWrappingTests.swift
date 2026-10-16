import Testing
@testable import UX_Music

struct DetailTitleWrappingTests {
    private let nbsp = "\u{00A0}"

    @Test func spacesInsideSquareBracketsBecomeNoBreakSpaces() {
        #expect(DetailTitleWrapping.keepingBracketedRunsTogether("LAST BEST [Disc 1]") == "LAST BEST [Disc\(nbsp)1]")
    }

    @Test func roundAndFullWidthBracketsAreKeptTogetherToo() {
        #expect(DetailTitleWrapping.keepingBracketedRunsTogether("Song (feat. A B)") == "Song (feat.\(nbsp)A\(nbsp)B)")
        #expect(DetailTitleWrapping.keepingBracketedRunsTogether("曲 【Live ver】") == "曲 【Live\(nbsp)ver】")
    }

    @Test func spacesOutsideBracketsAreUntouched() {
        #expect(DetailTitleWrapping.keepingBracketedRunsTogether("A B C") == "A B C")
        #expect(DetailTitleWrapping.keepingBracketedRunsTogether("") == "")
    }

    @Test func anUnclosedBracketStopsAtTheEndOfTheText() {
        #expect(DetailTitleWrapping.keepingBracketedRunsTogether("X [a b") == "X [a\(nbsp)b")
    }

    @Test func nestedBracketsStayTogetherUntilTheOutermostCloses() {
        #expect(DetailTitleWrapping.keepingBracketedRunsTogether("[a (b c) d] e f") == "[a\(nbsp)(b\(nbsp)c)\(nbsp)d] e f")
    }
}

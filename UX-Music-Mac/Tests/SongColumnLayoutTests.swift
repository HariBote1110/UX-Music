import CoreGraphics
import Testing
@testable import UX_Music

struct SongColumnLayoutTests {
    private func width(_ column: SongColumn, in layout: [SongColumnLayout.Placed]) -> CGFloat? {
        layout.first { $0.column == column }?.width
    }

    @Test func fixedColumnsKeepTheWebWidths() {
        let layout = SongColumnLayout.resolve(availableWidth: 1000, visible: SongColumn.allCases)
        #expect(width(.index, in: layout) == 40)
        #expect(width(.artwork, in: layout) == 56)
        #expect(width(.hires, in: layout) == 40)
        #expect(width(.duration, in: layout) == 70)
        #expect(width(.playCount, in: layout) == 60)
    }

    @Test func flexibleColumnsShareTheRestInTheWebRatio() throws {
        let layout = SongColumnLayout.resolve(availableWidth: 1000, visible: SongColumn.allCases)
        // 1000 - 32 padding - 70 gaps - 266 fixed = 632 to share as 5 : 4 : 4.
        let title = try #require(width(.title, in: layout))
        let artist = try #require(width(.artist, in: layout))
        let album = try #require(width(.album, in: layout))
        #expect(abs(title - 632 * 5 / 13) < 0.001)
        #expect(abs(artist - 632 * 4 / 13) < 0.001)
        #expect(artist == album)
    }

    @Test func rowFillsTheAvailableWidth() {
        let layout = SongColumnLayout.resolve(availableWidth: 900, visible: SongColumn.allCases)
        let total = layout.reduce(0) { $0 + $1.width } + CGFloat(layout.count - 1) * 10 + 32
        #expect(abs(total - 900) < 0.001)
    }

    @Test func narrowWidthsDropHiResThenPlayCountThenAlbum() {
        // 479pt is the song list's width in a 1024pt window.
        let narrow = SongColumnLayout.resolve(availableWidth: 479, visible: SongColumn.allCases).map(\.column)
        #expect(!narrow.contains(.hires))
        #expect(!narrow.contains(.playCount))
        #expect(narrow.contains(.album))

        let tiny = SongColumnLayout.resolve(availableWidth: 400, visible: SongColumn.allCases).map(\.column)
        #expect(!tiny.contains(.album))
        #expect(tiny.contains(.title) && tiny.contains(.artist))
    }

    @Test func theTitleIsNeverDropped() {
        let layout = SongColumnLayout.resolve(availableWidth: 100, visible: SongColumn.allCases).map(\.column)
        #expect(layout.contains(.title))
    }

    @Test func theRowNeverOverflowsTheAvailableWidth() {
        // A 600pt right pane leaves roughly 133...197pt in a 960...1024pt window; nothing may be cut off.
        for available in stride(from: CGFloat(120), through: 1000, by: 1) {
            let layout = SongColumnLayout.resolve(availableWidth: available, visible: SongColumn.allCases)
            let total = layout.reduce(0) { $0 + $1.width } + CGFloat(layout.count - 1) * SongColumnLayout.gap
                + SongColumnLayout.horizontalPadding * 2
            #expect(total <= available + 0.001, "overflow at \(available)pt")
        }
    }

    @Test func extremelyNarrowWidthsDropIndexAndArtworkLast() {
        let narrow = SongColumnLayout.resolve(availableWidth: 197, visible: SongColumn.allCases).map(\.column)
        #expect(narrow.contains(.title))
        #expect(!narrow.contains(.artist) && !narrow.contains(.album))
    }

    @Test func titleKeepsItsReadableFloor() throws {
        let layout = SongColumnLayout.resolve(availableWidth: 479, visible: SongColumn.allCases)
        #expect(try #require(width(.title, in: layout)) >= 90)
        #expect(try #require(width(.artist, in: layout)) >= 56)
    }

    @Test func onlyTheRequestedColumnsAreLaidOut() {
        let layout = SongColumnLayout.resolve(availableWidth: 800, visible: [.index, .artwork, .title, .duration])
        #expect(layout.map(\.column) == [.index, .artwork, .title, .duration])
    }

    @Test func lockedFlagsMatchTheWebConfig() {
        #expect(SongColumn.allCases.filter(\.isLocked) == [.index, .artwork, .title])
    }
}

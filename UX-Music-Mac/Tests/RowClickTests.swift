import AppKit
import Testing
@testable import UX_Music

struct RowClickTests {
    @Test func aPlainClickPlays() {
        #expect(RowClick.action(for: []) == .play)
        #expect(RowClick.action(for: [.shift]) == .play)
        #expect(RowClick.action(for: [.option]) == .play)
    }

    @Test func commandClickTogglesTheSelection() {
        #expect(RowClick.action(for: [.command]) == .toggleSelection)
        #expect(RowClick.action(for: [.command, .shift]) == .toggleSelection)
    }

    @Test func controlClickIsTheSecondaryClickAndNeverPlaysOrSelects() {
        #expect(RowClick.action(for: [.control]) == .ignore)
        #expect(RowClick.action(for: [.control, .shift]) == .ignore)
    }

    @Test func commandWinsOverControl() {
        #expect(RowClick.action(for: [.command, .control]) == .toggleSelection)
    }
}

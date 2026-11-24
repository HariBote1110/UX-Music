import Testing
@testable import UX_Music

/// Keys of `handleEditorKeyDown`. T and I ignore case and Shift; with ⌘ or ⌃ held only Z (undo) counts.
struct LrcEditorShortcutTests {
    private func resolve(_ character: String?, code: UInt16 = 0, command: Bool = false, control: Bool = false,
                         option: Bool = false, shift: Bool = false) -> LrcEditorShortcut? {
        LrcEditorShortcut.resolve(keyCode: code, character: character, command: command, control: control, option: option, shift: shift)
    }

    @Test func tStampsAndIInsertsAnInterlude() {
        #expect(resolve("t") == .timestamp)
        #expect(resolve("T", shift: true) == .timestamp)
        #expect(resolve("i") == .interlude)
        #expect(resolve("I", shift: true) == .interlude)
    }

    @Test func commandZUndoes() {
        #expect(resolve("z", command: true) == .undo)
        #expect(resolve("z", control: true) == .undo)
        #expect(resolve("z") == nil)
        // ⌘⇧Z is the redo chord; with no redo it must be ignored, not treated as another undo.
        #expect(resolve("Z", command: true, shift: true) == nil)
        #expect(resolve("z", control: true, shift: true) == nil)
    }

    @Test func otherCommandChordsAreLeftAlone() {
        #expect(resolve("t", command: true) == nil)
        #expect(resolve("i", control: true) == nil)
        #expect(resolve("c", command: true) == nil)
    }

    @Test func arrowsMoveTheSelection() {
        #expect(resolve(nil, code: 126) == .previousLine)
        #expect(resolve(nil, code: 125) == .nextLine)
    }

    @Test func spaceTogglesPlaybackOnlyWithoutModifiers() {
        #expect(resolve(" ", code: 49) == .togglePlayback)
        #expect(resolve(" ", code: 49, command: true) == nil)
        #expect(resolve(" ", code: 49, option: true) == nil)
        #expect(resolve(" ", code: 49, shift: true) == nil)
    }

    @Test func otherKeysDoNothing() {
        #expect(resolve("a") == nil)
        #expect(resolve("1") == nil)
        #expect(resolve(nil, code: 53) == nil)
    }
}

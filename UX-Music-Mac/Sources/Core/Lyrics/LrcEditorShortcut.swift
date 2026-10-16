import Foundation

/// The editor's keys (`handleEditorKeyDown` in lrc-editor.ts): T stamps, I inserts an interlude, ⌘Z undoes,
/// ↑ / ↓ move the selection, Space toggles playback.
enum LrcEditorShortcut: Equatable {
    case timestamp, interlude, undo, previousLine, nextLine, togglePlayback

    static let arrowUpKeyCode: UInt16 = 126
    static let arrowDownKeyCode: UInt16 = 125
    static let spaceKeyCode: UInt16 = 49

    /// Red-phase stub.
    static func resolve(keyCode: UInt16, character: String?, command: Bool, control: Bool, option: Bool, shift: Bool) -> LrcEditorShortcut? { nil }
}

import Foundation

/// The editor's keys (`handleEditorKeyDown` in lrc-editor.ts): T stamps, I inserts an interlude, ⌘Z undoes,
/// ↑ / ↓ move the selection, Space toggles playback.
enum LrcEditorShortcut: Equatable {
    case timestamp, interlude, undo, previousLine, nextLine, togglePlayback

    static let arrowUpKeyCode: UInt16 = 126
    static let arrowDownKeyCode: UInt16 = 125
    static let spaceKeyCode: UInt16 = 49

    /// `character` is the key without modifiers (`charactersIgnoringModifiers`). The web accepts T and I with
    /// ⌘ or ⌃ held too; the native app leaves those chords alone, which also keeps ⌘T-style shortcuts free.
    /// ⌘⇧Z / ⌃⇧Z is deliberately not an undo either: the model has no redo, so the chord is ignored
    /// rather than rewinding a second edit (which is what treating it as undo did).
    static func resolve(keyCode: UInt16, character: String?, command: Bool, control: Bool, option: Bool, shift: Bool) -> LrcEditorShortcut? {
        let key = character?.lowercased()
        if command || control { return key == "z" && !shift ? .undo : nil }
        switch keyCode {
        case arrowUpKeyCode: return .previousLine
        case arrowDownKeyCode: return .nextLine
        case spaceKeyCode: return option || shift ? nil : .togglePlayback
        default: break
        }
        switch key {
        case "t": return .timestamp
        case "i": return .interlude
        default: return nil
        }
    }
}

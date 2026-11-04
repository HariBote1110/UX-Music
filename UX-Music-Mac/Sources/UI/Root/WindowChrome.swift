import AppKit
import SwiftUI

enum WindowPersistence {
    @MainActor
    static func configure(_ window: NSWindow) {
        // SwiftUI still needs window restoration to reopen the window and restore its frame.
        window.disableSnapshotRestoration()
    }
}

/// Makes the dark web-UI colours reach the window's top edge: no title bar, content under it, and
/// the window's own background set to the web UI's `--bg-dark`, so no system material shows through.
struct WindowChrome: NSViewRepresentable {
    func makeNSView(context: Context) -> NSView { ChromeView() }
    func updateNSView(_ nsView: NSView, context: Context) {}

    private final class ChromeView: NSView {
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            guard let window else { return }
            WindowPersistence.configure(window)
            window.titlebarAppearsTransparent = true
            window.titleVisibility = .hidden
            window.styleMask.insert(.fullSizeContentView)
            window.isMovableByWindowBackground = false
            window.backgroundColor = NSColor(srgbRed: 0x1C / 255, green: 0x1C / 255, blue: 0x1E / 255, alpha: 1)
            // The search field must not own the keyboard at launch (the web UI's input is not focused),
            // or Space and 0 would be typed into it instead of controlling playback.
            for delay in [0.0, 0.3, 1.0] {
                DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak window] in
                    guard let window, window.firstResponder is NSText else { return }
                    window.makeFirstResponder(nil)
                }
            }
        }
    }
}

/// The 32px `.title-bar` strip (layout.css): a drag region for the window, with the traffic lights
/// sitting on it. Double-click zooms, like a title bar.
struct TitleBarStrip: View {
    var body: some View {
        Rectangle()
            .fill(Theme.titleBarBackground)
            .frame(height: Theme.Metrics.titleBarHeight)
            .overlay(WindowDragArea())
    }
}

struct WindowDragArea: NSViewRepresentable {
    func makeNSView(context: Context) -> NSView { DragView() }
    func updateNSView(_ nsView: NSView, context: Context) {}

    private final class DragView: NSView {
        override var mouseDownCanMoveWindow: Bool { false }
        override func mouseDown(with event: NSEvent) {
            if event.clickCount == 2 {
                window?.performZoom(nil)
            } else {
                window?.performDrag(with: event)
            }
        }
    }
}

/// Window-level keys the web UI handles: Space toggles playback, 0 seeks to the start (neither
/// while a text field is being edited), Esc clears the song selection (or closes the library
/// popup, or an open modal) before it falls through to its "back" behaviour, Delete / Backspace
/// removes the selected songs after a confirmation, and ⌘C / ⌘V copy and paste songs.
@MainActor
final class KeyCommandMonitor {
    private var monitor: Any?
    private var clickMonitor: Any?

    func install(model: AppModel) {
        guard monitor == nil else { return }
        // A click outside the text field being edited ends the edit, like blurring the web UI's input.
        clickMonitor = NSEvent.addLocalMonitorForEvents(matching: .leftMouseDown) { event in
            nonisolated(unsafe) let captured = event
            MainActor.assumeIsolated { Self.blurSearchIfClickedElsewhere(captured) }
            return event
        }
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak model] event in
            guard let model else { return event }
            // Local monitors run on the main thread; NSEvent itself is not Sendable.
            nonisolated(unsafe) let captured = event
            let handled = MainActor.assumeIsolated { Self.handle(captured, model: model) }
            return handled ? nil : event
        }
    }

    func remove() {
        if let monitor { NSEvent.removeMonitor(monitor) }
        if let clickMonitor { NSEvent.removeMonitor(clickMonitor) }
        monitor = nil
        clickMonitor = nil
    }

    private static func blurSearchIfClickedElsewhere(_ event: NSEvent) {
        guard let window = event.window, let editor = window.firstResponder as? NSText,
              let field = editor.delegate as? NSView, let content = window.contentView else { return }
        var view = content.hitTest(content.convert(event.locationInWindow, from: nil))
        while let current = view {
            if current === field || current === editor { return }
            view = current.superview
        }
        window.makeFirstResponder(nil)
    }

    private static func handle(_ event: NSEvent, model: AppModel) -> Bool {
        let modifiers = event.modifierFlags.intersection(.deviceIndependentFlagsMask).subtracting([.capsLock, .numericPad])
        let isEditingText = event.window?.firstResponder is NSText
        if model.modals.isPresenting { return handleModalKey(event, modifiers: modifiers, model: model) }
        // The CD sheets sit above the page: Esc closes them, and Space / 0 must not control playback behind them.
        if model.route == .cdRip, model.cdRip.sheet != nil {
            guard modifiers.isEmpty, event.keyCode == 53 else { return false }
            model.cdRip.closeSheet()
            return true
        }
        if model.fullscreen.isOpen, modifiers.isEmpty, event.keyCode == 53 { model.fullscreen.close(); return true }
        // The UX Sync sheet sits above the settings page, so Esc closes it first.
        if model.sync.isSheetOpen, modifiers.isEmpty, event.keyCode == 53 { model.sync.closeSheet(); return true }
        // The settings page closes on Esc even from its search box, like the web page's document listener.
        if model.isSettingsOpen, modifiers.isEmpty, event.keyCode == 53 { model.closeSettings(); return true }
        if model.isDevicePopupOpen, modifiers.isEmpty, event.keyCode == 53 { model.isDevicePopupOpen = false; return true }
        if let editor = model.lrcEditor, !isEditingText {
            if editor.isHelpVisible, modifiers.isEmpty, event.keyCode == 53 { editor.isHelpVisible = false; return true }
            if let shortcut = LrcEditorShortcut.resolve(
                keyCode: event.keyCode, character: event.charactersIgnoringModifiers,
                command: modifiers.contains(.command), control: modifiers.contains(.control),
                option: modifiers.contains(.option), shift: modifiers.contains(.shift)) {
                editor.perform(shortcut)
                return true
            }
        }
        if modifiers == .command, !isEditingText {
            switch event.keyCode {
            case 8: model.copySelection(); return true // ⌘C
            case 9: model.pasteIntoOpenPlaylist(); return true // ⌘V
            default: return false
            }
        }
        guard modifiers.isEmpty else { return false }
        switch event.keyCode {
        case 53: // Esc
            if isEditingText { event.window?.makeFirstResponder(nil); return true }
            if model.isLibraryPopupOpen { model.isLibraryPopupOpen = false; return true }
            if !model.selectedSongIDs.isEmpty { model.selectedSongIDs.removeAll(); return true }
            return false
        case 51 where !isEditingText && !model.selectedSongIDs.isEmpty, 117 where !isEditingText && !model.selectedSongIDs.isEmpty: // Backspace / Delete
            model.confirmDeleteSelection()
            return true
        case 49 where !isEditingText: // Space
            model.player.requestPlayPause()
            return true
        case 29 where !isEditingText: // 0 (main row)
            model.player.seek(to: 0)
            return true
        default:
            return false
        }
    }

    /// While a modal is open: Esc closes it, Return confirms a modal without an input field; every
    /// other key goes to the modal's own fields (Space and 0 must not control playback behind it).
    private static func handleModalKey(_ event: NSEvent, modifiers: NSEvent.ModifierFlags, model: AppModel) -> Bool {
        guard modifiers.isEmpty else { return false }
        switch event.keyCode {
        case 53:
            model.modals.dismissTopmost()
            return true
        case 36, 76:
            guard let request = model.modals.input, !request.requiresInput else { return false }
            model.modals.submit("")
            return true
        default:
            return false
        }
    }
}

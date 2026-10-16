import AppKit
import SwiftUI

/// Makes the dark web-UI colours reach the window's top edge: no title bar, content under it, and
/// the window's own background set to the web UI's `--bg-dark`, so no system material shows through.
struct WindowChrome: NSViewRepresentable {
    func makeNSView(context: Context) -> NSView { ChromeView() }
    func updateNSView(_ nsView: NSView, context: Context) {}

    private final class ChromeView: NSView {
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            guard let window else { return }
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

private struct WindowDragArea: NSViewRepresentable {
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
/// while a text field is being edited), and Esc clears the song selection (or closes the library
/// popup) before it falls through to its "back" behaviour.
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
        guard modifiers.isEmpty else { return false }
        let isEditingText = event.window?.firstResponder is NSText
        switch event.keyCode {
        case 53: // Esc
            if isEditingText { event.window?.makeFirstResponder(nil); return true }
            if model.isLibraryPopupOpen { model.isLibraryPopupOpen = false; return true }
            if !model.selectedSongIDs.isEmpty { model.selectedSongIDs.removeAll(); return true }
            return false
        case 49 where !isEditingText: // Space
            model.player.togglePlayPause()
            return true
        case 29 where !isEditingText: // 0 (main row)
            model.player.seek(to: 0)
            return true
        default:
            return false
        }
    }
}

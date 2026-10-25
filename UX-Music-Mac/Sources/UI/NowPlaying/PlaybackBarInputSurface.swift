import AppKit
import SwiftUI

/// An undrawn `.playback-bar` background consumes secondary clicks; SwiftUI handles primary input.
struct PlaybackBarInputSurface: NSViewRepresentable {
    func makeNSView(context: Context) -> InputView { InputView() }
    func updateNSView(_ nsView: InputView, context: Context) {}

    final class InputView: NSView {
        override func hitTest(_ point: NSPoint) -> NSView? {
            guard let event = NSApp.currentEvent else { return nil }
            let secondary = event.type == .rightMouseDown || event.type == .rightMouseUp
                || ((event.type == .leftMouseDown || event.type == .leftMouseUp) && event.modifierFlags.contains(.control))
            guard secondary else { return nil }
            let local = convert(point, from: superview)
            return PlaybackBarHitRegion.contains(local, in: bounds) ? self : nil
        }
        override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
        override func mouseDown(with event: NSEvent) {}
        override func mouseUp(with event: NSEvent) {}
        override func rightMouseDown(with event: NSEvent) {}
        override func rightMouseUp(with event: NSEvent) {}
    }
}

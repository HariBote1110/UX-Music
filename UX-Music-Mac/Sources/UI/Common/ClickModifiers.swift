import AppKit

/// Modifier keys of the click being handled. SwiftUI's tap gestures do not pass them on, so they are
/// read from the event AppKit is dispatching.
@MainActor
enum ClickModifiers {
    #if DEBUG
    /// Set by `DebugInputScript` while it delivers a synthetic event: `NSApp.currentEvent` is not
    /// updated for events passed straight to `NSApp.sendEvent`.
    static var debugOverride: NSEvent.ModifierFlags?
    #endif

    static var current: NSEvent.ModifierFlags {
        #if DEBUG
        if let debugOverride { return debugOverride }
        #endif
        return (NSApp.currentEvent?.modifierFlags ?? NSEvent.modifierFlags).intersection(.deviceIndependentFlagsMask)
    }

    /// 1 for a single click, 2 for the second click of a double click.
    static var clickCount: Int {
        // `clickCount` raises on a non-mouse event.
        guard let event = NSApp.currentEvent, [.leftMouseDown, .leftMouseUp].contains(event.type) else { return 1 }
        return event.clickCount
    }
}

import AppKit
import SwiftUI

/// The area the embed's WKWebView is shown in. The web view is moved in when the slot appears and parked
/// again when it goes (the placement keeps the page alive in between).
struct EmbedVideoSlot: NSViewRepresentable {
    let session: YouTubeEmbedSession
    var cornerRadius: CGFloat = 8

    func makeNSView(context: Context) -> SlotView {
        let view = SlotView()
        view.session = session
        view.wantsLayer = true
        view.layer?.cornerRadius = cornerRadius
        view.layer?.masksToBounds = true
        view.layer?.backgroundColor = NSColor.black.cgColor
        return view
    }

    func updateNSView(_ view: SlotView, context: Context) {
        view.layer?.cornerRadius = cornerRadius
        // The representable can be re-created with another session while the view lives on:
        // follow it, or the new session never attaches and the old one stays attached.
        guard view.session !== session else { return }
        if view.window != nil { view.session?.detach(slot: view) }
        view.session = session
        if view.window != nil { session.attach(slot: view) }
    }

    static func dismantleNSView(_ view: SlotView, coordinator: ()) {
        view.session?.detach(slot: view)
    }

    final class SlotView: NSView {
        weak var session: YouTubeEmbedSession?
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            if window != nil { session?.attach(slot: self) } else { session?.detach(slot: self) }
        }
    }
}

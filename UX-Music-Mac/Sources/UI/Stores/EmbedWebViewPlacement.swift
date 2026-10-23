import AppKit
import WebKit

/// Where the embed's WKWebView lives. WebKit keeps a page running only while its view is in a visible
/// window, so the view is either inside the slot a SwiftUI view offers (right pane or fullscreen video area)
/// or parked in a tiny helper window that stays on screen.
@MainActor
final class EmbedWebViewPlacement {
    private(set) var webView: WKWebView?
    private weak var slot: NSView?
    private var parkWindow: NSWindow?
    private var observers: [NSObjectProtocol] = []
    var debugVariant = "default"

    func makeWebView(relay: EmbedMessageRelay) -> WKWebView {
        let controller = WKUserContentController()
        controller.addUserScript(WKUserScript(source: EmbedMessageRelay.forwardingScript, injectionTime: .atDocumentStart, forMainFrameOnly: true))
        controller.add(relay, name: EmbedMessageRelay.handlerName)
        let configuration = WKWebViewConfiguration()
        configuration.userContentController = controller
        // The page starts muted and autoplays; the later unmute comes from script, not from a click.
        configuration.mediaTypesRequiringUserActionForPlayback = []
        let view = WKWebView(frame: NSRect(x: 0, y: 0, width: 320, height: 180), configuration: configuration)
        view.navigationDelegate = relay
        view.setValue(false, forKey: "drawsBackground")
        webView = view
        refresh()
        return view
    }

    func attach(slot: NSView) {
        self.slot = slot
        refresh()
    }

    func detach(slot: NSView) {
        guard self.slot === slot else { return }
        self.slot = nil
        refresh()
    }

    /// Puts the view where it should be now: in the slot when the slot's window is on screen, else parked.
    func refresh() {
        guard let webView else { return }
        if let slot, let window = slot.window, window.isVisible, !window.isMiniaturized {
            if webView.superview !== slot {
                webView.removeFromSuperview()
                webView.frame = slot.bounds
                webView.autoresizingMask = [.width, .height]
                slot.addSubview(webView)
                EmbedLog.log("placement: slot (\(Int(slot.bounds.width))x\(Int(slot.bounds.height)))")
            }
            parkWindow?.orderOut(nil)
            watch(window)
        } else {
            let window = ensureParkWindow()
            if webView.superview !== window.contentView {
                webView.removeFromSuperview()
                webView.frame = window.contentView?.bounds ?? .zero
                webView.autoresizingMask = [.width, .height]
                window.contentView?.addSubview(webView)
                EmbedLog.log("placement: park window")
            }
            window.orderFrontRegardless()
        }
    }

    func release() {
        webView?.removeFromSuperview()
        webView?.configuration.userContentController.removeScriptMessageHandler(forName: EmbedMessageRelay.handlerName)
        webView?.navigationDelegate = nil
        webView = nil
        parkWindow?.close()
        parkWindow = nil
        removeObservers()
    }

    func describe() -> String {
        let place = webView.map { view -> String in
            if let window = view.window {
                return "window=\(window === parkWindow ? "park" : "main") visible=\(window.isVisible) occlusionVisible=\(window.occlusionState.contains(.visible)) alpha=\(window.alphaValue) frame=\(view.frame.size)"
            }
            return "no window"
        } ?? "no web view"
        return "\(place) variant=\(debugVariant)"
    }

    private func ensureParkWindow() -> NSWindow {
        if let parkWindow { return parkWindow }
        let window = NSWindow(contentRect: NSRect(x: 20, y: 20, width: 320, height: 180), styleMask: .borderless, backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.backgroundColor = .black
        window.ignoresMouseEvents = true
        window.hasShadow = false
        window.collectionBehavior = [.canJoinAllSpaces, .stationary, .ignoresCycle, .transient]
        window.isExcludedFromWindowsMenu = true
        parkWindow = window
        return window
    }

    private func watch(_ window: NSWindow) {
        guard observers.isEmpty else { return }
        for name in [NSWindow.didMiniaturizeNotification, NSWindow.didDeminiaturizeNotification, NSWindow.willCloseNotification,
                     NSWindow.didChangeOcclusionStateNotification] {
            observers.append(NotificationCenter.default.addObserver(forName: name, object: window, queue: .main) { [weak self] note in
                let name = note.name.rawValue
                MainActor.assumeIsolated {
                    EmbedLog.log("window notification \(name)")
                    self?.refresh()
                }
            })
        }
    }

    private func removeObservers() {
        for observer in observers { NotificationCenter.default.removeObserver(observer) }
        observers.removeAll()
    }
}

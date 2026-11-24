import AppKit
import WebKit

/// Where the embed's WKWebView lives. Measured (see progress notes): a page only starts playing when its view
/// belongs to a window, but a window that is never shown is enough, and once playing it keeps going while the
/// window is hidden, minimised or the app is hidden. So the view sits in the slot a SwiftUI view offers (right
/// pane or fullscreen video area) and, with no slot, in an unshown helper window; moving it between the two
/// does not reload the page.
@MainActor
final class EmbedWebViewPlacement {
    private(set) var webView: WKWebView?
    private weak var slot: NSView?
    private var parkWindow: NSWindow?

    func makeWebView(relay: EmbedMessageRelay) -> WKWebView {
        // A second call must not strand the first view in the slot or the helper window with
        // its script handler still registered and its page still playing: release it first.
        if webView != nil { release() }
        let controller = WKUserContentController()
        controller.addUserScript(WKUserScript(source: EmbedMessageRelay.forwardingScript, injectionTime: .atDocumentStart, forMainFrameOnly: true))
        controller.add(relay, name: EmbedMessageRelay.handlerName)
        let configuration = WKWebViewConfiguration()
        configuration.userContentController = controller
        // WebKit's default media policy is enough: the page starts muted and autoplays, and the later unmute
        // (a script, not a click) is not blocked (checked: the video reports muted=false and keeps playing).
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

    /// The slot when it is in a window, else the helper window (never ordered onto the screen).
    func refresh() {
        guard let webView else { return }
        if let slot, slot.window != nil {
            guard webView.superview !== slot else { return }
            webView.removeFromSuperview()
            webView.frame = slot.bounds
            webView.autoresizingMask = [.width, .height]
            slot.addSubview(webView)
            EmbedLog.log("placement: slot (\(Int(slot.bounds.width))x\(Int(slot.bounds.height)))")
        } else {
            let content = ensureParkWindow().contentView
            guard webView.superview !== content else { return }
            webView.removeFromSuperview()
            webView.frame = content?.bounds ?? .zero
            webView.autoresizingMask = [.width, .height]
            content?.addSubview(webView)
            EmbedLog.log("placement: helper window (hidden)")
        }
    }

    func release() {
        webView?.removeFromSuperview()
        webView?.configuration.userContentController.removeScriptMessageHandler(forName: EmbedMessageRelay.handlerName)
        webView?.navigationDelegate = nil
        webView = nil
        parkWindow?.close()
        parkWindow = nil
    }

    func describe() -> String {
        guard let webView else { return "no web view" }
        guard let window = webView.window else { return "no window" }
        return "window=\(window === parkWindow ? "helper" : "main") visible=\(window.isVisible) occlusionVisible=\(window.occlusionState.contains(.visible)) size=\(webView.frame.size)"
    }

    private func ensureParkWindow() -> NSWindow {
        if let parkWindow { return parkWindow }
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 320, height: 180), styleMask: .borderless, backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.backgroundColor = .black
        window.isExcludedFromWindowsMenu = true
        parkWindow = window
        return window
    }
}

#if DEBUG
import AppKit
import Foundation
import ObjectiveC

/// Scripted-input harness for verifying interactions without touching the user's keyboard or mouse:
/// `--debug-input-script <file>`. Synthetic `NSEvent`s are built here and handed to this app's own
/// `NSApp.sendEvent` (never posted to the system with CGEvent), so only this process sees them.
/// Every `log` line goes to stderr as `[input] <label>: …` with the model state.
///
/// Commands (one per line, `#` starts a comment, coordinates are window points from the top-left):
/// - `sleep <seconds>` · `log <label>` · `quit`
/// - `key <space|esc|0|f|…> [cmd] [ctrl] [shift]`: key down + up through `NSApp.sendEvent`
/// - `click <x> <y> [cmd] [ctrl] [shift]` and `rightclick <x> <y>`: mouse down + up
/// - `scroll <x> <y> <dy>`: a scroll-wheel event delivered to the scroll view under the point
/// - `scrollto <x> <y> <offset>`: sets the scroll view's offset through AppKit (not an event)
/// - `menu-pick <title>`: when the next context menu opens, run the item with that title through
///   `NSMenu.performActionForItem` (not a mouse click), then close the menu
@MainActor
final class DebugInputScript {
    private let model: AppModel
    private lazy var window: NSWindow? = NSApp.windows.first { $0.isVisible && $0.frame.width > 600 && $0.frame.width < 4000 && $0.title == "UX Music" } ?? NSApp.windows.first
    private var pendingMenuPick: String?
    private var eventNumber = 100
    private var menuObserver: NSObjectProtocol?

    init(model: AppModel) { self.model = model }

    static func run(path: String, model: AppModel) {
        guard let text = try? String(contentsOfFile: path, encoding: .utf8) else {
            FileHandle.standardError.write(Data("[input] cannot read script \(path)\n".utf8))
            return
        }
        let script = DebugInputScript(model: model)
        Task { @MainActor in await script.execute(text) }
    }

    /// The app runs in the background (`open -g`), so a plain click on its window would only be an
    /// activation click and be dropped, as for any inactive window. Let views accept the first mouse
    /// so the scripted clicks reach SwiftUI. (⌘-click is delivered to inactive windows anyway.)
    private static func acceptFirstMouse() {
        guard let method = class_getInstanceMethod(NSView.self, #selector(NSView.acceptsFirstMouse(for:))) else { return }
        let block: @convention(block) (AnyObject, NSEvent?) -> Bool = { _, _ in true }
        method_setImplementation(method, imp_implementationWithBlock(block))
    }

    private func execute(_ text: String) async {
        Self.acceptFirstMouse()
        observeMenus()
        window?.makeKey() // key within this app only; the app stays in the background
        for raw in text.split(separator: "\n") {
            let line = raw.split(separator: "#", maxSplits: 1, omittingEmptySubsequences: false).first.map(String.init) ?? ""
            let parts = line.split(separator: " ").map(String.init)
            guard let command = parts.first else { continue }
            let args = Array(parts.dropFirst())
            switch command {
            case "sleep": try? await Task.sleep(for: .seconds(Double(args.first ?? "1") ?? 1))
            case "log": log(args.joined(separator: " "))
            case "key": key(args)
            case "click": click(args, secondary: false)
            case "rightclick": click(args, secondary: true)
            case "scroll": scroll(args)
            case "scrollto": scrollTo(args)
            case "menu-pick": pendingMenuPick = args.joined(separator: " ")
            case "quit": NSApp.terminate(nil)
            default: emit("unknown command: \(line)")
            }
            try? await Task.sleep(for: .milliseconds(350))
        }
    }

    // MARK: - Events

    private func flags(_ names: [String]) -> NSEvent.ModifierFlags {
        var flags: NSEvent.ModifierFlags = []
        if names.contains("cmd") { flags.insert(.command) }
        if names.contains("ctrl") { flags.insert(.control) }
        if names.contains("shift") { flags.insert(.shift) }
        return flags
    }

    private func key(_ args: [String]) {
        guard let window, let name = args.first else { return }
        let table: [String: (code: UInt16, chars: String)] = [
            "space": (49, " "), "esc": (53, "\u{1B}"), "0": (29, "0"), "f": (3, "f"), "return": (36, "\r")
        ]
        let entry = table[name] ?? (0, name)
        let modifiers = flags(Array(args.dropFirst()))
        for type in [NSEvent.EventType.keyDown, .keyUp] {
            guard let event = NSEvent.keyEvent(with: type, location: .zero, modifierFlags: modifiers,
                                               timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
                                               context: nil, characters: entry.chars, charactersIgnoringModifiers: entry.chars,
                                               isARepeat: false, keyCode: entry.code) else { continue }
            NSApp.sendEvent(event)
        }
    }

    private func windowPoint(_ args: [String]) -> NSPoint? {
        guard let window, let contentView = window.contentView, args.count >= 2, let x = Double(args[0]), let y = Double(args[1]) else { return nil }
        return NSPoint(x: x, y: contentView.bounds.height - y)
    }

    private func click(_ args: [String], secondary: Bool) {
        guard let window, let point = windowPoint(args) else { return }
        let modifiers = flags(Array(args.dropFirst(2)))
        let types: [NSEvent.EventType] = secondary ? [.rightMouseDown, .rightMouseUp] : [.leftMouseDown, .leftMouseUp]
        for type in types {
            eventNumber += 1
            guard let event = NSEvent.mouseEvent(with: type, location: point, modifierFlags: modifiers,
                                                 timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
                                                 context: nil, eventNumber: eventNumber, clickCount: 1, pressure: 1) else { continue }
            ClickModifiers.debugOverride = modifiers
            NSApp.sendEvent(event)
            ClickModifiers.debugOverride = nil
        }
    }

    private func scrollView(at args: [String]) -> NSScrollView? {
        guard let contentView = window?.contentView, let point = windowPoint(args) else { return nil }
        var view = contentView.hitTest(contentView.convert(point, from: nil))
        while let current = view {
            if let scroll = current as? NSScrollView { return scroll }
            view = current.superview
        }
        return nil
    }

    private func scroll(_ args: [String]) {
        guard let scroll = scrollView(at: args), args.count >= 3, let dy = Int32(args[2]),
              let cg = CGEvent(scrollWheelEvent2Source: nil, units: .pixel, wheelCount: 1, wheel1: dy, wheel2: 0, wheel3: 0),
              let event = NSEvent(cgEvent: cg) else { emit("scroll: no scroll view or event"); return }
        scroll.scrollWheel(with: event)
    }

    private func scrollTo(_ args: [String]) {
        guard let scroll = scrollView(at: args), args.count >= 3, let offset = Double(args[2]) else { emit("scrollto: no scroll view"); return }
        scroll.contentView.scroll(to: NSPoint(x: 0, y: offset))
        scroll.reflectScrolledClipView(scroll.contentView)
    }

    // MARK: - Context menus

    private func observeMenus() {
        menuObserver = NotificationCenter.default.addObserver(forName: NSMenu.didBeginTrackingNotification, object: nil, queue: .main) { [weak self] note in
            nonisolated(unsafe) let menu = note.object as? NSMenu
            MainActor.assumeIsolated {
                guard let self, let menu else { return }
                let titles = menu.items.map(\.title).filter { !$0.isEmpty }
                self.emit("context-menu requested: items=\(titles)")
                if let pick = self.pendingMenuPick, let index = menu.items.firstIndex(where: { $0.title == pick }) {
                    self.pendingMenuPick = nil
                    self.emit("context-menu: running item '\(pick)' with performActionForItem (handler call, not a click)")
                    menu.performActionForItem(at: index)
                }
                // Closes the menu: it tracks modally, so this runs from a common-mode timer.
                let timer = Timer(timeInterval: 0.3, repeats: false) { _ in
                    nonisolated(unsafe) let captured = menu
                    MainActor.assumeIsolated { captured.cancelTracking() }
                }
                RunLoop.main.add(timer, forMode: .common)
            }
        }
    }

    // MARK: - Logging

    private func scrollOffsets() -> String {
        guard let contentView = window?.contentView else { return "[]" }
        var found: [String] = []
        func visit(_ view: NSView) {
            if let scroll = view as? NSScrollView, scroll.frame.width > 150, scroll.frame.height > 150 {
                let frame = scroll.convert(scroll.bounds, to: nil)
                found.append("x\(Int(frame.minX))w\(Int(frame.width))@\(Int(scroll.contentView.bounds.origin.y))")
            }
            view.subviews.forEach(visit)
        }
        visit(contentView)
        return "[" + found.joined(separator: " ") + "]"
    }

    private func log(_ label: String) {
        let timing = model.player.timing()
        let hidden = UserDefaults.standard.string(forKey: "songColumnsHidden") ?? ""
        emit("\(label): active=\(NSApp.isActive) key=\(window?.isKeyWindow ?? false) selected=\(model.selectedSongIDs.count) isPlaying=\(model.player.isPlaying) position=\(String(format: "%.1f", timing.position)) " +
             "current=\(model.player.currentItem?.title ?? "-") queue=\(model.player.queue?.items.count ?? -1)@\(model.player.queue?.index ?? -1) error=\(model.player.lastError ?? "-") route=\(model.route) popup=\(model.isLibraryPopupOpen) " +
             "search='\(model.searchText)' hiddenColumns='\(hidden)' scroll=\(scrollOffsets())")
    }

    private func emit(_ message: String) {
        FileHandle.standardError.write(Data("[input] \(message)\n".utf8))
    }
}
#endif

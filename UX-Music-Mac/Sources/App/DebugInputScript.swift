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
/// - `key <space|esc|0|f|…> [cmd] [alt] [ctrl] [shift]`: key down + up through `NSApp.sendEvent`
/// - `click <x> <y> [cmd] [ctrl] [shift]` and `rightclick <x> <y>`: mouse down + up
/// - `scroll <x> <y> <dy>`: a scroll-wheel event delivered to the scroll view under the point
/// - `scrollto <x> <y> <offset>`: sets the scroll view's offset through AppKit (not an event)
/// - `menu-pick <title>` or `<menu> > <item>`: when the next context menu opens, run the item with that
///   title (inside a submenu with `>`) through `NSMenu.performActionForItem` (not a mouse click), then close it
/// - `menu-hold`: the next context menu stays open (for a screenshot of the whole screen)
/// - `type <text>`: one synthetic key event per character, delivered to the focused field
/// - `dump <label>`: logs Go's own state (songs, playlists, album order, default shuffle) read through the
///   bridge, plus the toast / modal the window shows
/// - `drop <path…>`: calls the drop handler directly (a real drag cannot be synthesised; handler call)
/// Mutating commands (`type`, `drop`, `menu-pick`, `contract`, Return / Delete keys) are refused unless the data
/// directory is a `fixture-data` copy (`DebugSafety`). `contract` is mutating as a class: it can invoke any
/// contract operation, including writes, so it is gated as a whole rather than per operation.
@MainActor
final class DebugInputScript {
    private let model: AppModel
    private lazy var window: NSWindow? = NSApp.windows.first { $0.isVisible && $0.frame.width > 600 && $0.frame.width < 4000 && $0.title == "UX Music Native" } ?? NSApp.windows.first
    private var pendingMenuPick: String?
    /// `menu-hold`: leaves the next context menu open so it can be photographed.
    private var holdNextMenu = false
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
            case "menus": DebugLaunch.dumpMenus()
            case "key": key(args)
            case "click": click(args, secondary: false)
            case "rightclick": click(args, secondary: true)
            case "hover": hover(args)
            case "scroll": scroll(args)
            case "scrollto": scrollTo(args)
            case "menu-pick", "type", "drop":
                guard DebugSafety.isFixtureData else { emit("refused '\(command)': UXM_USER_DATA_PATH is not a fixture-data directory"); continue }
                if command == "menu-pick" { pendingMenuPick = args.joined(separator: " ") }
                else if command == "type" { type(line.drop(while: { $0 != " " }).dropFirst()) }
                else { model.importDropped(args) }
            case "menu-hold": holdNextMenu = true
            case "dump": await dump(args.joined(separator: " "))
            case "state": await state(args.joined(separator: " "))
            case "call": await directCall(args)
            case "contract":
                guard DebugSafety.isFixtureData else { emit("refused 'contract': UXM_USER_DATA_PATH is not a fixture-data directory"); continue }
                await contractCall(line.drop(while: { $0 != " " }).dropFirst())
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
        if names.contains("alt") { flags.insert(.option) }
        return flags
    }

    private func key(_ args: [String]) {
        guard let window, let name = args.first else { return }
        if ["return", "delete", "backspace"].contains(name), !DebugSafety.isFixtureData {
            emit("refused 'key \(name)': UXM_USER_DATA_PATH is not a fixture-data directory")
            return
        }
        let table: [String: (code: UInt16, chars: String)] = [
            "space": (49, " "), "esc": (53, "\u{1B}"), "0": (29, "0"), "f": (3, "f"), "return": (36, "\r"),
            "delete": (117, "\u{F728}"), "backspace": (51, "\u{7F}"), "c": (8, "c"), "v": (9, "v"),
            "t": (17, "t"), "s": (1, "s"), "i": (34, "i"), "z": (6, "z"), "up": (126, "\u{F700}"), "down": (125, "\u{F701}")
        ]
        let entry = table[name] ?? (0, name)
        let modifiers = flags(Array(args.dropFirst()))
        for type in [NSEvent.EventType.keyDown, .keyUp] {
            guard let event = NSEvent.keyEvent(with: type, location: .zero, modifierFlags: modifiers,
                                               timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
                                               context: nil, characters: entry.chars, charactersIgnoringModifiers: entry.chars,
                                               isARepeat: false, keyCode: entry.code) else { continue }
            // An inactive app (`open -g`) never offers ⌘-key events to its menu bar, so offer them the way
            // AppKit does for the key window: the window's responder chain first (a focused field gets the
            // first say), then the main menu.
            if type == .keyDown, modifiers.contains(.command), !NSApp.isActive {
                let consumed = window.performKeyEquivalent(with: event) || (NSApp.mainMenu?.performKeyEquivalent(with: event) ?? false)
                emit("key-equivalent \(name) offered to window then menu bar: consumed=\(consumed)")
                continue
            }
            NSApp.sendEvent(event)
        }
    }

    private func type(_ text: Substring) {
        guard let window else { return }
        for character in text {
            let chars = String(character)
            for type in [NSEvent.EventType.keyDown, .keyUp] {
                guard let event = NSEvent.keyEvent(with: type, location: .zero, modifierFlags: [],
                                                   timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
                                                   context: nil, characters: chars, charactersIgnoringModifiers: chars,
                                                   isARepeat: false, keyCode: 0) else { continue }
                NSApp.sendEvent(event)
            }
        }
    }

    /// Go's state, read through the bridge rather than from the UI's copy.
    private func dump(_ label: String) async {
        let client = CoreClient()
        let songs = (try? await client.getLibrarySongs()) ?? []
        let playlists = ((try? await client.getPlaylistSummaries()) ?? []).map { "\($0.name)=\($0.songIds.count)" }
        let preferences = (try? await model.library.collections?.shufflePreferences()) ?? nil
        let shuffle = (preferences ?? [:]).sorted { $0.key < $1.key }.map { "\($0.key)=\($0.value.contractValue)" }
        var albums: [String: [(Int, String)]] = [:]
        for song in songs { albums[song.album ?? "", default: []].append((song.customOrder ?? 0, song.title ?? "")) }
        let order = albums.sorted { $0.key < $1.key }.map { name, rows in
            "\(name): " + rows.sorted { ($0.0, $0.1) < ($1.0, $1.1) }.map { "\($0.1)#\($0.0)" }.joined(separator: ", ")
        }
        emit("dump \(label): songs=\(songs.count) playlists=[\(playlists.joined(separator: ", "))] shuffle=[\(shuffle.joined(separator: ", "))] " +
             "albumOrder=[\(order.joined(separator: " | "))] uiSongs=\(model.library.index.songs.count) uiPlaylists=\(model.library.index.playlists.count) " +
             "toast='\(model.toasts.current?.message ?? "-")' modal=\(model.modals.input?.title ?? (model.modals.albumOrder != nil ? "albumOrder" : "-")) " +
             "copied=\(model.copiedSongIDs.count) selected=\(model.selectedSongIDs.count) route=\(model.route) scanning=\(model.library.isScanning)")
    }

    /// Go-side state of the wave 2 features: the saved settings keys, the equaliser, the output devices and For You.
    private func state(_ label: String) async {
        let saved = model.settings.values
        let devices = ((try? await model.player.listOutputs()) ?? []).map { "\($0.id):\($0.name)\($0.isDefault ? "*" : "")" }
        let current = model.player.outputID ?? "-"
        let situations = model.situation.playlists.map { "\($0.key)=\($0.songIDs.count)" }
        emit("state \(label): settings{hiddenDeviceIds=\(saved.hiddenDeviceIds) " +
             "visualiserMode=\(saved.visualiserMode) gridDensity=\(saved.gridDensity.rawValue) analysedQueue=\(saved.analysedQueueEnabled) " +
             "cdRipMode=\(saved.cdRipMode) enableEasterEggs=\(saved.enableEasterEggs)} " +
             "goCurrentDevice=\(current) devices=[\(devices.joined(separator: ", "))] forYou=[\(situations.joined(separator: ", "))] " +
             "eqStore(active=\(model.equaliser.settings.active) preamp=\(model.equaliser.settings.preamp) bands=\(model.equaliser.settings.bands) preset=\(model.equaliser.matchedPreset ?? "custom")) " +
             "devicePopup=\(model.isDevicePopupOpen) settingsOpen=\(model.isSettingsOpen) visualiserPolls=\(VisualiserBarsView.totalPolls) windowVisible=\(window?.isVisible ?? false) occlusionVisible=\(window?.occlusionState.contains(.visible) ?? false)")
    }

    /// Direct handler call (not synthetic input): `call eq-preset Rock`, `call eq-active on`, `call eq-drag 3 5.5`, `call setting key json`.
    /// Wave 4-A flows. `yt-add <url>` / `yt-playlist <url>` / `network-folder <path>` call the model's handlers (handler calls,
    /// not clicks); `fake-import start|done` drives the playlist import toast with a fake result (no Go import runs).
    private func wave4aCall(_ name: String, _ rest: [String]) async {
        switch name {
        case "yt-add": await model.addYouTubeLink(rest.joined(separator: " "))
        case "yt-playlist": await model.importYouTubePlaylist(rest.joined(separator: " "))
        case "network-folder": model.addNetworkFolder(rest.joined(separator: " "))
        case "fake-import":
            switch rest.first {
            case "start": model.setImportingPlaylist(true); model.toasts.show("取り込み中…", duration: nil)
            case "done":
                let result = YouTubePlaylistOutcome(playlistID: "pl-debug", playlistTitle: "お気に入り", importedCount: 3, updatedCount: 1,
                                                    skippedCount: 4, skipped: [
                    .init(title: "Private video", reason: "private"), .init(title: "Deleted video", reason: "unavailable"),
                    .init(title: "Blocked", reason: "duplicate"), .init(title: "Extra", reason: "novel")])
                model.finishPlaylistImport(summary: YouTubeImportMessage.summary(result), duration: 10, playlistID: result.playlistID)
            default: break
            }
        default: break
        }
    }

    /// `setting key json`: the settings page's changes for the harness; a key the page does not change is reported.
    private func debugSetting(_ key: String, _ value: JSONValue) {
        switch (key, value) {
        case ("analysedQueue", .object(let object)):
            if case .bool(let enabled)? = object["enabled"] { model.settings.apply(.analysedQueue(enabled)) }
        case ("cdRipMode", .string(let mode)): model.settings.apply(.cdRipMode(mode))
        case ("hiddenDeviceIds", .array(let ids)):
            model.settings.apply(.hiddenOutputIds(ids.compactMap { if case .string(let id) = $0 { id } else { nil } }))
        case ("visualiserMode", .string(let mode)): model.settings.setVisualiserMode(mode)
        case ("gridDensity", .string(let raw)): model.settings.setGridDensity(GridDensity(storedValue: raw))
        case ("enableEasterEggs", .bool(let enabled)): model.settings.setEnableEasterEggs(enabled)
        default: emit("setting: \(key) is not a settings key the Mac changes")
        }
    }

    /// `contract <operationId> [json input]`: one request through the app's in-process contract transport, the same
    /// path the Sync sheet's storage tab and invitation QR use. Reports the reply status and size, or the error, not the body.
    private func contractCall(_ rest: Substring) async {
        let parts = rest.trimmingCharacters(in: .whitespaces).split(separator: " ", maxSplits: 1).map(String.init)
        guard let operation = parts.first else { emit("contract: missing operation id"); return }
        let input = parts.count > 1 ? parts[1] : "{}"
        do {
            let reply = try await UXCore.shared.transport.call(operationID: operation, input: Data(input.utf8))
            emit("contract \(operation): status=\(reply.status) bytes=\(reply.result.count)")
        } catch {
            emit("contract \(operation): failed: \(error.localizedDescription)")
        }
    }

    private func directCall(_ args: [String]) async {
        guard let name = args.first else { return }
        let rest = Array(args.dropFirst())
        switch name {
        case "eq-preset": model.equaliser.applyPreset(rest.joined(separator: " "))
        case "eq-active": model.equaliser.setActive(rest.first == "on")
        case "eq-drag":
            if rest.count >= 2, let band = Int(rest[0]), let db = Double(rest[1]) { model.equaliser.drag(band: band, db: db); model.equaliser.endDrag() }
        case "eq-reset": model.equaliser.reset()
        case "setting":
            if rest.count >= 2, let data = rest.dropFirst().joined(separator: " ").data(using: .utf8),
               let value = try? JSONDecoder().decode(JSONValue.self, from: data) { debugSetting(rest[0], value) }
        case "select-device": if let id = rest.first { model.selectOutputDevice(id) }
        case "hide-device": if let id = rest.first { model.hideOutputDevice(id) }
        case "open-settings": model.openSettings(section: rest.first.flatMap(SettingsSection.init(rawValue:)))
        case "close-settings": model.closeSettings()
        case "device-popup": model.toggleDevicePopup()
        case "gocall":
            // A read-only Go method with no arguments, printed as JSON.
            let value: JSONValue? = try? UXCore.shared.call(rest.first ?? "Ping", args: [], as: JSONValue.self)
            emit("gocall \(rest.first ?? ""): \(value.flatMap { try? String(decoding: JSONEncoder().encode($0), as: UTF8.self) } ?? "n/a")")
        case "rms":
            emit("rms: \(NativeFFT.read().map { String($0.rms) } ?? "n/a")")
        case "freq":
            let data = NativeFFT.read()?.bins ?? []
            emit("freq: count=\(data.count) max=\(data.max() ?? 0) sum=\(data.reduce(0) { $0 + Int($1) })")
        case "route-foryou": model.select(.forYou)
        case "lyrics-go":
            guard let id = model.player.currentItem?.id, let lyrics = try? await ContractLyricsBackend(transport: UXCore.shared.transport).lyrics(trackID: id) else { emit("lyrics-go: none"); break }
            emit("lyrics-go: found=\(lyrics.found) type=\(lyrics.type ?? "-") format=\(lyrics.format ?? "-") revision=\(lyrics.revision) translationFormat=\(lyrics.translationFormat ?? "-")\n--content--\n\(lyrics.content ?? "")\n--translation--\n\(lyrics.translationContent ?? "")")
        case "copy-prompt":
            let saved = NSPasteboard.general.string(forType: .string)
            model.copyTranslationPrompt()
            emit("copy-prompt:\n\(NSPasteboard.general.string(forType: .string) ?? "<empty>")")
            NSPasteboard.general.clearContents()
            if let saved { NSPasteboard.general.setString(saved, forType: .string) } // the user's clipboard is put back
        case "paste-open": model.presentTranslationPaste()
        case "paste-save":
            let reason = await model.saveTranslation(pasted: rest.joined(separator: " ").replacingOccurrences(of: "|", with: "\n"))
            emit("paste-save: hint=\(reason ?? "-") toast='\(model.toasts.current?.message ?? "-")'")
        case "toast": emit("toast='\(model.toasts.current?.message ?? "-")' menu=\(LyricsMenu.items(context: model.lyrics.context, hasSong: model.player.currentItem != nil).map(\.label))")
        case "yt-add", "yt-playlist", "network-folder", "fake-import":
            guard DebugSafety.isFixtureData else { emit("refused 'call \(name)': UXM_USER_DATA_PATH is not a fixture-data directory"); break }
            await wave4aCall(name, rest)
        case "play-title":
            let songs = model.library.index.songs
            if let index = songs.firstIndex(where: { ($0.title ?? "").localizedCaseInsensitiveContains(rest.joined(separator: " ")) }) {
                model.player.play(songIDs: songs.map(\.id), startIndex: index)
            } else { emit("play-title: no match") }
        case "seek": if let seconds = rest.first.flatMap(Double.init) { model.player.seek(to: seconds) }
        case "toggle-play": model.player.requestPlayPause()
        case "next": model.player.next()
        case "window-mini": window?.miniaturize(nil)
        case "window-unmini": window?.deminiaturize(nil)
        case "app-hide": NSApp.hide(nil)
        case "app-unhide": NSApp.unhide(nil)
        case "section": if let section = SidebarSection.allCases.first(where: { $0.rawValue == rest.first }) { model.select(section) }
        case "embed-dump": emit("embed-dump: showsVideo=\(model.embed.showsVideo) active=\(model.embed.activeSongID ?? "-") \(model.embed.debugDescribe())")
        case "fs-open": model.fullscreen.open(tab: rest.first == "queue" ? .queue : .lyrics)
        case "fs-dump": emit("fs-dump: isOpen=\(model.fullscreen.isOpen) windowFullScreen=\(window?.styleMask.contains(.fullScreen) ?? false) frame=\(window?.frame.size ?? .zero)")
        case "window-normal": if let window, window.styleMask.contains(.fullScreen) { window.toggleFullScreen(nil) } // undo a restored full-screen state before a test
        case "fs-close": model.fullscreen.close()
        case "fs-inwindow": model.fullscreen.staysInWindow = true // shows the view in the normal window, no real full screen
        case "lrc-help": model.lrcEditor?.isHelpVisible = true
        case "lrc-open": model.openLrcEditor()
        case "lrc-close": model.closeLrcEditor()
        case "lrc-save": model.lrcEditor?.save()
        case "lrc-dump":
            if let editor = model.lrcEditor { let rows = editor.model.lines.enumerated().map { "  \($0.offset)|\($0.element.timestamp.map { LrcEditorModel.formatLrcTime($0) } ?? "--")|\($0.element.text)" }.joined(separator: "\n")
                emit("lrc-dump: active=\(editor.model.activeIndex) undo=\(editor.model.canUndo) lines:\n\(rows)\n  --lrc--\n\(editor.model.lrcContent())") } else { emit("lrc-dump: no editor") }
        case "lrc-go":
            if let text = rest.dropFirst().first, let index = Int(text), rest.first == "select" { model.lrcEditor?.select(index) }
        default: emit("call: unknown \(name)")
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
        let events: [NSEvent] = types.compactMap { type in
            eventNumber += 1
            return NSEvent.mouseEvent(with: type, location: point, modifierFlags: modifiers,
                                      timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
                                      context: nil, eventNumber: eventNumber, clickCount: 1, pressure: 1)
        }
        guard events.count == 2 else { return }
        // A text field's mouseDown runs its own tracking loop until the mouse-up arrives, so the
        // mouse-up is queued first; the mouse-down is then handed straight to the app.
        NSApp.postEvent(events[1], atStart: false)
        ClickModifiers.debugOverride = modifiers
        NSApp.sendEvent(events[0])
        ClickModifiers.debugOverride = nil
    }

    private func hover(_ args: [String]) {
        guard let window, let point = windowPoint(args) else { return }
        eventNumber += 1
        guard let event = NSEvent.mouseEvent(with: .mouseMoved, location: point, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                                             windowNumber: window.windowNumber, context: nil, eventNumber: eventNumber, clickCount: 0, pressure: 0) else { return }
        NSApp.sendEvent(event)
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
                for item in menu.items where item.hasSubmenu {
                    self.emit("context-menu submenu '\(item.title)': items=\(item.submenu?.items.map(\.title) ?? [])")
                }
                if let pick = self.pendingMenuPick {
                    var target = menu
                    var found: Int?
                    for part in pick.components(separatedBy: " > ") {
                        guard let index = target.items.firstIndex(where: { $0.title == part }) else { found = nil; break }
                        found = index
                        if part != pick.components(separatedBy: " > ").last, let sub = target.items[index].submenu { target = sub }
                    }
                    if let found {
                        self.pendingMenuPick = nil
                        self.emit("context-menu: running item '\(pick)' with performActionForItem (handler call, not a click)")
                        target.performActionForItem(at: found)
                    }
                }
                if self.holdNextMenu { self.holdNextMenu = false; self.emit("context-menu: held open for a screenshot"); return }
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
        emit("\(label): active=\(NSApp.isActive) key=\(window?.isKeyWindow ?? false) selected=\(model.selectedSongIDs.count) isPlaying=\(model.player.isPlaying) shuffled=\(model.player.isShuffled) position=\(String(format: "%.1f", timing.position)) " +
             "current=\(model.player.currentItem?.title ?? "-") queue=\(model.player.queue?.items.count ?? -1)@\(model.player.queue?.index ?? -1) error=\(model.player.lastError ?? "-") route=\(model.route) rightPaneCollapsed=\(model.isRightPaneCollapsed) settings=\(model.isSettingsOpen) fullscreen=\(model.fullscreen.isOpen) popup=\(model.isLibraryPopupOpen) " +
             "search='\(model.searchText)' hiddenColumns='\(hidden)' scroll=\(scrollOffsets())")
    }

    private func emit(_ message: String) {
        FileHandle.standardError.write(Data("[input] \(message)\n".utf8))
    }
}
#endif

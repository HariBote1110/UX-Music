import AppKit
import SwiftUI

@main
struct UXMusicMacEntry {
    static func main() {
        if UXCore.runHeadlessIfRequested(arguments: CommandLine.arguments) { return }
        UXMusicMacApp.main()
    }
}

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate {
    func applicationWillFinishLaunching(_ notification: Notification) {
        // The web UI is dark-only; keep panels and alerts dark too.
        NSApp.appearance = NSAppearance(named: .darkAqua)
        // Start the core before any window exists: if another process holds the data directory's lock,
        // the user hears about it (or the other instance comes forward) and the app quits windowless.
        if ProcessInfo.processInfo.environment["XCTestConfigurationFilePath"] != nil { return }
        do {
            try UXCore.shared.start()
        } catch let conflict as UXCore.InstanceLockedError {
            Self.resolveLockConflict(holderJSON: conflict.holderJSON)
        } catch {
            // Any other failure is reported by `AppModel.start()`, which retries the start.
        }
    }

    /// Never returns: quits the process once the user has been told.
    private static func resolveLockConflict(holderJSON: String?) -> Never {
        switch InstanceLockConflict.resolve(holderJSON: holderJSON) {
        case .activateRunningInstance(let pid):
            let own = ProcessInfo.processInfo.processIdentifier
            let others = NSRunningApplication.runningApplications(withBundleIdentifier: Bundle.main.bundleIdentifier ?? "")
                .filter { $0.processIdentifier != own }
            (others.first { $0.processIdentifier == pid } ?? others.first)?.activate()
        case .alert(let title, let message):
            let alert = NSAlert()
            alert.alertStyle = .critical
            alert.messageText = title
            alert.informativeText = message
            alert.addButton(withTitle: "OK")
            NSApp.activate(ignoringOtherApps: true)
            alert.runModal()
        }
        exit(2)
    }
    func applicationWillTerminate(_ notification: Notification) { UXCore.shared.shutdown() }
}

struct UXMusicMacApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @State private var model = AppModel()

    private static var isRunningTests: Bool {
        ProcessInfo.processInfo.environment["XCTestConfigurationFilePath"] != nil
    }

    var body: some Scene {
        WindowGroup("UX Music Native") {
            RootView()
                .environment(model)
                .preferredColorScheme(.dark)
                .task {
                    if Self.isRunningTests { return }
                    await model.start()
                }
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 1280, height: 820)
        .commands {
            // One library window: the model (and the Go core) is shared, so no "New Window";
            // the File menu holds the library command instead.
            CommandGroup(replacing: .newItem) {
                Button("ライブラリの場所を選択…") { Task { await model.library.manageLibrary() } }
                    .keyboardShortcut("o", modifiers: [.command, .shift])
                    .disabled(model.library.isScanning)
            }
            // ⌘, opens the in-window settings page (there is no separate Settings window).
            CommandGroup(replacing: .appSettings) {
                Button("設定…") { model.openSettings() }.keyboardShortcut(",", modifiers: .command)
            }
            // ⌘I edits the selected songs (⌘-click selection), as Music.app's 情報を見る does.
            CommandGroup(after: .pasteboard) {
                Divider()
                Button("情報を編集...") { model.openMetadataEditorForSelection() }
                    .keyboardShortcut("i", modifiers: .command)
                    .disabled(!model.canEditSelectionMetadata)
            }
            NavigationCommands(model: model)
            PlaybackCommands(model: model)
        }

    }
}

/// 表示 menu: ⌘1–5 jump to the sidebar sections.
private struct NavigationCommands: Commands {
    let model: AppModel

    var body: some Commands {
        // Replaces the standard sidebar group: the web layout's sidebar cannot be collapsed.
        CommandGroup(replacing: .sidebar) {
            ForEach(SidebarSection.allCases) { section in
                Button(section.title) { model.select(section) }
                    .keyboardShortcut(KeyEquivalent(section.shortcut), modifiers: .command)
            }
            Divider()
            Button(RightPaneToggle.title(isCollapsed: model.isRightPaneCollapsed)) {
                withAnimation(.easeOut(duration: 0.25)) { model.toggleRightPane() }
            }
            .keyboardShortcut("s", modifiers: [.command, .option])
            .disabled(!model.canToggleRightPane)
        }
    }
}

/// コントロール menu: the transport, with Music.app's shortcuts where they don't clash with typing.
private struct PlaybackCommands: Commands {
    let model: AppModel

    var body: some Commands {
        CommandMenu("コントロール") {
            Button(model.player.isPlaying ? "一時停止" : "再生") { model.player.requestPlayPause() }
                .keyboardShortcut(.return, modifiers: .command)
            Button("次の曲") { model.player.next() }
                .keyboardShortcut(.rightArrow, modifiers: .command)
            Button("前の曲") { model.player.previous() }
                .keyboardShortcut(.leftArrow, modifiers: .command)
            Divider()
            Button(model.player.isShuffled ? "シャッフルをオフ" : "シャッフルをオン") { model.player.setShuffle(!model.player.isShuffled) }
            Menu("リピート") {
                Button("オフ") { model.player.setRepeat(.off) }
                Button("すべて") { model.player.setRepeat(.all) }
                Button("1曲") { model.player.setRepeat(.one) }
            }
        }
    }
}

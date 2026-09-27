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
        WindowGroup("UX Music") {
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
            // One library window: the model (and the Go core) is shared, so no second window.
            CommandGroup(replacing: .newItem) {}
            PlaybackCommands(model: model)
        }
    }
}

/// コントロール menu: the transport, with Music.app's shortcuts where they don't clash with typing.
private struct PlaybackCommands: Commands {
    let model: AppModel

    var body: some Commands {
        CommandMenu("コントロール") {
            Button(model.player.isPlaying ? "一時停止" : "再生") { model.player.togglePlayPause() }
                .keyboardShortcut(.return, modifiers: .command)
            Button("次の曲") { model.player.next() }
                .keyboardShortcut(.rightArrow, modifiers: .command)
            Button("前の曲") { model.player.previous() }
                .keyboardShortcut(.leftArrow, modifiers: .command)
            Divider()
            Button(model.player.isShuffled ? "シャッフルをオフ" : "シャッフルをオン") { model.player.toggleShuffle() }
            Button("リピートを切り替え") { model.player.cycleLoopMode() }
        }
    }
}

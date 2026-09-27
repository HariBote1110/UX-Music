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
    func applicationWillTerminate(_ notification: Notification) { UXCore.shared.shutdown() }
}

struct UXMusicMacApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    var body: some Scene {
        WindowGroup("UX Music") { PlaceholderView() }
    }
}

private struct PlaceholderView: View {
    @State private var status = "読み込み中"
    var body: some View {
        Text(status)
            .frame(minWidth: 420, minHeight: 240)
            .task {
                if ProcessInfo.processInfo.environment["XCTestConfigurationFilePath"] != nil { return }
                do {
                    try UXCore.shared.start()
                    let client = CoreClient()
                    let ping = try client.ping()
                    let songs = try await client.getLibrarySongs()
                    status = "\(songs.count) songs · Ping: \(ping)"
                } catch {
                    status = "起動エラー: \(error.localizedDescription)"
                }
            }
    }
}

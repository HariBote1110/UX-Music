import AppKit
import UniformTypeIdentifiers

/// The app's own image picker for the album picture (Go's dialogs need the Wails window). The path goes to Go as `artworkPath`.
@MainActor
enum CDArtworkPicker {
    static func choose() -> String? {
        let panel = NSOpenPanel()
        panel.canChooseFiles = true
        panel.canChooseDirectories = false
        panel.allowsMultipleSelection = false
        panel.allowedContentTypes = [.image]
        panel.message = "ジャケット画像を選択"
        panel.prompt = "選択"
        return panel.runModal() == .OK ? panel.url?.path : nil
    }
}

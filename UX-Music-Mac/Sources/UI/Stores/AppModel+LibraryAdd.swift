import AppKit
import Foundation

/// The "+ ライブラリを管理" entries that add music: a network folder, a YouTube link (with the caption
/// chooser) and a YouTube playlist. The native app registers YouTube songs for official embed playback only.
extension AppModel {
    private var client: CoreClient { CoreClient() }

    // MARK: - Network folder

    func promptAddNetworkFolder() {
        modals.present(InputModalRequest(title: "ネットワークフォルダのパス", placeholder: "/Volumes/共有名/フォルダ",
                                         browseTitle: "選択…", browse: { Self.chooseFolder() }) { [self] input in
            addNetworkFolder(input)
        })
    }

    func addNetworkFolder(_ input: String) {
        switch NetworkFolderPath.validate(input, isDirectory: NetworkFolderPath.fileSystemIsDirectory) {
        case .failure(let failure):
            toasts.show(failure.message, duration: 4)
        case .success(let path):
            Task { if let failure = await library.scanFolder(path) { toasts.show(failure, duration: 4) } }
        }
    }

    private static func chooseFolder() -> String? {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.allowsMultipleSelection = false
        panel.prompt = "選択"
        panel.directoryURL = URL(fileURLWithPath: "/Volumes")
        return panel.runModal() == .OK ? panel.url?.path : nil
    }

    // MARK: - YouTube link

    func promptAddYouTubeLink() {
        modals.present(InputModalRequest(title: "YouTubeのリンク", placeholder: "https://www.youtube.com/watch?v=...") { [self] input in
            guard let url = YouTubeURLInput.trimmed(input) else { return }
            Task { await addYouTubeLink(url) }
        })
    }

    /// Looks the video up; when it has caption tracks the chooser decides, otherwise it is added with 自動選択.
    /// A failed lookup falls back to 自動選択 too (as the web does): the add call then reports the real error.
    func addYouTubeLink(_ url: String) async {
        guard !isAddingYouTubeLink else { return }
        setAddingYouTubeLink(true)
        toasts.show("動画情報を取得中…", duration: nil)
        let info = try? await client.getYouTubeInfo(url: url)
        setAddingYouTubeLink(false)
        guard let info, info.needsCaptionChoice else {
            await submitYouTubeLink(url, choice: .auto)
            return
        }
        toasts.dismiss()
        modals.present(CaptionChooserRequest(videoTitle: info.title, choices: info.captionChoices) { [self] choice in
            Task { await submitYouTubeLink(url, choice: choice) }
        })
    }

    func submitYouTubeLink(_ url: String, choice: YouTubeCaptionChoice) async {
        guard !isAddingYouTubeLink else { return }
        setAddingYouTubeLink(true)
        defer { setAddingYouTubeLink(false) }
        toasts.show("YouTube の曲を追加中…", duration: nil)
        do {
            try await client.addYouTubeLink(YouTubeAddPayload(url: url, choice: choice))
            // Success: Go's `show-notification` replaces the toast and `scan-complete` refreshes the library.
        } catch {
            toasts.show("YouTubeリンクを追加できませんでした: \(error.localizedDescription)", duration: 5)
        }
    }

    // MARK: - YouTube playlist

    func promptImportYouTubePlaylist() {
        modals.present(InputModalRequest(title: "YouTubeプレイリストのリンク", placeholder: "https://www.youtube.com/playlist?list=...") { [self] input in
            guard let url = YouTubeURLInput.trimmed(input) else { return }
            Task { await importYouTubePlaylist(url) }
        })
    }

    func importYouTubePlaylist(_ url: String) async {
        guard !isImportingPlaylist else { return }
        setImportingPlaylist(true)
        toasts.show("取り込み中…", duration: nil)
        do {
            let result = try await client.importYouTubePlaylist(url: url)
            finishPlaylistImport(summary: result.summary, duration: result.skipped.isEmpty ? 5 : 10)
        } catch {
            finishPlaylistImport(summary: "プレイリストを取り込めませんでした: \(error.localizedDescription)", duration: 6)
        }
    }

    /// Shows the outcome, and keeps Go's own final notice from replacing it a moment later.
    func finishPlaylistImport(summary: String, duration: TimeInterval) {
        setImportingPlaylist(false)
        holdNotifications(for: 1.5)
        toasts.show(summary, duration: duration)
    }
}

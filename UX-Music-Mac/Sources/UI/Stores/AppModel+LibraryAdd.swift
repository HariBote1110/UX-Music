import AppKit
import Foundation

/// The "+ ライブラリを管理" entries that add music: a network folder, a YouTube link and a YouTube playlist. The native app
/// registers YouTube songs for official embed playback only, through the contract's jobs.
extension AppModel {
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

    /// Resolves the video through Go, then registers it with the resolution job. A video already in the library comes back
    /// as the track it was, so the message says so.
    func addYouTubeLink(_ url: String) async {
        guard !isAddingYouTubeLink, let youTube else { return }
        setAddingYouTubeLink(true)
        defer { setAddingYouTubeLink(false) }
        toasts.show("YouTube の曲を追加中…", duration: nil)
        let knownIDs = Set(library.index.songs.map(\.id))
        do {
            let outcome = try await youTube.add(url: url)
            let existed = YouTubeImportMessage.isAlreadyInLibrary(trackID: outcome.trackID, knownIDs: knownIDs)
            toasts.show(YouTubeImportMessage.addedMessage(title: outcome.title, alreadyInLibrary: existed), duration: 4)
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

    /// Imports the playlist through Go's job. The summary names the playlist, its counts and the skipped items; its action opens the playlist.
    func importYouTubePlaylist(_ url: String) async {
        guard !isImportingPlaylist, let youTube else { return }
        setImportingPlaylist(true)
        toasts.show("取り込み中…", duration: nil)
        do {
            let outcome = try await youTube.importPlaylist(url: url)
            finishPlaylistImport(summary: YouTubeImportMessage.summary(outcome), duration: outcome.skipped.isEmpty ? 5 : 10, playlistID: outcome.playlistID)
        } catch {
            finishPlaylistImport(summary: "プレイリストを取り込めませんでした: \(error.localizedDescription)", duration: 6, playlistID: nil)
        }
    }

    func finishPlaylistImport(summary: String, duration: TimeInterval, playlistID: String?) {
        setImportingPlaylist(false)
        let open = playlistID.map { id in ToastAction(title: "プレイリストを開く") { [weak self] in self?.open(.playlist(id: id)) } }
        toasts.show(summary, duration: duration, action: open)
    }
}

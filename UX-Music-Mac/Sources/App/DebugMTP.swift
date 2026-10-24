#if DEBUG
import Foundation

/// A device that exists only in the Swift stores, for visual checks without hardware (`--debug-mtp`): it answers the
/// store's calls from an in-memory tree and plays back progress events through the same handlers Go's events use.
/// It never reaches Go, so nothing touches a real device or any file on disk.
@MainActor
final class FakeMTPBackend: MTPBackend {
    static let device = MTPConnection(name: "NW-A306", storages: [
        MTPStorage(id: 65537, free: 18_400_000_000, total: 61_000_000_000, description: "内部ストレージ")
    ])

    private weak var store: MTPStore?
    private var tree: [String: [MTPFileEntry]] = [:]
    private var transferred = Set<String>()
    private var library: [MTPLibrarySong] = []
    /// Seconds between two progress events.
    var step: Double = 0.18

    init(store: MTPStore) {
        self.store = store
        func folder(_ name: String, in dir: String) -> MTPFileEntry { MTPFileEntry(name: name, path: "\(dir == "/" ? "" : dir)/\(name)", size: 0, isFolder: true, date: "") }
        func file(_ name: String, _ size: Int64, in dir: String) -> MTPFileEntry { MTPFileEntry(name: name, path: "\(dir == "/" ? "" : dir)/\(name)", size: size, isFolder: false, date: "") }
        tree["/"] = [folder("Music", in: "/"), folder("DCIM", in: "/"), folder("Podcasts", in: "/"), file("readme.txt", 1_240, in: "/"), file("cover.jpg", 482_300, in: "/")]
        tree["/Music"] = [folder("宇多田ヒカル", in: "/Music"), folder("YOASOBI", in: "/Music"), folder("Unknown Artist", in: "/Music")]
        tree["/Music/YOASOBI"] = [folder("THE BOOK", in: "/Music/YOASOBI")]
        tree["/Music/YOASOBI/THE BOOK"] = [file("01 夜に駆ける.flac", 31_457_280, in: "/Music/YOASOBI/THE BOOK"), file("02 あの夢をなぞって.flac", 36_700_160, in: "/Music/YOASOBI/THE BOOK"), file("03 ハルジオン.mp3", 9_437_184, in: "/Music/YOASOBI/THE BOOK"), file("cover.png", 120_400, in: "/Music/YOASOBI/THE BOOK")]
        tree["/DCIM"] = [file("IMG_0001.jpg", 3_200_000, in: "/DCIM"), file("MOV_0002.mp4", 82_000_000, in: "/DCIM")]
    }

    func connection() async throws -> MTPConnection? { Self.device }

    func walk(storageID: UInt32, path: String) async throws -> [MTPFileEntry] {
        try await Task.sleep(for: .milliseconds(200))
        guard let entries = tree[path] else { return [] }
        return entries
    }

    func untransferredSongs(for songs: [MTPLibrarySong]) async throws -> MTPUntransferredResult {
        try await Task.sleep(for: .milliseconds(400))
        library = songs
        let pending = songs.prefix(14).filter { !transferred.contains($0.path) }
        let onDevice = songs.dropFirst(14).prefix(12)
        return MTPUntransferredResult(
            songs: pending.map { MTPTransferSong(id: $0.id, path: $0.path, title: $0.title, artist: $0.artist, album: $0.album, reason: "名前不一致: \"\(($0.path as NSString).lastPathComponent.lowercased())\"") },
            deviceFiles: onDevice.map {
                let name = ($0.path as NSString).lastPathComponent
                return MTPDeviceFile(name: name, normalizedName: name.lowercased(), size: 28_311_552, path: "/Music/\($0.artist ?? "Unknown Artist")/\($0.album ?? "Unknown Album")/\(name)")
            })
    }

    func upload(storageID: UInt32, items: [MTPTransferItem]) async throws -> MTPUploadResult {
        let groups = Dictionary(grouping: items, by: \.destination)
        for (_, group) in groups { store?.handle(preprocess: MTPPreprocessEvent(direction: .upload, count: group.count)) }
        try await play(paths: items.map(\.source), direction: .upload)
        transferred.formUnion(items.map(\.source))
        return MTPUploadResult(successCount: items.count, errorCount: 0)
    }

    func download(storageID: UInt32, sources: [String], destination: String) async throws {
        store?.handle(preprocess: MTPPreprocessEvent(direction: .download, count: sources.count))
        try await play(paths: sources, direction: .download)
    }

    func delete(storageID: UInt32, files: [String]) async throws {
        try await Task.sleep(for: .milliseconds(500))
        for (directory, entries) in tree { tree[directory] = entries.filter { !files.contains($0.path) } }
    }

    func eject() async throws {
        try await Task.sleep(for: .milliseconds(300))
        store?.handleDisconnected()
    }

    private func play(paths: [String], direction: MTPDirection) async throws {
        for path in paths {
            let name = (path as NSString).lastPathComponent
            for done in [25, 50, 75, 100] {
                try await Task.sleep(for: .milliseconds(Int(step * 1000)))
                store?.handle(progress: MTPProgressEvent(direction: direction,
                                                         progress: MTPTransferProgress(name: name, fullPath: path, bytesTransferred: Int64(done), totalBytes: 100)))
            }
        }
    }
}

extension DebugLaunch {
    /// `--debug-mtp` puts the fake device in the stores. `--debug-mtp-screen popup|transfer|queue-transfer|browser|transfer-run|download-run`
    /// opens a screen; `--debug-mtp-path <folder>` (with `browser`) lists that folder; `--debug-mtp-step <seconds>` slows the progress events.
    static func applyMTP(to model: AppModel, arguments: [String]) {
        guard arguments.contains("--debug-mtp") else { return }
        func value(_ flag: String) -> String? {
            guard let index = arguments.firstIndex(of: flag), arguments.indices.contains(index + 1) else { return nil }
            return arguments[index + 1]
        }
        let fake = FakeMTPBackend(store: model.mtp)
        if let step = value("--debug-mtp-step").flatMap(Double.init) { fake.step = step }
        model.mtp.backend = fake
        model.mtp.handle(connected: FakeMTPBackend.device)
        switch value("--debug-mtp-screen") {
        case "popup": model.mtp.isPopupOpen = true
        case "transfer": model.openMTPTransfer()
        case "queue-transfer": model.openMTPQueueTransfer()
        case "transfer-run":
            model.openMTPTransfer()
            Task {
                try? await Task.sleep(for: .seconds(1.2))
                await model.mtp.transfer(.all)
            }
        case "browser", "download-run":
            model.openMTPBrowser()
            let target = value("--debug-mtp-path")
            Task {
                try? await Task.sleep(for: .seconds(0.8))
                if let target { await model.mtp.browse(to: target) }
                if value("--debug-mtp-screen") == "download-run" {
                    try? await Task.sleep(for: .seconds(0.5))
                    let selected = model.mtp.browserEntries.map(\.path)
                    await model.mtp.download(paths: selected, to: "/tmp/fake-destination")
                }
            }
        default: break
        }
    }
}
#endif

import Foundation

/// `formatBytes` of the web UI's `utils.ts`: 1024-based, at most two decimals, trailing zeros dropped.
enum MTPByteFormat {
    private static let units = ["Bytes", "KB", "MB", "GB", "TB", "PB", "EB"]

    static func string(_ bytes: Int64) -> String {
        if bytes == 0 { return "0 Bytes" }
        if bytes < 0 { return "N/A" }
        var value = Double(bytes)
        var index = 0
        while value >= 1024, index < units.count - 1 {
            value /= 1024
            index += 1
        }
        var text = String(format: "%.2f", value)
        while text.contains("."), text.hasSuffix("0") || text.hasSuffix(".") { text.removeLast() }
        return "\(text) \(units[index])"
    }
}

/// The storage bar and its labels (`updateMtpDeviceView` in `ui-manager.ts`, `updateDeviceHeader` in `mtp-browser.ts`).
struct MTPStorageUsage: Equatable, Sendable {
    static let missing = "ストレージ情報なし"

    private let storage: MTPStorage?

    init(storage: MTPStorage?) { self.storage = storage }

    /// 0...1 of the capacity that is used; an unknown or empty capacity reads as an empty bar.
    var usedFraction: Double {
        guard let storage, storage.total > 0 else { return 0 }
        return min(1, max(0, Double(storage.total - storage.free) / Double(storage.total)))
    }

    /// The footer popup: `25 GB 空き (75 GB / 100 GB)`.
    var popupLabel: String {
        guard let storage else { return Self.missing }
        let used = storage.total - storage.free
        return "\(MTPByteFormat.string(storage.free)) 空き (\(MTPByteFormat.string(used)) / \(MTPByteFormat.string(storage.total)))"
    }

    /// The browser's header: `25 GB 空き / 100 GB (75.0% 使用中)`.
    var headerLabel: String {
        guard let storage else { return Self.missing }
        return "\(MTPByteFormat.string(storage.free)) 空き / \(MTPByteFormat.string(storage.total)) (\(String(format: "%.1f", usedFraction * 100))% 使用中)"
    }
}

/// One `{source, destination}` pair of `MTPUploadFilesWithStructure`'s `transferList`.
struct MTPTransferItem: Equatable, Sendable, Encodable {
    var source: String
    var destination: String
}

/// A library song as `MTPGetUntransferredSongs` takes it. Contract songs arrive with an empty `path`:
/// Go resolves it from the `id` against the catalogue's file locators and echoes the song back with the
/// resolved path, which is what a transfer then sends.
struct MTPLibrarySong: Equatable, Sendable, Encodable {
    var id: String
    var path: String
    var title: String?
    var artist: String?
    var album: String?
}

/// What goes to the device and where (`ui.ts`, the `>>` / すべて転送 handler).
enum MTPTransferPlan {
    /// `/[\\/:*?"<>|]/g` → `_`.
    private static let forbidden = CharacterSet(charactersIn: "\\/:*?\"<>|")

    private static func safeName(_ name: String?, fallback: String) -> String {
        guard let name, !name.isEmpty else { return fallback }
        let cleaned = String(name.unicodeScalars.map { forbidden.contains($0) ? "_" : Character($0) })
        // "." and ".." are not names but path navigation: as an artist or album they would take the
        // destination out of /Music, so they read as missing.
        return cleaned == "." || cleaned == ".." ? fallback : cleaned
    }

    /// `/Music/{artist}/{album}/`, exactly as the web UI builds it.
    static func destination(artist: String?, album: String?) -> String {
        "/Music/\(safeName(artist, fallback: "Unknown Artist"))/\(safeName(album, fallback: "Unknown Album"))/"
    }

    /// The flat list Go takes, grouped by destination in the order each destination first appears (a `Map` in the web UI).
    static func items(for songs: [MTPTransferSong]) -> [MTPTransferItem] {
        var order: [String] = []
        var groups: [String: [String]] = [:]
        for song in songs {
            let destination = destination(artist: song.artist, album: song.album)
            if groups[destination] == nil { order.append(destination) }
            groups[destination, default: []].append(song.path)
        }
        return order.flatMap { destination in (groups[destination] ?? []).map { MTPTransferItem(source: $0, destination: destination) } }
    }

    static func destinationCount(of items: [MTPTransferItem]) -> Int { Set(items.map(\.destination)).count }

    /// The songs' total size on this Mac, for the free-space check before a transfer starts.
    /// A file that cannot be read counts as 0: the check only stops a transfer whose known
    /// size cannot fit, it never invents a size for a file Go would fail on anyway.
    static func localBytes(of songs: [MTPTransferSong]) -> Int64 {
        songs.reduce(Int64(0)) { total, song in
            let size = (try? FileManager.default.attributesOfItem(atPath: song.path))?[.size] as? NSNumber
            return total + (size?.int64Value ?? 0)
        }
    }

    /// Songs with a file on this Mac. Remote (UX Sync) songs have no local file until they are downloaded, and
    /// YouTube songs have no file at all, so neither can be copied to a device. The contract library carries no
    /// paths, so a missing path no longer excludes a song — Go resolves it from the track id at scan time. What
    /// excludes a song here is the catalogue saying it has no local audio.
    static func isTransferable(_ song: Song) -> Bool {
        guard !song.isRemote, song.sourceType != .youtube else { return false }
        return song.hasLocalAudio != false
    }

    static func librarySongs(from songs: [Song]) -> [MTPLibrarySong] {
        songs.filter(isTransferable).map { MTPLibrarySong(id: $0.id, path: $0.path ?? "", title: $0.title, artist: $0.artist, album: $0.album) }
    }

    /// The play queue's songs that can be transferred, in queue order, each once.
    static func queueSongs(items: [QueueItem], in library: LibraryIndex) -> [Song] {
        var seen = Set<String>()
        return items.compactMap { item in
            guard seen.insert(item.id).inserted, let song = library.song(forID: item.id), isTransferable(song) else { return nil }
            return song
        }
    }
}

/// Progress of the transfer in flight. Go reports each file's bytes (`mtp-*-progress`) and, per call, how many sources it
/// has (`mtp-*-preprocess`); the total number of files is only known to the caller (a download of a folder expands into
/// more files than sources), so the bar is exact when the caller knows it and indeterminate otherwise.
struct MTPTransferTracker: Equatable, Sendable {
    let direction: MTPDirection
    let knownTotal: Int?
    private(set) var completedFiles = 0
    private(set) var sourceGroups = 0
    private(set) var currentName: String?
    private var currentPath: String?
    private var currentFraction = 0.0
    private var currentIsCounted = false

    init(direction: MTPDirection, knownTotal: Int?) {
        self.direction = direction
        self.knownTotal = knownTotal.map { max(0, $0) }
    }

    mutating func noteSourceGroup(count: Int) { sourceGroups += 1 }

    mutating func apply(_ progress: MTPTransferProgress) {
        if progress.fullPath != currentPath {
            // Go works through the files one at a time, so a new path means the previous file is finished.
            if currentPath != nil, !currentIsCounted { completedFiles += 1 }
            currentPath = progress.fullPath
            currentName = progress.name
            currentFraction = 0
            currentIsCounted = false
        }
        if progress.totalBytes > 0 {
            currentFraction = min(1, Double(progress.bytesTransferred) / Double(progress.totalBytes))
            if progress.bytesTransferred >= progress.totalBytes, !currentIsCounted {
                currentIsCounted = true
                completedFiles += 1
            }
        }
    }

    /// 0...1, or nil when the number of files is not known.
    var fraction: Double? {
        guard let total = knownTotal else { return nil }
        guard total > 0 else { return 0 }
        let inFlight = currentIsCounted ? 0 : currentFraction
        return min(1, (Double(completedFiles) + inFlight) / Double(total))
    }

    var label: String {
        guard let name = currentName else { return "\(direction.verb)を準備中..." }
        if let total = knownTotal { return "\(direction.verb)中 (\(min(completedFiles + 1, max(total, 1)))/\(total)): \(name)" }
        return "\(direction.verb)中: \(name) (\(completedFiles)件完了)"
    }
}

/// Words of the transfer page's lists (`ipc.ts`, the デバイス click handler).
enum MTPTransferWording {
    static func status(phase: MTPScanPhase, untransferredCount: Int) -> String {
        switch phase {
        case .idle: ""
        case .scanning: "未転送の曲を確認中..."
        case .loaded: untransferredCount == 0 ? "すべての曲が転送済みです 🎉" : "未転送の曲: \(untransferredCount)曲"
        case .failed(let message): "未転送曲の確認に失敗しました: \(message)"
        }
    }

    static func deviceCount(_ count: Int) -> String { "デバイス上のファイル: \(count)件" }

    /// `正規化: "name" (N KB)`, the size rounded to whole kilobytes as the web UI does.
    static func deviceFileDetail(_ file: MTPDeviceFile) -> String {
        "正規化: \"\(file.normalizedName)\" (\(Int((Double(file.size) / 1024).rounded())) KB)"
    }
}

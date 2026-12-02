import Foundation
import Observation

/// What Go does for the device screens. The app uses `CoreMTPBackend`; tests (and the DEBUG fake device) stand in for it.
@MainActor
protocol MTPBackend {
    func connection() async throws -> MTPConnection?
    func walk(storageID: UInt32, path: String) async throws -> [MTPFileEntry]
    func untransferredSongs(for songs: [MTPLibrarySong]) async throws -> MTPUntransferredResult
    func upload(storageID: UInt32, items: [MTPTransferItem]) async throws -> MTPUploadResult
    func download(storageID: UInt32, sources: [String], destination: String) async throws
    func delete(storageID: UInt32, files: [String]) async throws
    func eject() async throws
}

struct CoreMTPBackend: MTPBackend {
    private let client = CoreClient()

    func connection() async throws -> MTPConnection? { try await client.getMTPDevices() }
    func walk(storageID: UInt32, path: String) async throws -> [MTPFileEntry] { try await client.mtpWalk(storageID: storageID, path: path) }
    func untransferredSongs(for songs: [MTPLibrarySong]) async throws -> MTPUntransferredResult { try await client.mtpGetUntransferredSongs(songs) }
    func upload(storageID: UInt32, items: [MTPTransferItem]) async throws -> MTPUploadResult {
        try await client.mtpUploadFilesWithStructure(storageID: storageID, items: items)
    }
    func download(storageID: UInt32, sources: [String], destination: String) async throws {
        try await client.mtpDownloadFiles(storageID: storageID, sources: sources, destination: destination)
    }
    func delete(storageID: UInt32, files: [String]) async throws { try await client.mtpDeleteFile(storageID: storageID, files: files) }
    func eject() async throws { try await client.mtpEject() }
}

enum MTPTransferScope: Equatable, Sendable {
    /// Every local song of the library (the sidebar's デバイス entry).
    case library
    /// Only the play queue's local songs (the footer popup's 「キューを転送」).
    case queue

    var note: String? { self == .queue ? "再生キューの曲だけを対象にしています" : nil }
}

enum MTPScanPhase: Equatable, Sendable { case idle, scanning, loaded, failed(String) }
enum MTPBrowserPhase: Equatable, Sendable { case idle, loading, loaded, failed(String) }
enum MTPTransferMode: Equatable, Sendable { case selected, all }

/// The device screens' state: the connection, the untransferred-songs view, the storage browser and the transfer in
/// flight. Go does the work (`MTPBackend`); this sequences the calls, keeps what the views show, and reports the outcome
/// in the web UI's words. A result that arrives after the device was unplugged is dropped.
@MainActor
@Observable
final class MTPStore {
    private(set) var connection: MTPConnection?
    /// The footer device popup.
    var isPopupOpen = false

    // 転送 view
    private(set) var transferScope = MTPTransferScope.library
    private(set) var scanPhase = MTPScanPhase.idle
    private(set) var untransferred: [MTPTransferSong] = []
    private(set) var deviceFiles: [MTPDeviceFile] = []
    private(set) var selectedTransferPaths = Set<String>()

    /// The upload or download in flight (nil while idle).
    private(set) var activity: MTPTransferTracker?
    private(set) var isDeleting = false
    private(set) var isEjecting = false

    // ブラウザ
    private(set) var browserPath = "/"
    private(set) var browserEntries: [MTPFileEntry] = []
    private(set) var browserPhase = MTPBrowserPhase.idle
    private(set) var browserSelection = MTPSelection()
    private var history = MTPBrowserHistory(initial: "/")

    @ObservationIgnored var notify: (@MainActor (String, TimeInterval?) -> Void)?
    /// Replaced only by the DEBUG fake device.
    @ObservationIgnored var backend: MTPBackend
    /// Bumped when the device goes away, so results of calls started before it are ignored.
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var lastScan: (songs: [MTPLibrarySong], scope: MTPTransferScope)?

    init(backend: MTPBackend = CoreMTPBackend()) { self.backend = backend }

    var isConnected: Bool { connection != nil }
    var deviceName: String { connection?.name ?? "" }
    var usage: MTPStorageUsage { MTPStorageUsage(storage: connection?.primaryStorage) }
    var isBusy: Bool { activity != nil || scanPhase == .scanning || isDeleting || isEjecting }
    var canGoBack: Bool { history.canGoBack }
    var canGoForward: Bool { history.canGoForward }
    var crumbs: [MTPBrowserPaths.Crumb] { MTPBrowserPaths.crumbs(path: browserPath, deviceName: deviceName) }

    private func say(_ message: String, _ duration: TimeInterval? = 3) { notify?(message, duration) }

    // MARK: - Connection

    /// At launch: the device may have been plugged in before the app started, so ask Go what it has.
    func restore() async {
        if let restored = try? await backend.connection() { handle(connected: restored) }
    }

    func handle(connected: MTPConnection) {
        // A different device (another name, or other storages) starts over: the old device's lists, browser
        // and in-flight results must not be read as the new one's. The same device connecting again keeps
        // its state and only refreshes the connection (free space moves without a reconnect too).
        if let current = connection,
           current.name != connected.name || current.storages.map(\.id) != connected.storages.map(\.id) {
            handleDisconnected()
        }
        connection = connected
    }

    /// Forgets everything about the device. Returns whether one had been connected.
    @discardableResult
    func handleDisconnected() -> Bool {
        let wasConnected = connection != nil
        connection = nil
        isPopupOpen = false
        generation += 1
        scanPhase = .idle
        untransferred = []
        deviceFiles = []
        selectedTransferPaths = []
        lastScan = nil
        activity = nil
        isDeleting = false
        isEjecting = false
        browserPath = "/"
        browserEntries = []
        browserPhase = .idle
        browserSelection.clear()
        history = MTPBrowserHistory(initial: "/")
        return wasConnected
    }

    /// Free space changes with every transfer and deletion.
    private func refreshStorage() async {
        let token = generation
        guard let fresh = try? await backend.connection(), token == generation else { return }
        connection = fresh
    }

    func eject() async {
        // `isBusy`, not just a transfer: a scan, deletion, or eject in flight blocks an eject too.
        if isBusy {
            say("転送中は取り外せません。")
            return
        }
        isEjecting = true
        let token = generation
        defer {
            if token == generation { isEjecting = false }
        }
        isPopupOpen = false
        do {
            try await backend.eject()
            guard token == generation else { return }
            // The device is gone even if Go never sends the disconnect event (it stays physically
            // attached): forget its state here, which also drops the results of anything still in flight.
            handleDisconnected()
            say("デバイスを取り外しました。")
        } catch {
            guard token == generation else { return }
            say("デバイスを取り外せませんでした: \(error.localizedDescription)", 4)
        }
    }

    // MARK: - Transfer progress (Go's events)

    func handle(preprocess event: MTPPreprocessEvent) {
        guard activity?.direction == event.direction else { return }
        activity?.noteSourceGroup(count: event.count)
    }

    func handle(progress event: MTPProgressEvent) {
        guard activity?.direction == event.direction else { return }
        activity?.apply(event.progress)
    }

    // MARK: - 転送 view

    /// 「未転送の曲を検出」: asks Go which of `songs` are not on the device yet. A rescan after a transfer is `quiet`.
    func scan(songs: [MTPLibrarySong], scope: MTPTransferScope, quiet: Bool = false) async {
        guard connection?.primaryStorage != nil else {
            say("ストレージ情報がありません")
            return
        }
        guard !isBusy else { return }
        transferScope = scope
        lastScan = (songs, scope)
        scanPhase = .scanning
        selectedTransferPaths = []
        let token = generation
        do {
            let result = try await backend.untransferredSongs(for: songs)
            guard token == generation else { return }
            untransferred = result.songs
            deviceFiles = result.deviceFiles
            scanPhase = .loaded
        } catch is CancellationError {
            if token == generation { scanPhase = .idle }
        } catch {
            guard token == generation else { return }
            scanPhase = .failed(error.localizedDescription)
            if !quiet { say("未転送曲の確認に失敗しました") }
        }
    }

    func toggleTransferSelection(_ path: String) {
        if selectedTransferPaths.contains(path) { selectedTransferPaths.remove(path) } else { selectedTransferPaths.insert(path) }
    }

    func selectAllTransfers() { selectedTransferPaths = Set(untransferred.map(\.path)) }
    func clearTransferSelection() { selectedTransferPaths = [] }

    /// 「>>」 (the selected songs) and 「すべて転送」.
    func transfer(_ mode: MTPTransferMode) async {
        guard !isBusy else { return }
        guard connection?.primaryStorage != nil else {
            say("デバイスのストレージ情報が見つかりません。")
            return
        }
        guard !untransferred.isEmpty else {
            say("転送する曲がありません。")
            return
        }
        let songs = mode == .all ? untransferred : untransferred.filter { selectedTransferPaths.contains($0.path) }
        guard !songs.isEmpty else {
            say("転送する曲を選択してください。")
            return
        }
        await uploadSongs(songs, rescanAfter: true)
    }

    /// The song / album context menus' 「デバイスへ転送」: sends the given songs without opening
    /// the transfer page. Songs already on the device are skipped (Go's untransferred scan
    /// decides, exactly as on the transfer page), so re-sending an album is harmless.
    func transferDirectly(songs: [Song]) async {
        guard !isBusy else {
            say("別の転送または処理が進行中です。", 4)
            return
        }
        guard connection?.primaryStorage != nil else {
            say("デバイスのストレージ情報が見つかりません。")
            return
        }
        let candidates = MTPTransferPlan.librarySongs(from: songs)
        guard !candidates.isEmpty else {
            say("転送できる曲がありません。")
            return
        }
        // The tracker stands in as the busy flag while the scan runs; the upload's own
        // tracker (with its exact total) replaces it below. The scan walks the whole
        // device and can take a while, so the click is acknowledged at once: with no
        // word until the upload starts, it reads as if nothing happened.
        activity = MTPTransferTracker(direction: .upload, knownTotal: nil)
        say("未転送の曲を確認中...", nil)
        let token = generation
        let pending: [MTPTransferSong]
        do {
            pending = try await backend.untransferredSongs(for: candidates).songs
        } catch {
            guard token == generation else { return }
            activity = nil
            say("未転送曲の確認に失敗しました: \(error.localizedDescription)", 4)
            return
        }
        guard token == generation else { return }
        activity = nil
        guard !pending.isEmpty else {
            say("選択した曲はすべて転送済みです。")
            return
        }
        await uploadSongs(pending, rescanAfter: false)
    }

    /// One upload run over `songs`: the free-space check, the progress tracker, the result
    /// toast (with Go's first failure reason, when there is one) and the storage refresh.
    /// The free-space check matters: a batch larger than the free space used to run anyway,
    /// fill the device partway, and fail the rest file by file with the reasons dropped.
    private func uploadSongs(_ songs: [MTPTransferSong], rescanAfter: Bool) async {
        guard let storage = connection?.primaryStorage else {
            say("デバイスのストレージ情報が見つかりません。")
            return
        }
        let needed = MTPTransferPlan.localBytes(of: songs)
        if needed > storage.free {
            say("デバイスの空き容量が不足しています（必要 \(MTPByteFormat.string(needed)) / 空き \(MTPByteFormat.string(storage.free))）", 5)
            return
        }
        let items = MTPTransferPlan.items(for: songs)
        activity = MTPTransferTracker(direction: .upload, knownTotal: items.count)
        say("\(songs.count)曲の転送を開始します...", nil)
        let token = generation
        var succeeded = 0
        do {
            let result = try await backend.upload(storageID: storage.id, items: items)
            guard token == generation else { return }
            succeeded = result.successCount
            if result.errorCount == 0 {
                say("\(result.successCount)曲の転送が完了しました。", 4)
            } else if let reason = result.errors.first {
                say("転送完了: \(result.successCount)曲成功, \(result.errorCount)曲失敗（\(reason)）", 6)
            } else {
                say("転送完了: \(result.successCount)曲成功, \(result.errorCount)曲失敗", 4)
            }
        } catch {
            guard token == generation else { return }
            say("転送中にエラーが発生しました: \(error.localizedDescription)", 4)
        }
        activity = nil
        await refreshStorage()
        if rescanAfter, succeeded > 0, let last = lastScan { await scan(songs: last.songs, scope: last.scope, quiet: true) }
    }

    // MARK: - ブラウザ

    func openBrowser() async {
        guard let storage = connection?.primaryStorage else {
            say("ストレージ情報がありません")
            return
        }
        history = MTPBrowserHistory(initial: "/")
        browserEntries = []
        _ = await load("/", storageID: storage.id)
    }

    func browse(to path: String) async {
        guard let storage = connection?.primaryStorage else { return }
        if await load(path, storageID: storage.id) { history.visit(path) }
    }

    func activate(_ entry: MTPFileEntry) async {
        guard entry.isFolder else { return }
        await browse(to: entry.path)
    }

    func goBack() async {
        guard let storage = connection?.primaryStorage else { return }
        var moved = history
        guard let path = moved.back() else { return }
        if await load(path, storageID: storage.id) { history = moved }
    }

    func goForward() async {
        guard let storage = connection?.primaryStorage else { return }
        var moved = history
        guard let path = moved.forward() else { return }
        if await load(path, storageID: storage.id) { history = moved }
    }

    func refresh() async {
        guard let storage = connection?.primaryStorage else { return }
        _ = await load(browserPath, storageID: storage.id)
    }

    /// Lists one folder. A click while a listing is loading is ignored, as in the web UI.
    private func load(_ path: String, storageID: UInt32) async -> Bool {
        guard browserPhase != .loading else { return false }
        browserPhase = .loading
        browserSelection.clear()
        let token = generation
        do {
            let walked = try await backend.walk(storageID: storageID, path: path)
            guard token == generation else { return false }
            browserEntries = MTPBrowserPaths.sorted(walked.map { entry in
                var entry = entry
                entry.path = MTPBrowserPaths.childPath(of: entry, in: path)
                return entry
            })
            browserPath = path
            browserPhase = .loaded
            return true
        } catch {
            guard token == generation else { return false }
            browserPhase = .failed(error.localizedDescription)
            return false
        }
    }

    func click(_ entry: MTPFileEntry, kind: MTPSelection.ClickKind) {
        switch kind {
        case .replace: browserSelection.selectOnly(entry.path)
        case .toggle: browserSelection.toggle(entry.path)
        case .range: browserSelection.selectRange(to: entry.path, in: browserEntries.map(\.path))
        }
    }

    func clearSelection() { browserSelection.clear() }

    /// What a menu action on `entry` applies to: the whole selection when the row is in it, otherwise just the row.
    func targets(for entry: MTPFileEntry) -> [String] {
        browserSelection.contains(entry.path) ? browserSelection.ordered(in: browserEntries.map(\.path)) : [entry.path]
    }

    func download(paths: [String], to destination: String) async {
        guard !paths.isEmpty, !isBusy, let storage = connection?.primaryStorage else { return }
        // A folder expands into more files than sources, so the bar is exact only for plain files.
        let folderPaths = Set(browserEntries.filter(\.isFolder).map(\.path))
        let filePaths = Set(browserEntries.filter { !$0.isFolder }.map(\.path))
        let allKnownFiles = paths.allSatisfy { filePaths.contains($0) && !folderPaths.contains($0) }
        activity = MTPTransferTracker(direction: .download, knownTotal: allKnownFiles ? paths.count : nil)
        say("\(paths.count)件のダウンロードを開始します...", nil)
        let token = generation
        do {
            try await backend.download(storageID: storage.id, sources: paths, destination: destination)
            guard token == generation else { return }
            say("\(paths.count)件のダウンロードが完了しました")
        } catch {
            guard token == generation else { return }
            say("ダウンロードエラー: \(error.localizedDescription)")
        }
        activity = nil
    }

    func delete(paths: [String]) async {
        guard !paths.isEmpty, !isBusy, let storage = connection?.primaryStorage else { return }
        isDeleting = true
        say("\(paths.count)件を削除中...", nil)
        let token = generation
        do {
            try await backend.delete(storageID: storage.id, files: paths)
            guard token == generation else { return }
            say("\(paths.count)件を削除しました")
        } catch {
            guard token == generation else { return }
            say("削除エラー: \(error.localizedDescription)")
        }
        isDeleting = false
        _ = await load(browserPath, storageID: storage.id)
        await refreshStorage()
    }
}

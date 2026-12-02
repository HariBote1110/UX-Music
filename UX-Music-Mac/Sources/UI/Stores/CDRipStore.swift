import Foundation
import Observation

/// What Go does for CDからインポート. The app uses `CoreCDRipBackend`; tests and the debug harness stand in for it.
@MainActor
protocol CDRipBackend {
    func scan() async throws -> [CDTrack]
    func searchTOC(_ tracks: [CDTrack]) async throws -> [CDCandidate]
    func searchText(_ query: String) async throws -> [CDCandidate]
    func searchVocaDB(_ query: String) async throws -> [CDCandidate]
    func applyMetadata(tracks: [CDTrack], releaseID: String) async throws -> CDMetadataResult
    func applyVocaDBMetadata(tracks: [CDTrack], releaseID: String) async throws -> CDMetadataResult
    /// Returns when the rip is over; the per-track events arrive meanwhile.
    func startRip(_ request: CDRipRequest) async throws -> CDRipResult
    func cancelRip() async throws
    func eject() async throws
    /// The app's own open panel (Go's dialog needs the Wails window); nil when cancelled.
    func chooseArtwork() -> String?
    func savedFormat() async -> CDRipFormat?
    func saveFormat(_ format: CDRipFormat)
}

struct CoreCDRipBackend: CDRipBackend {
    private let client = CoreClient()
    private let settings = GeneratedSettingsBackend(transport: UXCore.shared.transport)

    func scan() async throws -> [CDTrack] { try await client.cdScan() }
    func searchTOC(_ tracks: [CDTrack]) async throws -> [CDCandidate] { try await client.cdSearchTOC(tracks) }
    func searchText(_ query: String) async throws -> [CDCandidate] { try await client.cdSearchText(query) }
    func searchVocaDB(_ query: String) async throws -> [CDCandidate] { try await client.cdSearchVocaDB(query) }
    func applyMetadata(tracks: [CDTrack], releaseID: String) async throws -> CDMetadataResult {
        try await client.cdApplyMetadata(tracks: tracks, releaseID: releaseID)
    }
    func applyVocaDBMetadata(tracks: [CDTrack], releaseID: String) async throws -> CDMetadataResult {
        try await client.cdApplyVocaDBMetadata(tracks: tracks, releaseID: releaseID)
    }
    func startRip(_ request: CDRipRequest) async throws -> CDRipResult { try await client.cdStartRip(request) }
    func cancelRip() async throws { try await client.cdCancelRip() }
    func eject() async throws { try await client.cdEject() }
    func chooseArtwork() -> String? { CDArtworkPicker.choose() }
    /// The disc format is Go's `import.discEncoding.format`, read and written through the contract.
    func savedFormat() async -> CDRipFormat? { try? await settings.load().discFormat }
    func saveFormat(_ format: CDRipFormat) {
        Task {
            guard let current = try? await settings.load() else { return }
            _ = try? await settings.apply(.cdRipFormat(format), expectedRevision: current.revision)
        }
    }
}

/// A message for the toast; `revealPath` adds the 「Finder で表示」 action.
struct CDRipNotice: Equatable, Sendable {
    var message: String
    var duration: TimeInterval? = 4
    var revealPath: String?
    /// Adds the 「開く」 action that goes to the CD import page.
    var offersOpen = false
}

enum CDRipSheet: Equatable { case metadata, ai }
enum CDCandidateSource: Equatable { case musicBrainz, vocaDB }

enum CDSearchState: Equatable {
    case idle
    case searching
    case results([CDCandidate])
    case empty
    case failed(String)
}

/// The state of the CDからインポート page. It lives in the app model, not in the view: a rip goes on while another page is open,
/// and coming back shows where it is. Go's `rip-progress` and `cd-rip-finished` events are routed here once, by the app model.
@MainActor
@Observable
final class CDRipStore {
    enum Scan: Equatable {
        case notScanned
        case scanning
        case ready
        /// No disc, or the drive could not be read: an empty state with the reason, not a modal.
        case unavailable(String)
    }

    private(set) var scan = Scan.notScanned
    private(set) var rows: [CDRipRow] = []
    private(set) var album = CDAlbumInfo.empty
    private(set) var artwork = CDArtwork.none
    private(set) var statusMessage = ""
    private(set) var format = CDRipFormat.flac
    private(set) var bitrate = CDBitrate.k320
    private(set) var isRipping = false
    private(set) var isCancelling = false
    private(set) var isEjecting = false
    private(set) var progress: CDRipProgress?
    private(set) var lastResult: CDRipResult?

    // The 「アルバム情報を設定」 sheet and the AI sheet.
    var sheet: CDRipSheet?
    private(set) var tocSearch = CDSearchState.idle
    private(set) var textSearch = CDSearchState.idle
    private(set) var vocaSearch = CDSearchState.idle
    private(set) var isApplyingMetadata = false
    private(set) var metadataError: String?
    private(set) var aiError: String?

    @ObservationIgnored var notify: (@MainActor (CDRipNotice) -> Void)?
    /// Called (once per burst of events) when the rip wrote songs into the library.
    @ObservationIgnored var onLibraryChanged: (@MainActor () async -> Void)?
    @ObservationIgnored var backend: CDRipBackend
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var didRestoreFormat = false
    @ObservationIgnored private var reloadTask: Task<Void, Never>?
    @ObservationIgnored private var tocTask: Task<Void, Never>?
    @ObservationIgnored private var textSearchTask: Task<CDSearchState, Never>?
    @ObservationIgnored private var vocaSearchTask: Task<CDSearchState, Never>?
    @ObservationIgnored private var textSearchGeneration = 0
    @ObservationIgnored private var vocaSearchGeneration = 0
    @ObservationIgnored private var autoScanTask: Task<Void, Never>?
    /// A disc came while the page was closed: the tracks kept from an earlier visit may belong to another disc.
    @ObservationIgnored private var isStale = false
    /// Whether the CD import page is the one on screen; the app model supplies it.
    @ObservationIgnored var isPageVisible: @MainActor () -> Bool = { false }
    @ObservationIgnored var sleep: @MainActor (TimeInterval) async -> Void = { try? await Task.sleep(for: .seconds($0)) }

    init(backend: CDRipBackend = CoreCDRipBackend()) { self.backend = backend }

    // MARK: - Derived state

    var selectedCount: Int { rows.filter(\.isSelected).count }
    var selectionState: CDRipPlan.SelectionState { CDRipPlan.selection(of: rows) }
    var showsBitrate: Bool { format.usesBitrate }
    var canRip: Bool { scan == .ready && !isRipping && !isEjecting && selectedCount > 0 }
    var canScan: Bool { !isRipping && !isEjecting && scan != .scanning }
    var canSearchMetadata: Bool { scan == .ready && !isRipping }
    var canEject: Bool { scan == .ready && !isRipping && !isEjecting }
    var importTitle: String { CDRipWording.importButton(selected: selectedCount, total: rows.count) }
    var aiPrompt: String { CDAiMetadata.prompt(trackCount: rows.count) }
    private var currentTracks: [CDTrack] { rows.map(\.track) }

    private func say(_ message: String, duration: TimeInterval? = 4, reveal: String? = nil, offersOpen: Bool = false) {
        notify?(CDRipNotice(message: message, duration: duration, revealPath: reveal, offersOpen: offersOpen))
    }

    // MARK: - The disc

    /// Opening the page: the first time (or after "no disc") the drive is read; later visits keep the tracks and edits.
    func enter() async {
        await restoreSavedFormat()
        guard !isRipping else { return }
        switch scan {
        case .notScanned, .unavailable: await scanDisc()
        case .ready where isStale: await scanDisc()
        case .scanning, .ready: break
        }
    }

    func restoreSavedFormat() async {
        guard !didRestoreFormat else { return }
        didRestoreFormat = true
        if let saved = await backend.savedFormat() { format = saved }
    }

    /// 再読込: read the drive, then look the disc up by its table of contents.
    func scanDisc() async {
        guard canScan else { return }
        generation += 1
        let mine = generation
        tocTask?.cancel()
        textSearchTask?.cancel()
        vocaSearchTask?.cancel()
        textSearchTask = nil
        vocaSearchTask = nil
        isStale = false
        scan = .scanning
        rows = []
        album = .empty
        artwork = .none
        lastResult = nil
        progress = nil
        // The searches and the sheet belong to the disc just read; a new disc starts without them, so a
        // candidate found for the old disc can never be applied to this one.
        sheet = nil
        tocSearch = .idle
        textSearch = .idle
        vocaSearch = .idle
        metadataError = nil
        statusMessage = CDRipWording.scanning
        let tracks: [CDTrack]
        do {
            tracks = try await backend.scan()
        } catch {
            guard mine == generation else { return }
            fail(with: error.localizedDescription)
            return
        }
        guard mine == generation else { return }
        guard !tracks.isEmpty else { fail(with: CDRipWording.noDisc); return }
        rows = tracks.sorted { $0.number < $1.number }.map { CDRipRow(track: $0) }
        scan = .ready
        statusMessage = CDRipWording.detected(tracks.count)
        await autoLookup(generation: mine)
    }

    private func fail(with message: String) {
        let text = message.trimmingCharacters(in: .whitespacesAndNewlines)
        scan = .unavailable(text.isEmpty ? CDRipWording.noDisc : text)
        statusMessage = ""
    }

    private func autoLookup(generation mine: Int) async {
        let found: [CDCandidate]
        do { found = try await backend.searchTOC(currentTracks) } catch {
            if mine == generation { statusMessage = CDRipWording.lookupFailed }
            return
        }
        guard mine == generation else { return }
        switch found.count {
        case 0:
            statusMessage = CDRipWording.notFoundHint
        case 1:
            statusMessage = CDRipWording.applying
            await apply(found[0], from: .musicBrainz)
        default:
            tocSearch = .results(found)
            metadataError = nil
            sheet = .metadata
            statusMessage = CDRipWording.chooseCandidate
        }
    }

    // MARK: - Discs coming and going

    /// A disc appeared in the drive. With the page open it is read on its own (after the drive settles, retrying while it
    /// answers "no disc" or "busy"); otherwise the page is marked stale and, if `announce`, a toast offers to open it.
    func discDidAppear(announce: Bool) {
        // A disc swapped in mid-rip cannot be read now, but it must not be forgotten either: the rows the
        // rip leaves behind belong to the old disc, so the store is stale and `enter()`/`startRip()` re-read.
        if isRipping { isStale = true; return }
        autoScanTask?.cancel()
        guard isPageVisible() else {
            autoScanTask = nil
            isStale = true
            if announce { say(CDRipWording.discInserted, duration: 6, offersOpen: true) }
            return
        }
        autoScanTask = Task { await autoScan() }
    }

    /// The disc left the drive: back to the empty state, unless a rip is running (Go reports that failure itself) or this
    /// app ejected it (that message stays).
    func discDidDisappear() {
        autoScanTask?.cancel()
        autoScanTask = nil
        guard !isRipping, !isEjecting else { return }
        switch scan {
        case .scanning, .ready: break
        case .notScanned, .unavailable: return
        }
        generation += 1
        tocTask?.cancel()
        textSearchTask?.cancel()
        vocaSearchTask?.cancel()
        textSearchTask = nil
        vocaSearchTask = nil
        isStale = false
        rows = []
        album = .empty
        artwork = .none
        lastResult = nil
        progress = nil
        sheet = nil
        tocSearch = .idle
        textSearch = .idle
        vocaSearch = .idle
        scan = .unavailable(CDRipWording.noDisc)
        statusMessage = ""
    }

    /// Returns when a pending automatic scan is over.
    func settleAutoScan() async {
        let task = autoScanTask
        await task?.value
    }

    private func autoScan() async {
        await sleep(CDAutoScanPolicy.settleDelay)
        var attempt = 0
        while !Task.isCancelled, !isRipping {
            await scanDisc()
            guard !Task.isCancelled,
                  case .unavailable(let message) = scan, CDAutoScanPolicy.isRetryable(message),
                  let delay = CDAutoScanPolicy.retryDelay(afterAttempt: attempt) else { return }
            attempt += 1
            await sleep(delay)
        }
    }

    func eject() async {
        guard canEject else { return }
        isEjecting = true
        defer { isEjecting = false }
        do {
            try await backend.eject()
            generation += 1
            tocTask?.cancel()
            textSearchTask?.cancel()
            vocaSearchTask?.cancel()
            textSearchTask = nil
            vocaSearchTask = nil
            rows = []
            album = .empty
            artwork = .none
            lastResult = nil
            sheet = nil
            tocSearch = .idle
            textSearch = .idle
            vocaSearch = .idle
            scan = .unavailable(CDRipWording.ejected)
            statusMessage = ""
        } catch {
            say(CDRipWording.ejectFailed(error.localizedDescription))
        }
    }

    // MARK: - Tracks

    func setSelected(_ number: Int, _ value: Bool) {
        guard !isRipping, let index = rows.firstIndex(where: { $0.track.number == number }) else { return }
        rows[index].isSelected = value
    }

    func setAllSelected(_ value: Bool) {
        guard !isRipping else { return }
        for index in rows.indices { rows[index].isSelected = value }
    }

    func setTitle(_ number: Int, _ text: String) {
        if let index = rows.firstIndex(where: { $0.track.number == number }) { rows[index].track.title = text }
    }

    func setArtist(_ number: Int, _ text: String) {
        if let index = rows.firstIndex(where: { $0.track.number == number }) { rows[index].track.artist = text }
    }

    // MARK: - Options

    func setFormat(_ value: CDRipFormat) {
        guard value != format else { return }
        format = value
        backend.saveFormat(value)
    }

    func setBitrate(_ value: CDBitrate) { bitrate = value }

    func chooseArtwork() {
        if let path = backend.chooseArtwork(), !path.isEmpty { artwork = .file(path) }
    }

    func clearArtwork() { artwork = .none }

    // MARK: - Metadata

    func openMetadataSheet() {
        guard canSearchMetadata else { return }
        metadataError = nil
        sheet = .metadata
        tocTask?.cancel()
        tocTask = Task { await lookupTOC() }
    }

    func openAISheet() {
        guard canSearchMetadata else { return }
        aiError = nil
        sheet = .ai
    }

    func closeSheet() {
        sheet = nil
        metadataError = nil
        aiError = nil
    }

    private func lookupTOC() async {
        tocSearch = .searching
        do {
            let found = try await backend.searchTOC(currentTracks)
            guard !Task.isCancelled else { return }
            tocSearch = found.isEmpty ? .empty : .results(found)
        } catch {
            guard !Task.isCancelled else { return }
            tocSearch = .failed(error.localizedDescription)
        }
    }

    func searchText(_ query: String) async {
        let query = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !query.isEmpty else { return }
        textSearchTask?.cancel()
        textSearchGeneration += 1
        let discGen = generation
        let searchGen = textSearchGeneration
        textSearch = .searching
        let task = Task { await search { try await backend.searchText(query) } }
        textSearchTask = task
        let result = await task.value
        guard discGen == generation, searchGen == textSearchGeneration, !task.isCancelled else { return }
        textSearch = result
    }

    func searchVocaDB(_ query: String) async {
        let query = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !query.isEmpty else { return }
        vocaSearchTask?.cancel()
        vocaSearchGeneration += 1
        let discGen = generation
        let searchGen = vocaSearchGeneration
        vocaSearch = .searching
        let task = Task { await search { try await backend.searchVocaDB(query) } }
        vocaSearchTask = task
        let result = await task.value
        guard discGen == generation, searchGen == vocaSearchGeneration, !task.isCancelled else { return }
        vocaSearch = result
    }

    private func search(_ call: () async throws -> [CDCandidate]) async -> CDSearchState {
        do {
            let found = try await call()
            return found.isEmpty ? .empty : .results(found)
        } catch {
            return .failed(error.localizedDescription)
        }
    }

    /// Picks a candidate: Go reads the release and the tracks come back named. A failure stays in the sheet.
    func apply(_ candidate: CDCandidate, from source: CDCandidateSource) async {
        guard !isApplyingMetadata else { return }
        isApplyingMetadata = true
        metadataError = nil
        defer { isApplyingMetadata = false }
        // The disc this candidate was picked for; a rescan or eject while Go answers makes the result
        // belong to a disc that is no longer in the drive, and it is dropped rather than merged.
        let mine = generation
        do {
            let result: CDMetadataResult
            switch source {
            case .musicBrainz: result = try await backend.applyMetadata(tracks: currentTracks, releaseID: candidate.id)
            case .vocaDB: result = try await backend.applyVocaDBMetadata(tracks: currentTracks, releaseID: candidate.id)
            }
            guard mine == generation else { return }
            merge(result)
            sheet = nil
            statusMessage = source == .vocaDB ? CDRipWording.appliedVocaDB : CDRipWording.applied
        } catch {
            guard mine == generation else { return }
            let message = CDRipWording.applyFailed(error.localizedDescription)
            metadataError = message
            statusMessage = message
        }
    }

    private func merge(_ result: CDMetadataResult) {
        for incoming in result.tracks {
            guard let index = rows.firstIndex(where: { $0.track.number == incoming.number }) else { continue }
            let old = rows[index].track
            var track = incoming
            if track.sectors == 0 { track.sectors = old.sectors }
            if track.length == nil { track.length = old.length }
            track.year = incoming.year ?? result.year ?? old.year
            track.albumArtist = incoming.albumArtist ?? old.albumArtist
            rows[index].track = track
        }
        album = CDAlbumInfo(title: result.album.isEmpty ? album.title : result.album,
                            artist: result.artist.isEmpty ? album.artist : result.artist,
                            year: result.year ?? album.year)
        // A picture the user chose themselves stays; otherwise the release's cover (if any) is used.
        if case .file = artwork {} else if let cover = result.artwork { artwork = CDArtwork(candidate: cover) }
    }

    private func take(_ application: CDMetadataApplication) {
        for incoming in application.tracks {
            if let index = rows.firstIndex(where: { $0.track.number == incoming.number }) { rows[index].track = incoming }
        }
        album = CDAlbumInfo(title: application.album.title.isEmpty ? album.title : application.album.title,
                            artist: application.album.artist.isEmpty ? album.artist : application.album.artist,
                            year: application.album.year ?? album.year)
    }

    /// 手入力 → 適用. Returns whether it was applied; otherwise `metadataError` says why.
    @discardableResult
    func applyManual(album: String, artist: String, yearText: String) -> Bool {
        switch CDManualMetadata.apply(album: album, artist: artist, yearText: yearText, to: currentTracks) {
        case .failure(let error):
            metadataError = error.message
            return false
        case .success(let application):
            take(application)
            metadataError = nil
            sheet = nil
            statusMessage = CDRipWording.appliedManual
            return true
        }
    }

    @discardableResult
    func applyAI(raw: String, albumOverride: String, artistOverride: String) -> Bool {
        switch CDAiMetadata.parse(raw) {
        case .failure(let error):
            aiError = error.message
            return false
        case .success(let reply):
            take(reply.apply(to: currentTracks, albumOverride: albumOverride, artistOverride: artistOverride))
            aiError = nil
            sheet = nil
            statusMessage = CDRipWording.appliedAI
            return true
        }
    }

    // MARK: - Ripping

    func startRip() async {
        guard canRip else { return }
        // The rows belong to a disc that was swapped during the last rip: read the drive again instead of
        // ripping the disc now in it under the old disc's titles.
        if isStale { await scanDisc(); return }
        isRipping = true
        isCancelling = false
        lastResult = nil
        for index in rows.indices { rows[index].status = rows[index].isSelected ? .waiting : .skipped }
        let request = CDRipRequest(tracksToRip: CDRipPlan.tracksToRip(rows), options: CDRipOptions(format: format, bitrate: bitrate, artwork: artwork))
        progress = CDRipProgress(trackNumbers: request.tracksToRip.map(\.number))
        do {
            finish(try await backend.startRip(request))
        } catch {
            isRipping = false
            isCancelling = false
            progress = nil
            for index in rows.indices where !rows[index].status.isSettled || rows[index].status == .skipped { rows[index].status = .waiting }
            say(CDRipWording.startFailed(error.localizedDescription), duration: 6)
        }
    }

    func cancelRip() async {
        guard isRipping, !isCancelling else { return }
        isCancelling = true
        do { try await backend.cancelRip() } catch {
            isCancelling = false
            say("中止できませんでした: \(error.localizedDescription)")
        }
    }

    private func finish(_ result: CDRipResult) {
        isRipping = false
        isCancelling = false
        progress = nil
        lastResult = result
        let failures = Dictionary(result.failed.map { ($0.trackNumber, $0.error) }, uniquingKeysWith: { first, _ in first })
        for index in rows.indices {
            let number = rows[index].track.number
            if let reason = failures[number] {
                rows[index].status = .failed(reason.isEmpty ? nil : reason)
                continue
            }
            switch rows[index].status {
            case .waiting, .ripping, .encoding: rows[index].status = result.cancelled ? .cancelled : .completed
            case .completed, .failed, .cancelled, .skipped: break
            }
        }
        let landed = result.count > 0
        let reveal = landed ? result.outputDir : nil
        say(CDRipWording.summary(result), duration: reveal == nil ? 6 : 12, reveal: reveal)
    }

    func dismissResult() { lastResult = nil }

    // MARK: - Go's events

    func handle(progress event: CDRipProgressEvent) {
        guard isRipping, var current = progress else { return }
        current.apply(event)
        progress = current
        if let index = rows.firstIndex(where: { $0.track.number == event.trackNumber }) { rows[index].status = CDTrackStatus(event: event) }
    }

    /// `cd-rip-finished` (or `cd-rip-complete`): the library changed. One reload serves a burst of events.
    func libraryDidChange() {
        guard reloadTask == nil else { return }
        reloadTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(300))
            guard let self else { return }
            reloadTask = nil
            await onLibraryChanged?()
        }
    }

    func settleLibraryReload() async {
        let task = reloadTask
        await task?.value
    }
}

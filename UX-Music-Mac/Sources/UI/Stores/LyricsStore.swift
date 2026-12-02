import Foundation
import Observation

/// The lyrics of the playing song as the contract returns them, shared by the lyrics tab, the fullscreen view
/// and the lyrics context menu (the web's `loadLyricsForSong` state). Nothing is cached here beyond the last
/// result: a save asks Go again.
@MainActor
@Observable
final class LyricsStore {
    enum Phase: Equatable { case idle, loading, loaded, failed }

    private(set) var phase = Phase.idle
    /// The song the data belongs to (the queue item's id, which is the track's id).
    private(set) var songID: String?
    private(set) var document = LyricsDocument.none
    private(set) var context = LyricsContext.none
    /// The lyrics as the contract last returned them. A translation save quotes its revision.
    private(set) var current: SongLyrics?
    /// Raised by every finished load, so views that follow playback restart on fresh lines.
    private(set) var revision = 0
    @ObservationIgnored private var item: QueueItem?
    @ObservationIgnored private var task: Task<Void, Never>?
    @ObservationIgnored private var loadGeneration = 0
    @ObservationIgnored private let backend: any LyricsBackend

    init(backend: any LyricsBackend = ContractLyricsBackend(transport: UXCore.shared.transport)) {
        self.backend = backend
    }

    /// Loads the lyrics when the playing song changed.
    func sync(to item: QueueItem?) {
        guard item?.id != songID else { return }
        start(item)
    }

    /// Asks Go again for the same song (after a save, or a lyrics file drop).
    func reload() { start(item) }

    /// Loads the lyrics of `item` and returns once they are shown.
    func load(_ item: QueueItem?) async {
        await start(item)?.value
    }

    /// The translation of the loaded lyrics. The main text is left as it is: the save sends the translation only,
    /// against the revision the lyrics were read at. While a load is in flight `current` still holds the previous
    /// song's lyrics under the new `songID`, so a save is only accepted once the load has finished and the two
    /// belong together again.
    func saveTranslation(text: String, format: String) async throws {
        guard phase == .loaded, let songID, let current else { throw ContractError.malformed("no lyrics are loaded") }
        let mine = loadGeneration
        let saved = try await backend.save(LyricsSave(trackID: songID,
                                                      expectedRevision: current.revision,
                                                      format: current.format ?? "plain",
                                                      text: nil,
                                                      translation: text,
                                                      translationFormat: format))
        // The song may have switched or reloaded while the save was in flight; never overwrite the newer state.
        guard mine == loadGeneration, self.songID == songID else { return }
        // The save moved the revision on; quoting the read one again would be refused as stale.
        self.current = saved
        document = LyricsDocument(saved)
        context = LyricsContext(lyrics: saved)
        revision += 1
    }

    @discardableResult
    private func start(_ item: QueueItem?) -> Task<Void, Never>? {
        task?.cancel()
        loadGeneration += 1
        self.item = item
        songID = item?.id
        guard let item else {
            phase = .idle
            document = .none
            context = .none
            current = nil
            revision += 1
            return nil
        }
        phase = .loading
        let loading = Task { await fetch(item) }
        task = loading
        return loading
    }

    private func fetch(_ item: QueueItem) async {
        let lyrics: SongLyrics
        do {
            lyrics = try await backend.lyrics(trackID: item.id)
        } catch {
            guard !Task.isCancelled else { return }
            // A failed read is not a song without lyrics: the phase says so, and no stale text stays behind.
            current = nil
            document = .none
            context = .none
            phase = .failed
            revision += 1
            return
        }
        guard !Task.isCancelled else { return }
        current = lyrics
        document = LyricsDocument(lyrics)
        context = LyricsContext(lyrics: lyrics)
        phase = .loaded
        revision += 1
    }
}

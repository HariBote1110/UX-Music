import Foundation
import Observation

/// The lyrics of the playing song as Go returns them (`GetSongLyrics`), shared by the lyrics tab, the
/// fullscreen view and the lyrics context menu (the web's `loadLyricsForSong` state). Nothing is cached
/// here beyond the last result: a save or a drop asks Go again.
@MainActor
@Observable
final class LyricsStore {
    enum Phase: Equatable { case idle, loading, loaded }

    private(set) var phase = Phase.idle
    /// The song the data belongs to (the queue item's id).
    private(set) var songID: String?
    private(set) var document = LyricsDocument.none
    private(set) var context = LyricsContext.none
    /// Raised by every finished load, so views that follow playback restart on fresh lines.
    private(set) var revision = 0
    @ObservationIgnored private var item: QueueItem?
    @ObservationIgnored private var task: Task<Void, Never>?
    @ObservationIgnored private let client = CoreClient()

    /// Loads the lyrics when the playing song changed.
    func sync(to item: QueueItem?) {
        guard item?.id != songID else { return }
        load(item)
    }

    /// Asks Go again for the same song (after a save, or a lyrics file drop).
    func reload() { load(item) }

    private func load(_ item: QueueItem?) {
        task?.cancel()
        self.item = item
        songID = item?.id
        guard let item else {
            phase = .idle
            document = .none
            context = .none
            revision += 1
            return
        }
        phase = .loading
        task = Task { [client] in
            let lyrics = try? await client.getSongLyrics(item.id)
            guard !Task.isCancelled else { return }
            document = LyricsDocument(lyrics)
            context = LyricsContext(lyrics: lyrics, path: item.path, title: item.title)
            phase = .loaded
            revision += 1
        }
    }
}

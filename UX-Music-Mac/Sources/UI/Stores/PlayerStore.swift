import Foundation
import Observation

/// Mirrors Go's queue (`queue-state-changed` / `QueueGetState`) and playback clock. Every control
/// is a call into Go; nothing here is the source of truth.
@MainActor
@Observable
final class PlayerStore {
    private(set) var queue: QueueState?
    private(set) var isPlaying = false
    private(set) var isPaused = false
    /// Changes whenever Go publishes a new timeline (seek, stop, new track). Paused views observe it
    /// so they redraw after a seek even though their timeline is not ticking.
    private(set) var generation: UInt64 = 0
    /// Bumped when a seek starts and ends, for the same reason.
    private(set) var seekRevision = 0
    private(set) var volume: Double = 1
    private(set) var lastError: String?

    @ObservationIgnored private let client = CoreClient()
    @ObservationIgnored private let clock = PlaybackClock()
    @ObservationIgnored private var positionFilter = PlaybackPositionFilter()

    var currentItem: QueueItem? { QueueRows.currentItem(in: queue) }
    var rows: [QueueRow] { QueueRows.rows(from: queue) }
    var loopMode: QueueLoopMode { queue?.loopMode ?? .off }
    var isShuffled: Bool { queue?.shuffled ?? false }

    func loadInitialState() {
        queue = try? client.queueGetState()
        if let settings = try? client.getSettings(), let saved = VolumeLevel.initial(from: settings) {
            volume = saved
        }
        refreshClock()
    }

    func apply(_ state: QueueState) { queue = state }

    /// Position and duration for the current frame, with stale pre-seek positions filtered out.
    func timing() -> (position: Double, duration: Double) {
        guard let snapshot = clock.read() else { return (0, 0) }
        return (positionFilter.position(for: snapshot), snapshot.duration)
    }

    /// Low-rate poll of the lock-free snapshot for the observable flags only; writes on change.
    func runClockPolling() async {
        while !Task.isCancelled {
            refreshClock()
            try? await Task.sleep(for: .milliseconds(200))
        }
    }

    private func refreshClock() {
        guard let snapshot = clock.read() else { return }
        if snapshot.isPlaying != isPlaying { isPlaying = snapshot.isPlaying }
        if snapshot.isPaused != isPaused { isPaused = snapshot.isPaused }
        if snapshot.generation != generation { generation = snapshot.generation }
    }

    // MARK: - Controls

    func play(songIDs: [String], startIndex: Int, kind: String = "", key: String = "") {
        guard !songIDs.isEmpty else { return }
        perform { try await $0.queuePlaySongIDs(songIDs, startIndex: startIndex, kind: kind, key: key) }
    }

    /// シャッフル再生: starts from a random track, then turns the queue's shuffle on.
    func shufflePlay(songIDs: [String], kind: String, key: String) {
        guard !songIDs.isEmpty else { return }
        let start = Int.random(in: 0..<songIDs.count)
        perform { client in
            try await client.queuePlaySongIDs(songIDs, startIndex: start, kind: kind, key: key)
            if self.queue?.shuffled != true { try client.queueSetShuffle(true) }
        }
    }

    func togglePlayPause() {
        if isPlaying {
            perform { try $0.audioPause() }
        } else if isPaused {
            perform { try await $0.audioResume() }
        } else if let queue, queue.items.indices.contains(queue.index) {
            let index = queue.index
            perform { try await $0.queueJump(index) }
        }
    }

    func next() { perform { try await $0.queueNext() } }
    func previous() { perform { try await $0.queuePrev() } }
    func jump(to index: Int) { perform { try await $0.queueJump(index) } }
    func toggleShuffle() { let value = !isShuffled; perform { try $0.queueSetShuffle(value) } }
    func cycleLoopMode() { let mode = loopMode.next; perform { try $0.queueSetLoopMode(mode) } }

    func seek(to seconds: Double) {
        let before = clock.read()?.generation ?? generation
        positionFilter.beginSeek(to: seconds, currentGeneration: before)
        seekRevision += 1
        perform { client in
            try await client.audioSeek(seconds)
            self.finishSeek(fallbackGeneration: before)
        } onError: { [weak self] in
            self?.finishSeek(fallbackGeneration: before)
        }
    }

    private func finishSeek(fallbackGeneration: UInt64) {
        positionFilter.finishSeek(currentGeneration: clock.read()?.generation ?? fallbackGeneration)
        seekRevision += 1
        refreshClock()
    }

    /// Applies the slider's value to Go immediately; `commit` also saves it to settings.
    func setVolume(_ value: Double, commit: Bool) {
        volume = min(1, max(0, value))
        let level = volume
        perform { client in
            try client.audioSetVolume(level)
            if commit { try client.saveSettings(["volume": .number(level)]) }
        }
    }

    private func perform(_ action: @escaping @MainActor (CoreClient) async throws -> Void, onError: (@MainActor () -> Void)? = nil) {
        let client = client
        Task { @MainActor in
            do {
                try await action(client)
                lastError = nil
            } catch is CancellationError {
            } catch {
                lastError = error.localizedDescription
                onError?()
            }
            refreshClock()
        }
    }
}

import Foundation

// LEGACY(P4-C2): TV target only. The TV does not follow a Go plan yet, so it still orders its own
// queue. This file is the old index arithmetic, moved out of `MusicPlayerService` so the iPhone
// player no longer contains it; unit C2 deletes the file when the TV follows directives.

/// Wrap-around queue for the TV: next/previous/auto-advance as `MusicPlayerService` did before
/// the iPhone moved onto Go's plan.
@MainActor
final class LegacyQueueSequencer: PlaybackSequencing {
    private var songs: [Song]
    private var index: Int
    private(set) var repeatMode: PlaybackRepeatMode
    private let positionSeconds: () -> Double
    private let gainDb: (Song) -> Double?

    init(
        songs: [Song],
        startingAt songId: String,
        positionSeconds: @escaping () -> Double,
        gainDb: @escaping (Song) -> Double?
    ) {
        self.songs = songs
        index = songs.firstIndex(where: { $0.id == songId }) ?? 0
        self.positionSeconds = positionSeconds
        self.gainDb = gainDb
        let stored = UserDefaults.standard.string(forKey: "uxmusic.playback.repeatMode")
        repeatMode = stored.flatMap(PlaybackRepeatMode.init(rawValue:)) ?? .off
    }

    private func item(at position: Int) -> PlaybackSequenceItem? {
        guard songs.indices.contains(position) else { return nil }
        let song = songs[position]
        return PlaybackSequenceItem(id: song.id, song: song, gainDb: gainDb(song))
    }

    var items: [PlaybackSequenceItem] { songs.indices.compactMap(item(at:)) }
    var currentItem: PlaybackSequenceItem? { item(at: index) }
    var isShuffled: Bool { false }

    func apply(_ action: PlaybackSequenceAction) throws -> PlaybackSequenceStep {
        guard !songs.isEmpty else { return PlaybackSequenceStep(effect: .retain, item: nil) }
        switch action {
        case .next:
            index = PlaybackQueueNavigation.nextIndex(current: index, count: songs.count)
            return PlaybackSequenceStep(effect: .play, item: currentItem)
        case .previous:
            if !PlaybackQueueNavigation.shouldRestartOnPrevious(position: positionSeconds()) {
                index = PlaybackQueueNavigation.previousIndex(current: index, count: songs.count)
            }
            return PlaybackSequenceStep(effect: .play, item: currentItem)
        case .restart:
            return PlaybackSequenceStep(effect: .play, item: currentItem)
        case .ended:
            switch PlaybackQueueNavigation.autoAdvance(current: index, count: songs.count, repeatMode: repeatMode) {
            case .stop: return PlaybackSequenceStep(effect: .stop, item: currentItem)
            case .index(let next):
                index = next
                return PlaybackSequenceStep(effect: .play, item: currentItem)
            }
        case .select(let entryId):
            guard let found = songs.firstIndex(where: { $0.id == entryId }) else {
                throw PlaybackSequenceError.unknownEntry(entryId)
            }
            index = found
            return PlaybackSequenceStep(effect: .play, item: currentItem)
        case .setRepeat(let mode):
            repeatMode = mode
            return PlaybackSequenceStep(effect: .retain, item: currentItem)
        case .play: return PlaybackSequenceStep(effect: .play, item: currentItem)
        case .pause: return PlaybackSequenceStep(effect: .pause, item: currentItem)
        case .stop: return PlaybackSequenceStep(effect: .stop, item: currentItem)
        case .toggleShuffle: return PlaybackSequenceStep(effect: .retain, item: currentItem)
        }
    }

    func replaceSong(_ song: Song) {
        if let found = songs.firstIndex(where: { $0.id == song.id }) { songs[found] = song }
    }
}

/// The TV's own LUFS-to-gain rule (`TVPlaybackController.linearLoudnessGain` is the stream-path
/// twin), expressed in decibels because the player takes decibels now.
enum LegacyTVLoudness {
    static func gainDb(lufs: Double?, target: Double, enabled: Bool) -> Double? {
        guard enabled, let lufs, lufs.isFinite, target.isFinite else { return nil }
        // The old linear factor was capped at 4 (about +12 dB).
        return min(target - lufs, 20 * log10(4))
    }
}

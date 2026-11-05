import Foundation

/// What the player is told to play, in whatever order the decision-maker chose. The player never
/// computes an order, an index or a next track: it asks a `PlaybackSequencing` object and carries
/// out the answer. On the iPhone that object follows Go's offline plan (`OfflinePlanSequencer`).
struct PlaybackSequenceItem: Equatable, Identifiable, Sendable {
    /// The queue entry id. The same song can appear twice; the entry id tells the positions apart.
    var id: String
    var song: Song
    /// Normalisation gain in decibels exactly as the plan states it. `nil` means "no gain".
    var gainDb: Double?
}

/// A request the player forwards to the sequencer. These mirror the contract's `OfflineAction`s.
enum PlaybackSequenceAction: Equatable, Sendable {
    case play, pause, stop, next, previous, restart, ended
    case select(entryId: String)
    case setRepeat(PlaybackRepeatMode)
    case toggleShuffle
}

/// What the player must do after the sequencer answered.
enum PlaybackSequenceEffect: Equatable, Sendable {
    case play, pause, stop
    /// Nothing audible changes (a repeat or shuffle mode switch, or an action that does not apply).
    case retain
}

struct PlaybackSequenceStep: Equatable, Sendable {
    var effect: PlaybackSequenceEffect
    /// The item the effect applies to. `nil` when there is nothing to play.
    var item: PlaybackSequenceItem?
}

enum PlaybackSequenceError: Error, Equatable {
    /// The plan refuses this action (Go lists the actions a plan allows).
    case actionUnavailable
    /// The plan names an entry whose audio is not on this device.
    case assetMissing(entryId: String)
    case unknownEntry(String)
}

/// Why a play ended; the values are the contract's `PlayObservation.finishReason`.
enum PlaybackFinishReason: String, Equatable, Sendable {
    case ended, userSkip, stopped, unknown
}

@MainActor
protocol PlaybackSequencing: AnyObject {
    /// Every item in the order Go decided the plan plays them.
    var items: [PlaybackSequenceItem] { get }
    var currentItem: PlaybackSequenceItem? { get }
    var repeatMode: PlaybackRepeatMode { get }
    var isShuffled: Bool { get }
    func apply(_ action: PlaybackSequenceAction) throws -> PlaybackSequenceStep
    /// The action the back button takes when playback is `positionSeconds` into the current item.
    /// Only the plan knows its restart threshold, so the player asks instead of deciding.
    func previousAction(positionSeconds: Double) -> PlaybackSequenceAction
    /// The file resolver found the audio at another path.
    func replaceSong(_ song: Song)
    /// Persists where playback is, so a restart resumes at the same place.
    func checkpoint(positionSeconds: Double)
    /// The player finished (or abandoned) `item`; the sequencer keeps the record Go needs.
    func recordFinish(of item: PlaybackSequenceItem, reason: PlaybackFinishReason, elapsedSeconds: Double)
}

extension PlaybackSequencing {
    func previousAction(positionSeconds: Double) -> PlaybackSequenceAction { .previous }
    func replaceSong(_ song: Song) {}
    func checkpoint(positionSeconds: Double) {}
    func recordFinish(of item: PlaybackSequenceItem, reason: PlaybackFinishReason, elapsedSeconds: Double) {}
}

/// Nothing queued.
@MainActor
final class IdleSequencer: PlaybackSequencing {
    var items: [PlaybackSequenceItem] { [] }
    var currentItem: PlaybackSequenceItem? { nil }
    var repeatMode: PlaybackRepeatMode { .off }
    var isShuffled: Bool { false }

    func apply(_ action: PlaybackSequenceAction) throws -> PlaybackSequenceStep {
        PlaybackSequenceStep(effect: .retain, item: nil)
    }
}

/// One song with no queue (a YouTube track opened from a library row). There is nothing to order:
/// reaching the end stops, and every other action leaves things as they are.
@MainActor
final class SingleSongSequencer: PlaybackSequencing {
    private var item: PlaybackSequenceItem

    init(song: Song) {
        item = PlaybackSequenceItem(id: song.id, song: song, gainDb: nil)
    }

    var items: [PlaybackSequenceItem] { [item] }
    var currentItem: PlaybackSequenceItem? { item }
    var repeatMode: PlaybackRepeatMode { .off }
    var isShuffled: Bool { false }

    func apply(_ action: PlaybackSequenceAction) throws -> PlaybackSequenceStep {
        switch action {
        case .ended: return PlaybackSequenceStep(effect: .stop, item: item)
        case .play: return PlaybackSequenceStep(effect: .play, item: item)
        case .pause: return PlaybackSequenceStep(effect: .pause, item: item)
        case .stop: return PlaybackSequenceStep(effect: .stop, item: item)
        case .next, .previous, .restart, .select, .setRepeat, .toggleShuffle:
            return PlaybackSequenceStep(effect: .retain, item: item)
        }
    }

    func replaceSong(_ song: Song) {
        if song.id == item.song.id { item.song = song }
    }
}

import Foundation

enum TimeFormat {
    /// `m:ss`, or `h:mm:ss` from one hour. Negative and non-finite values read as `0:00`.
    static func string(_ seconds: Double) -> String {
        let total = seconds.isFinite ? max(0, Int(seconds.rounded(.down))) : 0
        let hours = total / 3600
        let minutes = (total % 3600) / 60
        let secs = total % 60
        if hours > 0 { return String(format: "%d:%02d:%02d", hours, minutes, secs) }
        return String(format: "%d:%02d", minutes, secs)
    }

    /// Music.app-style remaining time, e.g. `-4:38`.
    static func remaining(position: Double, duration: Double) -> String {
        "-" + string(max(0, duration - max(0, position)))
    }
}

/// Conversions for the toolbar's thin seek bar.
enum SeekBarMath {
    /// Seconds moved by one keyboard / VoiceOver adjustment.
    static let keyboardStep: Double = 10

    static func seconds(forFraction fraction: Double, duration: Double) -> Double {
        guard duration > 0 else { return 0 }
        return min(1, max(0, fraction)) * duration
    }

    static func fraction(position: Double, duration: Double) -> Double {
        guard duration > 0 else { return 0 }
        return min(1, max(0, position / duration))
    }

    static func stepped(from position: Double, by steps: Int, duration: Double) -> Double {
        min(max(0, duration), max(0, position + Double(steps) * keyboardStep))
    }
}

extension QueueLoopMode {
    /// The loop button cycles off → all → one → off, as in the web UI.
    var next: QueueLoopMode {
        switch self {
        case .off: .all
        case .all: .one
        case .one: .off
        }
    }
}

enum VolumeLevel {
    /// The saved master volume (`GetSettings().volume`), clamped to 0...1; `nil` when absent.
    static func initial(from settings: [String: JSONValue]) -> Double? {
        guard case .number(let value)? = settings["volume"] else { return nil }
        return min(1, max(0, value))
    }

    /// The web UI's volume icon (`player-ui.ts`): mute at 0, the small speaker below 0.5, else the big one.
    enum Glyph: Equatable { case mute, small, big }

    static func glyph(for volume: Double) -> Glyph {
        if volume <= 0 { return .mute }
        return volume < 0.5 ? .small : .big
    }
}

/// Discards stale positions after a seek using the snapshot `generation` only (no timers).
///
/// Go advances the generation when it publishes a new timeline (seek, stop, a new track), not on
/// ordinary playback progress. So after asking for a seek, every snapshot that still carries the
/// generation read just before the request describes the old timeline, and the seek target is shown
/// instead. When the `AudioSeek` call returns without the generation having moved (no decoder, a
/// live source), the seek changed nothing and the filter lets go.
struct PlaybackPositionFilter {
    private var pendingTarget: Double?
    private var pendingGeneration: UInt64 = 0

    mutating func beginSeek(to target: Double, currentGeneration: UInt64) {
        pendingTarget = target
        pendingGeneration = currentGeneration
    }

    mutating func finishSeek(currentGeneration: UInt64) {
        if pendingTarget != nil, currentGeneration == pendingGeneration { pendingTarget = nil }
    }

    mutating func position(for snapshot: PlaybackSnapshot) -> Double {
        let raw: Double
        if let target = pendingTarget, snapshot.generation == pendingGeneration {
            raw = target
        } else {
            pendingTarget = nil
            raw = snapshot.position
        }
        let upper = snapshot.duration > 0 ? snapshot.duration : .greatestFiniteMagnitude
        return min(upper, max(0, raw))
    }
}

struct QueueRow: Identifiable {
    let index: Int
    let item: QueueItem
    let isCurrent: Bool
    /// Queue items can repeat the same song, so the position is the identity.
    var id: Int { index }
}

enum QueueRows {
    static func rows(from state: QueueState?) -> [QueueRow] {
        guard let state else { return [] }
        return state.items.enumerated().map { QueueRow(index: $0.offset, item: $0.element, isCurrent: $0.offset == state.index) }
    }

    static func currentItem(in state: QueueState?) -> QueueItem? {
        guard let state, state.items.indices.contains(state.index) else { return nil }
        return state.items[state.index]
    }
}

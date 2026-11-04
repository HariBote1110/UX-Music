import Foundation

struct PlaybackSnapshot: Sendable {
    let position: Double
    let duration: Double
    let isPlaying: Bool
    let isPaused: Bool
    let isLive: Bool
    let generation: UInt64
}

/// The lock-free playback clock (`uxm_read_clock`), read every frame while a timeline is on screen.
@MainActor
final class PlaybackClock {
    func read() -> PlaybackSnapshot? {
        var clock = uxm_clock_t()
        clock.abiVersion = 1
        clock.structSize = UInt32(MemoryLayout<uxm_clock_t>.size)
        if uxm_read_clock(&clock) == 0, clock.sequence > 0 {
            return PlaybackSnapshot(position: clock.positionSeconds, duration: clock.durationSeconds,
                                    isPlaying: clock.rate > 0, isPaused: false, isLive: false, generation: clock.generation)
        }
        return legacySnapshot()
    }

    /// TEMPORARY. The Go core does not publish the v2 clock yet (nothing calls `Clock.Publish`), so `uxm_read_clock`
    /// stays at sequence 0. Until it is wired to the audio engine the position is read from the engine's own
    /// snapshot, which is the same `audio.Player` the host executor drives. Remove together with the legacy ABI.
    private func legacySnapshot() -> PlaybackSnapshot? {
        var raw = uxm_audio_snapshot_t()
        guard uxm_audio_snapshot(&raw) == 0 else { return nil }
        return PlaybackSnapshot(position: raw.position, duration: raw.duration,
                                isPlaying: raw.playing != 0, isPaused: raw.paused != 0,
                                isLive: raw.live != 0, generation: raw.generation)
    }
}

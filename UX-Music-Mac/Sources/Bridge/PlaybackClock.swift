import Foundation

/// What the position filter needs for one frame: the shown position's source and the track length.
struct PlaybackSnapshot: Sendable {
    let position: Double
    let duration: Double
    let generation: UInt64
}

/// One publication of the host clock (`uxm_read_clock`). The host publishes it on its own tick and on every state
/// change, so the position between two publications is the last one carried forward by the time since it was observed.
struct ClockSample: Equatable, Sendable {
    var position: Double
    /// Seconds of audio per second of wall time: 0 while paused or stopped, 1 while playing.
    var rate: Double
    var generation: UInt64
    var observedAtUnixNanos: Int64

    func position(atUnixNanos now: Int64) -> Double {
        guard rate > 0, now > observedAtUnixNanos else { return position }
        return position + Double(now - observedAtUnixNanos) / 1_000_000_000 * rate
    }
}

/// The lock-free host clock of the native ABI, read every frame while a timeline is on screen.
enum NativeClock {
    /// `nil` until the host has published once (sequence 0), or when the ABI refuses the read.
    static func read() -> ClockSample? {
        var clock = uxm_clock_t()
        clock.abiVersion = NativeABI.version
        clock.structSize = UInt32(MemoryLayout<uxm_clock_t>.size)
        guard uxm_read_clock(&clock) == NativeABI.ok, clock.sequence > 0 else { return nil }
        return ClockSample(position: clock.positionSeconds, rate: clock.rate, generation: clock.generation,
                           observedAtUnixNanos: clock.observedAtUnixNanos)
    }

    static func nowUnixNanos() -> Int64 { Int64(Date().timeIntervalSince1970 * 1_000_000_000) }
}

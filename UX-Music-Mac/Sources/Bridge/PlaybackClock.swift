import Foundation

struct PlaybackSnapshot: Sendable {
    let position: Double
    let duration: Double
    let isPlaying: Bool
    let isPaused: Bool
    let isLive: Bool
    let generation: UInt64
}

@MainActor
final class PlaybackClock {
    private var fftBuffer = [UInt8](repeating: 0, count: 1024)
    func read() -> PlaybackSnapshot? {
        var raw = uxm_audio_snapshot_t()
        guard uxm_audio_snapshot(&raw) == 0 else { return nil }
        return PlaybackSnapshot(position: raw.position, duration: raw.duration,
                                isPlaying: raw.playing != 0, isPaused: raw.paused != 0,
                                isLive: raw.live != 0, generation: raw.generation)
    }
    func readFFT() -> [UInt8] {
        let count = fftBuffer.withUnsafeMutableBufferPointer { buffer in
            uxm_audio_fft(buffer.baseAddress, Int32(buffer.count))
        }
        if count < fftBuffer.count {
            for index in max(0, Int(count))..<fftBuffer.count { fftBuffer[index] = 0 }
        }
        return fftBuffer
    }
}

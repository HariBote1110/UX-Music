import Foundation

/// The host's spectrum (`uxm_read_fft`): unit floats the visualiser scales to the bytes it has always drawn.
enum NativeFFT {
    struct Frame: Equatable, Sendable {
        /// The buffer as the core wrote it (the six band levels from the Go core, `0...1`).
        let values: [Float]
        let bins: [UInt8]
        let rms: Double
        let generation: UInt64
    }

    /// Larger than any spectrum the host publishes; a bigger one is read again with the capacity it asks for.
    private static let initialCapacity = 512
    /// The largest spectrum the read will grow to. The core publishes a handful of band levels, so a core
    /// answer asking for more than this is corrupt, not a bigger spectrum.
    private static let maximumCapacity = 65_536

    /// `0...1` to `0...255`; anything outside that range or not a number is clamped (NaN reads as silence).
    static func bytes(from values: [Float]) -> [UInt8] {
        values.map { value in
            guard !value.isNaN else { return 0 }
            return UInt8((min(1, max(0, value)) * 255).rounded())
        }
    }

    /// `nil` when the ABI refuses the read; an empty frame when the host has no spectrum yet.
    static func read() -> Frame? {
        var capacity = initialCapacity
        for _ in 0..<2 {
            var values = [Float](repeating: 0, count: capacity)
            var frame = uxm_fft_t()
            let status: Int32 = values.withUnsafeMutableBufferPointer { buffer in
                frame.abiVersion = NativeABI.version
                frame.structSize = UInt32(MemoryLayout<uxm_fft_t>.size)
                frame.values = buffer.baseAddress
                frame.capacity = UInt64(capacity)
                return uxm_read_fft(&frame)
            }
            if status == NativeABI.bufferTooSmall {
                // `frame.length` is core-supplied: convert it only when it fits an `Int`, grows the
                // buffer and stays within the sanity bound; anything else is a corrupt answer.
                guard let needed = Int(exactly: frame.length), needed > capacity, needed <= maximumCapacity else { return nil }
                capacity = needed
                continue
            }
            guard status == NativeABI.ok, let count = Int(exactly: frame.length), count <= capacity else { return nil }
            let used = Array(values.prefix(count))
            return Frame(values: used, bins: bytes(from: used), rms: frame.rms, generation: frame.generation)
        }
        return nil
    }
}

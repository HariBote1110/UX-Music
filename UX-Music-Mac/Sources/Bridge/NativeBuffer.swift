import Foundation

/// The constants of `uxm_abi.h` the Swift side compares against (C anonymous enums import as `Int`).
enum NativeABI {
    static let version: UInt32 = 1
    static let ok: Int32 = 0
    static let bufferTooSmall: Int32 = -6
}

/// A caller-owned output buffer of the native ABI (`uxm_buffer_t`): `length` is the bytes written, or the capacity
/// that is needed when the call answers `NativeABI.bufferTooSmall`.
enum NativeBuffer {
    /// Calls `fill` with a buffer of `initialCapacity` bytes, and once more with the capacity it asked for when that
    /// was too small. `nil` when the call fails.
    static func read(initialCapacity: Int = 512, _ fill: (UnsafeMutablePointer<uxm_buffer_t>) -> Int32) -> Data? {
        var capacity = initialCapacity
        for _ in 0..<2 {
            var storage = [UInt8](repeating: 0, count: max(capacity, 1))
            var length: UInt64 = 0
            let status: Int32 = storage.withUnsafeMutableBufferPointer { bytes in
                var buffer = uxm_buffer_t()
                buffer.abiVersion = NativeABI.version
                buffer.structSize = UInt32(MemoryLayout<uxm_buffer_t>.size)
                buffer.data = bytes.baseAddress
                buffer.capacity = UInt64(capacity)
                let result = fill(&buffer)
                length = buffer.length
                return result
            }
            if status == NativeABI.bufferTooSmall {
                capacity = Int(length)
                continue
            }
            guard status == NativeABI.ok, Int(length) <= storage.count else { return nil }
            return Data(storage.prefix(Int(length)))
        }
        return nil
    }
}

/// Who holds the data directory's instance lock (`uxm_instance_lock_holder` of the contract ABI).
enum NativeLockHolder {
    /// The holder's record as JSON, or `nil` when nobody is recorded (the ABI answers `null`).
    static func read() -> String? {
        json(from: NativeBuffer.read { uxm_v2_instance_lock_holder($0) })
    }

    static func json(from data: Data?) -> String? {
        guard let data, !data.isEmpty else { return nil }
        let text = String(decoding: data, as: UTF8.self)
        return text == "null" ? nil : text
    }
}

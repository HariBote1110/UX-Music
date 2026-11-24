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
        guard let reply = reply(initialCapacity: initialCapacity, fill), reply.status == NativeABI.ok else { return nil }
        return reply.body
    }

    /// Like `read`, but answers the status with the body: the bytes of a success, or the error JSON of a failure.
    /// `nil` only when the buffer is still too small after the retry.
    static func reply(initialCapacity: Int = 512, _ fill: (UnsafeMutablePointer<uxm_buffer_t>) -> Int32) -> (status: Int32, body: Data)? {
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
                // `length` is core-supplied: a value that does not fit an `Int`, or one that does not
                // grow the buffer, is a corrupt answer, not a bigger allocation.
                guard let needed = Int(exactly: length), needed > capacity else { return nil }
                capacity = needed
                continue
            }
            guard let used = Int(exactly: length), used <= storage.count else { return nil }
            return (status, Data(storage.prefix(used)))
        }
        return nil
    }
}

/// The bytes of a media rendition, read by a `ReadMediaRequest` (`path`, `query.lease`, `headers`).
protocol MediaByteReading: Sendable {
    /// The bytes the request names. Throws a `ContractError.failure` when Go refuses it (`not_found`, and so on).
    func readMedia(request: Data) throws -> Data
}

/// `uxm_read_media`, the synchronous readMedia of the native ABI. It blocks until the bytes are read, so call it off the main thread.
struct NativeMediaReader: MediaByteReading {
    typealias Call = @Sendable (_ request: Data, _ result: UnsafeMutablePointer<uxm_buffer_t>) -> Int32

    private let call: Call

    init(call: @escaping Call = NativeMediaReader.nativeCall) {
        self.call = call
    }

    func readMedia(request: Data) throws -> Data {
        guard let reply = NativeBuffer.reply({ buffer in call(request, buffer) }) else {
            throw ContractError.malformed("readMedia needs a larger buffer than it asked for")
        }
        guard reply.status == NativeABI.ok else {
            // A failure's body is the ApiError JSON, the same shape as a failed contract completion.
            if let failure = ContractTransport.parseFailureResponse(reply.body) { throw ContractError.failure(failure) }
            throw ContractError.malformed("readMedia failed with status \(reply.status)")
        }
        return reply.body
    }

    private static let nativeCall: Call = { request, result in
        request.withUnsafeBytes { raw in
            uxm_read_media(raw.bindMemory(to: UInt8.self).baseAddress, UInt64(request.count), result)
        }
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
        // The core's answer may carry surrounding whitespace (a JSON encoder's trailing newline, say);
        // compare and return the trimmed text so `null` is recognised either way.
        let text = String(decoding: data, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
        return text == "null" || text.isEmpty ? nil : text
    }
}

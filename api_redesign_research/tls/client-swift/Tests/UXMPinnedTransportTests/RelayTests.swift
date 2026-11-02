import Foundation
import Security
import Testing
@testable import UXMPinnedTransport

@Suite("Relay stream", .serialized)
struct RelayTests {
    struct Stats: Sendable {
        var totalBytes = 0
        var consumedBytes = 0
        var frames = 0
        var invalidFrames = 0
        var buffered = 0
        var elapsed: Double = 0
        var endedBy = "running"
    }

    @Test("bytes(for:) feeds ADTSFrameParser: whole frames only for >= 5 s, no byte dropped, cancellation is prompt")
    func relayStreamsWholeFrames() async throws {
        let (session, delegate) = makeSession()
        let (bytes, response) = try await session.bytes(for: request("/v1/relay/stream"))
        let http = response as! HTTPURLResponse
        #expect(http.statusCode == 200)
        #expect(http.value(forHTTPHeaderField: "Cache-Control") == "no-store")
        #expect(http.value(forHTTPHeaderField: "Accept-Ranges") == "none")
        evidence("relay content-type=\(http.value(forHTTPHeaderField: "Content-Type") ?? "nil") content-length=\(http.value(forHTTPHeaderField: "Content-Length") ?? "absent")")

        let reader = Task { () -> Stats in
            var stats = Stats()
            var parser = ADTSFrameParser()
            var chunk = Data()
            let started = Date()
            func flush() {
                guard !chunk.isEmpty else { return }
                stats.totalBytes += chunk.count
                for frame in parser.feed(chunk) {
                    stats.frames += 1
                    stats.consumedBytes += frame.header.frameLength
                    let valid = frame.header.sampleRate == 44100 && frame.header.channelCount == 2
                        && frame.header.profile == .lc && frame.payload.count == frame.header.frameLength - frame.header.headerLength
                    if !valid { stats.invalidFrames += 1 }
                }
                chunk.removeAll(keepingCapacity: true)
            }
            do {
                for try await byte in bytes {
                    chunk.append(byte)
                    if chunk.count >= 777 { flush() } // deliberately not aligned to anything
                    stats.elapsed = Date().timeIntervalSince(started)
                }
                stats.endedBy = "stream ended"
            } catch is CancellationError {
                stats.endedBy = "CancellationError"
            } catch let error as URLError {
                stats.endedBy = "URLError.\(error.code.rawValue)"
            } catch {
                stats.endedBy = "\(error)"
            }
            flush()
            stats.buffered = parser.bufferedByteCount
            return stats
        }

        try await Task.sleep(for: .seconds(5.5))
        let cancelledAt = Date()
        reader.cancel()
        let stats = await reader.value
        let stopLatency = Date().timeIntervalSince(cancelledAt)

        let frameDuration = 1024.0 / 44100.0
        let expectedFrames = Int(5.0 / frameDuration)
        evidence("relay: \(stats.frames) frames / \(stats.totalBytes) bytes in \(String(format: "%.2f", stats.elapsed)) s, invalid=\(stats.invalidFrames), tail=\(stats.buffered) B, ended by \(stats.endedBy), stop latency \(String(format: "%.3f", stopLatency)) s")
        #expect(stats.frames >= Int(Double(expectedFrames) * 0.9))
        #expect(stats.invalidFrames == 0)
        #expect(stats.totalBytes == stats.consumedBytes + stats.buffered) // no byte dropped by resynchronisation
        #expect(stats.buffered < 2048) // at most one partial frame retained
        #expect(stopLatency < 2.0)
        #expect(stats.endedBy == "CancellationError" || stats.endedBy.hasPrefix("URLError.-999"))

        let metrics = await delegate.waitForMetrics(count: 1)
        let t = metrics.last?.transactionMetrics.last
        evidence("relay transport: protocol=\(t?.networkProtocolName ?? "nil") tls=\(t?.negotiatedTLSProtocolVersion.map { String($0.rawValue, radix: 16) } ?? "nil")")

        // The session still works after the cancelled stream.
        let (_, after) = try await session.data(for: request("/v1/identity"))
        #expect((after as! HTTPURLResponse).statusCode == 200)
    }

    @Test("UNSUPPORTED: a delegate with only the session-level challenge method works for data(for:) but not for bytes(for:) on a fresh connection")
    func unsupportedSessionLevelOnlyDelegateFailsForBytes() async throws {
        let delegate = SessionLevelOnlyDelegate(expectedPin: Env.config.pin)
        let session = URLSession(configuration: .ephemeral, delegate: delegate, delegateQueue: nil)
        // bytes(for:) first, on a fresh connection.
        do {
            let (b, _) = try await session.bytes(for: request("/v1/relay/stream"))
            b.task.cancel()
            Issue.record("expected failure")
        } catch let error as URLError {
            evidence("bytes(for:) with a session-level-only delegate on a fresh session -> URLError.\(error.code.rawValue); session-level challenges=\(delegate.count)")
            #expect(error.code == .serverCertificateUntrusted)
        }
        // The same delegate pins correctly for data(for:) on a fresh session.
        let other = SessionLevelOnlyDelegate(expectedPin: Env.config.pin)
        let session2 = URLSession(configuration: .ephemeral, delegate: other, delegateQueue: nil)
        let (_, response) = try await session2.data(for: request("/v1/identity"))
        #expect((response as! HTTPURLResponse).statusCode == 200)
        #expect(other.count == 1)
    }

    @Test("Range on the relay is rejected with 400 range_not_supported")
    func relayRangeRejected() async throws {
        let (session, _) = makeSession()
        let (data, response) = try await session.data(for: request("/v1/relay/stream", headers: ["Range": "bytes=0-"]))
        #expect((response as! HTTPURLResponse).statusCode == 400)
        let object = try JSONSerialization.jsonObject(with: data) as! [String: String]
        #expect(object["code"] == "range_not_supported")
    }
}

/// Pre-fix shape of the pin delegate: only `urlSession(_:didReceive:completionHandler:)`.
final class SessionLevelOnlyDelegate: NSObject, URLSessionDelegate, @unchecked Sendable {
    let expectedPin: String
    private let lock = NSLock()
    private var _count = 0
    var count: Int { lock.withLock { _count } }
    init(expectedPin: String) { self.expectedPin = expectedPin }

    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
                    completionHandler: @escaping @Sendable (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        lock.withLock { _count += 1 }
        guard let trust = challenge.protectionSpace.serverTrust,
              let leaf = (SecTrustCopyCertificateChain(trust) as? [SecCertificate])?.first,
              SPKIPin.fingerprint(of: leaf) == expectedPin else {
            completionHandler(.cancelAuthenticationChallenge, nil)
            return
        }
        completionHandler(.useCredential, URLCredential(trust: trust))
    }
}

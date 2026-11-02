import Foundation
import Security

/// Session-level delegate that trusts a server only if its leaf certificate's SPKI hash equals the expected pin.
/// No chain, hostname or expiry evaluation is performed (pin-only trust); anything else is cancelled.
public final class PinnedSessionDelegate: NSObject, URLSessionDelegate, URLSessionTaskDelegate, @unchecked Sendable {
    private let expectedPin: String
    private let lock = NSLock()
    private var _observedPins: [String] = []
    private var _challengeCount = 0
    private var _accepted = 0
    private var _rejected = 0
    private var _metrics: [URLSessionTaskMetrics] = []

    public init(expectedPin: String) { self.expectedPin = expectedPin }

    public var observedPins: [String] { lock.withLock { _observedPins } }
    public var challengeCount: Int { lock.withLock { _challengeCount } }
    public var acceptedCount: Int { lock.withLock { _accepted } }
    public var rejectedCount: Int { lock.withLock { _rejected } }
    public var metrics: [URLSessionTaskMetrics] { lock.withLock { _metrics } }

    /// Task metrics arrive asynchronously after a task finishes; poll briefly.
    public func waitForMetrics(count: Int, timeout: TimeInterval = 3) async -> [URLSessionTaskMetrics] {
        let deadline = Date().addingTimeInterval(timeout)
        while metrics.count < count, Date() < deadline { try? await Task.sleep(for: .milliseconds(20)) }
        return metrics
    }

    public func urlSession(
        _ session: URLSession,
        didReceive challenge: URLAuthenticationChallenge,
        completionHandler: @escaping @Sendable (URLSession.AuthChallengeDisposition, URLCredential?) -> Void
    ) {
        evaluate(challenge, completionHandler: completionHandler)
    }

    /// Task-level variant. `URLSession.bytes(for:)` on a fresh connection needs this method on the session delegate;
    /// the session-level method alone is not consulted for that API (see RelayTests).
    public func urlSession(
        _ session: URLSession,
        task: URLSessionTask,
        didReceive challenge: URLAuthenticationChallenge,
        completionHandler: @escaping @Sendable (URLSession.AuthChallengeDisposition, URLCredential?) -> Void
    ) {
        evaluate(challenge, completionHandler: completionHandler)
    }

    private func evaluate(
        _ challenge: URLAuthenticationChallenge,
        completionHandler: @escaping @Sendable (URLSession.AuthChallengeDisposition, URLCredential?) -> Void
    ) {
        lock.withLock { _challengeCount += 1 }
        guard challenge.protectionSpace.authenticationMethod == NSURLAuthenticationMethodServerTrust,
              let trust = challenge.protectionSpace.serverTrust,
              let leaf = (SecTrustCopyCertificateChain(trust) as? [SecCertificate])?.first,
              let pin = SPKIPin.fingerprint(of: leaf) else {
            lock.withLock { _rejected += 1 }
            completionHandler(.cancelAuthenticationChallenge, nil)
            return
        }
        lock.withLock { _observedPins.append(pin) }
        if pin == expectedPin {
            lock.withLock { _accepted += 1 }
            completionHandler(.useCredential, URLCredential(trust: trust))
        } else {
            lock.withLock { _rejected += 1 }
            completionHandler(.cancelAuthenticationChallenge, nil)
        }
    }

    public func urlSession(_ session: URLSession, task: URLSessionTask, didFinishCollecting metrics: URLSessionTaskMetrics) {
        lock.withLock { _metrics.append(metrics) }
    }
}

public enum PinnedSession {
    public static func make(
        expectedPin: String,
        configuration: URLSessionConfiguration = {
            let c = URLSessionConfiguration.ephemeral
            c.requestCachePolicy = .reloadIgnoringLocalCacheData
            c.urlCache = nil
            c.timeoutIntervalForRequest = 30
            return c
        }()
    ) -> (URLSession, PinnedSessionDelegate) {
        let delegate = PinnedSessionDelegate(expectedPin: expectedPin)
        return (URLSession(configuration: configuration, delegate: delegate, delegateQueue: nil), delegate)
    }
}

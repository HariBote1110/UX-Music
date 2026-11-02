import Foundation
import Security
import Testing
@testable import UXMPinnedTransport

@Suite("Pinned TLS", .serialized)
struct PinTests {
    @Test("SPKI of tls/state/cert.pem equals the server's printed fingerprint; raw key hash does not")
    func spkiMatchesPrintedFingerprint() throws {
        let pem = try String(contentsOf: Env.tlsDir.appendingPathComponent("state/cert.pem"), encoding: .utf8)
        let base64 = pem.split(separator: "\n").filter { !$0.hasPrefix("-----") }.joined()
        let der = try #require(Data(base64Encoded: base64))
        let cert = try #require(SecCertificateCreateWithData(nil, der as CFData))
        #expect(SPKIPin.fingerprint(of: cert) == Env.config.pin)
        // SecKeyCopyExternalRepresentation is the bare X9.63 point, NOT DER SubjectPublicKeyInfo.
        #expect(SPKIPin.rawKeyFingerprint(of: cert) != Env.config.pin)
        #expect(Env.config.pin.count == 43)
    }

    @Test("pinned GET /v1/identity succeeds; observed pin equals identity.fingerprint")
    func identityWithCorrectPin() async throws {
        let (session, delegate) = makeSession()
        let (data, response) = try await session.data(for: request("/v1/identity"))
        #expect((response as! HTTPURLResponse).statusCode == 200)
        let object = try JSONSerialization.jsonObject(with: data) as! [String: String]
        #expect(object["fingerprint"] == Env.config.pin)
        #expect(delegate.observedPins.contains(Env.config.pin))
        #expect(delegate.acceptedCount >= 1)
        evidence("challenge handled at session level: count=\(delegate.challengeCount) accepted=\(delegate.acceptedCount)")
    }

    @Test("wrong pin: connection fails before any request is sent")
    func wrongPinFails() async throws {
        let wrong = String(repeating: "A", count: 43)
        let (session, delegate) = makeSession(pin: wrong)
        do {
            _ = try await session.data(for: request("/v1/identity"))
            Issue.record("expected failure")
        } catch let error as URLError {
            evidence("wrong pin -> URLError.\(error.code.rawValue) (\(error.code)) \(error.localizedDescription)")
            #expect(delegate.rejectedCount == 1)
            #expect(delegate.observedPins == [Env.config.pin]) // the cert was seen but refused
            let m = try #require(await delegate.waitForMetrics(count: 1).first)
            let t = try #require(m.transactionMetrics.first)
            // No request line was ever written: the handshake was cancelled in the trust challenge.
            #expect(t.countOfRequestHeaderBytesSent == 0)
            #expect(t.requestStartDate == nil)
            #expect(t.responseStartDate == nil)
        }
    }

    @Test("pinned bytes are compared with the Bearer-bearing request never sent: unpinned default session also fails")
    func defaultSessionRejectsSelfSigned() async throws {
        let session = URLSession(configuration: .ephemeral)
        do {
            _ = try await session.data(for: request("/v1/identity"))
            Issue.record("expected failure")
        } catch let error as URLError {
            evidence("default session (no delegate) -> URLError.\(error.code.rawValue) (\(error.code))")
            #expect(error.code == .serverCertificateUntrusted || error.code == .secureConnectionFailed || error.code == .cancelled)
        }
    }

    @Test("TLS version and ALPN protocol seen through URLSessionTaskMetrics")
    func negotiatedProtocols() async throws {
        let (session, delegate) = makeSession()
        _ = try await session.data(for: request("/v1/identity"))
        let metrics = await delegate.waitForMetrics(count: 1)
        let t = try #require(metrics.first?.transactionMetrics.last)
        let tls = t.negotiatedTLSProtocolVersion?.rawValue
        evidence("TLS version raw=\(tls.map { String($0, radix: 16) } ?? "nil") (0x304 = TLS 1.3), ALPN/protocol name=\(t.networkProtocolName ?? "nil"), cipher=\(t.negotiatedTLSCipherSuite.map { String($0.rawValue, radix: 16) } ?? "nil"), proxy=\(t.isProxyConnection), reused=\(t.isReusedConnection)")
        #expect(tls == 0x0304)
        #expect(t.networkProtocolName == "h2" || t.networkProtocolName == "http/1.1")
    }

    @Test("bogus lease and missing Bearer are refused by the server (401)")
    func authorisationFailures() async throws {
        let (session, _) = makeSession()
        let (_, noBearer) = try await session.data(for: request("/v1/identity", bearer: false))
        #expect((noBearer as! HTTPURLResponse).statusCode == 401)
        let bogus = Lease(url: URL(string: "/v1/assets/a/renditions/r?lease=bogus", relativeTo: Env.base)!.absoluteURL, expiresAt: "")
        let (_, bogusResponse) = try await session.data(for: leaseRequest(bogus))
        #expect((bogusResponse as! HTTPURLResponse).statusCode == 401)
    }
}

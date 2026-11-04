import Foundation
import HTTPTypes
import OpenAPIRuntime
import OpenAPIURLSession
import UXMAPIClient
import UXMAPITypes

/// Transport for the generated contract client (`UXMAPIClient`): it rides on the app's
/// `URLSession` (normally `RemoteLANURLSession`, which keeps RFC1918 traffic away from system
/// proxies), adds the bearer token and the request id header the contract defines, and turns every
/// non-2xx answer into the app's `RemoteAPIError`.
enum ContractAPI {
    /// Correlates a request with the desktop's logs and the `FailureResponse.requestId`.
    static let requestIdHeader = HTTPField.Name("X-Request-Id")!

    static func client(baseURLString: String, token: String, session: URLSession) throws -> UXMAPIClient.Client {
        guard let baseURL = URL(string: baseURLString) else { throw URLError(.badURL) }
        return UXMAPIClient.Client(
            serverURL: baseURL,
            transport: URLSessionTransport(
                configuration: .init(session: session, httpBodyProcessingMode: .buffered)
            ),
            middlewares: [ContractMiddleware(token: token)]
        )
    }

    /// Runs `operation`, unwrapping the generated client's `ClientError` so callers see the
    /// original `RemoteAPIError` / `URLError` (connection failures drive the host failover).
    static func run<T>(_ operation: () async throws -> T) async throws -> T {
        do {
            return try await operation()
        } catch let error as ClientError {
            throw error.underlyingError
        }
    }

    /// Fails with `URLError(.timedOut)` when `operation` outlives `seconds`.
    static func withDeadline<T: Sendable>(
        _ seconds: TimeInterval?,
        _ operation: @escaping @Sendable () async throws -> T
    ) async throws -> T {
        guard let seconds else { return try await operation() }
        return try await withThrowingTaskGroup(of: T.self) { group in
            group.addTask { try await operation() }
            group.addTask {
                try await Task.sleep(nanoseconds: UInt64(seconds * 1_000_000_000))
                throw URLError(.timedOut)
            }
            defer { group.cancelAll() }
            return try await group.next()!
        }
    }
}

/// Adds `Authorization: Bearer <device token>` and `X-Request-Id`, and converts failures.
struct ContractMiddleware: ClientMiddleware {
    let token: String

    func intercept(
        _ request: HTTPRequest,
        body: HTTPBody?,
        baseURL: URL,
        operationID: String,
        next: (HTTPRequest, HTTPBody?, URL) async throws -> (HTTPResponse, HTTPBody?)
    ) async throws -> (HTTPResponse, HTTPBody?) {
        var request = request
        if !token.isEmpty {
            request.headerFields[.authorization] = "Bearer \(token)"
        }
        request.headerFields[ContractAPI.requestIdHeader] = "req_" + UUID().uuidString.lowercased()
        let (response, responseBody) = try await next(request, body, baseURL)
        guard !(200 ... 299).contains(response.status.code) else {
            return (response, responseBody)
        }
        let data: Data
        if let responseBody {
            data = (try? await Data(collecting: responseBody, upTo: 1 << 20)) ?? Data()
        } else {
            data = Data()
        }
        throw ContractMapping.failure(status: response.status.code, data: data)
    }
}

/// Mints the bearer token a device registers when it redeems an invitation: 32 random bytes as
/// unpadded base64url (43 characters), the form the desktop accepts.
enum DeviceTokenGenerator {
    static func make() -> String {
        var generator = SystemRandomNumberGenerator()
        let bytes = (0 ..< 32).map { _ in UInt8.random(in: .min ... .max, using: &generator) }
        return Data(bytes).base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }
}

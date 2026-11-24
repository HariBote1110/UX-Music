import Foundation
import HTTPTypes
import OpenAPIRuntime
import os.lock
import UXMAPIClient

// MARK: - ABI seam

/// `uxm_invoke` / `uxm_cancel`. A seam so the transport can be driven without the Go core in tests.
protocol ContractInvoker: Sendable {
    /// Returns the ABI status: `0` when the request was accepted (it then completes exactly once).
    func invoke(request: Data, handle: UInt64) -> Int32
    @discardableResult func cancel(handle: UInt64) -> Int32
}

/// One `uxm_completion_t`, copied out of the callback.
struct ContractCompletion: Sendable {
    let handle: UInt64
    /// `UXM_OK` / `UXM_FAILED` / `UXM_CANCELLED`.
    let status: Int32
    let json: Data
}

/// One `uxm_event_t`, copied out of the callback.
struct ContractEvent: Sendable {
    let handle: UInt64
    /// `UXM_EVENT_DATA` (1) / `UXM_EVENT_CLOSED` (2).
    let action: UInt32
    let json: Data
}

enum ContractEventFrame: Sendable {
    /// An `EventEnvelope` as JSON.
    case data(Data)
    /// The subscription ended, with the `FailureResponse` Go attached if any. The receiver must resynchronise.
    case closed(ContractFailure?)
}

struct ContractSubscription: Sendable {
    let handle: UInt64
    let frames: AsyncStream<ContractEventFrame>
}

// MARK: - Errors

/// An `ApiError` from a failed completion or a closed subscription.
struct ContractFailure: Error, Sendable, Equatable {
    let code: String
    let message: String
    let retryable: Bool
    var resourceID: String? = nil
    var currentRevision: String? = nil
    var retryAfterMilliseconds: Int? = nil
    /// The `details.reason` Go attaches to a conflict, such as `revision_mismatch`.
    var reason: String? = nil

    /// Go's own conflict (`revision_conflict`), or the precondition that a command's expected revision no longer matches.
    var isRevisionConflict: Bool {
        code == "revision_conflict" || (code == "precondition_failed" && reason == "revision_mismatch")
    }
}

extension ContractFailure: LocalizedError {
    var errorDescription: String? { message }
}

enum ContractError: Error, Sendable {
    case failure(ContractFailure)
    case cancelled
    /// `uxm_invoke` did not accept the request (not started, shutting down, rate limited, invalid).
    case rejected(Int32)
    case malformed(String)
    case unsupported(String)
    case shutDown

    /// The contract failure inside `error`, looking through the generated client's `ClientError` wrapper.
    static func failure(in error: any Error) -> ContractFailure? {
        if let contract = error as? ContractError, case .failure(let failure) = contract { return failure }
        if let failure = error as? ContractFailure { return failure }
        if let client = error as? ClientError { return failure(in: client.underlyingError) }
        return nil
    }

    static func isCancellation(_ error: (any Error)?) -> Bool {
        guard let error else { return false }
        if error is CancellationError { return true }
        if let contract = error as? ContractError {
            if case .cancelled = contract { return true }
            if case .failure(let failure) = contract { return failure.code == "cancelled" }
        }
        if let client = error as? ClientError { return isCancellation(client.underlyingError) }
        return false
    }
}

extension ContractError: LocalizedError {
    var errorDescription: String? {
        switch self {
        case .failure(let failure): failure.message
        case .cancelled: "キャンセルされました"
        case .rejected(let status): "Go コアが要求を受け付けませんでした (\(status))"
        case .malformed(let detail): "Go コアの応答を解釈できません: \(detail)"
        case .unsupported(let operation): "未対応の操作です: \(operation)"
        case .shutDown: "Go コアは停止しています"
        }
    }
}

/// A successful reply: the HTTP-equivalent status and the response envelope as JSON.
struct ContractReply: Sendable {
    let status: Int
    let result: Data
}

// MARK: - Transport

/// The generated client's `ClientTransport` over the in-process ABI: each request becomes one `uxm_invoke`
/// whose completion (arriving on Go's delivery queue) resumes the caller. Cancelling the calling task calls
/// `uxm_cancel` for the same handle.
final class ContractTransport: ClientTransport, @unchecked Sendable {
    private struct State {
        var lastHandle: UInt64 = 0
        var pending: [UInt64: CheckedContinuation<ContractCompletion, any Error>] = [:]
        var sinks: [UInt64: AsyncStream<ContractEventFrame>.Continuation] = [:]
        var isShutDown = false
    }

    private let invoker: any ContractInvoker
    private let makeRequestID: @Sendable () -> String
    private let state = OSAllocatedUnfairLock(initialState: State())

    init(invoker: any ContractInvoker, makeRequestID: @escaping @Sendable () -> String = { "mac_" + UUID().uuidString }) {
        self.invoker = invoker
        self.makeRequestID = makeRequestID
    }

    // MARK: Delivery (called from the ABI callbacks)

    func deliver(completion: ContractCompletion) {
        let continuation = state.withLock { $0.pending.removeValue(forKey: completion.handle) }
        continuation?.resume(returning: completion)
    }

    func deliver(event: ContractEvent) {
        switch event.action {
        case 1:
            let sink = state.withLock { $0.sinks[event.handle] }
            sink?.yield(.data(event.json))
        case 2:
            let sink = state.withLock { $0.sinks.removeValue(forKey: event.handle) }
            guard let sink else { return }
            sink.yield(.closed(Self.parseFailureResponse(event.json)))
            sink.finish()
        default:
            break
        }
    }

    /// Fails every pending call and ends every subscription (the core is going away).
    func shutdown() {
        let (pending, sinks) = state.withLock { state -> ([CheckedContinuation<ContractCompletion, any Error>], [AsyncStream<ContractEventFrame>.Continuation]) in
            state.isShutDown = true
            defer { state.pending.removeAll(); state.sinks.removeAll() }
            return (Array(state.pending.values), Array(state.sinks.values))
        }
        for continuation in pending { continuation.resume(throwing: ContractError.shutDown) }
        for sink in sinks { sink.yield(.closed(nil)); sink.finish() }
    }

    // MARK: Calls

    /// Invokes `operationID` with the contract `input` (`{path, query, headers, body}`) and waits for its completion.
    func call(operationID: String, input: Data) async throws -> ContractReply {
        let (handle, requestID) = try allocate()
        let request = Self.encodeRequest(requestID: requestID, operationID: operationID, input: input)
        let completion = try await completion(for: handle, request: request)
        return try Self.reply(from: completion)
    }

    /// Opens an event subscription. Events are keyed by the subscription's request handle; the stream ends when
    /// Go closes the subscription, and dropping it cancels the subscription.
    func subscribe(topics: [String], lanes: [String] = [], engineInstanceID: String? = nil) async throws -> ContractSubscription {
        let (handle, requestID) = try allocate()
        var query: [String: Any] = ["topics": topics]
        if !lanes.isEmpty { query["lanes"] = lanes }
        if let engineInstanceID { query["engineInstanceId"] = engineInstanceID }
        let queryJSON = try JSONSerialization.data(withJSONObject: query, options: [.sortedKeys])
        let input = Data(#"{"query":"#.utf8) + queryJSON + Data("}".utf8)
        let request = Self.encodeRequest(requestID: requestID, operationID: "subscribeEvents", input: input)

        let (stream, continuation) = AsyncStream<ContractEventFrame>.makeStream()
        state.withLock { $0.sinks[handle] = continuation }
        continuation.onTermination = { [weak self] _ in
            // Closed by Go: the sink is already gone and there is nothing to cancel.
            guard let self, self.state.withLock({ $0.sinks.removeValue(forKey: handle) }) != nil else { return }
            self.invoker.cancel(handle: handle)
        }
        do {
            let completion = try await completion(for: handle, request: request)
            _ = try Self.reply(from: completion)
        } catch {
            state.withLock { _ = $0.sinks.removeValue(forKey: handle) }
            continuation.finish()
            throw error
        }
        return ContractSubscription(handle: handle, frames: stream)
    }

    private func allocate() throws -> (UInt64, String) {
        try state.withLock { state in
            if state.isShutDown { throw ContractError.shutDown }
            state.lastHandle += 1
            return (state.lastHandle, makeRequestID())
        }
    }

    private func completion(for handle: UInt64, request: Data) async throws -> ContractCompletion {
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<ContractCompletion, any Error>) in
                // Registered before the invoke: the completion may arrive before `uxm_invoke` returns.
                state.withLock { $0.pending[handle] = continuation }
                let status = invoker.invoke(request: request, handle: handle)
                if status != 0 {
                    let rejected = state.withLock { $0.pending.removeValue(forKey: handle) }
                    rejected?.resume(throwing: ContractError.rejected(status))
                } else if Task.isCancelled {
                    invoker.cancel(handle: handle)
                }
            }
        } onCancel: {
            invoker.cancel(handle: handle)
        }
    }

    // MARK: ClientTransport

    func send(_ request: HTTPRequest, body: HTTPBody?, baseURL: URL, operationID: String) async throws -> (HTTPResponse, HTTPBody?) {
        guard let route = ContractRoutes.route(for: operationID) else { throw ContractError.unsupported(operationID) }
        let rendered = request.path ?? ""
        let pathPart = String(rendered.prefix { $0 != "?" })
        guard let pathParameters = route.parameters(in: pathPart) else { throw ContractError.malformed("path \(pathPart) does not fit \(route.template)") }
        let queryItems = URLComponents(string: "contract://host" + rendered)?.queryItems ?? []
        // The generated client puts the operation's header parameters in `headerFields`; the ABI input
        // carries them under `headers`, keyed by the parameter's name, like the HTTP path builds them.
        // `Accept` / `Content-Type` describe the envelope, not an operation parameter, so they stay out.
        var headers: [String: String] = [:]
        for field in request.headerFields where field.name != .accept && field.name != .contentType {
            let name = field.name.canonicalName
            headers[name] = headers[name].map { $0 + ", " + field.value } ?? field.value
        }
        var bodyData: Data?
        if let body { bodyData = try await Data(collecting: body, upTo: 1 << 20) }
        let input = try Self.encodeInput(path: pathParameters, query: queryItems, headers: headers, body: bodyData)
        let reply = try await call(operationID: operationID, input: input)
        var response = HTTPResponse(status: .init(code: reply.status))
        response.headerFields[HTTPField.Name.contentType] = "application/json"
        return (response, HTTPBody(reply.result))
    }

    // MARK: Encoding

    static func encodeInput(path: [String: String], query: [URLQueryItem], headers: [String: String] = [:], body: Data?) throws -> Data {
        var parts: [Data] = []
        func part(_ key: String, _ value: [String: Any]) throws {
            parts.append(Data("\"\(key)\":".utf8) + (try JSONSerialization.data(withJSONObject: value, options: [.sortedKeys])))
        }
        if !path.isEmpty { try part("path", path) }
        var queryObject: [String: Any] = [:]
        for item in query {
            guard let value = item.value else { continue }
            if ContractRoutes.arrayQueryParameters.contains(item.name) {
                queryObject[item.name] = (queryObject[item.name] as? [String] ?? []) + [value]
            } else if ContractRoutes.integerQueryParameters.contains(item.name), let number = Int(value) {
                queryObject[item.name] = number
            } else {
                queryObject[item.name] = value
            }
        }
        if !queryObject.isEmpty { try part("query", queryObject) }
        if !headers.isEmpty { try part("headers", headers) }
        if let body, !body.isEmpty { parts.append(Data(#""body":"#.utf8) + body) }
        return Data("{".utf8) + parts.enumerated().reduce(into: Data()) { result, entry in
            if entry.offset > 0 { result.append(Data(",".utf8)) }
            result.append(entry.element)
        } + Data("}".utf8)
    }

    static func encodeRequest(requestID: String, operationID: String, input: Data) -> Data {
        func string(_ value: String) -> Data { (try? JSONSerialization.data(withJSONObject: value, options: [.fragmentsAllowed])) ?? Data("\"\"".utf8) }
        return Data(#"{"requestId":"#.utf8) + string(requestID) + Data(#","operationId":"#.utf8) + string(operationID) + Data(#","input":"#.utf8) + input + Data("}".utf8)
    }

    // MARK: Decoding

    static func reply(from completion: ContractCompletion) throws -> ContractReply {
        // Cancellation is decided by the ABI status alone: a cancelled completion is not owed a JSON
        // envelope, so checking the status after parsing would misreport it as malformed.
        if completion.status == 2 { throw ContractError.cancelled }
        guard let object = (try? JSONSerialization.jsonObject(with: completion.json)) as? [String: Any] else {
            throw ContractError.malformed("completion is not a JSON object")
        }
        if object["ok"] as? Bool == true {
            // The result may be any JSON value, scalars included; it is re-encoded with fragments allowed.
            guard let result = object["result"] else {
                throw ContractError.malformed("completion has no result")
            }
            let status = object["status"] as? Int ?? 200
            let data = try JSONSerialization.data(withJSONObject: result, options: [.fragmentsAllowed])
            return ContractReply(status: status, result: data)
        }
        guard let error = object["error"] as? [String: Any], let failure = failure(from: error) else {
            throw ContractError.malformed("failed completion has no error")
        }
        if failure.code == "cancelled" { throw ContractError.cancelled }
        throw ContractError.failure(failure)
    }

    static func parseFailureResponse(_ data: Data) -> ContractFailure? {
        guard !data.isEmpty, let object = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any],
              let error = object["error"] as? [String: Any] else { return nil }
        return failure(from: error)
    }

    private static func failure(from error: [String: Any]) -> ContractFailure? {
        guard let code = error["code"] as? String else { return nil }
        let details = error["details"] as? [String: Any]
        return ContractFailure(code: code, message: error["message"] as? String ?? code, retryable: error["retryable"] as? Bool ?? false,
                               resourceID: error["resourceId"] as? String, currentRevision: error["currentRevision"] as? String,
                               retryAfterMilliseconds: error["retryAfterMilliseconds"] as? Int,
                               reason: details?["reason"] as? String)
    }
}

// MARK: - Client

/// RFC 3339 with or without fractional seconds (Go trims trailing zeros, so both occur).
struct ContractDateTranscoder: DateTranscoder {
    func encode(_ date: Date) throws -> String {
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return formatter.string(from: date)
    }

    func decode(_ dateString: String) throws -> Date {
        // ISO8601DateFormatter reads at most millisecond precision; trim the rest.
        let trimmed = dateString.replacingOccurrences(of: #"(\.\d{3})\d+"#, with: "$1", options: .regularExpression)
        let fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let date = fractional.date(from: trimmed) { return date }
        let plain = ISO8601DateFormatter()
        plain.formatOptions = [.withInternetDateTime]
        if let date = plain.date(from: trimmed) { return date }
        throw ContractError.malformed("invalid date \(dateString)")
    }
}

enum ContractClient {
    /// The server URL is never dialled; the contract's own origin keeps the generated paths intact.
    static func make(transport: ContractTransport) -> Client {
        Client(serverURL: URL(string: "https://localhost:8765")!,
               configuration: Configuration(dateTranscoder: ContractDateTranscoder()),
               transport: transport)
    }
}

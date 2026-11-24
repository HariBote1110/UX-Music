import Foundation
import HTTPTypes
import OpenAPIRuntime
import Testing
import UXMAPIClient
import UXMAPITypes
@testable import UX_Music

/// A `uxm_invoke` stand-in: records the request JSON and lets a test answer it.
final class FakeInvoker: ContractInvoker, @unchecked Sendable {
    private let lock = NSLock()
    private var _sent: [(request: [String: Any], handle: UInt64)] = []
    private var _cancelled: [UInt64] = []
    var acceptStatus: Int32 = 0
    /// Called synchronously inside `invoke`, like a completion that arrives before `uxm_invoke` returns.
    var respond: (@Sendable (_ request: [String: Any], _ handle: UInt64) -> Void)?

    var sent: [(request: [String: Any], handle: UInt64)] { lock.withLock { _sent } }
    var cancelled: [UInt64] { lock.withLock { _cancelled } }

    func invoke(request: Data, handle: UInt64) -> Int32 {
        let object = (try? JSONSerialization.jsonObject(with: request)) as? [String: Any] ?? [:]
        lock.withLock { _sent.append((object, handle)) }
        if acceptStatus == 0 { respond?(object, handle) }
        return acceptStatus
    }

    func cancel(handle: UInt64) -> Int32 {
        lock.withLock { _cancelled.append(handle) }
        return 0
    }
}

func contractJSON(_ text: String) -> Data { Data(text.utf8) }

func successCompletion(_ requestID: String, operation: String, result: String) -> Data {
    contractJSON(#"{"requestId":"\#(requestID)","ok":true,"status":200,"result":{"apiMajor":1,"requestId":"\#(requestID)","operation":"\#(operation)","result":\#(result),"snapshotCursor":"c","eventWatermark":"0"}}"#)
}

private let sessionJSON = #"""
{"sessionId":"s1","revision":"3","state":"open","phase":"playing","authorityDeviceId":"dev","targetDeviceId":"dev","engineInstanceId":"eng","authorityEpoch":"1","bootEpoch":"boot","queueRevision":"2","executionMode":"online","directiveWatermark":"0","ackedDirectiveWatermark":"0","pendingDirectiveCount":0,"resolvedPolicy":{"shuffle":true,"repeat":"all","analysed":false},"currentEntryId":null,"outputId":null,"volume":1,"positionAnchor":{"positionMs":0,"durationMs":null,"anchoredAt":"2026-11-05T00:00:00Z","playing":false,"rate":1}}
"""#

private func makeClient(_ transport: ContractTransport) -> Client {
    ContractClient.make(transport: transport)
}

struct ContractTransportTests {
    @Test func getEncodesPathParametersAndDecodesTheEnvelope() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: successCompletion(id, operation: "getPlaybackSession", result: sessionJSON)))
        }
        let response = try await makeClient(transport).getPlaybackSession(.init(path: .init(id: "s1")))
        let session = try response.ok.body.json.result
        #expect(session.sessionId == "s1")
        #expect(session.phase == .playing)
        #expect(session.resolvedPolicy.shuffle)

        let request = try #require(invoker.sent.first?.request)
        #expect(request["operationId"] as? String == "getPlaybackSession")
        #expect((request["requestId"] as? String)?.isEmpty == false)
        let input = try #require(request["input"] as? [String: Any])
        #expect((input["path"] as? [String: String]) == ["id": "s1"])
        #expect(input["body"] == nil)
    }

    @Test func commandBodyIsCarriedUnchanged() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let receipt = #"{"commandId":"c1","acceptedRevision":"4","status":"applied","requestId":"\#(id)"}"#
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: successCompletion(id, operation: "commandPlayback", result: receipt)))
        }
        let command = Components.Schemas.PlaybackCommand.seek(.init(kind: .seek, expectedRevision: "3", idempotencyKey: "k1", positionSeconds: 12.5))
        _ = try await makeClient(transport).commandPlayback(.init(path: .init(id: "s1"), body: .json(command))).ok

        let input = try #require(invoker.sent.first?.request["input"] as? [String: Any])
        let body = try #require(input["body"] as? [String: Any])
        #expect(body["kind"] as? String == "seek")
        #expect(body["expectedRevision"] as? String == "3")
        #expect(body["idempotencyKey"] as? String == "k1")
        #expect(body["positionSeconds"] as? Double == 12.5)
        #expect((input["path"] as? [String: String]) == ["id": "s1"])
    }

    @Test func queryParametersKeepTheirContractTypes() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let page = #"{"items":[],"revision":"1","snapshotCursor":"c","eventWatermark":"0","queueRevision":"1"}"#
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: successCompletion(id, operation: "getQueue", result: page)))
        }
        _ = try await makeClient(transport).getQueue(.init(path: .init(id: "s 1"), query: .init(cursor: "next", limit: 100))).ok

        let input = try #require(invoker.sent.first?.request["input"] as? [String: Any])
        let query = try #require(input["query"] as? [String: Any])
        #expect(query["limit"] as? Int == 100)
        #expect(query["cursor"] as? String == "next")
        #expect((input["path"] as? [String: String]) == ["id": "s 1"])
    }

    @Test func failureCompletionBecomesATypedSwiftError() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let body = #"{"requestId":"\#(id)","ok":false,"error":{"code":"revision_conflict","message":"stale","retryable":true,"currentRevision":"9"}}"#
            transport.deliver(completion: ContractCompletion(handle: handle, status: 1, json: contractJSON(body)))
        }
        do {
            _ = try await makeClient(transport).getPlaybackSession(.init(path: .init(id: "s1")))
            Issue.record("expected a failure")
        } catch {
            let failure = try #require(ContractError.failure(in: error))
            #expect(failure.code == "revision_conflict")
            #expect(failure.currentRevision == "9")
            #expect(failure.retryable)
            #expect(failure.message == "stale")
        }
    }

    @Test func aPreconditionFailureKeepsItsDetailsReason() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let body = #"{"requestId":"\#(id)","ok":false,"error":{"code":"precondition_failed","message":"stale","retryable":false,"details":{"kind":"conflict","currentRevision":"9","reason":"revision_mismatch"}}}"#
            transport.deliver(completion: ContractCompletion(handle: handle, status: 1, json: contractJSON(body)))
        }
        do {
            _ = try await makeClient(transport).getPlaybackSession(.init(path: .init(id: "s1")))
            Issue.record("expected a failure")
        } catch {
            let failure = try #require(ContractError.failure(in: error))
            #expect(failure.code == "precondition_failed")
            #expect(failure.reason == "revision_mismatch")
            #expect(failure.isRevisionConflict)
        }
    }

    @Test func aCancelledCompletionReadsAsCancellation() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            transport.deliver(completion: ContractCompletion(handle: handle, status: 2, json: contractJSON(#"{"requestId":"\#(id)","ok":false,"error":{"code":"cancelled","message":"cancelled","retryable":false}}"#)))
        }
        await #expect(throws: ContractError.self) {
            _ = try await transport.call(operationID: "getIdentity", input: contractJSON("{}"))
        }
        let error = await captured { _ = try await transport.call(operationID: "getIdentity", input: contractJSON("{}")) }
        #expect(ContractError.isCancellation(error))
    }

    @Test func aCancelledCompletionWithNoEnvelopeReadsAsCancellation() async throws {
        // A cancelled completion is not owed a JSON envelope; the ABI status alone decides.
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { _, handle in
            transport.deliver(completion: ContractCompletion(handle: handle, status: 2, json: Data()))
        }
        let error = await captured { _ = try await transport.call(operationID: "getIdentity", input: contractJSON("{}")) }
        guard case .cancelled? = error as? ContractError else {
            Issue.record("expected cancelled, got \(String(describing: error))")
            return
        }
    }

    @Test func aCancelledCompletionWithANonObjectBodyReadsAsCancellation() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { _, handle in
            transport.deliver(completion: ContractCompletion(handle: handle, status: 2, json: contractJSON("not json")))
        }
        let error = await captured { _ = try await transport.call(operationID: "getIdentity", input: contractJSON("{}")) }
        guard case .cancelled? = error as? ContractError else {
            Issue.record("expected cancelled, got \(String(describing: error))")
            return
        }
    }

    @Test func aScalarResultIsDelivered() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: contractJSON(#"{"requestId":"\#(id)","ok":true,"status":200,"result":"pong"}"#)))
        }
        let reply = try await transport.call(operationID: "ping", input: contractJSON("{}"))
        #expect(reply.status == 200)
        #expect(reply.result == contractJSON(#""pong""#))
    }

    @Test func headerFieldsAreForwardedInTheInput() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: successCompletion(id, operation: "getPlaybackSession", result: sessionJSON)))
        }
        var request = HTTPRequest(method: .get, scheme: "https", authority: "localhost", path: "/v1/playback-sessions/s1")
        request.headerFields[.ifNoneMatch] = "\"v1\""
        let (response, _) = try await transport.send(request, body: nil, baseURL: URL(string: "https://localhost:8765")!, operationID: "getPlaybackSession")
        #expect(response.status.code == 200)
        let input = try #require(invoker.sent.first?.request["input"] as? [String: Any])
        let headers = try #require(input["headers"] as? [String: String])
        // HTTPTypes canonicalises field names to lowercase; Go's encoding/json binds the
        // generated header structs' keys case-insensitively, so this reaches `If-None-Match`.
        #expect(headers == ["if-none-match": "\"v1\""])
    }

    @Test func cancellingTheTaskCallsUxmCancelForTheSameHandle() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        let task = Task { try await transport.call(operationID: "getIdentity", input: contractJSON("{}")) }
        while invoker.sent.isEmpty { await Task.yield() }
        let handle = try #require(invoker.sent.first?.handle)
        task.cancel()
        while invoker.cancelled.isEmpty { await Task.yield() }
        #expect(invoker.cancelled == [handle])
        // Go answers every accepted request once, including a cancelled one.
        transport.deliver(completion: ContractCompletion(handle: handle, status: 2, json: contractJSON(#"{"requestId":"x","ok":false,"error":{"code":"cancelled","message":"cancelled","retryable":false}}"#)))
        let outcome = await task.result
        #expect(throws: (any Error).self) { try outcome.get() }
    }

    @Test func aRejectedInvokeFailsImmediately() async throws {
        let invoker = FakeInvoker()
        invoker.acceptStatus = -2
        let transport = ContractTransport(invoker: invoker)
        let error = await captured { _ = try await transport.call(operationID: "getIdentity", input: contractJSON("{}")) }
        guard case .rejected(let status)? = error as? ContractError else {
            Issue.record("expected rejected, got \(String(describing: error))")
            return
        }
        #expect(status == -2)
    }

    @Test func eachCallGetsItsOwnHandleAndRequestID() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: contractJSON(#"{"requestId":"\#(id)","ok":true,"status":200,"result":{}}"#)))
        }
        _ = try await transport.call(operationID: "getIdentity", input: contractJSON("{}"))
        _ = try await transport.call(operationID: "getIdentity", input: contractJSON("{}"))
        let sent = invoker.sent
        #expect(sent.count == 2)
        #expect(sent[0].handle != sent[1].handle)
        #expect((sent[0].request["requestId"] as? String) != (sent[1].request["requestId"] as? String))
    }

    @Test func routesCoverEveryOperationTheMacUses() {
        for operation in ["getIdentity", "createPlaybackSession", "listPlaybackSessions", "getPlaybackSession", "closePlaybackSession",
                          "commandPlayback", "getQueue", "replaceQueue", "setQueuePolicy", "editQueue", "readEventBatch",
                          "listTracks", "getTrack", "getAlbum", "listAlbumTracks", "listPlaylists", "listOutputs", "setPlaybackOutput",
                          "setPlaybackProcessing", "getSettings", "updateSettings"] {
            #expect(ContractRoutes.route(for: operation) != nil, "missing route for \(operation)")
        }
    }

    @Test func routeTemplatesMatchTheContract() throws {
        // The route table is hand written; the contract is the source of truth.
        let url = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("api/openapi.yaml")
        let text = try String(contentsOf: url, encoding: .utf8)
        for operation in ContractRoutes.operationIDs {
            let route = try #require(ContractRoutes.route(for: operation))
            let escapedTemplate = route.template
            let lines = text.components(separatedBy: "\n")
            let operationIndex = try #require(lines.firstIndex { $0.trimmingCharacters(in: .whitespaces) == "operationId: \(operation)" })
            // The operation sits under `  <path>:` then `    <method>:`.
            var pathLine: String?
            var methodLine: String?
            var index = operationIndex
            while index >= 0 {
                let line = lines[index]
                if methodLine == nil, line.hasPrefix("    "), !line.hasPrefix("     "), line.hasSuffix(":") { methodLine = line.trimmingCharacters(in: .whitespaces) }
                if line.hasPrefix("  /"), line.hasSuffix(":") { pathLine = line.trimmingCharacters(in: .whitespaces); break }
                index -= 1
            }
            #expect(pathLine == escapedTemplate + ":", "\(operation) path")
            #expect(methodLine == route.method.lowercased() + ":", "\(operation) method")
        }
    }

    @Test func everyBridgeOperationInTheContractHasARoute() throws {
        // The in-process bridge refuses any operation the Swift route table lacks, so every operation the
        // contract declares for `bridge` must have a route. GUI-only operations are included: they are routed too.
        let url = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("api/openapi.yaml")
        let lines = try String(contentsOf: url, encoding: .utf8).components(separatedBy: "\n")
        var bridgeOperations: [String] = []
        var currentOperation: String?
        var readingTransports = false
        for line in lines {
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if trimmed.hasPrefix("operationId: ") {
                currentOperation = String(trimmed.dropFirst("operationId: ".count))
                readingTransports = false
            } else if trimmed.hasPrefix("x-transports:") {
                readingTransports = false
                if trimmed.contains("[") {
                    if trimmed.contains("bridge"), let operation = currentOperation { bridgeOperations.append(operation) }
                } else {
                    readingTransports = true
                }
            } else if readingTransports, trimmed.hasPrefix("- ") {
                if trimmed == "- bridge", let operation = currentOperation { bridgeOperations.append(operation) }
            } else {
                readingTransports = false
            }
        }
        #expect(bridgeOperations.count > 100, "the contract declares bridge operations")
        let unrouted = bridgeOperations.filter { ContractRoutes.route(for: $0) == nil }
        #expect(unrouted.isEmpty, "bridge operations without a Swift route: \(unrouted.joined(separator: ", "))")
    }
}

struct ContractSubscriptionTests {
    @Test func aSubscriptionCanBeScopedToOneEngineAndLane() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: successCompletion(id, operation: "subscribeEvents", result: #"{"subscriptionId":"\#(handle)"}"#)))
        }
        _ = try await transport.subscribe(topics: ["engine"], lanes: ["directive"], engineInstanceID: "engine-9")
        let request = try #require(invoker.sent.first?.request)
        let query = try #require((request["input"] as? [String: Any])?["query"] as? [String: Any])
        #expect(query["topics"] as? [String] == ["engine"])
        #expect(query["lanes"] as? [String] == ["directive"])
        #expect(query["engineInstanceId"] as? String == "engine-9")
    }

    @Test func subscribingSendsTopicsAndStreamsEventFramesUntilClosed() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: successCompletion(id, operation: "subscribeEvents", result: #"{"subscriptionId":"\#(handle)"}"#)))
        }
        let subscription = try await transport.subscribe(topics: ["playback", "queue"])
        let request = try #require(invoker.sent.first?.request)
        #expect(request["operationId"] as? String == "subscribeEvents")
        let query = try #require((request["input"] as? [String: Any])?["query"] as? [String: Any])
        #expect(query["topics"] as? [String] == ["playback", "queue"])

        transport.deliver(event: ContractEvent(handle: subscription.handle, action: 1, json: contractJSON(#"{"n":1}"#)))
        transport.deliver(event: ContractEvent(handle: subscription.handle, action: 1, json: contractJSON(#"{"n":2}"#)))
        transport.deliver(event: ContractEvent(handle: subscription.handle, action: 2, json: contractJSON(#"{"apiMajor":1,"error":{"code":"resync_required","message":"overflow","retryable":true}}"#)))

        var frames: [ContractEventFrame] = []
        for await frame in subscription.frames { frames.append(frame) }
        #expect(frames.count == 3)
        guard case .data(let first) = frames[0], case .data(let second) = frames[1], case .closed(let failure) = frames[2] else {
            Issue.record("unexpected frames \(frames)")
            return
        }
        #expect(String(decoding: first, as: UTF8.self) == #"{"n":1}"#)
        #expect(String(decoding: second, as: UTF8.self) == #"{"n":2}"#)
        #expect(failure?.code == "resync_required")
    }

    @Test func terminatingTheStreamCancelsTheSubscription() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: successCompletion(id, operation: "subscribeEvents", result: #"{"subscriptionId":"x"}"#)))
        }
        var subscription: ContractSubscription? = try await transport.subscribe(topics: ["queue"])
        let handle = try #require(subscription?.handle)
        subscription = nil
        for _ in 0..<200 where invoker.cancelled.isEmpty { try await Task.sleep(for: .milliseconds(5)) }
        #expect(invoker.cancelled == [handle])
    }

    @Test func aFailedSubscribeThrowsAndLeavesNoSink() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            transport.deliver(completion: ContractCompletion(handle: handle, status: 1, json: contractJSON(#"{"requestId":"\#(id)","ok":false,"error":{"code":"rate_limited","message":"busy","retryable":true}}"#)))
        }
        let error = await captured { _ = try await transport.subscribe(topics: ["queue"]) }
        guard case .failure(let failure)? = error as? ContractError else {
            Issue.record("expected a failure, got \(String(describing: error))")
            return
        }
        #expect(failure.code == "rate_limited")
    }
}

func captured(_ work: () async throws -> Void) async -> (any Error)? {
    do { try await work(); return nil } catch { return error }
}

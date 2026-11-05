import Foundation
import Testing
@testable import UX_Music

/// Reads the engine.directive events and the pending list the same way as the Wails renderer's embed-session.
struct EmbedDirectiveDecoderTests {
    private func directive(id: String = "d1", sequence: String = "12", engine: String = "engine-9", action: String) -> String {
        #"{"kind":"engine.directive","directiveId":"\#(id)","sessionId":"ps_1","authorityDeviceId":"a","targetDeviceId":"b","engineInstanceId":"\#(engine)","authorityEpoch":"7","directiveSequence":"\#(sequence)","action":\#(action)}"#
    }

    @Test func aSeekDirectiveInAnEnvelopeIsRead() throws {
        let json = #"{"topic":"engine","payload":\#(directive(action: #"{"kind":"seek","positionSeconds":42.5}"#))}"#
        let read = try #require(EmbedDirectiveDecoder.decode(Data(json.utf8)))
        #expect(read == EmbedDirective(directiveID: "d1", directiveSequence: "12", engineInstanceID: "engine-9", action: .seek(42.5)))
    }

    @Test func playPauseAndStopAreTransportDirectives() throws {
        for (kind, expected) in [("play", EmbedDirective.Action.play), ("pause", .pause), ("stop", .stop)] {
            let json = #"{"payload":\#(directive(action: #"{"kind":"\#(kind)"}"#))}"#
            #expect(try #require(EmbedDirectiveDecoder.decode(Data(json.utf8))).action == expected)
        }
    }

    @Test func aDirectiveTheEmbedCannotCarryOutHasNoAction() throws {
        let json = #"{"payload":\#(directive(action: #"{"kind":"setVolume","volume":0.5}"#))}"#
        let read = try #require(EmbedDirectiveDecoder.decode(Data(json.utf8)))
        #expect(read.action == nil)
        #expect(read.engineInstanceID == "engine-9")
    }

    @Test func otherEventsAndGarbageAreNotDirectives() {
        #expect(EmbedDirectiveDecoder.decode(Data(#"{"kind":"playback.transitioned","payload":{"kind":"playback.transitioned","sessionId":"s","reason":"x","authorityEpoch":"1"}}"#.utf8)) == nil)
        #expect(EmbedDirectiveDecoder.decode(Data("not json".utf8)) == nil)
    }
}

@MainActor
private final class Recorder {
    var log: [String] = []
    var opens = 0
    var pendingReads = 0
    var executed: [EmbedDirective.Action] = []
    var acknowledged: [String] = []
}

@MainActor
private func eventually(_ description: String, _ condition: @MainActor () -> Bool) async {
    for _ in 0..<400 {
        if condition() { return }
        try? await Task.sleep(for: .milliseconds(10))
    }
    Issue.record("timed out waiting for \(description)")
}

private func frame(_ id: String, sequence: String = "1", engine: String = "engine-9", action: String) -> ContractEventFrame {
    .data(Data(#"{"topic":"engine","payload":{"kind":"engine.directive","directiveId":"\#(id)","sessionId":"ps_1","authorityDeviceId":"a","targetDeviceId":"b","engineInstanceId":"\#(engine)","authorityEpoch":"7","directiveSequence":"\#(sequence)","action":\#(action)}}"#.utf8))
}

private func directive(_ id: String, action: EmbedDirective.Action?, engine: String = "engine-9") -> EmbedDirective {
    EmbedDirective(directiveID: id, directiveSequence: "1", engineInstanceID: engine, action: action)
}

@MainActor
struct EmbedDirectiveFollowerTests {
    private func follower(_ recorder: Recorder, streams: [AsyncStream<ContractEventFrame>], pending: [EmbedDirective] = [],
                          failing: Set<String> = []) -> EmbedDirectiveFollower {
        var queue = streams
        return EmbedDirectiveFollower(
            engineInstanceID: "engine-9", retryDelay: .milliseconds(10),
            open: {
                recorder.opens += 1
                guard !queue.isEmpty else { return AsyncStream { _ in } }
                return queue.removeFirst()
            },
            pending: {
                recorder.pendingReads += 1
                return pending
            },
            execute: { action in
                recorder.executed.append(action)
                recorder.log.append("exec:\(action)")
                if case .play = action, failing.contains("play") { throw ContractFailure(code: "internal_error", message: "boom", retryable: false) }
            },
            acknowledge: { directive, applied in
                recorder.acknowledged.append(directive.directiveID)
                recorder.log.append("ack:\(directive.directiveID):\(applied)")
            })
    }

    @Test func directivesRunInOrderAndEachIsAcknowledgedAfterItRan() async {
        let recorder = Recorder()
        let (stream, continuation) = AsyncStream<ContractEventFrame>.makeStream()
        let follower = follower(recorder, streams: [stream])
        follower.start()
        continuation.yield(frame("d1", action: #"{"kind":"play"}"#))
        continuation.yield(frame("d2", action: #"{"kind":"seek","positionSeconds":30}"#))
        continuation.yield(frame("d3", action: #"{"kind":"pause"}"#))
        await eventually("three acks") { recorder.acknowledged.count == 3 }
        #expect(recorder.log == ["exec:play", "ack:d1:true", "exec:seek(30.0)", "ack:d2:true", "exec:pause", "ack:d3:true"])
        #expect(recorder.pendingReads == 0)
        follower.stop()
    }

    @Test func aDirectiveThatThrowsIsAcknowledgedAsFailedAndTheNextOneStillRuns() async {
        let recorder = Recorder()
        let (stream, continuation) = AsyncStream<ContractEventFrame>.makeStream()
        let follower = follower(recorder, streams: [stream], failing: ["play"])
        follower.start()
        continuation.yield(frame("d1", action: #"{"kind":"play"}"#))
        continuation.yield(frame("d2", action: #"{"kind":"stop"}"#))
        await eventually("two acks") { recorder.acknowledged.count == 2 }
        #expect(recorder.log == ["exec:play", "ack:d1:false", "exec:stop", "ack:d2:true"])
        follower.stop()
    }

    @Test func otherEnginesDuplicatesAndNonTransportDirectivesAreIgnored() async {
        let recorder = Recorder()
        let (stream, continuation) = AsyncStream<ContractEventFrame>.makeStream()
        let follower = follower(recorder, streams: [stream])
        follower.start()
        continuation.yield(frame("x1", engine: "engine-OTHER", action: #"{"kind":"play"}"#))
        continuation.yield(frame("v1", action: #"{"kind":"setVolume","volume":0.5}"#))
        continuation.yield(frame("d1", action: #"{"kind":"pause"}"#))
        continuation.yield(frame("d1", action: #"{"kind":"pause"}"#))
        continuation.yield(frame("d2", action: #"{"kind":"play"}"#))
        await eventually("two acks") { recorder.acknowledged.count == 2 }
        try? await Task.sleep(for: .milliseconds(60))
        #expect(recorder.log == ["exec:pause", "ack:d1:true", "exec:play", "ack:d2:true"])
        follower.stop()
    }

    @Test func aLostStreamIsReopenedAndWhatWasPendingIsReadOnceWithoutRunningAnythingTwice() async {
        let recorder = Recorder()
        let (first, firstContinuation) = AsyncStream<ContractEventFrame>.makeStream()
        let (second, secondContinuation) = AsyncStream<ContractEventFrame>.makeStream()
        let follower = follower(recorder, streams: [first, second],
                                pending: [directive("d1", action: .play), directive("d2", action: .seek(5)), directive("d9", action: nil)])
        follower.start()
        firstContinuation.yield(frame("d1", action: #"{"kind":"play"}"#))
        await eventually("first ack") { recorder.acknowledged == ["d1"] }
        #expect(recorder.opens == 1)
        #expect(recorder.pendingReads == 0)
        firstContinuation.yield(.closed(nil))
        firstContinuation.finish()
        await eventually("pending directive after the reconnect") { recorder.acknowledged == ["d1", "d2"] }
        #expect(recorder.opens == 2)
        #expect(recorder.pendingReads == 1)
        secondContinuation.yield(frame("d3", action: #"{"kind":"pause"}"#))
        await eventually("event after the reconnect") { recorder.acknowledged == ["d1", "d2", "d3"] }
        #expect(recorder.pendingReads == 1)
        #expect(recorder.executed == [.play, .seek(5), .pause])
        follower.stop()
    }

    @Test func stoppingEndsTheLoopAndLaterEventsAreNotRun() async {
        let recorder = Recorder()
        let (stream, continuation) = AsyncStream<ContractEventFrame>.makeStream()
        let follower = follower(recorder, streams: [stream])
        follower.start()
        await eventually("opened") { recorder.opens == 1 }
        follower.stop()
        continuation.yield(frame("d1", action: #"{"kind":"play"}"#))
        try? await Task.sleep(for: .milliseconds(80))
        #expect(recorder.executed.isEmpty)
        #expect(recorder.opens == 1)
    }
}

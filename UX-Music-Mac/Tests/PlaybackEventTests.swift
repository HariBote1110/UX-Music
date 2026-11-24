import Foundation
import Testing
@testable import UX_Music

private func envelope(kind: String, topic: String, payload: String, resource: String = "s1") -> Data {
    Data(#"{"eventId":"e1","sequence":"7","cursor":"c7","topic":"\#(topic)","lane":"invalidation","kind":"\#(kind)","occurredAt":"2026-11-04T10:00:00.123456789Z","revision":"5","payload":\#(payload),"resourceId":"\#(resource)"}"#.utf8)
}

struct PlaybackEventDecodingTests {
    @Test func decodesATransition() {
        let data = envelope(kind: "playback.transitioned", topic: "playback",
                            payload: #"{"kind":"playback.transitioned","sessionId":"s1","previousEntryId":"e1","entryId":"e2","reason":"ended","authorityEpoch":"2"}"#)
        #expect(PlaybackEventDecoder.decode(data) == .transitioned(sessionID: "s1", entryID: "e2", reason: "ended"))
    }

    @Test func aTransitionWithoutAnEntryMeansNothingIsCurrent() {
        let data = envelope(kind: "playback.transitioned", topic: "playback",
                            payload: #"{"kind":"playback.transitioned","sessionId":"s1","reason":"no_playable_entries","authorityEpoch":"2"}"#)
        #expect(PlaybackEventDecoder.decode(data) == .transitioned(sessionID: "s1", entryID: nil, reason: "no_playable_entries"))
    }

    @Test func decodesAQueueChange() {
        let data = envelope(kind: "queue.changed", topic: "queue",
                            payload: #"{"kind":"queue.changed","sessionId":"s1","queueRevision":"4","totalEntries":12,"pageRef":{"resource":"queue/s1","revision":"4"}}"#)
        #expect(PlaybackEventDecoder.decode(data) == .queueChanged(sessionID: "s1", queueRevision: "4", totalEntries: 12))
    }

    @Test func decodesAnOutputsChange() {
        let data = envelope(kind: "outputs.changed", topic: "outputs",
                            payload: #"{"kind":"outputs.changed","outputsRevision":"12","defaultOutputId":"hostAudio"}"#)
        #expect(PlaybackEventDecoder.decode(data) == .outputsChanged)
    }

    @Test func thePlaybackSubscriptionAlsoAsksForOutputs() {
        #expect(PlaybackEventSource.topics == ["playback", "queue", "outputs"])
    }

    @Test func anUnknownPlaybackKindAsksForAResync() {
        let data = envelope(kind: "playback.somethingNew", topic: "playback", payload: #"{"kind":"playback.somethingNew"}"#)
        #expect(PlaybackEventDecoder.decode(data) == .resync)
    }

    @Test func otherTopicsAreNotPlaybackEvents() {
        let data = envelope(kind: "library.changed", topic: "library", payload: #"{"kind":"library.changed"}"#, resource: "library")
        #expect(PlaybackEventDecoder.decode(data) == nil)
    }

    @Test func garbageAsksForAResyncRatherThanBeingDropped() {
        #expect(PlaybackEventDecoder.decode(Data("not json".utf8)) == .resync)
    }
}

struct PlaybackEventSourceTests {
    @Test func aNewSubscriptionAsksForAResyncBeforeAnyFrame() async {
        // The snapshot a consumer holds was read before this subscription took effect, so the first
        // event of every subscription is a resync, closing the gap between the two.
        let stream = PlaybackEventSource.stream(retryDelay: .seconds(3600)) {
            ContractSubscription(handle: 1, frames: AsyncStream { $0.finish() })
        }
        var iterator = stream.makeAsyncIterator()
        #expect(await iterator.next() == .resync)
    }
}

struct PlaybackEventStreamTests {
    @Test func framesBecomeTypedEventsAndAClosedStreamAsksForAResync() async {
        let frames = AsyncStream<ContractEventFrame> { continuation in
            continuation.yield(.data(envelope(kind: "queue.changed", topic: "queue",
                                              payload: #"{"kind":"queue.changed","sessionId":"s1","queueRevision":"4","totalEntries":1,"pageRef":{"resource":"queue/s1","revision":"4"}}"#)))
            continuation.yield(.data(envelope(kind: "library.changed", topic: "library", payload: #"{"kind":"library.changed"}"#, resource: "library")))
            continuation.yield(.closed(ContractFailure(code: "resync_required", message: "overflow", retryable: true)))
            continuation.finish()
        }
        var events: [PlaybackEvent] = []
        for await event in PlaybackEventDecoder.stream(from: frames) { events.append(event) }
        #expect(events == [.queueChanged(sessionID: "s1", queueRevision: "4", totalEntries: 1), .resync])
    }
}

import Foundation
import Testing
@testable import UX_Music

struct PlayCountsTests {
    @Test func readsTheCountPerPathFromTheEventPayload() {
        let payload = Data(#"{"/a.flac":{"count":9,"history":["2026-02-08T16:11:10+09:00"],"totalDuration":225.0},"/b.flac":{"count":1}}"#.utf8)
        #expect(PlayCounts.parse(payload) == ["/a.flac": 9, "/b.flac": 1])
    }

    @Test func ignoresEntriesWithoutACount() {
        let payload = Data(#"{"/a.flac":{"history":[]},"/b.flac":{"count":2},"/c.flac":null}"#.utf8)
        #expect(PlayCounts.parse(payload) == ["/b.flac": 2])
    }

    @Test func malformedPayloadsGiveNoCounts() {
        #expect(PlayCounts.parse(Data("[]".utf8)).isEmpty)
        #expect(PlayCounts.parse(Data("broken".utf8)).isEmpty)
        #expect(PlayCounts.parse(Data("null".utf8)).isEmpty)
    }

    @Test func aSongWithoutAPathOrEntryCountsZero() {
        #expect(PlayCounts.value(forPath: nil, in: ["/a": 3]) == 0)
        #expect(PlayCounts.value(forPath: "/missing", in: ["/a": 3]) == 0)
        #expect(PlayCounts.value(forPath: "/a", in: ["/a": 3]) == 3)
    }
}

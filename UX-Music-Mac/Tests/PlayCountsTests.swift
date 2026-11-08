import Foundation
import Testing
@testable import UX_Music

struct PlayCountsTests {
    private func song(_ id: String, syncCount: Int? = nil) throws -> Song {
        var json = #"{"id":"\#(id)""#
        if let syncCount { json += #","syncPlayCount":{"count":\#(syncCount)}"# }
        json += "}"
        return try JSONDecoder().decode(Song.self, from: Data(json.utf8))
    }

    @Test func aSongCountsItsPlaysByTrackId() throws {
        #expect(PlayCounts.value(for: try song("t1"), in: ["t1": 3]) == 3)
    }

    @Test func aSongWithoutAnEntryCountsZero() throws {
        #expect(PlayCounts.value(for: try song("missing"), in: ["t1": 3]) == 0)
    }

    @Test func aRemoteSongFallsBackToTheCountOtherDevicesReported() throws {
        #expect(PlayCounts.value(for: try song("r1", syncCount: 7), in: [:]) == 7)
        #expect(PlayCounts.value(for: try song("r1", syncCount: 7), in: ["r1": 2]) == 2)
    }
}

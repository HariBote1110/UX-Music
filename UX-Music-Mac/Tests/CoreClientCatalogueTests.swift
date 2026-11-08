import Foundation
import Testing
@testable import UX_Music

struct CoreClientCatalogueTests {
    private func fixture(_ name: String) throws -> Data {
        let url = try #require(Bundle(for: FixtureAnchor.self).url(forResource: name, withExtension: "json", subdirectory: "Fixtures"))
        return try Data(contentsOf: url)
    }

    @Test func catalogue() throws {
        let envelope = try JSONDecoder().decode(CatalogueEnvelope.self, from: fixture("core-catalogue"))
        let byName = Dictionary(uniqueKeysWithValues: envelope.result.map { ($0.name, $0.numIn) })
        for entry in CoreClient.methodNames {
            #expect(byName[entry.name] == entry.argumentCount)
        }
    }

    @Test func models() throws {
        let decoder = JSONDecoder()
        let songs = try decoder.decode([Song].self, from: fixture("library-songs"))
        #expect(songs.count == 2)
        #expect(songs[1].path == nil)
        #expect(songs[0].customOrder == 2)
        #expect(try decoder.decode(LibraryCollections.self, from: fixture("library-collections")).albums.count == 1)
        #expect(try decoder.decode([PlaylistSummary].self, from: fixture("playlist-summaries")).count == 1)
        #expect(try decoder.decode(QueueState.self, from: fixture("queue-state")).loopMode == .off)
    }

    @Test func envelopes() throws {
        #expect(try CoreEnvelope.decode(Int.self, from: Data(#"{"apiVersion":1,"result":7}"#.utf8)) == 7)
        #expect(try CoreEnvelope.decode(JSONValue.self, from: Data(#"{"apiVersion":1,"result":null}"#.utf8)) == .null)
        #expect(throws: CoreError.self) { try CoreEnvelope.decode(Int.self, from: Data(#"{"apiVersion":1,"error":{"code":"bad_arguments","message":"bad"}}"#.utf8)) }
        #expect(throws: Error.self) { try CoreEnvelope.decode(Int.self, from: Data("broken".utf8)) }
    }

    @Test func jsonValues() throws {
        let value: JSONValue = .object(["flag": .bool(true), "volume": .number(0.5), "null": .null, "items": .array([.string("one")])])
        #expect(try JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode(value)) == value)
    }
}

private final class FixtureAnchor {}
private struct CatalogueEnvelope: Decodable {
    let result: [Entry]
    struct Entry: Decodable { let name: String; let numIn: Int }
}

struct CoreErrorDescriptionTests {
    @Test func theGoMessageIsTheLocalisedDescription() {
        #expect(CoreError(code: "x", message: "playlist already exists").localizedDescription == "playlist already exists")
    }
}

// P4-K6-M7: the YouTube and For You legacy channels are gone; nothing on the Mac calls them.
struct LegacyYouTubeChannelTests {
    @Test func theYouTubeAndForYouChannelsAreNotInTheCatalogue() {
        let names = Set(CoreClient.methodNames.map(\.name))
        for legacy in ["GetYouTubeInfo", "AddYouTubeLink", "ImportYouTubePlaylist", "GetSituationPlaylists"] {
            #expect(!names.contains(legacy))
        }
    }
}

// P4-K6-M8: album artwork goes through the contract; the legacy `SelectAndChangeAlbumArtwork` channel is gone.
struct LegacyAlbumArtworkChannelTests {
    @Test func theAlbumArtworkChannelIsNotInTheCatalogue() {
        #expect(!CoreClient.methodNames.map(\.name).contains("SelectAndChangeAlbumArtwork"))
    }
}

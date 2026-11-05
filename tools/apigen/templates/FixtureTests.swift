import Foundation
import OpenAPIRuntime
import Testing
import UXMAPITypes

private func decoder() -> JSONDecoder {
    let transcoder: any DateTranscoder = .iso8601
    let result = JSONDecoder()
    result.dateDecodingStrategy = .custom { decoder in
        try transcoder.decode(try decoder.singleValueContainer().decode(String.self))
    }
    return result
}
private func encoder() -> JSONEncoder {
    let transcoder: any DateTranscoder = .iso8601
    let result = JSONEncoder()
    result.dateEncodingStrategy = .custom { date, encoder in
        var container = encoder.singleValueContainer()
        try container.encode(try transcoder.encode(date))
    }
    return result
}
private func fixture(_ name: String) throws -> Data {
    let url = try #require(Bundle.module.url(forResource: name, withExtension: "json"))
    return try Data(contentsOf: url)
}
private func equal(_ a: Data, _ b: Data) throws -> Bool {
    let x = try JSONSerialization.jsonObject(with: a) as! NSDictionary
    let y = try JSONSerialization.jsonObject(with: b) as! NSDictionary
    return x == y
}
@Test(arguments: ["patch-omitted", "patch-set", "patch-clear"])
func patchRoundTrip(_ name: String) throws {
    let data = try fixture(name)
    let value = try decoder().decode(Components.Schemas.TrackMetadataPatch.self, from: data)
    #expect(try equal(data, encoder().encode(value)))
}
@Test func actionRoundTrip() throws {
    let set = Data(#"{"kind":"set","value":""}"#.utf8)
    let clear = Data(#"{"kind":"clear"}"#.utf8)
    #expect(try equal(set, encoder().encode(decoder().decode(Components.Schemas.SetString.self, from: set))))
    #expect(try equal(clear, encoder().encode(decoder().decode(Components.Schemas.ClearValue.self, from: clear))))
}
@Test func eventDateAndUnknownKind() throws {
    let data = try fixture("event-known")
    let event = try decoder().decode(Components.Schemas.EventEnvelope.self, from: data)
    #expect(try equal(data, encoder().encode(event)))
    let unknown = try fixture("event-unknown")
    #expect(throws: (any Error).self) {
        try decoder().decode(Components.Schemas.EventEnvelope.self, from: unknown)
    }
}

@Test func equaliserPreampRoundTrip() throws {
    let data = try fixture("p4-k2-equaliser")
    let value = try decoder().decode(Components.Schemas.Equaliser.self, from: data)
    #expect(try equal(data, encoder().encode(value)))
}
@Test(arguments: ["p4-k2-anchor", "p4-k2-anchor-unknown"])
func playbackAnchorRoundTrip(_ name: String) throws {
    let data = try fixture(name)
    let value = try decoder().decode(Components.Schemas.PlaybackPositionAnchor.self, from: data)
    #expect(try equal(data, encoder().encode(value)))
}
@Test func embedSessionRoundTrip() throws {
    let data = try fixture("p4-k2-embed")
    let value = try decoder().decode(Components.Schemas.EmbedSessionDescriptor.self, from: data)
    #expect(try equal(data, encoder().encode(value)))
}
@Test func playbackSessionRoundTrip() throws {
    let data = try fixture("p4-k2-session")
    let value = try decoder().decode(Components.Schemas.PlaybackSession.self, from: data)
    #expect(try equal(data, encoder().encode(value)))
}

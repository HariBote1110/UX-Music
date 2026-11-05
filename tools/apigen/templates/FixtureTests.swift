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

@Test func transcodingFixturesRoundTrip() throws {
    _ = try decoder().decode(Components.Schemas.MediaProfile.self, from: fixture("p4-t1-profile-original"))
    _ = try decoder().decode(Components.Schemas.MediaProfile.self, from: fixture("p4-t1-profile-aac_128"))
    _ = try decoder().decode(Components.Schemas.MediaProfile.self, from: fixture("p4-t1-profile-aac_192"))
    _ = try decoder().decode(Components.Schemas.MediaProfile.self, from: fixture("p4-t1-profile-aac_256"))
    _ = try decoder().decode(Components.Schemas.MediaProfile.self, from: fixture("p4-t1-profile-aac_320"))
    _ = try decoder().decode(Components.Schemas.MediaProfile.self, from: fixture("p4-t1-profile-mp3_320"))
    do {
        let data = try fixture("p4-t1-profile-set")
        let value = try decoder().decode(Components.Schemas.SetMediaProfile.self, from: data)
        #expect(try equal(data, encoder().encode(value)))
    }
    do {
        let data = try fixture("p4-t1-profile-patch")
        let value = try decoder().decode(Components.Schemas.MediaProfilePatch.self, from: data)
        #expect(try equal(data, encoder().encode(value)))
    }
    do {
        let data = try fixture("p4-t1-profile-clear")
        let value = try decoder().decode(Components.Schemas.MediaProfilePatch.self, from: data)
        #expect(try equal(data, encoder().encode(value)))
    }
    do {
        let data = try fixture("p4-t1-cache")
        let value = try decoder().decode(Components.Schemas.CachePolicy.self, from: data)
        #expect(try equal(data, encoder().encode(value)))
    }
    do {
        let data = try fixture("p4-t1-cache-patch")
        let value = try decoder().decode(Components.Schemas.CachePolicyPatch.self, from: data)
        #expect(try equal(data, encoder().encode(value)))
    }
    do {
        let data = try fixture("p4-t1-engine")
        let value = try decoder().decode(Components.Schemas.EngineProfile.self, from: data)
        #expect(try equal(data, encoder().encode(value)))
    }
    do {
        let data = try fixture("p4-t1-resolve")
        let value = try decoder().decode(Components.Schemas.MediaResolve.self, from: data)
        #expect(try equal(data, encoder().encode(value)))
    }
    do {
        let data = try fixture("p4-t1-preparing")
        let value = try decoder().decode(Components.Schemas.MediaPreparing.self, from: data)
        #expect(try equal(data, encoder().encode(value)))
    }
    do {
        let data = try fixture("p4-t1-unavailable")
        let value = try decoder().decode(Components.Schemas.MediaUnavailable.self, from: data)
        #expect(try equal(data, encoder().encode(value)))
    }
    do {
        let data = try fixture("p4-t1-ready")
        let value = try decoder().decode(Components.Schemas.MediaReady.self, from: data)
        #expect(try equal(data, encoder().encode(value)))
    }
    do {
        let data = try fixture("p4-t1-download")
        let value = try decoder().decode(Components.Schemas.DownloadCreate.self, from: data)
        #expect(try equal(data, encoder().encode(value)))
    }
    do {
        let data = try fixture("p4-t1-upload-rendition")
        let value = try decoder().decode(Components.Schemas.UploadRendition.self, from: data)
        #expect(try equal(data, encoder().encode(value)))
    }
    do {
        let data = try fixture("p4-t1-upload")
        let value = try decoder().decode(Components.Schemas.UploadCreate.self, from: data)
        #expect(try equal(data, encoder().encode(value)))
    }
}

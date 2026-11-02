import Foundation
import OpenAPIRuntime
import Testing
import UXMAPITypes

typealias S = Components.Schemas

struct ManifestRow: Decodable, Sendable, CustomTestStringConvertible {
    let file: String
    let schema: String
    let expectation: String
    var testDescription: String { file }
}

enum Fixtures {
    /// `.process` on a symlinked directory flattens it: SwiftPM (swift test and xcodebuild alike) keeps a
    /// relative symlink dangling with `.copy`. Fixture base names are unique across valid/ and invalid/,
    /// so lookup is by last path component and the manifest stays the only index.
    static func data(_ relative: String) throws -> Data {
        let name = (relative as NSString).lastPathComponent
        guard let url = Bundle.module.url(forResource: name, withExtension: nil) else {
            throw CocoaError(.fileNoSuchFile, userInfo: [NSFilePathErrorKey: relative])
        }
        return try Data(contentsOf: url)
    }

    static func manifest() -> [ManifestRow] {
        // Loaded at test-discovery time; the manifest is the single source of truth.
        try! JSONDecoder().decode([ManifestRow].self, from: data("manifest.json"))
    }

    static func rows(_ expectation: String) -> [ManifestRow] {
        manifest().filter { $0.expectation == expectation }
    }
}

/// JSON coders using the runtime's own ISO 8601 transcoder, as the generated client does.
func makeDecoder() -> JSONDecoder {
    let transcoder: any DateTranscoder = .iso8601
    let decoder = JSONDecoder()
    decoder.dateDecodingStrategy = .custom { decoder in
        try transcoder.decode(try decoder.singleValueContainer().decode(String.self))
    }
    return decoder
}

func makeEncoder() -> JSONEncoder {
    let transcoder: any DateTranscoder = .iso8601
    let encoder = JSONEncoder()
    encoder.dateEncodingStrategy = .custom { date, encoder in
        var container = encoder.singleValueContainer()
        try container.encode(try transcoder.encode(date))
    }
    return encoder
}

/// Decodes `data` as the generated type named by the manifest, then encodes it again.
func reencode(schema: String, _ data: Data) throws -> Data {
    let d = makeDecoder()
    let e = makeEncoder()
    switch schema {
    case "Track": return try e.encode(try d.decode(S.Track.self, from: data))
    case "TrackPage": return try e.encode(try d.decode(S.TrackPage.self, from: data))
    case "TrackMetadataPatchNullable":
        return try e.encode(try d.decode(S.TrackMetadataPatchNullable.self, from: data))
    case "TrackMetadataPatchActions":
        return try e.encode(try d.decode(S.TrackMetadataPatchActions.self, from: data))
    case "ApiError": return try e.encode(try d.decode(S.ApiError.self, from: data))
    case "CallRequest": return try e.encode(try d.decode(S.CallRequest.self, from: data))
    case "CallResponse": return try e.encode(try d.decode(S.CallResponse.self, from: data))
    case "EventEnvelope": return try e.encode(try d.decode(S.EventEnvelope.self, from: data))
    case "Job": return try e.encode(try d.decode(S.Job.self, from: data))
    case "MediaResolution": return try e.encode(try d.decode(S.MediaResolution.self, from: data))
    default: throw SchemaNotRegistered(schema: schema)
    }
}

struct SchemaNotRegistered: Error { let schema: String }

/// Key-order-insensitive JSON equality.
func jsonEqual(_ a: Data, _ b: Data) throws -> Bool {
    let x = try JSONSerialization.jsonObject(with: a, options: [.fragmentsAllowed])
    let y = try JSONSerialization.jsonObject(with: b, options: [.fragmentsAllowed])
    return (x as AnyObject).isEqual(y)
}

func jsonObject(_ data: Data) throws -> [String: Any] {
    try JSONSerialization.jsonObject(with: data) as! [String: Any]
}

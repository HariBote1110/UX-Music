import Foundation

/// Hand-written tri-state value: the generated `Optional` collapses "omitted" and `null`.
public enum Patch<Value: Codable & Hashable & Sendable>: Hashable, Sendable {
    case omitted
    case null
    case value(Value)
}

/// Hand-written replacement for the schema `TrackMetadataPatchNullable`, wired in through the
/// generator's `typeOverrides.schemas`. Omitted / null / value survive both decode and encode.
public struct TrackMetadataPatchTri: Codable, Hashable, Sendable {
    public var title: Patch<String>
    public var albumId: Patch<String>
    public var durationSeconds: Patch<Double>

    public enum CodingKeys: String, CodingKey { case title, albumId, durationSeconds }

    public init(title: Patch<String> = .omitted, albumId: Patch<String> = .omitted, durationSeconds: Patch<Double> = .omitted) {
        self.title = title
        self.albumId = albumId
        self.durationSeconds = durationSeconds
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        title = try Self.read(c, .title)
        albumId = try Self.read(c, .albumId)
        durationSeconds = try Self.read(c, .durationSeconds)
    }

    private static func read<V: Codable & Hashable & Sendable>(_ c: KeyedDecodingContainer<CodingKeys>, _ key: CodingKeys) throws -> Patch<V> {
        if !c.contains(key) { return .omitted }
        if try c.decodeNil(forKey: key) { return .null }
        return .value(try c.decode(V.self, forKey: key))
    }

    public func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try Self.write(&c, .title, title)
        try Self.write(&c, .albumId, albumId)
        try Self.write(&c, .durationSeconds, durationSeconds)
    }

    private static func write<V: Codable & Hashable & Sendable>(_ c: inout KeyedEncodingContainer<CodingKeys>, _ key: CodingKeys, _ patch: Patch<V>) throws {
        switch patch {
        case .omitted: break
        case .null: try c.encodeNil(forKey: key)
        case .value(let v): try c.encode(v, forKey: key)
        }
    }
}

import Foundation
import OpenAPIRuntime
import Testing
import UXMAPITypes

/// Fixtures whose generated Swift type cannot keep every key (unknown fields are dropped).
private let lossyAccept: Set<String> = ["valid/Track.extra.json"]

/// Rows where an explicit JSON null is meaningful (clear) but the generated Optional cannot carry it.
private func isNullPatchRow(_ row: ManifestRow) -> Bool {
    row.schema == "TrackMetadataPatchNullable" && row.file.hasSuffix("-null.json")
}

@Suite("Fixture table")
struct FixtureTests {
    @Test("manifest lists 41 rows", .tags(.table))
    func manifestSize() {
        #expect(Fixtures.manifest().count == 41)
    }

    @Test("accept: decode -> encode -> semantic JSON equality", .tags(.table),
          arguments: Fixtures.rows("accept").filter { !lossyAccept.contains($0.file) && !isNullPatchRow($0) })
    func acceptRoundtrip(row: ManifestRow) throws {
        let original = try Fixtures.data(row.file)
        let again = try reencode(schema: row.schema, original)
        #expect(try jsonEqual(original, again), "\(row.file) did not round-trip")
    }

    @Test("UNSUPPORTED: nullable-patch rows with explicit null do NOT round-trip through the generated type", .tags(.table),
          arguments: Fixtures.rows("accept").filter(isNullPatchRow))
    func unsupportedNullRowsLost(row: ManifestRow) throws {
        let original = try Fixtures.data(row.file)
        let again = try reencode(schema: row.schema, original)
        #expect(try !jsonEqual(original, again), "\(row.file) unexpectedly survived")
        #expect(try jsonObject(again).isEmpty)
    }

    /// Which `reject` fixtures does the generated Codable refuse on its own? Observed, not wished for.
    private static let rejectedByDecodeAlone: Set<String> = [
        "invalid/Track.missing-discriminator.json",
        "invalid/Track.missing-required.json",
        "invalid/Track.source-missing-required.json",
        "invalid/CallRequest.missing-required.json",
        "invalid/Track.nan-string.json",
        "invalid/Track.invalid-enum.json",
        "invalid/TrackMetadataPatchActions.missing-value.json",
    ]

    @Test("reject: generated decode alone refuses exactly the structural violations", .tags(.table),
          arguments: Fixtures.rows("reject"))
    func rejectByDecode(row: ManifestRow) throws {
        let data = try Fixtures.data(row.file)
        var refused = false
        do { _ = try reencode(schema: row.schema, data) } catch { refused = true }
        #expect(refused == Self.rejectedByDecodeAlone.contains(row.file), "\(row.file): decode-only refusal = \(refused)")
    }

    @Test("UNSUPPORTED: pattern (Revision ^[0-9]+$) is not enforced by generated decode")
    func unsupportedPatternNotEnforced() throws {
        let track = try makeDecoder().decode(S.Track.self, from: Fixtures.data("invalid/Track.revision-nondigit.json"))
        #expect(track.revision == "12x")
    }

    @Test("UNSUPPORTED: literal null for a non-nullable Optional property is accepted and collapses to nil")
    func unsupportedLiteralNullAccepted() throws {
        let patch = try makeDecoder().decode(S.TrackMetadataPatchActions.self, from: Fixtures.data("invalid/TrackMetadataPatchActions.literal-null.json"))
        #expect(patch.title == nil)
    }

    @Test("acceptUnknown: unknown event kind throws a typed error and the raw envelope path still works")
    func unknownEventKind() throws {
        let data = try Fixtures.data("valid/EventEnvelope.unknown.json")
        // 1. Typed decode fails (does not crash) ...
        #expect(throws: DecodingError.self) { _ = try makeDecoder().decode(S.EventEnvelope.self, from: data) }
        // 2. ... and the failure is distinguishable from a generic malformed event.
        do { _ = try makeDecoder().decode(S.EventEnvelope.self, from: data); Issue.record("expected throw") }
        catch let DecodingError.keyNotFound(key, context) {
            // The runtime reports an unknown discriminator as keyNotFound(kind) with a telltale message.
            #expect(key.stringValue == "kind")
            #expect(context.debugDescription.contains("future.event"), "\(context.debugDescription)")
        }
        // 3. Fallback: a raw envelope keeps payload as an open object so the caller can resync.
        struct RawEnvelope: Decodable { let apiMajor: Int; let eventId: String; let cursor: String; let payload: OpenAPIObjectContainer }
        let raw = try makeDecoder().decode(RawEnvelope.self, from: data)
        #expect(raw.cursor == "opaque:cursor/==")
        #expect(raw.payload.value["kind"] as? String == "future.event")
    }

    @Test("UNSUPPORTED: unknown extra Track field is dropped by the generated type")
    func unsupportedExtraTrackFieldDropped() throws {
        let original = try Fixtures.data("valid/Track.extra.json")
        let again = try reencode(schema: "Track", original)
        let obj = try jsonObject(again)
        #expect(obj["futureField"] == nil)
        // Everything else is kept.
        var expected = try jsonObject(original)
        expected["futureField"] = nil
        #expect((obj as NSDictionary).isEqual(expected))
    }

    @Test("decimal strings and opaque Cursor stay String; precision survives")
    func decimalStringsAndCursor() throws {
        let track = try makeDecoder().decode(S.Track.self, from: Fixtures.data("valid/Track.precision.json"))
        #expect(track.revision == "9007199254740993") // > 2^53; would be lost as Double
        #expect(type(of: track.revision) == String.self)
        #expect(track.durationSeconds == 0.123456789012345)
        let page = try makeDecoder().decode(S.TrackPage.self, from: Fixtures.data("valid/TrackPage.page.json"))
        #expect(type(of: page.nextCursor) == String?.self)
        let event = try makeDecoder().decode(S.EventEnvelope.self, from: Fixtures.data("valid/EventEnvelope.queue.json"))
        #expect(event.cursor == "opaque:cursor/==")
        #expect(type(of: event.cursor) == String.self)
    }

    @Test("default JSONDecoder cannot decode occurredAt (needs the runtime's date transcoder)")
    func unsupportedDefaultDecoderDates() throws {
        #expect(throws: DecodingError.self) {
            _ = try JSONDecoder().decode(S.EventEnvelope.self, from: Fixtures.data("valid/EventEnvelope.queue.json"))
        }
    }
}

extension Tag { @Tag static var table: Self }

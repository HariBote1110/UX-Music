import Foundation
import Testing
import UXMAPITypesTriState
import UXMAPITypes

@Suite("Tri-state patch")
struct PatchTests {
    static let nullableRows = Fixtures.rows("accept").filter { $0.schema == "TrackMetadataPatchNullable" }

    @Test("UNSUPPORTED: generated nullable type collapses omitted and null", arguments: ["title", "albumId", "durationSeconds"])
    func unsupportedGeneratedCollapsesNull(field: String) throws {
        let nullJSON = try JSONSerialization.data(withJSONObject: [field: NSNull()])
        let decoded = try makeDecoder().decode(S.TrackMetadataPatchNullable.self, from: nullJSON)
        let omitted = try makeDecoder().decode(S.TrackMetadataPatchNullable.self, from: Data("{}".utf8))
        #expect(decoded == omitted) // indistinguishable after decode
        let encoded = try makeEncoder().encode(decoded)
        #expect(try jsonObject(encoded).isEmpty) // null is lost on encode: not equal to the input
        #expect(try !jsonEqual(nullJSON, encoded))
    }

    @Test("generated nullable type keeps values", arguments: nullableRows.filter { $0.file.hasSuffix("-value.json") })
    func generatedKeepsValues(row: ManifestRow) throws {
        let original = try Fixtures.data(row.file)
        #expect(try jsonEqual(original, reencode(schema: row.schema, original)))
    }

    @Test("wrapper Patch<T>: omitted / null / value survive decode and encode", arguments: nullableRows)
    func wrapperRoundtrip(row: ManifestRow) throws {
        let original = try Fixtures.data(row.file)
        let patch = try JSONDecoder().decode(TrackMetadataPatchTri.self, from: original)
        let again = try JSONEncoder().encode(patch)
        #expect(try jsonEqual(original, again))
    }

    @Test("wrapper Patch<T>: the three states are distinct values")
    func wrapperDistinguishes() throws {
        let omitted = try JSONDecoder().decode(TrackMetadataPatchTri.self, from: Data("{}".utf8))
        let null = try JSONDecoder().decode(TrackMetadataPatchTri.self, from: Data(#"{"title":null}"#.utf8))
        let value = try JSONDecoder().decode(TrackMetadataPatchTri.self, from: Data(#"{"title":"x"}"#.utf8))
        #expect(omitted.title == .omitted)
        #expect(null.title == .null)
        #expect(value.title == .value("x"))
        #expect(null != omitted)
    }

    @Test("Actions patch: omitted / clear / set branches for every field", arguments: Fixtures.rows("accept").filter { $0.schema == "TrackMetadataPatchActions" })
    func actionsBranches(row: ManifestRow) throws {
        let original = try Fixtures.data(row.file)
        let patch = try makeDecoder().decode(S.TrackMetadataPatchActions.self, from: original)
        let fields = [patch.title, patch.albumId, patch.durationSeconds]
        let obj = try jsonObject(original)
        for (key, action) in zip(["title", "albumId", "durationSeconds"], fields) {
            switch (obj[key] as? [String: Any])?["kind"] as? String {
            case nil:
                #expect(action == nil, "\(key) should be omitted")
            case "clear":
                guard case .clear = action else { Issue.record("\(key) expected clear"); continue }
            case "set":
                guard case let .set(set) = action else { Issue.record("\(key) expected set"); continue }
                #expect(set.value == (obj[key] as! [String: Any])["value"] as? String)
            default:
                Issue.record("unexpected kind")
            }
        }
        #expect(try jsonEqual(original, makeEncoder().encode(patch)))
    }
}

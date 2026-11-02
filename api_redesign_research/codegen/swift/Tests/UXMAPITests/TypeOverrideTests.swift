import Foundation
import Testing
import UXMAPITypesTriState

@Suite("typeOverrides variant")
struct TypeOverrideTests {
    @Test("Nullable patch rows round-trip losslessly through the schema type generated with typeOverrides",
          arguments: Fixtures.rows("accept").filter { $0.schema == "TrackMetadataPatchNullable" })
    func overriddenNullableRoundtrip(row: ManifestRow) throws {
        let original = try Fixtures.data(row.file)
        let patch = try JSONDecoder().decode(Components.Schemas.TrackMetadataPatchNullable.self, from: original)
        #expect(try jsonEqual(original, JSONEncoder().encode(patch)))
        #expect(ObjectIdentifier(Components.Schemas.TrackMetadataPatchNullable.self) == ObjectIdentifier(TrackMetadataPatchTri.self))
    }

    @Test("override also reaches operation inputs (updateTrackMetadata body)")
    func operationInputUsesOverride() {
        let body: Operations.updateTrackMetadata.Input.Body = .json(.init(title: .null))
        guard case let .json(patch) = body else { return }
        #expect(patch.title == .null)
    }
}

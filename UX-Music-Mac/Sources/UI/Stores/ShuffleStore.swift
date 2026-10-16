import Foundation
import Observation

/// Mirrors Go's collection default-shuffle preferences. Writes go to Go first; the local copy only
/// changes once Go has accepted the new value.
@MainActor
@Observable
final class ShuffleStore {
    private(set) var preferences = ShufflePreferences()
    @ObservationIgnored private let client = CoreClient()

    func preference(for ref: CollectionRef) -> ShufflePreference { preferences.preference(for: ref) }

    func reload() async {
        guard let raw = try? await client.getCollectionShufflePreferences() else { return }
        preferences = ShufflePreferences(raw: raw)
    }

    func set(_ preference: ShufflePreference, for ref: CollectionRef) async throws {
        try await client.setCollectionShufflePreference(preference, for: ref)
        preferences.set(preference, for: ref)
    }
}

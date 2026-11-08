import Foundation
import Observation

/// Mirrors the contract's collection default-shuffle preferences. Writes go to Go first; the local copy only
/// changes once Go has accepted the new value.
@MainActor
@Observable
final class ShuffleStore {
    private(set) var preferences = ShufflePreferences()
    /// Where the preferences are read and written; set once the core has started.
    @ObservationIgnored var backend: (any LibraryCollectionBackend)?

    func preference(for ref: CollectionRef) -> ShufflePreference { preferences.preference(for: ref) }

    func reload() async {
        guard let backend, let values = try? await backend.shufflePreferences() else { return }
        preferences = ShufflePreferences(values)
    }

    func set(_ preference: ShufflePreference, for ref: CollectionRef) async throws {
        guard let backend else { return }
        try await backend.setShufflePreference(preference, collectionID: ref.key)
        preferences.set(preference, for: ref)
    }
}

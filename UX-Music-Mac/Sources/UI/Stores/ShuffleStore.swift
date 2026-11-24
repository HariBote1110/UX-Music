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
    /// Bumped by every accepted write, so a read that started before it does not overwrite the newer value.
    @ObservationIgnored private var writes = 0

    func preference(for ref: CollectionRef) -> ShufflePreference { preferences.preference(for: ref) }

    func reload() async {
        guard let backend else { return }
        let writesBefore = writes
        guard let values = try? await backend.shufflePreferences() else { return }
        guard writes == writesBefore else { return }
        preferences = ShufflePreferences(values)
    }

    func set(_ preference: ShufflePreference, for ref: CollectionRef) async throws {
        // Before the core has started there is nowhere to write: say so instead of dropping the choice silently.
        guard let backend else { throw PlayerStoreError.notConnected }
        try await backend.setShufflePreference(preference, collectionID: ref.key)
        writes += 1
        preferences.set(preference, for: ref)
    }
}

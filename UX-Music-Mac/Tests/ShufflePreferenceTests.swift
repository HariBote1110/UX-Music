import Foundation
import Testing
@testable import UX_Music

/// `collection-shuffle.ts` / `collection-shuffle-control.ts`. Preferences are the contract's, keyed by collection id.
struct ShufflePreferenceTests {
    @Test func contractValuesRoundTrip() {
        #expect(ShufflePreference(contractValue: "on") == .on)
        #expect(ShufflePreference(contractValue: "off") == .off)
        #expect(ShufflePreference(contractValue: "inherit") == .unset)
        #expect(ShufflePreference(contractValue: nil) == .unset)
        #expect(ShufflePreference(contractValue: "maybe") == .unset)
        #expect(ShufflePreference.unset.contractValue == "inherit")
        #expect(ShufflePreference.on.contractValue == "on")
        #expect(ShufflePreference.off.contractValue == "off")
    }

    @Test func labelsAndTooltips() {
        #expect(ShufflePreference.unset.label == "未設定（通常の設定に従う）")
        #expect(ShufflePreference.on.label == "シャッフル")
        #expect(ShufflePreference.off.label == "順番通り")
        #expect(ShufflePreference.on.tooltip == "既定のシャッフル: シャッフル")
        #expect(ShufflePreference.off.accessibilityLabel == "既定のシャッフル設定（現在: 順番通り）")
        #expect(ShufflePreference.menuOrder == [.unset, .on, .off])
    }

    @Test func iconsFollowThePreference() {
        #expect(ShufflePreference.unset.icon == .neutral)
        #expect(ShufflePreference.on.icon == .shuffle)
        #expect(ShufflePreference.off.icon == .ordered)
    }

    @Test func lookupIsByCollectionIdAndAbsentMeansUnset() {
        let table = ShufflePreferences(["alb1": .on, "pl1": .off, "pl2": .unset])
        #expect(table.preference(for: CollectionRef(kind: .album, key: "alb1")) == .on)
        #expect(table.preference(for: CollectionRef(kind: .playlist, key: "pl1")) == .off)
        #expect(table.preference(for: CollectionRef(kind: .playlist, key: "pl2")) == .unset)
        #expect(table.preference(for: CollectionRef(kind: .album, key: "none")) == .unset)
    }

    @Test func updatingASingleEntry() {
        var table = ShufflePreferences(["alb1": .on])
        table.set(.off, for: CollectionRef(kind: .album, key: "alb1"))
        #expect(table.preference(for: CollectionRef(kind: .album, key: "alb1")) == .off)
        table.set(.unset, for: CollectionRef(kind: .album, key: "alb1"))
        #expect(table.preference(for: CollectionRef(kind: .album, key: "alb1")) == .unset)
    }
}

/// A one-way gate for tests: `wait` suspends until `open` is called; `entered` says a waiter arrived.
private final class ShuffleGate: @unchecked Sendable {
    private let lock = NSLock()
    private var isOpen = false
    private var waiters: [CheckedContinuation<Void, Never>] = []
    private var _entered = false
    var entered: Bool { lock.withLock { _entered } }

    func wait() async {
        lock.withLock { _entered = true }
        await withCheckedContinuation { continuation in
            lock.withLock {
                if isOpen { continuation.resume() } else { waiters.append(continuation) }
            }
        }
    }

    func open() {
        let pending = lock.withLock { () -> [CheckedContinuation<Void, Never>] in
            isOpen = true
            let waiting = waiters
            waiters = []
            return waiting
        }
        for waiter in pending { waiter.resume() }
    }
}

/// A collection backend that only serves the shuffle preferences; the rest is never called here.
private final class FakeShuffleBackend: LibraryCollectionBackend, @unchecked Sendable {
    var values: [String: ShufflePreference] = [:]
    private(set) var written: [(ShufflePreference, String)] = []
    /// Awaited inside `shufflePreferences` after the answer is taken, so a test can write while a
    /// read is in flight and the read still answers what it saw when it started.
    var readGate: ShuffleGate?

    func shufflePreferences() async throws -> [String: ShufflePreference] {
        let snapshot = values
        await readGate?.wait()
        return snapshot
    }
    func setShufflePreference(_ preference: ShufflePreference, collectionID: String) async throws {
        written.append((preference, collectionID))
        values[collectionID] = preference
    }
    func createPlaylist(title: String) async throws {}
    func renamePlaylist(_ playlist: PlaylistSummary, to title: String) async throws {}
    func deletePlaylist(_ playlist: PlaylistSummary) async throws {}
    func addTracks(_ trackIDs: [String], to playlist: PlaylistSummary) async throws -> Int { 0 }
    func addAlbum(_ albumID: String, to playlist: PlaylistSummary) async throws -> Int { 0 }
    func setAlbumTrackOrder(albumID: String, trackIDs: [String]) async throws {}
    func changeAlbumArtwork(albumID: String) async throws -> String? { nil }
}

@MainActor
struct ShuffleStoreTests {
    private let album = CollectionRef(kind: .album, key: "alb1")

    /// F122: before the core has started there is no backend; the write must say so (the caller shows
    /// the failure) instead of returning as if the preference had been kept.
    @Test func writingBeforeTheCoreStartedThrows() async {
        let store = ShuffleStore()
        await #expect(throws: (any Error).self) { try await store.set(.on, for: album) }
        #expect(store.preference(for: album) == .unset)
    }

    @Test func writingGoesToGoFirstAndThenShowsLocally() async throws {
        let store = ShuffleStore()
        let backend = FakeShuffleBackend()
        store.backend = backend
        try await store.set(.on, for: album)
        #expect(backend.written.map(\.1) == ["alb1"])
        #expect(store.preference(for: album) == .on)
    }

    /// F122: a reload whose read started before a write must not land afterwards and revert the value
    /// the write just showed.
    @Test func aReloadThatStartedBeforeAWriteDoesNotRevertIt() async throws {
        let store = ShuffleStore()
        let backend = FakeShuffleBackend()
        store.backend = backend
        let gate = ShuffleGate()
        backend.readGate = gate
        let reloading = Task { await store.reload() }
        for _ in 0..<400 where !gate.entered { try? await Task.sleep(for: .milliseconds(2)) }
        #expect(gate.entered)
        try await store.set(.on, for: album)
        gate.open()
        await reloading.value
        #expect(store.preference(for: album) == .on)
    }
}

import Foundation
import Testing
@testable import UX_Music

/// A `SettingsBackend` that keeps Go's settings in memory. A write is refused as a revision conflict when it names a
/// revision other than the current one, or while `refusals` is positive; an accepted write moves the revision on.
final class FakeSettingsBackend: SettingsBackend, @unchecked Sendable {
    private let lock = NSLock()
    private var current: ContractSettings
    private var refusals: Int
    private var loadCount = 0
    private(set) var applied: [(change: SettingsChange, revision: String)] = []

    init(settings: ContractSettings, refusals: Int = 0) {
        current = settings
        self.refusals = refusals
    }

    var loads: Int { lock.withLock { loadCount } }

    /// Another client (or Go itself) changes the settings.
    func externalChange(to settings: ContractSettings) { lock.withLock { current = settings } }

    func load() async throws -> ContractSettings { lock.withLock { loadCount += 1; return current } }

    func apply(_ change: SettingsChange, expectedRevision: String) async throws -> ContractSettings {
        let refused = lock.withLock { () -> Bool in
            applied.append((change, expectedRevision))
            if refusals > 0 { refusals -= 1; return true }
            return expectedRevision != current.revision
        }
        if refused {
            throw ContractError.failure(ContractFailure(code: "revision_conflict", message: "stale", retryable: true, currentRevision: current.revision))
        }
        return lock.withLock {
            current = current.applying(change, revision: String((Int(current.revision) ?? 0) + 1))
            return current
        }
    }
}

extension ContractSettings {
    /// What Go holds after `change`, for the fake only.
    func applying(_ change: SettingsChange, revision: String) -> ContractSettings {
        var next = self
        next.revision = revision
        switch change {
        case .analysedQueue(let enabled): next.analysedQueueEnabled = enabled
        case .cdRipMode(let mode): next.cdRipMode = mode
        case .cdRipFormat(let format): next.discFormat = format
        case .hiddenOutputIds(let ids): next.hiddenOutputIds = ids
        case .defaultVolume(let volume): next.defaultVolume = volume
        }
        return next
    }
}

/// A fresh `UserDefaults` suite, so no test sees the app's real preferences.
func makeIsolatedDefaults() -> UserDefaults {
    let name = "uxmusic.tests.\(UUID().uuidString)"
    let defaults = UserDefaults(suiteName: name) ?? .standard
    defaults.removePersistentDomain(forName: name)
    return defaults
}

@MainActor
struct SettingsStoreTests {
    private func contract(revision: String = "3", analysed: Bool = false, cdRipMode: String = "secure", hidden: [String] = []) -> ContractSettings {
        ContractSettings(revision: revision, analysedQueueEnabled: analysed, defaultVolume: 1, cdRipMode: cdRipMode,
                         discFormat: .flac, discBitrateKbps: nil, hiddenOutputIds: hidden)
    }

    private func makeStore(_ backend: FakeSettingsBackend, defaults: UserDefaults) -> (store: SettingsStore, errors: ErrorLog) {
        let store = SettingsStore(backend: backend, preferences: DisplayPreferences(defaults: defaults))
        let errors = ErrorLog()
        store.errorReporter = { errors.messages.append($0) }
        return (store, errors)
    }

    @Test func reloadReadsTheContractIntoTheSettingsPage() async {
        let backend = FakeSettingsBackend(settings: contract(analysed: true, cdRipMode: "burst", hidden: ["2"]))
        let (store, _) = makeStore(backend, defaults: makeIsolatedDefaults())
        await store.reload()
        #expect(store.values.analysedQueueEnabled == true)
        #expect(store.values.cdRipMode == "burst")
        #expect(store.values.hiddenDeviceIds == ["2"])
    }

    @Test func aChangeIsSentOnTheLoadedRevisionAndAdoptsWhatGoReturns() async {
        let backend = FakeSettingsBackend(settings: contract())
        let (store, _) = makeStore(backend, defaults: makeIsolatedDefaults())
        await store.reload()
        await store.apply(.analysedQueue(true)).value
        #expect(backend.applied.map(\.revision) == ["3"])
        #expect(store.values.analysedQueueEnabled == true)
    }

    @Test func aRevisionConflictRereadsOnceAndReappliesTheSameChange() async {
        let backend = FakeSettingsBackend(settings: contract(revision: "3"))
        let (store, errors) = makeStore(backend, defaults: makeIsolatedDefaults())
        await store.reload()
        backend.externalChange(to: contract(revision: "5", cdRipMode: "burst"))
        await store.apply(.analysedQueue(true)).value
        #expect(backend.applied.map(\.revision) == ["3", "5"])
        #expect(backend.applied.map(\.change) == [.analysedQueue(true), .analysedQueue(true)])
        #expect(store.values.analysedQueueEnabled == true)
        #expect(store.values.cdRipMode == "burst")
        #expect(errors.messages.isEmpty)
        #expect(backend.loads == 2) // the first read, then the one re-read after the conflict
    }

    @Test func aSecondConflictIsReportedAndNotRetriedAgain() async {
        let backend = FakeSettingsBackend(settings: contract(), refusals: 2)
        let (store, errors) = makeStore(backend, defaults: makeIsolatedDefaults())
        await store.reload()
        await store.apply(.cdRipMode("burst")).value
        #expect(backend.applied.count == 2)
        #expect(errors.messages.count == 1)
        #expect(store.values.cdRipMode == "secure")
    }

    @Test func aSettingsChangedEventReloadsTheSettings() async {
        let backend = FakeSettingsBackend(settings: contract())
        let (store, _) = makeStore(backend, defaults: makeIsolatedDefaults())
        await store.reload()
        let before = backend.loads
        backend.externalChange(to: contract(revision: "4", hidden: ["7"]))
        await store.handleEvent(Data(#"{"payload":{"kind":"local.settings.changed","settingsRevision":"4","sections":["platform"]}}"#.utf8))
        #expect(backend.loads == before + 1)
        #expect(store.values.hiddenDeviceIds == ["7"])
    }

    @Test func otherEventsDoNotReloadTheSettings() async {
        let backend = FakeSettingsBackend(settings: contract())
        let (store, _) = makeStore(backend, defaults: makeIsolatedDefaults())
        await store.reload()
        let before = backend.loads
        await store.handleEvent(Data(#"{"payload":{"kind":"library.changed"}}"#.utf8))
        #expect(backend.loads == before)
    }

    @Test func gridDensityIsAMacPreferenceAndNeverReachesTheContract() {
        let backend = FakeSettingsBackend(settings: contract())
        let defaults = makeIsolatedDefaults()
        let (store, _) = makeStore(backend, defaults: defaults)
        store.setGridDensity(.large)
        #expect(store.values.gridDensity == .large)
        #expect(defaults.string(forKey: "gridDensity") == GridDensity.large.rawValue)
        #expect(backend.applied.isEmpty)
    }

    @Test func visualiserModeAndEasterEggsArePersistedInUserDefaults() {
        let defaults = makeIsolatedDefaults()
        let (store, _) = makeStore(FakeSettingsBackend(settings: contract()), defaults: defaults)
        #expect(store.values.visualiserMode == "active")
        #expect(store.values.enableEasterEggs == true)
        store.setVisualiserMode("static")
        store.setEnableEasterEggs(false)
        #expect(defaults.string(forKey: "visualiserMode") == "static")
        #expect(defaults.object(forKey: "enableEasterEggs") as? Bool == false)
        #expect(store.values.visualiserMode == "static")
    }

    @Test func theMisspelledVisualiserKeyIsNoLongerRead() {
        let defaults = makeIsolatedDefaults()
        defaults.set("static", forKey: "visualizerMode")
        let (store, _) = makeStore(FakeSettingsBackend(settings: contract()), defaults: defaults)
        #expect(store.values.visualiserMode == "active")
    }

    @Test func theDisplayDefaultsAreTheWebOnes() {
        let preferences = DisplayPreferences(defaults: makeIsolatedDefaults())
        #expect(preferences.visualiserMode == "active")
        #expect(preferences.gridDensity == .standard)
        #expect(preferences.enableEasterEggs == true)
    }

    /// N-04: releasing `SettingsStore` must cancel its contract subscription watch task via `deinit`.
    @Test func deallocatingStoreCancelsContractWatchSubscription() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            transport.deliver(completion: ContractCompletion(
                handle: handle,
                status: 0,
                json: successCompletion(id, operation: "subscribeEvents", result: #"{"subscriptionId":"sub_1"}"#)
            ))
        }

        var store: SettingsStore? = SettingsStore(
            backend: FakeSettingsBackend(settings: contract()),
            preferences: DisplayPreferences(defaults: makeIsolatedDefaults())
        )
        store?.watchContractChanges(transport)

        for _ in 0..<400 where invoker.sent.isEmpty {
            try? await Task.sleep(for: .milliseconds(5))
        }
        let handle = try #require(invoker.sent.first?.handle)

        store = nil
        for _ in 0..<100 where invoker.cancelled.isEmpty {
            try? await Task.sleep(for: .milliseconds(5))
        }
        #expect(invoker.cancelled == [handle])
    }

    /// N-04: when a subscription closes after `SettingsStore` is released, the watch loop must exit without
    /// sleeping, resubscribing, or calling `reload()`.
    @Test func closingSubscriptionAfterDeallocationDoesNotResubscribeOrReload() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            transport.deliver(completion: ContractCompletion(
                handle: handle,
                status: 0,
                json: successCompletion(id, operation: "subscribeEvents", result: #"{"subscriptionId":"sub_1"}"#)
            ))
        }
        let backend = FakeSettingsBackend(settings: contract())
        var store: SettingsStore? = SettingsStore(
            backend: backend,
            preferences: DisplayPreferences(defaults: makeIsolatedDefaults())
        )
        store?.watchContractChanges(transport)

        for _ in 0..<400 where invoker.sent.isEmpty {
            try? await Task.sleep(for: .milliseconds(5))
        }
        let handle = try #require(invoker.sent.first?.handle)
        let loadsBefore = backend.loads

        store = nil
        transport.deliver(event: ContractEvent(handle: handle, action: 2, json: Data()))
        try? await Task.sleep(for: .milliseconds(1200))

        #expect(invoker.sent.count == 1)
        #expect(backend.loads == loadsBefore)
    }
}

/// Collects the messages an error reporter receives, on the main actor.
@MainActor
final class ErrorLog {
    var messages: [String] = []
}

import Foundation
import Observation
import os.lock

/// The settings page's state. Go's settings come from the contract (`getSettings`); every change is one
/// `updateSettings` on the revision last read, so Go stays the source of truth. The Mac's own display preferences
/// live in `DisplayPreferences`.
@MainActor
@Observable
final class SettingsStore {
    private(set) var values: AppSettings
    @ObservationIgnored private let backend: any SettingsBackend
    @ObservationIgnored private let preferences: DisplayPreferences
    /// Go's settings as last read or returned: the revision every write names.
    @ObservationIgnored private var contract: ContractSettings?
    /// The writes queued so far; each runs after the one before, so the last change is the one Go ends up with.
    @ObservationIgnored private var tail: Task<Void, Never>?
    @ObservationIgnored nonisolated private let watch = OSAllocatedUnfairLock<Task<Void, Never>?>(initialState: nil)
    @ObservationIgnored var errorReporter: (@MainActor (String) -> Void)?

    init(backend: any SettingsBackend = GeneratedSettingsBackend(transport: UXCore.shared.transport),
         preferences: DisplayPreferences = .standard) {
        self.backend = backend
        self.preferences = preferences
        values = AppSettings(display: preferences)
    }

    func reload() async {
        guard let settings = try? await backend.load() else { return }
        adopt(settings)
    }

    /// Queues one change to Go's settings and returns the task that applies it.
    @discardableResult
    func apply(_ change: SettingsChange) -> Task<Void, Never> {
        let previous = tail
        let task = Task { [weak self] in
            await previous?.value
            await self?.perform(change)
        }
        tail = task
        return task
    }

    func setVisualiserMode(_ mode: String) {
        preferences.visualiserMode = mode
        refreshDisplay()
    }

    func setEnableEasterEggs(_ enabled: Bool) {
        preferences.enableEasterEggs = enabled
        refreshDisplay()
    }

    func setGridDensity(_ density: GridDensity) {
        preferences.gridDensity = density
        refreshDisplay()
    }

    /// Re-reads the settings when Go announces a change (`local.settings.changed`).
    func handleEvent(_ data: Data) async {
        guard ContractSettingsEvent.isSettingsChanged(data) else { return }
        await reload()
    }

    /// Keeps the settings in step with Go: the subscription is reopened if Go closes it.
    func watchContractChanges(_ transport: ContractTransport) {
        watch.withLock {
            $0?.cancel()
            $0 = nil
        }
        let task = Task { [weak self] in
            while !Task.isCancelled {
                guard !Task.isCancelled, self != nil else { return }
                guard let subscription = try? await transport.subscribe(topics: ["local"]) else {
                    try? await Task.sleep(for: .seconds(1))
                    continue
                }
                for await frame in subscription.frames {
                    guard !Task.isCancelled, let self else { return }
                    guard case .data(let data) = frame else { continue }
                    await self.handleEvent(data)
                }
                guard !Task.isCancelled, self != nil else { return }
                try? await Task.sleep(for: .seconds(1))
                await self?.reload()
            }
        }
        watch.withLock { $0 = task }
    }

    deinit {
        watch.withLock {
            $0?.cancel()
            $0 = nil
        }
    }

    private func perform(_ change: SettingsChange) async {
        do {
            let current = try await currentContract()
            adopt(try await backend.apply(change, expectedRevision: current.revision))
        } catch {
            guard ContractError.failure(in: error)?.isRevisionConflict == true else { return report(error) }
            // Another write moved the revision on: read once more and make the same change once more.
            await reload()
            do {
                guard let current = contract else { return }
                adopt(try await backend.apply(change, expectedRevision: current.revision))
            } catch {
                report(error)
            }
        }
    }

    private func currentContract() async throws -> ContractSettings {
        if let contract { return contract }
        let loaded = try await backend.load()
        adopt(loaded)
        return loaded
    }

    private func adopt(_ settings: ContractSettings) {
        contract = settings
        refreshDisplay()
    }

    private func refreshDisplay() {
        values = AppSettings(contract: contract, display: preferences)
    }

    private func report(_ error: any Error) {
        errorReporter?("設定を保存できませんでした: \(error.localizedDescription)")
    }
}

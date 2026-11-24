import Foundation
import Observation

/// The graphic equaliser. Every change is applied to Go at once (`setPlaybackProcessing`) and persisted shortly after as
/// the contract's `playback.equaliser` setting (200 ms debounce); it is restored from there at start.
@MainActor
@Observable
final class EqualiserStore {
    private(set) var settings = EqualiserSettings.default
    /// The band being dragged, drawn white.
    private(set) var draggingBand: Int?

    @ObservationIgnored private var saveTask: Task<Void, Never>?
    @ObservationIgnored private var saveTail: Task<Void, Never>?
    @ObservationIgnored private var applyTail: Task<Void, Never>?
    /// Hands the settings to Go (`setPlaybackProcessing`); set when the core has started.
    @ObservationIgnored var applier: @MainActor (EqualiserBackendPayload) async throws -> Void = { _ in }
    @ObservationIgnored var errorReporter: (@MainActor (String) -> Void)?
    /// Stores the settings as `playback.equaliser` (`updateSettings`); set when the core has started.
    @ObservationIgnored var persister: @MainActor (EqualiserBackendPayload) async throws -> Void = { _ in }

    /// Restores the equaliser the contract's Settings hold and pushes it to the engine. A refused read is reported and
    /// leaves the default (nothing is sent, so a failed read never overwrites what is stored).
    func load(_ loader: @MainActor () async throws -> EqualiserBackendPayload) async {
        do {
            settings = EqualiserSettings(persisted: try await loader())
        } catch {
            errorReporter?("イコライザーの設定を読み込めませんでした: \(error.localizedDescription)")
            return
        }
        apply()
    }

    var matchedPreset: String? { EqualiserMaths.matchedPreset(for: settings.bands) }

    func setActive(_ active: Bool) { settings.active = active; changed() }
    func applyPreset(_ name: String) {
        guard let bands = EqualiserMaths.presetBands(named: name) else { return }
        settings.bands = bands
        changed()
    }
    func reset() { applyPreset("Flat") }
    /// The pre-amplification in dB (the contract's `preampDb`, −24…+24); it travels with every processing update.
    func setPreamp(_ db: Double) {
        settings.preamp = EqualiserSettings.clampedPreamp(db)
        changed()
    }

    /// A drag on the curve: live to the engine, saved when the drag ends. The gain is held to the band range
    /// (a non-finite one becomes 0, as in the payloads), like the preamp is clamped in `setPreamp`.
    func drag(band: Int, db: Double) {
        guard settings.bands.indices.contains(band) else { return }
        draggingBand = band
        settings.bands[band] = db.isFinite ? min(EqualiserMaths.maxDB, max(EqualiserMaths.minDB, db)) : 0
        apply()
    }
    func endDrag() {
        guard draggingBand != nil else { return }
        draggingBand = nil
        scheduleSave()
    }

    private func changed() { apply(); scheduleSave() }

    /// Applies run one after another, so the last change is the one Go ends up with.
    private func apply() {
        let payload = settings.backendPayload
        let previous = applyTail
        applyTail = Task { @MainActor [weak self] in
            await previous?.value
            guard let self else { return }
            do { try await applier(payload) }
            catch { errorReporter?("イコライザーを適用できませんでした: \(error.localizedDescription)") }
        }
    }

    /// Waits until every queued apply has finished.
    func settleApplies() async { await applyTail?.value }

    /// The debounced writes run one after another, like the applies: a write already inside `persister` is not
    /// stopped by cancelling its debounce task, so each save first waits for the previous one to land —
    /// without that an older payload could finish last and overwrite the newer settings.
    private func scheduleSave() {
        saveTask?.cancel()
        let previous = saveTail
        saveTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(200))
            guard !Task.isCancelled, let self else { return }
            await previous?.value
            let payload = self.settings.persistedPayload
            do { try await self.persister(payload) }
            catch { self.errorReporter?("イコライザーの設定を保存できませんでした: \(error.localizedDescription)") }
        }
        saveTail = saveTask
    }

    /// Waits until every queued save has finished.
    func settleSaves() async { await saveTail?.value }
}

import Foundation
import Observation

/// The graphic equaliser: the state the web UI keeps in `state.equalizerSettings`. Every change is applied
/// to Go at once (`setPlaybackProcessing`) and saved as `equalizer` shortly after (200 ms
/// debounce, as `equalizer.ts` does).
@MainActor
@Observable
final class EqualiserStore {
    private(set) var settings = EqualiserSettings.default
    /// The band being dragged, drawn white.
    private(set) var draggingBand: Int?

    @ObservationIgnored private var saveTask: Task<Void, Never>?
    @ObservationIgnored private var applyTail: Task<Void, Never>?
    /// Hands the settings to Go (`setPlaybackProcessing`); set when the core has started.
    @ObservationIgnored var applier: @MainActor (EqualiserBackendPayload) async throws -> Void = { _ in }
    @ObservationIgnored var errorReporter: (@MainActor (String) -> Void)?
    @ObservationIgnored var saveHandler: (@MainActor (JSONValue) -> Void)?

    /// Loads the saved value and pushes it to the engine (`initEqualizer`).
    func load(saved: JSONValue?) {
        settings = EqualiserSettings(saved: saved)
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

    /// A drag on the curve: live to the engine, saved when the drag ends.
    func drag(band: Int, db: Double) {
        guard settings.bands.indices.contains(band) else { return }
        draggingBand = band
        settings.bands[band] = db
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

    private func scheduleSave() {
        saveTask?.cancel()
        saveTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(200))
            guard !Task.isCancelled, let self else { return }
            self.saveHandler?(self.settings.savedJSON)
        }
    }
}

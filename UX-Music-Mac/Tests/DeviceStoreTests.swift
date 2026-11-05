import Foundation
import Testing
@testable import UX_Music

@MainActor
struct DeviceStoreTests {
    private func output(_ id: String, _ name: String, isDefault: Bool = false) -> OutputDevice {
        OutputDevice(id: id, name: name, isDefault: isDefault, maxChannels: 0)
    }

    @Test func refreshShowsTheOutputsGoListsInItsOrder() async {
        let store = DeviceStore()
        store.listOutputs = { [self.output("o1", "Speakers", isDefault: true), self.output("o2", "DAC")] }
        await store.refresh()
        #expect(store.devices.map(\.id) == ["o1", "o2"])
    }

    @Test func selectingAnOutputAsksGoAndRefreshes() async {
        let store = DeviceStore()
        var chosen: [String] = []
        store.setOutput = { chosen.append($0) }
        store.listOutputs = { [self.output("o2", "DAC")] }
        #expect(await store.select("o2"))
        #expect(chosen == ["o2"])
        #expect(store.devices.map(\.id) == ["o2"])
    }

    @Test func aRefusedSwitchIsReportedAndReturnsFalse() async {
        let store = DeviceStore()
        var reported: [String] = []
        store.errorReporter = { reported.append($0) }
        store.setOutput = { _ in throw ContractFailure(code: "permission_denied", message: "no", retryable: false) }
        #expect(await store.select("o2") == false)
        #expect(reported.count == 1)
    }

    @Test func theSystemDefaultChoiceIsTheOutputGoMarksAsDefault() async {
        let store = DeviceStore()
        var chosen: [String] = []
        store.setOutput = { chosen.append($0) }
        store.listOutputs = { [self.output("o1", "Speakers", isDefault: true), self.output("o2", "DAC")] }
        await store.refresh()
        _ = await store.select(OutputDeviceList.systemDefaultID)
        #expect(chosen == ["o1"])
    }
}

@MainActor
struct EqualiserApplyTests {
    @Test func everyChangeIsHandedToGoAsTheBandGainsAndTheSwitch() async {
        let store = EqualiserStore()
        var applied: [EqualiserBackendPayload] = []
        store.applier = { applied.append($0) }
        store.setActive(true)
        store.applyPreset("Rock")
        await store.settleApplies()
        #expect(applied.last == EqualiserBackendPayload(active: true, preamp: 0, bands: [5, 3, 1, -2, -1, 1, 3, 4, 5, 6]))
    }

    @Test func aRefusedApplyIsReported() async {
        let store = EqualiserStore()
        var reported: [String] = []
        store.errorReporter = { reported.append($0) }
        store.applier = { _ in throw ContractFailure(code: "internal_error", message: "bad", retryable: false) }
        store.setActive(true)
        await store.settleApplies()
        #expect(reported.count == 1)
    }
}

@MainActor
struct EqualiserPreampTests {
    private func store(persisted: EqualiserBackendPayload?) async -> (EqualiserStore, Box) {
        let store = EqualiserStore()
        let box = Box()
        store.applier = { box.applied.append($0) }
        store.persister = { box.saved.append($0) }
        await store.load { persisted ?? EqualiserSettings.default.persistedPayload }
        return (store, box)
    }

    final class Box: @unchecked Sendable {
        var applied: [EqualiserBackendPayload] = []
        var saved: [EqualiserBackendPayload] = []
    }

    private let activeWithPreamp = EqualiserBackendPayload(active: true, preamp: 3, bands: [Double](repeating: 0, count: 10))

    @Test func theContractsEqualiserIsRestoredAndHandedToGoOnLoad() async {
        let (store, box) = await store(persisted: EqualiserBackendPayload(active: true, preamp: 3, bands: [5, 3, 1, -2, -1, 1, 3, 4, 5, 6]))
        await store.settleApplies()
        #expect(store.settings.active)
        #expect(store.settings.preamp == 3)
        #expect(store.settings.bands == [5, 3, 1, -2, -1, 1, 3, 4, 5, 6])
        #expect(box.applied.last == EqualiserBackendPayload(active: true, preamp: 3, bands: [5, 3, 1, -2, -1, 1, 3, 4, 5, 6]))
    }

    @Test func aFailedLoadIsReportedAndLeavesTheDefault() async {
        let store = EqualiserStore()
        var reported: [String] = []
        store.errorReporter = { reported.append($0) }
        await store.load { throw ContractFailure(code: "internal_error", message: "bad", retryable: false) }
        #expect(reported.count == 1)
        #expect(store.settings == .default)
    }

    @Test func everyLaterChangeKeepsThePreampInThePayload() async {
        let (store, box) = await store(persisted: activeWithPreamp)
        store.applyPreset("Rock")
        store.drag(band: 2, db: 4)
        await store.settleApplies()
        #expect(box.applied.last?.preamp == 3)
    }

    @Test func changingThePreampIsAppliedAndPersistedToTheContract() async throws {
        let (store, box) = await store(persisted: activeWithPreamp)
        store.setPreamp(-6.5)
        await store.settleApplies()
        #expect(box.applied.last?.preamp == -6.5)
        try await Task.sleep(for: .milliseconds(400))
        #expect(box.saved.last == EqualiserBackendPayload(active: true, preamp: -6.5, bands: [Double](repeating: 0, count: 10)))
    }

    @Test func aSwitchedOffEqualiserIsPersistedWithItsPreampAndBands() async throws {
        let (store, box) = await store(persisted: activeWithPreamp)
        store.setActive(false)
        try await Task.sleep(for: .milliseconds(400))
        #expect(box.saved.last == EqualiserBackendPayload(active: false, preamp: 3, bands: [Double](repeating: 0, count: 10)))
    }

    @Test func aRefusedPersistIsReported() async throws {
        let (store, _) = await store(persisted: activeWithPreamp)
        var reported: [String] = []
        store.errorReporter = { reported.append($0) }
        store.persister = { _ in throw ContractFailure(code: "precondition_failed", message: "stale", retryable: false) }
        store.setPreamp(1)
        try await Task.sleep(for: .milliseconds(400))
        #expect(reported.count == 1)
    }

    @Test func thePreampStaysWithinTheContractsRange() async {
        let (store, box) = await store(persisted: activeWithPreamp)
        store.setPreamp(40)
        await store.settleApplies()
        #expect(store.settings.preamp == 24)
        #expect(box.applied.last?.preamp == 24)
        store.setPreamp(-40)
        await store.settleApplies()
        #expect(box.applied.last?.preamp == -24)
    }

    @Test func aSwitchedOffEqualiserSendsAFlatZeroButKeepsThePreampForLater() async {
        let (store, box) = await store(persisted: activeWithPreamp)
        store.setActive(false)
        await store.settleApplies()
        #expect(box.applied.last == EqualiserBackendPayload(active: false, preamp: 0, bands: [Double](repeating: 0, count: 10)))
        store.setActive(true)
        await store.settleApplies()
        #expect(box.applied.last?.preamp == 3)
    }
}

@MainActor
struct AudioOutputEventTests {
    @Test func theLegacyAudioEventsNoLongerRefreshTheDeviceList() async {
        let model = AppModel()
        var listed = 0
        model.devices.listOutputs = { listed += 1; return [] }
        await model.handle(CoreEvent(name: "audio-devices-changed", data: Data("null".utf8)))
        await model.handle(CoreEvent(name: "audio-default-device-changed", data: Data("null".utf8)))
        #expect(listed == 0)
    }
}

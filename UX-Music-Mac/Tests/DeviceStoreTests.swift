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

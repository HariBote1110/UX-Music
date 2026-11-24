import Foundation
import Testing
@testable import UX_Music

@MainActor
struct DeviceStoreTests {
    private let system = OutputDevice(id: "hostAudio", name: "System", isDefault: true, maxChannels: 0, kind: .hostAudio)
    private let dac = OutputDevice(id: "hostDevice/USB DAC", name: "USB DAC", isDefault: false, maxChannels: 0, kind: .hostDevice)
    private let speakers = OutputDevice(id: "hostDevice/Speakers", name: "Speakers", isDefault: true, maxChannels: 0, kind: .hostDevice)

    /// A store whose device list and switch are recorded: `chosen` collects every id sent to Go.
    private func recording(listing: [OutputDevice]) -> (DeviceStore, Box) {
        let store = DeviceStore()
        let box = Box()
        store.listOutputs = { box.listed += 1; return listing }
        store.setOutput = { box.chosen.append($0) }
        return (store, box)
    }

    final class Box: @unchecked Sendable {
        var chosen: [String] = []
        var listed = 0
    }

    @Test func refreshShowsTheOutputsGoListsInItsOrder() async {
        let store = DeviceStore()
        store.listOutputs = { [self.system, self.dac] }
        await store.refresh()
        #expect(store.devices.map(\.id) == ["hostAudio", "hostDevice/USB DAC"])
    }

    @Test func selectingAPhysicalDeviceSendsItsOutputIdAndRefreshes() async {
        let (store, box) = recording(listing: [dac])
        #expect(await store.select(dac.id))
        #expect(box.chosen == [dac.id])
        #expect(store.devices.map(\.id) == [dac.id])
    }

    @Test func aRefusedSwitchIsReportedAndReturnsFalse() async {
        let store = DeviceStore()
        var reported: [String] = []
        store.errorReporter = { reported.append($0) }
        store.listOutputs = { [self.dac] }
        store.setOutput = { _ in throw ContractFailure(code: "permission_denied", message: "no", retryable: false) }
        #expect(await store.select(dac.id) == false)
        #expect(reported.count == 1)
    }

    @Test func selectingTheSystemDefaultSendsHostAudioAsItIs() async {
        let (store, box) = recording(listing: [system, speakers])
        await store.refresh()
        _ = await store.select(OutputDeviceList.systemDefaultID)
        #expect(box.chosen == ["hostAudio"])
    }

    @Test func selectingTheCurrentOutputSendsNothing() async {
        let (store, box) = recording(listing: [system, dac])
        store.currentOutputID = { self.dac.id }
        #expect(await store.select(dac.id))
        #expect(box.chosen.isEmpty)
    }

    @Test func selectingAnotherOutputWhileOneIsCurrentSendsIt() async {
        let (store, box) = recording(listing: [system, dac])
        store.currentOutputID = { self.dac.id }
        _ = await store.select(OutputDeviceList.systemDefaultID)
        #expect(box.chosen == ["hostAudio"])
    }

    @Test func anEmptyListNeverSendsAGuessedDefault() async {
        let (store, box) = recording(listing: [])
        #expect(await store.select(OutputDeviceList.systemDefaultID) == false)
        #expect(box.chosen.isEmpty)
        #expect(box.listed == 1) // it refreshed first, found nothing, and stopped
    }

    @Test func anEmptyListIsRefreshedBeforeTheSelectionIsSent() async {
        let store = DeviceStore()
        let box = Box()
        store.listOutputs = { box.listed += 1; return [self.dac] }
        store.setOutput = { box.chosen.append($0) }
        #expect(await store.select(dac.id))
        #expect(box.chosen == [dac.id])
        #expect(box.listed >= 1)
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

/// A one-way gate for tests: `wait` suspends until `open` is called.
private final class SelectionGate: @unchecked Sendable {
    private let lock = NSLock()
    private var isOpen = false
    private var waiters: [CheckedContinuation<Void, Never>] = []

    func wait() async {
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

@MainActor
struct OutputSelectionOrderTests {
    /// F094: choices run one after another, so a slower earlier switch cannot land after a later
    /// choice and leave the output on the device the user picked first.
    @Test func aSlowerEarlierSwitchDoesNotLandAfterALaterChoice() async {
        let model = AppModel()
        let dac = OutputDevice(id: "hostDevice/DAC", name: "DAC", isDefault: false, maxChannels: 0, kind: .hostDevice)
        let speakers = OutputDevice(id: "hostDevice/Speakers", name: "Speakers", isDefault: false, maxChannels: 0, kind: .hostDevice)
        model.devices.listOutputs = { [dac, speakers] }
        let gate = SelectionGate()
        let box = DeviceStoreTestsBox()
        model.devices.setOutput = { id in
            box.entered += 1
            if box.entered == 1 { await gate.wait() }
            box.chosen.append(id)
        }
        model.selectOutputDevice(dac.id)
        for _ in 0..<400 where box.entered == 0 { try? await Task.sleep(for: .milliseconds(2)) }
        #expect(box.entered == 1)
        model.selectOutputDevice(speakers.id)
        try? await Task.sleep(for: .milliseconds(50))
        gate.open()
        await model.deviceSelectTask?.value
        #expect(box.chosen == [dac.id, speakers.id])
    }
}

private final class DeviceStoreTestsBox: @unchecked Sendable {
    var chosen: [String] = []
    var saved: [EqualiserBackendPayload] = []
    var entered = 0
}

@MainActor
struct EqualiserDragTests {
    /// F103: a dragged gain is held to the band range, like the preamp is clamped; a non-finite one
    /// becomes 0, as in the payloads.
    @Test func draggingClampsTheGainToTheBandRange() {
        let store = EqualiserStore()
        store.drag(band: 0, db: 99)
        #expect(store.settings.bands[0] == EqualiserMaths.maxDB)
        store.drag(band: 0, db: -99)
        #expect(store.settings.bands[0] == EqualiserMaths.minDB)
        store.drag(band: 0, db: .nan)
        #expect(store.settings.bands[0] == 0)
        store.drag(band: 0, db: 5)
        #expect(store.settings.bands[0] == 5)
    }

    /// F102: a save already inside the persister is not overtaken by the next one; the payloads land
    /// in the order they were scheduled, so the latest settings are what survives.
    @Test func anInFlightSaveCannotLandAfterANewerOne() async {
        let store = EqualiserStore()
        let box = DeviceStoreTestsBox()
        store.persister = { payload in
            if box.entered == 0 {
                box.entered += 1
                try? await Task.sleep(for: .milliseconds(600))
            }
            box.saved.append(payload)
        }
        store.setPreamp(1)
        for _ in 0..<400 where box.entered == 0 { try? await Task.sleep(for: .milliseconds(2)) }
        #expect(box.entered == 1)
        store.setPreamp(2)
        await store.settleSaves()
        #expect(box.saved.map(\.preamp) == [1, 2])
    }
}

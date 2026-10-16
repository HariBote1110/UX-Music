import Foundation
import Testing
@testable import UX_Music

struct OutputDevicesTests {
    private let speakers = OutputDevice(id: "1", name: "MacBook Proのスピーカー", isDefault: true, maxChannels: 2)
    private let dac = OutputDevice(id: "2", name: "USB DAC", isDefault: false, maxChannels: 2)
    private let hdmi = OutputDevice(id: "3", name: "HDMI", isDefault: false, maxChannels: 8)

    @Test func theSystemDefaultComesFirstAndTheOSDefaultGetsAStar() {
        let entries = OutputDeviceList.entries(devices: [speakers, dac], hiddenIDs: [], activeID: "default")
        #expect(entries.map(\.title) == ["システムデフォルト", "MacBook Proのスピーカー ★", "USB DAC"])
        #expect(entries.map(\.id) == ["default", "1", "2"])
        #expect(entries.map(\.canHide) == [false, true, true])
    }

    @Test func exactlyTheActiveEntryIsMarked() {
        let onDefault = OutputDeviceList.entries(devices: [speakers, dac], hiddenIDs: [], activeID: "default")
        #expect(onDefault.map(\.isActive) == [true, false, false])
        let onDAC = OutputDeviceList.entries(devices: [speakers, dac], hiddenIDs: [], activeID: "2")
        #expect(onDAC.map(\.isActive) == [false, false, true])
    }

    @Test func hiddenDevicesAreLeftOutButTheSystemDefaultIsNeverHidden() {
        let entries = OutputDeviceList.entries(devices: [speakers, dac, hdmi], hiddenIDs: ["2", "default"], activeID: "default")
        #expect(entries.map(\.id) == ["default", "1", "3"])
    }

    @Test func noDevicesStillOffersTheSystemDefault() {
        #expect(OutputDeviceList.entries(devices: [], hiddenIDs: [], activeID: "default").map(\.id) == ["default"])
    }

    @Test func theActiveDeviceIsTheSavedOneOnlyWhileGoReportsTheSameDevice() {
        let devices = [speakers, dac]
        #expect(OutputDeviceList.activeID(saved: nil, currentName: "", devices: devices) == "default")
        #expect(OutputDeviceList.activeID(saved: "default", currentName: "USB DAC", devices: devices) == "default")
        #expect(OutputDeviceList.activeID(saved: "2", currentName: "USB DAC", devices: devices) == "2")
        // Saved a device earlier, but Go started on the default output (it does not restore the choice).
        #expect(OutputDeviceList.activeID(saved: "2", currentName: "", devices: devices) == "default")
        // The index changed since it was saved; Go's own device name wins.
        #expect(OutputDeviceList.activeID(saved: "7", currentName: "USB DAC", devices: devices) == "2")
        #expect(OutputDeviceList.activeID(saved: "9", currentName: "Gone", devices: devices) == "default")
    }

    @Test func rightClickHidingAppendsOnce() {
        #expect(OutputDeviceList.hiding("2", in: []) == ["2"])
        #expect(OutputDeviceList.hiding("3", in: ["2"]) == ["2", "3"])
        #expect(OutputDeviceList.hiding("2", in: ["2"]) == ["2"])
    }

    @Test func theManagementListShowsEveryDeviceCheckedUnlessHidden() {
        let nameless = OutputDevice(id: "4", name: "", isDefault: false, maxChannels: 2)
        let rows = OutputDeviceList.managementRows(devices: [speakers, dac, nameless], hiddenIDs: ["2"])
        #expect(rows.map(\.isVisible) == [true, false, true])
        #expect(rows.map(\.title) == ["MacBook Proのスピーカー", "USB DAC", "スピーカー 3"])
    }

    @Test func uncheckingInTheListSavesTheUncheckedDevicesAmongThoseListed() {
        let devices = [speakers, dac, hdmi]
        #expect(OutputDeviceList.hiddenIDs(settingVisible: false, id: "2", devices: devices, currentHidden: []) == ["2"])
        #expect(OutputDeviceList.hiddenIDs(settingVisible: false, id: "3", devices: devices, currentHidden: ["2"]) == ["2", "3"])
        #expect(OutputDeviceList.hiddenIDs(settingVisible: true, id: "2", devices: devices, currentHidden: ["2", "3"]) == ["3"])
        // A hidden id of a device that is not plugged in any more is dropped, as the web list does.
        #expect(OutputDeviceList.hiddenIDs(settingVisible: false, id: "1", devices: devices, currentHidden: ["99"]) == ["1"])
    }
}

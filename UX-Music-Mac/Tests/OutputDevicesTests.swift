import Foundation
import Testing
@testable import UX_Music

struct OutputDevicesTests {
    private let system = OutputDevice(id: "hostAudio", name: "System", isDefault: true, maxChannels: 0, kind: .hostAudio)
    private let speakers = OutputDevice(id: "hostDevice/MacBook Proのスピーカー", name: "MacBook Proのスピーカー", isDefault: true, maxChannels: 2, kind: .hostDevice)
    private let dac = OutputDevice(id: "hostDevice/USB DAC", name: "USB DAC", isDefault: false, maxChannels: 2, kind: .hostDevice)
    private let receiver = OutputDevice(id: "receiver/r1", name: "Living room", isDefault: false, maxChannels: 0, kind: .receiver)

    @Test func theSystemDefaultComesFirstThenPhysicalDevicesThenReceivers() {
        // The popup groups them as the system default, host devices, then receivers; within a group Go's order stands.
        let entries = OutputDeviceList.entries(devices: [receiver, dac, system, speakers], hiddenIDs: [], activeID: "hostAudio")
        #expect(entries.map(\.id) == ["hostAudio", dac.id, speakers.id, receiver.id])
        #expect(entries.map(\.title) == ["システムデフォルト", "USB DAC", "MacBook Proのスピーカー ★", "Living room"])
        #expect(entries.map(\.canHide) == [false, true, true, true])
    }

    @Test func exactlyTheActiveEntryIsMarked() {
        let entries = [system, speakers, dac, receiver]
        #expect(OutputDeviceList.entries(devices: entries, hiddenIDs: [], activeID: "hostAudio").map(\.isActive) == [true, false, false, false])
        #expect(OutputDeviceList.entries(devices: entries, hiddenIDs: [], activeID: dac.id).map(\.isActive) == [false, false, true, false])
        #expect(OutputDeviceList.entries(devices: entries, hiddenIDs: [], activeID: receiver.id).map(\.isActive) == [false, false, false, true])
    }

    @Test func hiddenDevicesAreLeftOutButTheSystemDefaultIsNeverHidden() {
        let entries = OutputDeviceList.entries(devices: [system, speakers, dac, receiver], hiddenIDs: [dac.id, "hostAudio"], activeID: "hostAudio")
        #expect(entries.map(\.id) == ["hostAudio", speakers.id, receiver.id])
    }

    @Test func noDevicesStillOffersTheSystemDefault() {
        #expect(OutputDeviceList.entries(devices: [], hiddenIDs: [], activeID: "hostAudio").map(\.id) == ["hostAudio"])
    }

    @Test func theActiveEntryIsTheSessionsOutputWhileGoStillListsIt() {
        let devices = [system, speakers, dac, receiver]
        #expect(OutputDeviceList.activeID(current: nil, devices: devices) == "hostAudio")
        #expect(OutputDeviceList.activeID(current: "hostAudio", devices: devices) == "hostAudio")
        #expect(OutputDeviceList.activeID(current: dac.id, devices: devices) == dac.id)
        #expect(OutputDeviceList.activeID(current: receiver.id, devices: devices) == receiver.id)
        // The session's output is not in Go's list (a device that went away): the system default is marked.
        #expect(OutputDeviceList.activeID(current: "hostDevice/Gone", devices: devices) == "hostAudio")
    }

    @Test func rightClickHidingAppendsOnceAndNeverHidesTheSystemDefault() {
        #expect(OutputDeviceList.hiding(dac.id, in: []) == [dac.id])
        #expect(OutputDeviceList.hiding(receiver.id, in: [dac.id]) == [dac.id, receiver.id])
        #expect(OutputDeviceList.hiding(dac.id, in: [dac.id]) == [dac.id])
        #expect(OutputDeviceList.hiding("hostAudio", in: []) == [])
    }

    @Test func theManagementListShowsEveryPhysicalDeviceCheckedUnlessHidden() {
        let nameless = OutputDevice(id: "hostDevice/", name: "", isDefault: false, maxChannels: 2, kind: .hostDevice)
        let rows = OutputDeviceList.managementRows(devices: [system, speakers, dac, receiver, nameless], hiddenIDs: [dac.id])
        #expect(rows.map(\.id) == [speakers.id, dac.id, receiver.id, nameless.id])
        #expect(rows.map(\.isVisible) == [true, false, true, true])
        #expect(rows.map(\.title) == ["MacBook Proのスピーカー", "USB DAC", "Living room", "スピーカー 4"])
    }

    @Test func uncheckingInTheListSavesTheUncheckedDevicesAmongThoseListed() {
        let devices = [system, speakers, dac, receiver]
        #expect(OutputDeviceList.hiddenIDs(settingVisible: false, id: dac.id, devices: devices, currentHidden: []) == [dac.id])
        #expect(OutputDeviceList.hiddenIDs(settingVisible: false, id: receiver.id, devices: devices, currentHidden: [dac.id]) == [dac.id, receiver.id])
        #expect(OutputDeviceList.hiddenIDs(settingVisible: true, id: dac.id, devices: devices, currentHidden: [dac.id, receiver.id]) == [receiver.id])
        // A hidden id of a device that is not plugged in any more is dropped, as the web list does.
        #expect(OutputDeviceList.hiddenIDs(settingVisible: false, id: speakers.id, devices: devices, currentHidden: ["hostDevice/Gone"]) == [speakers.id])
    }

    @Test func theSystemDefaultCanNeverBeHiddenFromTheSettingsList() {
        let devices = [system, speakers, dac]
        #expect(OutputDeviceList.hiddenIDs(settingVisible: false, id: "hostAudio", devices: devices, currentHidden: []) == [])
        #expect(OutputDeviceList.hiddenIDs(settingVisible: true, id: "hostAudio", devices: devices, currentHidden: ["hostAudio", dac.id]) == [dac.id])
    }
}

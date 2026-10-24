import Foundation
import Testing
@testable import UX_Music

struct SidecarMenuTests {
    private func device(_ id: String, _ name: String = "", online: Bool = true) -> PairedRemoteDevice {
        PairedRemoteDevice(deviceId: id, displayName: name, lastSeenAt: "", online: online)
    }

    @Test func withoutPairedDevicesOnlyTheLocalFullscreenIsOffered() {
        let items = SidecarMenu.items(devices: [], currentTarget: "")
        #expect(items == [SidecarMenuItem(label: "このMacでフルスクリーン", action: .openFullscreen)])
    }

    @Test func pairedDevicesAreListedInASubmenu() throws {
        let items = SidecarMenu.items(devices: [device("a", "iPad"), device("b", "iPhone", online: false)], currentTarget: "")
        #expect(items.count == 2)
        #expect(items[0].label == "このMacでフルスクリーン")
        #expect(items[1].label == "サイドカーに表示")
        #expect(items[1].action == nil)
        let sub = try #require(items[1].submenu)
        #expect(sub.map(\.label) == ["iPad", "iPhone (未接続)"])
        #expect(sub.map(\.enabled) == [true, false])
        #expect(sub.map(\.checked) == [false, false])
        #expect(sub.map(\.action) == [.setTarget("a"), .setTarget("b")])
    }

    @Test func theCurrentTargetIsCheckedAndChoosingItAgainClearsIt() throws {
        let sub = try #require(SidecarMenu.items(devices: [device("a", "iPad"), device("b", "iPhone")], currentTarget: "a")[1].submenu)
        #expect(sub.map(\.checked) == [true, false])
        #expect(sub[0].action == .setTarget(""))
        #expect(sub[1].action == .setTarget("b"))
    }

    @Test func anEmptyTargetChecksNothingEvenForABlankId() throws {
        let sub = try #require(SidecarMenu.items(devices: [device("", "odd")], currentTarget: "")[1].submenu)
        #expect(sub[0].checked == false)
    }

    @Test func labelsPreferTheNameThenAShortenedId() {
        #expect(SidecarMenu.label(for: device("abc", "  Kitchen iPad  ")) == "Kitchen iPad")
        #expect(SidecarMenu.label(for: device("abc", "   ")) == "abc")
        #expect(SidecarMenu.label(for: device("0123456789abcdef", "")) == "0123456789abcdef")
        #expect(SidecarMenu.label(for: device("0123456789abcdefXYZ", "")) == "0123456789abcde…")
        #expect(SidecarMenu.truncateDeviceID("short") == "short")
    }

    @Test func pairedDevicesDecodeFromGoJSON() throws {
        let data = Data(#"[{"deviceId":"a","displayName":"iPad","lastSeenAt":"2026-10-24T01:00:00Z","online":true},{"deviceId":"b","displayName":"","lastSeenAt":"","online":false}]"#.utf8)
        let devices = try JSONDecoder().decode([PairedRemoteDevice].self, from: data)
        #expect(devices.map(\.deviceId) == ["a", "b"])
        #expect(devices[0].online)
        #expect(!devices[1].online)
    }
}

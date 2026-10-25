import Foundation
import Testing
@testable import UX_Music

/// What the app tells the user when another process already holds the data directory's instance lock.
struct InstanceLockConflictTests {
    private func holder(app: String, mode: String, pid: Int = 4242) -> String {
        #"{"app":"\#(app)","mode":"\#(mode)","pid":\#(pid),"startedAt":"2026-10-25T09:00:00Z"}"#
    }

    @Test func aRunningWailsGUIIsNamedAndMustBeQuitFirst() {
        let resolution = InstanceLockConflict.resolve(holderJSON: holder(app: "wails", mode: "gui"))
        #expect(resolution == .alert(
            title: "UX-Music（Wails 版）が起動中です",
            message: "同じライブラリを使うため、同時には開けません。UX-Music を終了してから、もう一度開いてください。"))
    }

    @Test func aWailsServerIsNamedAsServerMode() {
        for mode in ["serve", "headless"] {
            let resolution = InstanceLockConflict.resolve(holderJSON: holder(app: "wails", mode: mode))
            #expect(resolution == .alert(
                title: "UX-Music のサーバーモード（--serve）が起動中です",
                message: "同じライブラリを使うため、同時には開けません。サーバーモードを停止してから、もう一度開いてください。"))
        }
    }

    @Test func anotherNativeGUIIsActivatedInsteadOfAlerting() {
        let resolution = InstanceLockConflict.resolve(holderJSON: holder(app: "native", mode: "gui", pid: 777))
        #expect(resolution == .activateRunningInstance(pid: 777))
    }

    @Test func aNativeServerHasNoWindowToActivateSoItAlerts() {
        for mode in ["serve", "headless"] {
            let resolution = InstanceLockConflict.resolve(holderJSON: holder(app: "native", mode: mode))
            #expect(resolution == .alert(
                title: "UX Music Native のサーバーモード（--serve）が起動中です",
                message: "同じライブラリを使うため、同時には開けません。サーバーモードを停止してから、もう一度開いてください。"))
        }
    }

    @Test func aMissingOrUnreadableHolderGetsAGenericMessage() {
        let generic = InstanceLockConflict.Resolution.alert(
            title: "UX Music Native を開けません",
            message: "同じライブラリを別の UX Music が使っています。起動中の UX Music を終了してから、もう一度開いてください。")
        #expect(InstanceLockConflict.resolve(holderJSON: nil) == generic)
        #expect(InstanceLockConflict.resolve(holderJSON: "") == generic)
        #expect(InstanceLockConflict.resolve(holderJSON: "not json") == generic)
        #expect(InstanceLockConflict.resolve(holderJSON: #"{"app":"other","mode":"gui","pid":1}"#) == generic)
    }

    @Test func theHolderRecordDecodesWithoutOptionalFields() {
        let resolution = InstanceLockConflict.resolve(holderJSON: #"{"app":"native","mode":"gui","pid":9}"#)
        #expect(resolution == .activateRunningInstance(pid: 9))
    }
}

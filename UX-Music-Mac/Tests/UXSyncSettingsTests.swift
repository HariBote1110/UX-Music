import Foundation
import Testing
@testable import UX_Music

struct UXSyncStorageSettingsTests {
    @Test func theMinimumFreeSpaceIsClampedAndRoundedToATenth() {
        #expect(UXSyncSettings.normaliseMinFreeSpaceGB(5) == 5)
        #expect(UXSyncSettings.normaliseMinFreeSpaceGB(2.26) == 2.3)
        #expect(UXSyncSettings.normaliseMinFreeSpaceGB(5000) == 1024)
        #expect(UXSyncSettings.normaliseMinFreeSpaceGB(-1) == 0)
        #expect(UXSyncSettings.normaliseMinFreeSpaceGB(.nan) == 0)
        #expect(UXSyncSettings.normaliseMinFreeSpaceGB("7.5") == 7.5)
        #expect(UXSyncSettings.normaliseMinFreeSpaceGB(" 3 ") == 3)
        #expect(UXSyncSettings.normaliseMinFreeSpaceGB("abc") == 0)
        #expect(UXSyncSettings.normaliseMinFreeSpaceGB("") == 0)
    }

    @Test func theSafetyStatusSaysWhetherSyncStopsOnLowSpace() {
        #expect(UXSyncSettings.freeSpaceSafetyStatus(5) == "空き容量が 5 GB 未満の場合は同期を停止します。")
        #expect(UXSyncSettings.freeSpaceSafetyStatus(2.5) == "空き容量が 2.5 GB 未満の場合は同期を停止します。")
        #expect(UXSyncSettings.freeSpaceSafetyStatus(0) == "空き容量による同期停止は無効です。")
    }

    @Test func theChoicesHaveTheirLabelsAndRawValues() {
        #expect(UXSyncSettings.CachePolicy.allCases.map(\.label) == ["全曲ミラー", "最近再生＋キュー先読み"])
        #expect(UXSyncSettings.PreferredFormat.allCases.map(\.label) == ["原本", "MP3 320kbps"])
        #expect(UXSyncSettings.EncodingMode.allCases.map(\.label) == ["原本のまま", "MP3 320kbps"])
        #expect(UXSyncSettings.EncodingMode.allCases.map(\.rawValue) == ["original", "mp3_320"])
    }
}

struct UXSyncMessageTests {
    @Test func theLANStatusViewFollowsTheBindResult() {
        #expect(UXSyncSettings.describe(nil) == .init(kind: .none, addressText: "", message: "", detail: ""))
        let quiet = UXSyncSettings.describe(LANServerStatus(listening: true, port: 8765, preferredPort: 8765, hopped: false, error: "", address: "http://h:8765"))
        #expect(quiet == .init(kind: .quiet, addressText: "http://h:8765", message: "", detail: ""))
        let hopped = UXSyncSettings.describe(LANServerStatus(listening: true, port: 8767, preferredPort: 8765, hopped: true, error: "", address: "http://h:8767"))
        #expect(hopped.kind == .info)
        #expect(hopped.message == "ポート 8765 は他のアプリが使用中のため、8767 で待ち受けています。ペア済みの端末は自動で再接続します。")
        let down = UXSyncSettings.describe(LANServerStatus(listening: false, port: 0, preferredPort: 8765, hopped: false, error: "bind: in use", address: ""))
        #expect(down.kind == .error)
        #expect(down.message.contains("ポート 8765〜8774 がすべて使用中"))
        #expect(down.detail == "bind: in use")
    }
}

import Foundation
import Testing
@testable import UX_Music

private func peer(_ id: String = "p", name: String = "P", host: String? = nil, hosts: [String] = [], port: Int? = nil,
                  roles: [String] = [], base: String? = nil, paired: Bool = false) -> SyncPeer {
    SyncPeer(deviceId: id, displayName: name, host: host, hosts: hosts, port: port, roles: roles, reachableBaseUrl: base, paired: paired)
}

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

    @Test func cachePolicyAndPreferredFormatFallBackToTheirDefaults() {
        #expect(UXSyncSettings.CachePolicy(raw: "selective") == .selective)
        #expect(UXSyncSettings.CachePolicy(raw: "mirror") == .mirror)
        #expect(UXSyncSettings.CachePolicy(raw: "other") == .mirror)
        #expect(UXSyncSettings.CachePolicy(raw: nil) == .mirror)
        #expect(UXSyncSettings.PreferredFormat(raw: "mp3_320") == .mp3_320)
        #expect(UXSyncSettings.PreferredFormat(raw: "flac") == .original)
        #expect(UXSyncSettings.CachePolicy.allCases.map(\.label) == ["全曲ミラー", "最近再生＋キュー先読み"])
        #expect(UXSyncSettings.PreferredFormat.allCases.map(\.label) == ["原本", "MP3 320kbps"])
        #expect(UXSyncSettings.EncodingMode.allCases.map(\.label) == ["原本のまま", "MP3 320kbps"])
        #expect(UXSyncSettings.EncodingMode.allCases.map(\.rawValue) == ["original", "mp3_320"])
    }

    @Test func theStoragePatchUsesTheGoSettingKeys() {
        let patch = UXSyncSettings.storagePatch(minFreeSpaceGB: 2.26, cachePolicy: .selective, preferredFormat: .mp3_320)
        #expect(patch == ["syncMinFreeSpaceGB": .number(2.3), "syncCachePolicy": .string("selective"), "syncPreferredFormat": .string("mp3_320")])
    }

    @Test func savedStorageSettingsAreReadWithTheWebDefaults() {
        let defaults = UXSyncSettings.StorageSettings(saved: [:])
        #expect(defaults == .init(minFreeSpaceGB: 5, cachePolicy: .mirror, preferredFormat: .original))
        let saved = UXSyncSettings.StorageSettings(saved: ["syncMinFreeSpaceGB": .number(12), "syncCachePolicy": .string("selective"), "syncPreferredFormat": .string("mp3_320")])
        #expect(saved == .init(minFreeSpaceGB: 12, cachePolicy: .selective, preferredFormat: .mp3_320))
        #expect(UXSyncSettings.StorageSettings(saved: ["syncMinFreeSpaceGB": .number(0)]).minFreeSpaceGB == 0) // an explicit 0 is kept
    }
}

struct UXSyncPeerLogicTests {
    @Test func mergingAddsDeviceDataToPeersAndAppendsUnseenDevices() {
        let peers = [peer("a", name: "A", host: "10.0.0.2", hosts: ["10.0.0.2"], port: 8765, base: "http://10.0.0.2:8765")]
        let devices = [
            SyncDevice(deviceId: "a", displayName: "Alias", baseUrl: "http://10.0.0.9:9", roles: ["mobile"], paired: true),
            SyncDevice(deviceId: "z", displayName: "Z", baseUrl: "http://10.0.0.7:8000", roles: ["desktop"], paired: false),
            SyncDevice(deviceId: "y", displayName: "Y", baseUrl: nil, roles: [], paired: true)
        ]
        let merged = UXSyncSettings.mergePeers(peers, with: devices)
        #expect(merged.map(\.deviceId) == ["a", "z", "y"])
        #expect(merged[0].displayName == "Alias") // the saved name wins
        #expect(merged[0].reachableBaseUrl == "http://10.0.0.2:8765") // a live endpoint beats the saved one
        #expect(merged[0].hosts == ["10.0.0.2", "10.0.0.9"])
        #expect(merged[0].roles == ["mobile"]) // empty peer roles take the device's
        #expect(merged[0].paired)
        #expect(merged[1].host == "10.0.0.7")
        #expect(merged[1].port == 8000)
        #expect(merged[1].reachableBaseUrl == "http://10.0.0.7:8000")
        #expect(merged[2].hosts == [])
        #expect(merged[2].paired)
    }

    @Test func aLivePeerKeepsItsOwnRolesAndPortWhenTheDeviceHasOthers() {
        let merged = UXSyncSettings.mergePeers([peer("a", port: 1, roles: ["desktop"])],
                                               with: [SyncDevice(deviceId: "a", displayName: "", baseUrl: "http://h:2", roles: ["mobile"], paired: false)])
        #expect(merged[0].roles == ["desktop"])
        #expect(merged[0].port == 1)
        #expect(merged[0].displayName == "P") // a blank saved name does not erase the peer's
        #expect(!merged[0].paired)
    }

    @Test func theConnectionLabelFollowsPairingAndReachability() {
        #expect(UXSyncSettings.connectionLabel(peer(paired: true)) == "ペアリング済み")
        #expect(UXSyncSettings.connectionLabel(peer(base: "http://h:1")) == "接続候補")
        #expect(UXSyncSettings.connectionLabel(peer()) == "未確認")
    }

    @Test func theEndpointPrefersTheReachableURLThenHostAndPort() {
        #expect(UXSyncSettings.endpoint(peer(host: "h", port: 1, base: "http://x:9")) == "http://x:9")
        #expect(UXSyncSettings.endpoint(peer(host: "h", port: 1)) == "http://h:1")
        #expect(UXSyncSettings.endpoint(peer(hosts: ["fe80::1"], port: 8765)) == "http://[fe80::1]:8765")
        #expect(UXSyncSettings.endpoint(peer(host: "h")) == "未確認")
        #expect(UXSyncSettings.pairingBaseURL(peer()) == "")
        #expect(UXSyncSettings.pairingBaseURL(peer(base: "http://x:9")) == "http://x:9")
    }

    @Test func rolesAreJoinedOrReportedMissing() {
        #expect(UXSyncSettings.roles(peer(roles: ["desktop", "mobile"])) == "desktop / mobile")
        #expect(UXSyncSettings.roles(peer()) == "役割未取得")
    }

    @Test func manualAddressesBecomeBaseURLs() {
        #expect(UXSyncSettings.manualBaseURL(host: "192.168.0.143", port: nil) == "http://192.168.0.143:8765")
        #expect(UXSyncSettings.manualBaseURL(host: " 192.168.0.143 ", port: "9000") == "http://192.168.0.143:9000")
        #expect(UXSyncSettings.manualBaseURL(host: "192.168.0.143:7000", port: "9000") == "http://192.168.0.143:7000") // the host's own port wins
        #expect(UXSyncSettings.manualBaseURL(host: "fe80::1", port: "8765") == "http://[fe80::1]:8765")
        #expect(UXSyncSettings.manualBaseURL(host: "https://mac.local:8765/", port: nil) == "https://mac.local:8765")
        #expect(UXSyncSettings.manualBaseURL(host: "mac.local", port: "") == "http://mac.local:8765")
    }

    @Test func invalidManualAddressesAreRejected() {
        #expect(UXSyncSettings.manualBaseURL(host: "", port: "8765") == nil)
        #expect(UXSyncSettings.manualBaseURL(host: "   ", port: nil) == nil)
        #expect(UXSyncSettings.manualBaseURL(host: "h", port: "0") == nil)
        #expect(UXSyncSettings.manualBaseURL(host: "h", port: "65536") == nil)
        #expect(UXSyncSettings.manualBaseURL(host: "h", port: "80a") == nil)
        #expect(UXSyncSettings.manualBaseURL(host: "h\u{7}x", port: nil) == nil)
        #expect(UXSyncSettings.manualBaseURL(host: "http://", port: nil) == nil)
    }

    @Test func aManualPeerCarriesTheTypedHostAsItsName() {
        let manual = UXSyncSettings.manualPeer(baseUrl: "http://192.168.0.143:9000", rawHost: "192.168.0.143")
        #expect(manual.deviceId == "manual:http://192.168.0.143:9000")
        #expect(manual.displayName == "192.168.0.143")
        #expect(manual.port == 9000)
        #expect(manual.hosts == ["192.168.0.143"])
        #expect(manual.reachableBaseUrl == "http://192.168.0.143:9000")
        #expect(!manual.paired)
    }

    @Test func startingAManualPairingAsksGoForTheCode() async throws {
        let started = jsonValue(#"{"baseUrl":"http://h:8765","sessionId":"s","localDeviceId":"l","remoteDeviceId":"r","remoteDisplayName":"R","code":"123456","expiresAt":""}"#)
        let asked = AskedURLs()
        let result = try await UXSyncSettings.startManualPairing(host: "h", port: nil) { url in await asked.add(url); return started }
        #expect(result?.started.code == "123456")
        #expect(result?.peer.reachableBaseUrl == "http://h:8765")
        #expect(await asked.urls == ["http://h:8765"])
        let none = try await UXSyncSettings.startManualPairing(host: "", port: nil) { _ in started }
        #expect(none == nil) // blank input never reaches Go
        await #expect(throws: UXSyncError.self) { _ = try await UXSyncSettings.startManualPairing(host: "h", port: nil) { _ in .null } }
    }

    @Test func theTransferPeerListHoldsOnlyReachablePeers() {
        let options = UXSyncSettings.transferPeerOptions(peers: [
            peer("a", name: "A", base: "http://a:1", paired: true), peer("b", name: "B"), peer("c", name: "C", host: "c", port: 2)
        ])
        #expect(options.map(\.value) == ["http://a:1", "http://c:2"])
        #expect(options.map(\.label) == ["A (ペアリング済み) - http://a:1", "C - http://c:2"])
    }

    @Test func theTransferSelectionKeepsTheChoiceOrTakesTheOnlyPeer() {
        let one = [UXSyncSettings.TransferPeerOption(value: "u1", label: "1")]
        let two = one + [UXSyncSettings.TransferPeerOption(value: "u2", label: "2")]
        #expect(UXSyncSettings.resolveTransferSelection(previous: "u2", options: two) == "u2")
        #expect(UXSyncSettings.resolveTransferSelection(previous: "gone", options: two) == "")
        #expect(UXSyncSettings.resolveTransferSelection(previous: "", options: one) == "u1")
        #expect(UXSyncSettings.resolveTransferSelection(previous: "", options: two) == "")
        #expect(UXSyncSettings.resolveTransferSelection(previous: "u1", options: []) == "")
        #expect(UXSyncSettings.transferPlaceholder(hasPeersOrDevices: true) == "同期元を選択")
        #expect(UXSyncSettings.transferPlaceholder(hasPeersOrDevices: false) == "検出済み端末なし")
    }
}

private actor AskedURLs {
    private(set) var urls: [String] = []
    func add(_ url: String) { urls.append(url) }
}

struct UXSyncMessageTests {
    @Test func theTransferActionsNeedASelectedPeer() {
        #expect(UXSyncSettings.pullActionState(selectedBaseURL: "") == .init(canRun: false, status: "同期元端末を選択してください"))
        #expect(UXSyncSettings.pullActionState(selectedBaseURL: "http://h:1") == .init(canRun: true, status: "待機中"))
        #expect(UXSyncSettings.pushActionState(selectedBaseURL: "") == .init(canRun: false, status: "転送先端末を選択してください"))
        #expect(UXSyncSettings.pushActionState(selectedBaseURL: "u") == .init(canRun: true, status: "待機中"))
    }

    @Test func resultSummariesNameTheDeviceAndCountTracks() throws {
        let pull = try #require(UXSync.pullResult(from: jsonValue(#"{"remoteDeviceId":"r","remoteDisplayName":"iPhone","downloaded":3,"skipped":1,"failed":2}"#)))
        #expect(UXSyncSettings.pullSummary(pull) == "iPhone: 取得 3曲 / 既存 1曲 / 失敗 2曲")
        let push = try #require(UXSync.pushResult(from: jsonValue(#"{"remoteDeviceId":"r","transferred":4,"skipped":0,"failed":1}"#)))
        #expect(UXSyncSettings.pushSummary(push) == "r: 転送 4曲 / 既存 0曲 / 失敗 1曲") // the id stands in for a missing name
    }

    @Test func theResultLogShowsTheFirstImportedPathAndTheErrors() throws {
        let both = try #require(UXSync.pullResult(from: jsonValue(#"{"remoteDeviceId":"r","importedPaths":["/a","/b"],"errors":["e1","e2"]}"#)))
        #expect(UXSyncSettings.resultLog(importedPaths: both.importedPaths, errors: both.errors) == "/a\ne1\ne2")
        #expect(UXSyncSettings.resultLog(importedPaths: [], errors: ["e1"]) == "\ne1") // the web prints the error list after a newline
        #expect(UXSyncSettings.resultLog(importedPaths: ["/a"], errors: []) == "/a")
        #expect(UXSyncSettings.resultLog(importedPaths: [], errors: []) == "")
    }

    @Test func theAutoResultToastSaysWhatMoved() {
        func note(_ result: SyncAutoResult) -> String { UXSyncSettings.autoResultNotification(result) }
        let moved = SyncAutoResult(checkedDevices: 1, syncedDevices: 1, failedDevices: 0, pushedPlayEvents: 2, syncedArtwork: 3, pulledTracks: 4, skippedTracks: 5, paused: false, pauseReason: "")
        #expect(note(moved) == "UX Sync: 接続できたため同期しました（取得 4曲 / 既存 5曲 / 再生回数 2件 / ジャケット 3件）")
        let quiet = SyncAutoResult(checkedDevices: 3, syncedDevices: 3, failedDevices: 0, pushedPlayEvents: 0, syncedArtwork: 0, pulledTracks: 0, skippedTracks: 9, paused: false, pauseReason: "")
        #expect(note(quiet) == "") // skipped tracks alone never raise a toast
        #expect(note(SyncAutoResult(checkedDevices: 0, syncedDevices: 0, failedDevices: 0, pushedPlayEvents: 1, syncedArtwork: 0, pulledTracks: 0, skippedTracks: 0, paused: false, pauseReason: "")) == "")
        let lowSpace = SyncAutoResult(checkedDevices: 0, syncedDevices: 0, failedDevices: 0, pushedPlayEvents: 0, syncedArtwork: 0, pulledTracks: 0, skippedTracks: 0, paused: true, pauseReason: "free-space-below-limit")
        #expect(note(lowSpace) == "UX Sync: 空き容量が少ないため同期を停止しました。")
        let other = SyncAutoResult(checkedDevices: 0, syncedDevices: 0, failedDevices: 0, pushedPlayEvents: 0, syncedArtwork: 0, pulledTracks: 0, skippedTracks: 0, paused: true, pauseReason: "x")
        #expect(note(other) == "UX Sync: 自動同期を停止しました。")
    }

    @Test func theProgressSummaryNamesTheStageFileCountAndSpeed() throws {
        func progress(_ literal: String) throws -> SyncTransferProgress { try #require(UXSync.transferProgress(from: jsonValue(literal))) }
        let full = try progress(#"{"direction":"pull","stage":"downloading","fileName":"a.flac","current":2,"total":5,"bytesPerSecond":2621440,"encodingMode":"mp3_320"}"#)
        #expect(UXSyncSettings.transferProgressSummary(full) == "取得中: a.flac (2 / 5) - 2.5 MB/s - MP3 320kbps")
        let slow = try progress(#"{"direction":"push","stage":"uploading","title":"T","bytesPerSecond":1536}"#)
        #expect(UXSyncSettings.transferProgressSummary(slow) == "転送中: T - 1.5 KB/s")
        let bare = try progress(#"{"direction":"pull","stage":"preparing"}"#)
        #expect(UXSyncSettings.transferProgressSummary(bare) == "取得準備中: 音源")
        #expect(UXSyncSettings.transferProgressSummary(try progress(#"{"direction":"push","stage":"zzz"}"#)) == "転送準備中: 音源")
        for (stage, label) in [("transcoding", "変換中"), ("done", "完了"), ("skipped", "既存"), ("failed", "失敗")] {
            #expect(UXSyncSettings.transferProgressSummary(try progress(#"{"direction":"pull","stage":"\#(stage)","trackId":"t"}"#)) == "\(label): t")
        }
    }

    @Test func theProgressLogAddsThePercentageLine() throws {
        let progress = try #require(UXSync.transferProgress(from: jsonValue(#"{"direction":"pull","stage":"downloading","fileName":"a","bytesDone":1572864,"bytesTotal":3145728}"#)))
        #expect(UXSyncSettings.transferProgressLog(progress) == "取得中: a\n50% (1.5 MB / 3.0 MB)")
        let unknown = try #require(UXSync.transferProgress(from: jsonValue(#"{"direction":"pull","stage":"downloading","fileName":"a"}"#)))
        #expect(UXSyncSettings.transferProgressLog(unknown) == "取得中: a")
        #expect(UXSyncSettings.transferBytes(0) == "0 B")
        #expect(UXSyncSettings.transferBytes(2048) == "2.0 KB")
        let over = try #require(UXSync.transferProgress(from: jsonValue(#"{"direction":"pull","stage":"downloading","bytesDone":9000,"bytesTotal":3000}"#)))
        #expect(UXSyncSettings.transferProgressLog(over).hasSuffix("100% (8.8 KB / 2.9 KB)"))
    }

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

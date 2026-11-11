import Foundation
import Testing
@testable import UX_Music

/// The 端末 tab's rows: paired sync peers from `listDevices` with online state from `getNetworkStatus`, plus the
/// unpaired candidates from `discoverDevices`.
struct SyncPeerListTests {
    @Test func pairedSyncPeersAreListedWithTheirReachability() {
        let rows = SyncPeerList.rows(candidates: [], devices: [
            SyncDeviceRecord(deviceId: "a", displayName: "Mac mini", roles: ["host", "syncPeer"], revoked: false),
            SyncDeviceRecord(deviceId: "b", displayName: "Studio", roles: ["syncPeer"], revoked: false),
        ], reachable: ["b"])
        #expect(rows.map { $0.deviceId } == ["a", "b"])
        #expect(rows.map { $0.isOnline } == [false, true])
        #expect(rows.allSatisfy { $0.isPaired })
        #expect(rows[0].statusText == "オフライン")
        #expect(rows[1].statusText == "接続中")
        #expect(rows[1].hintText == "")
    }

    @Test func revokedAndNonSyncDevicesAreLeftOut() {
        let rows = SyncPeerList.rows(candidates: [], devices: [
            SyncDeviceRecord(deviceId: "r", displayName: "Old", roles: ["syncPeer"], revoked: true),
            SyncDeviceRecord(deviceId: "m", displayName: "Phone", roles: ["receiver"], revoked: false),
        ], reachable: [])
        #expect(rows.isEmpty)
    }

    @Test func unpairedCandidatesFollowThePairedRowsAndAskForAURI() {
        let rows = SyncPeerList.rows(candidates: [
            SyncCandidateRecord(deviceId: "b", displayName: "Studio", roles: ["host"]), // already paired: not repeated
            SyncCandidateRecord(deviceId: "c", displayName: "Living", roles: ["host"]),
        ], devices: [SyncDeviceRecord(deviceId: "b", displayName: "Studio", roles: ["syncPeer"], revoked: false)], reachable: [])
        #expect(rows.map(\.deviceId) == ["b", "c"])
        #expect(rows[1].isPaired == false)
        #expect(rows[1].isOnline == false)
        #expect(rows[1].statusText == "未ペアリング")
        #expect(rows[1].hintText == "相手の画面のペアリング URI を貼り付けてください")
    }

    @Test func aCandidateWithoutAnyNameKeepsItsIdAsTheName() {
        let rows = SyncPeerList.rows(candidates: [SyncCandidateRecord(deviceId: "c", displayName: "", roles: [])], devices: [], reachable: [])
        #expect(rows.map(\.displayName) == ["c"])
    }
}

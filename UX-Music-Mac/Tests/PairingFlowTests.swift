import Foundation
import Testing
@testable import UX_Music

struct PairingFlowTests {
    private let started = SyncPairingStart(baseUrl: "http://h:1", sessionId: "s", localDeviceId: "l", remoteDeviceId: "r",
                                           remoteDisplayName: "iPhone", code: "123456", expiresAt: "")

    private func flow(paired: Bool = false, base: String? = "http://h:1") -> PairingFlow {
        PairingFlow(peer: SyncPeer(deviceId: "r", displayName: "Peer", host: nil, hosts: [], port: nil, roles: [], reachableBaseUrl: base, paired: paired))
    }

    @Test func aFreshFlowDescribesThePeersState() {
        #expect(flow().phase == .idle)
        #expect(flow().connectTitle == "接続")
        #expect(flow().canStart)
        #expect(flow().status == "")
        #expect(flow(paired: true).connectTitle == "接続済み")
        #expect(!flow(paired: true).canStart)
        #expect(flow(paired: true).status == "この端末とはペアリング済みです。")
        #expect(!flow(base: nil).canStart)
        #expect(flow(base: nil).status == "到達URL未確認")
    }

    @Test func theHappyPathGoesThroughCodeAndConfirmation() throws {
        var flow = flow()
        flow.begin()
        #expect(flow.phase == .starting)
        #expect(flow.connectTitle == "開始中...")
        #expect(!flow.canStart)
        #expect(flow.status == "6桁コードを取得しています。")
        flow.started(started, peerName: "Peer")
        #expect(flow.phase == .awaitingConfirmation(started))
        #expect(flow.status == "iPhone のコードを確認してください。")
        flow.confirm()
        #expect(flow.phase == .confirming(started))
        #expect(flow.isBusy)
        #expect(flow.status == "ペアリングを確定しています。")
        let confirmed = try UXSync.confirmedPairing(from: jsonValue(#"{"remoteDeviceId":"r","remoteDisplayName":"iPhone 15","tokenSaved":true}"#))
        flow.confirmed(confirmed, started: started, peerName: "Peer")
        #expect(flow.phase == .done)
        #expect(flow.status == "iPhone 15 とペアリングしました。")
    }

    @Test func theNameFallsBackToTheStartedThenThePeer() {
        var flow = flow()
        let anonymous = SyncPairingStart(baseUrl: "u", sessionId: "s", localDeviceId: "l", remoteDeviceId: "r", remoteDisplayName: "", code: "1", expiresAt: "")
        flow.started(anonymous, peerName: "Peer")
        #expect(flow.status == "Peer のコードを確認してください。")
        flow.confirmed(SyncPairingConfirm(remoteDeviceId: "r", remoteDisplayName: "", tokenSaved: true), started: started, peerName: "Peer")
        #expect(flow.status == "iPhone とペアリングしました。")
    }

    @Test func failuresReturnToTheRightStep() {
        var flow = flow()
        flow.begin()
        flow.startFailed("timeout")
        #expect(flow.phase == .idle)
        #expect(flow.status == "接続開始に失敗しました: timeout")
        #expect(flow.canStart)
        flow.started(started, peerName: "Peer")
        flow.confirm()
        flow.confirmFailed("wrong code")
        #expect(flow.phase == .awaitingConfirmation(started)) // the code stays so the user can retry
        #expect(flow.status == "ペアリングに失敗しました: wrong code")
        #expect(!flow.isBusy)
    }

    @Test func cancellingStartsOver() {
        var flow = flow()
        flow.started(started, peerName: "Peer")
        flow.cancel()
        #expect(flow.phase == .idle)
        #expect(flow.status == "")
        #expect(flow.canStart)
    }

    @Test func aCodeInvitationShowsTheCodeBesideItsPhrase() throws {
        let presentation = try #require(PairingCodePresentation(code: "123456", verificationPhrase: "2099 9012 1830"))
        #expect(presentation.code == "123456")
        #expect(presentation.verificationPhrase == "2099 9012 1830")
        #expect(PairingCodePresentation.instruction == "相手の画面に同じ確認コードが出ていることを確かめてください")
    }

    @Test func noCodeOrNoPhraseMeansNothingToShow() {
        #expect(PairingCodePresentation(code: nil, verificationPhrase: "2099 9012 1830") == nil)
        #expect(PairingCodePresentation(code: "", verificationPhrase: "2099 9012 1830") == nil)
        #expect(PairingCodePresentation(code: "123456", verificationPhrase: "") == nil)
    }
}

struct PairingSessionBoardTests {
    private func snapshot(_ id: String, _ state: String, _ name: String = "iPhone") -> PairingSessionSnapshot {
        PairingSessionSnapshot(sessionId: id, state: state, candidateName: name)
    }

    @Test func aWaitingSessionShowsTheCandidateNameAwaitingApproval() {
        let rows = PairingSessionBoard().rows(for: [snapshot("pair_a", "awaitingCode", "Pixel")])
        #expect(rows == [PairingSessionRow(id: "pair_a", deviceName: "Pixel", phase: .awaitingApproval)])
    }

    @Test func terminalSessionsAreNotShown() {
        let rows = PairingSessionBoard().rows(for: [snapshot("pair_a", "cancelled"), snapshot("pair_b", "expired")])
        #expect(rows.isEmpty)
    }

    @Test func aSessionApprovedHereStaysListedAsApprovedAfterTheListDropsIt() {
        var board = PairingSessionBoard()
        board.approve(snapshot("pair_a", "approved"))
        let rows = board.rows(for: [])
        #expect(rows.map(\.phase) == [.approved])
        #expect(rows.first?.message == "承認済み — 相手の端末でコードを入力してください")
    }

    @Test func anApprovedSessionIsNotDuplicatedWhenTheListStillReturnsIt() {
        var board = PairingSessionBoard()
        board.approve(snapshot("pair_a", "approved"))
        let rows = board.rows(for: [snapshot("pair_a", "approved"), snapshot("pair_b", "awaitingCode", "Galaxy")])
        #expect(rows == [
            PairingSessionRow(id: "pair_b", deviceName: "Galaxy", phase: .awaitingApproval),
            PairingSessionRow(id: "pair_a", deviceName: "iPhone", phase: .approved),
        ])
    }
}

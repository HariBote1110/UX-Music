import Foundation
import Testing
@testable import UX_Music

struct PairingCodeTests {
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

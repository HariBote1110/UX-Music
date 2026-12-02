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

@MainActor
struct SyncStorePairingGenerationTests {
    private static func invitationJSON(id: String, mode: String, phrase: String, code: String? = nil, pairingURI: String? = nil) -> String {
        var fields = [
            #""invitationId":"\#(id)""#,
            #""revision":"1""#,
            #""mode":"\#(mode)""#,
            #""state":"awaitingCandidate""#,
            #""grantedScopes":["library.read"]"#,
            #""issuerDeviceId":"dev_mac""#,
            #""expiresAt":"2026-12-02T14:00:00Z""#,
            #""verificationPhrase":"\#(phrase)""#,
            #""spkiFingerprint":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef""#,
            #""maxAttempts":5"#,
            #""ttlSeconds":\#(mode == "qr" ? 300 : 120)"#
        ]
        if let code { fields.append(#""code":"\#(code)""#) }
        if let pairingURI { fields.append(#""pairingUri":"\#(pairingURI)""#) }
        return "{\(fields.joined(separator: ","))}"
    }

    private static let idleLAN = LANServerStatus(listening: true, port: 48480, preferredPort: 48480, hopped: false, error: "", address: "http://192.168.1.10:48480")

    /// N-07: a slower QR invitation response must not wipe out the code-mode state that replaced it.
    @Test func aStalePairingInvitationDoesNotOverwriteANewerMode() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        let store = SyncStore(transport: transport, lanStatusReader: { Self.idleLAN })

        let firstTask = Task { await store.selectPairingMode(.qr) }
        for _ in 0..<400 where invoker.sent.count < 1 { try? await Task.sleep(for: .milliseconds(2)) }
        let qrReq = try #require(invoker.sent.first)

        let secondTask = Task { await store.selectPairingMode(.code) }
        for _ in 0..<400 where invoker.sent.count < 2 { try? await Task.sleep(for: .milliseconds(2)) }
        let codeReq = invoker.sent[1]

        // Answer the newer code-mode request first.
        let codeID = codeReq.request["requestId"] as? String ?? ""
        transport.deliver(completion: ContractCompletion(
            handle: codeReq.handle,
            status: 0,
            json: successCompletion(codeID, operation: "createPairingInvitation",
                                    result: Self.invitationJSON(id: "inv_code", mode: "code", phrase: "1111 2222 3333", code: "654321"))
        ))
        await secondTask.value
        #expect(store.pairingMode == .code)
        #expect(store.pairingCode?.code == "654321")

        // Now let the older QR request finish; it must be dropped.
        let qrID = qrReq.request["requestId"] as? String ?? ""
        transport.deliver(completion: ContractCompletion(
            handle: qrReq.handle,
            status: 0,
            json: successCompletion(qrID, operation: "createPairingInvitation",
                                    result: Self.invitationJSON(id: "inv_qr", mode: "qr", phrase: "9999 8888 7777", pairingURI: "uxmusic://pair?v=2"))
        ))
        await firstTask.value

        #expect(store.pairingMode == .code)
        #expect(store.pairingCode?.code == "654321")
        #expect(store.verificationPhrase == "1111 2222 3333")
        #expect(store.qrImage == nil)
        #expect(store.pairingURI == nil)
    }

    /// N-07: a code-session list returning after switching back to QR mode must not populate rows.
    @Test func stalePairingSessionsAreDroppedAfterSwitchingOutOfCodeMode() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        let store = SyncStore(transport: transport, lanStatusReader: { Self.idleLAN })

        let codeTask = Task { await store.selectPairingMode(.code) }
        for _ in 0..<400 where invoker.sent.count < 1 { try? await Task.sleep(for: .milliseconds(2)) }
        let codeReq = invoker.sent[0]
        transport.deliver(completion: ContractCompletion(
            handle: codeReq.handle,
            status: 0,
            json: successCompletion(codeReq.request["requestId"] as? String ?? "",
                                    operation: "createPairingInvitation",
                                    result: Self.invitationJSON(id: "inv_code", mode: "code", phrase: "1111 2222 3333", code: "654321"))
        ))
        await codeTask.value

        // Start polling sessions in code mode, then switch back to QR mode before it completes.
        let sessionsTask = Task { await store.refreshPairingSessions() }
        for _ in 0..<400 where invoker.sent.count < 2 { try? await Task.sleep(for: .milliseconds(2)) }
        let sessionsReq = invoker.sent[1]

        let qrTask = Task { await store.selectPairingMode(.qr) }
        for _ in 0..<400 where invoker.sent.count < 3 { try? await Task.sleep(for: .milliseconds(2)) }
        let qrReq = invoker.sent[2]
        transport.deliver(completion: ContractCompletion(
            handle: qrReq.handle,
            status: 0,
            json: successCompletion(qrReq.request["requestId"] as? String ?? "",
                                    operation: "createPairingInvitation",
                                    result: Self.invitationJSON(id: "inv_qr", mode: "qr", phrase: "9999 8888 7777", pairingURI: "uxmusic://pair?v=2"))
        ))
        await qrTask.value

        // Deliver the stale session list.
        let sessionsJSON = #"{"revision":"1","snapshotCursor":"c","eventWatermark":"0","items":[{"sessionId":"pair_1","state":"awaitingCode","expiresAt":"2026-12-02T14:00:00Z","candidate":{"deviceId":"dev_iphone","displayName":"iPhone","roles":["syncPeer"]}}]}"#
        transport.deliver(completion: ContractCompletion(
            handle: sessionsReq.handle,
            status: 0,
            json: successCompletion(sessionsReq.request["requestId"] as? String ?? "",
                                    operation: "listPairingSessions",
                                    result: sessionsJSON)
        ))
        await sessionsTask.value

        #expect(store.pairingMode == .qr)
        #expect(store.pairingSessionStatus == "")
        #expect(store.pairingSessionRows.isEmpty)
    }
}

import XCTest
@testable import UX_Music_TV

/// Network-free exercise of the code-mode `TVAppModel` flow: the identity probe and the pairing
/// client are both stubbed, so no real host is touched. Only pure logic and an isolated
/// `UserDefaults` suite are involved.
@MainActor
final class TVAppModelPairingFlowTests: XCTestCase {
    private var defaults: UserDefaults!
    private var suiteName: String!
    private var tokens: TVInMemoryTokenStore!

    /// Pin and phrase from the shared Go vector (`2099 9012 1830`).
    private static let pin = "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"
    private static let phrase = "2099 9012 1830"

    override func setUp() {
        super.setUp()
        tokens = TVInMemoryTokenStore()
        suiteName = "TVAppModelPairingFlowTests.\(UUID().uuidString)"
        defaults = UserDefaults(suiteName: suiteName)
    }

    override func tearDown() {
        defaults.removePersistentDomain(forName: suiteName)
        defaults = nil
        super.tearDown()
    }

    private func makePeer() -> LANDiscoveryPeer {
        LANDiscoveryPeer(
            name: "Mac mini",
            endpointHost: "macmini.local",
            addressHosts: ["192.168.1.10"],
            port: 8765,
            txt: ["displayName": "Mac mini", "deviceId": "desktop-1"]
        )
    }

    private func makeModel(
        stub: StubTVPairingClient,
        approvalRetryNanoseconds: UInt64 = 0,
        probe: @escaping (String) async throws -> LANPinProbeResult = { _ in LANPinProbeResult(spkiPin: TVAppModelPairingFlowTests.pin, deviceId: "desktop-1") }
    ) -> TVAppModel {
        TVAppModel(
            pairingClient: stub,
            store: TVServerConfigStore(defaults: defaults, tokens: tokens),
            identityProbe: probe,
            successAdvanceDelayNanoseconds: 0,
            approvalRetryNanoseconds: approvalRetryNanoseconds
        )
    }

    private func farFuture() -> Date { Date(timeIntervalSinceNow: 3_600) }

    private func okStub(recorder: PairingRecorder? = nil, confirms: [Result<TVPairingConfirmed, Error>]? = nil) -> StubTVPairingClient {
        StubTVPairingClient(
            startResult: .success(LANPairingSession(sessionId: "s1", expiresAt: farFuture())),
            confirmResults: confirms ?? [.success(TVPairingConfirmed(deviceId: "device-1", token: "tv-token"))],
            recorder: recorder
        )
    }

    func testSuccessfulPairingPersistsTokenAndReachesPairedState() async {
        let model = makeModel(stub: okStub())

        await model.pair(with: makePeer())
        await model.confirmPhrase()
        await model.submitPairingCode("123456")

        XCTAssertEqual(model.pairingState, .paired(spkiPin: Self.pin))
        XCTAssertTrue(model.isPaired)
        XCTAssertEqual(model.serverConfig.token, "tv-token")
        XCTAssertEqual(model.serverConfig.serverDeviceId, "desktop-1")
        XCTAssertEqual(model.serverConfig.spkiFingerprint, Self.pin, "the saved host carries the verified pin")
        XCTAssertEqual(TVServerConfigStore(defaults: defaults, tokens: tokens).load().token, "tv-token")
        XCTAssertEqual(tokens.load(), "tv-token", "the token lives in the token store")
        let persisted = String(decoding: defaults.data(forKey: AppConstants.serverConfigKey) ?? Data(), as: UTF8.self)
        XCTAssertFalse(persisted.contains("tv-token"), "and never in UserDefaults")
    }

    func testSuccessfulPairingAutoAdvancesToIdleAfterSuccessBeat() async {
        let model = makeModel(stub: okStub())

        await model.pair(with: makePeer())
        await model.confirmPhrase()
        await model.submitPairingCode("123456")
        XCTAssertEqual(model.pairingState, .paired(spkiPin: Self.pin))

        // The auto-advance runs as its own zero-delay Task, so give the run loop a turn.
        try? await Task.sleep(nanoseconds: 50_000_000)

        XCTAssertEqual(model.pairingState, .idle)
        XCTAssertTrue(model.isPaired)
        XCTAssertEqual(model.serverConfig.token, "tv-token")
    }

    /// Nothing reaches the desktop's pairing endpoints until the person has matched the phrase.
    func testPairingWaitsForMatchBeforeStartingOrRedeeming() async {
        let recorder = PairingRecorder()
        let model = makeModel(stub: okStub(recorder: recorder))

        await model.pair(with: makePeer())

        XCTAssertEqual(model.pairingState, .awaitingPhraseConfirmation(spkiPin: Self.pin, phrase: Self.phrase))
        XCTAssertEqual(recorder.startCalls, 0)
        XCTAssertEqual(recorder.confirmCalls, 0)
        XCTAssertFalse(model.isPaired)
    }

    /// The start call carries no invitation: the desktop picks the single open code invitation.
    /// After it succeeds the TV waits for the code the Mac shows, and confirms nothing before it.
    func testMatchStartsThePinnedSessionAndWaitsForTheCode() async {
        let recorder = PairingRecorder()
        let model = makeModel(stub: okStub(recorder: recorder))

        await model.pair(with: makePeer())
        await model.confirmPhrase()

        XCTAssertEqual(model.pairingState, .awaitingCode(spkiPin: Self.pin, sessionId: "s1", expiresAt: recorder.expiresAt))
        XCTAssertEqual(recorder.startCalls, 1)
        XCTAssertEqual(recorder.startPin, Self.pin)
        XCTAssertEqual(recorder.confirmCalls, 0, "no confirm before the person types the code")
        XCTAssertFalse(model.isPaired)
    }

    func testSubmittedCodeIsTrimmedAndConfirmedOverThePinnedSession() async {
        let recorder = PairingRecorder()
        let model = makeModel(stub: okStub(recorder: recorder))

        await model.pair(with: makePeer())
        await model.confirmPhrase()
        await model.submitPairingCode(" 654321 ")

        XCTAssertEqual(recorder.code, "654321")
        XCTAssertEqual(recorder.confirmPin, Self.pin)
        XCTAssertGreaterThanOrEqual(recorder.replacementToken.count, 43, "the TV chooses its own token")
    }

    func testResourceBusyAtConfirmRetriesUntilTheMacApproves() async {
        let recorder = PairingRecorder()
        let model = makeModel(stub: okStub(recorder: recorder, confirms: [
            .failure(LANPairingSessionError.busy),
            .failure(LANPairingSessionError.busy),
            .success(TVPairingConfirmed(deviceId: "device-1", token: "tv-token")),
        ]))

        await model.pair(with: makePeer())
        await model.confirmPhrase()
        await model.submitPairingCode("654321")

        XCTAssertEqual(recorder.confirmCalls, 3)
        XCTAssertEqual(model.pairingState, .paired(spkiPin: Self.pin))
        XCTAssertEqual(model.serverConfig.token, "tv-token")
    }

    func testResourceBusyAtStartFailsWithoutConfirming() async {
        let recorder = PairingRecorder()
        let stub = StubTVPairingClient(
            startResult: .failure(LANPairingSessionError.busy),
            confirmResults: [],
            recorder: recorder
        )
        let model = makeModel(stub: stub)

        await model.pair(with: makePeer())
        await model.confirmPhrase()

        XCTAssertEqual(model.pairingState, .failed(message: LANPairingSessionError.busy.message))
        XCTAssertEqual(recorder.confirmCalls, 0)
        XCTAssertFalse(model.isPaired)
    }

    func testNotFoundAtStartTellsThePersonToOpenTheMacCodeScreen() async {
        let stub = StubTVPairingClient(startResult: .failure(LANPairingSessionError.notFound), confirmResults: [])
        let model = makeModel(stub: stub)

        await model.pair(with: makePeer())
        await model.confirmPhrase()

        XCTAssertEqual(model.pairingState, .failed(message: LANPairingSessionError.notFound.message))
        XCTAssertFalse(model.isPaired)
        XCTAssertEqual(model.serverConfig.token, "")
    }

    func testRejectedCodeFailsWithoutSaving() async {
        let model = makeModel(stub: okStub(confirms: [.failure(LANPairingSessionError.rejected("invalid code"))]))

        await model.pair(with: makePeer())
        await model.confirmPhrase()
        await model.submitPairingCode("000000")

        XCTAssertEqual(model.pairingState, .failed(message: "invalid code"))
        XCTAssertFalse(model.isPaired)
        XCTAssertEqual(model.serverConfig.token, "")
    }

    /// Leaving the code screen (cancel) stops the approval retry: no further confirm is sent.
    func testCancelDuringApprovalStopsTheRetry() async {
        let recorder = PairingRecorder()
        let model = makeModel(
            stub: okStub(recorder: recorder, confirms: Array(repeating: .failure(LANPairingSessionError.busy), count: 1_000)),
            approvalRetryNanoseconds: 20_000_000
        )
        await model.pair(with: makePeer())
        await model.confirmPhrase()

        let submit = Task { await model.submitPairingCode("654321") }
        try? await Task.sleep(nanoseconds: 100_000_000)
        model.cancelPairing()
        await submit.value
        let callsAtCancel = recorder.confirmCalls
        try? await Task.sleep(nanoseconds: 120_000_000)

        XCTAssertEqual(model.pairingState, .idle)
        XCTAssertEqual(recorder.confirmCalls, callsAtCancel, "no confirm is sent after cancel")
        XCTAssertFalse(model.isPaired)
        XCTAssertEqual(model.serverConfig.token, "")
    }

    /// Once the session's expiry passes, the retry stops and nothing is saved.
    func testExpiredSessionStopsTheRetry() async {
        let recorder = PairingRecorder()
        let stub = StubTVPairingClient(
            startResult: .success(LANPairingSession(sessionId: "s1", expiresAt: Date(timeIntervalSinceNow: 0.2))),
            confirmResults: Array(repeating: .failure(LANPairingSessionError.busy), count: 100_000),
            recorder: recorder
        )
        let model = makeModel(stub: stub, approvalRetryNanoseconds: 10_000_000)

        await model.pair(with: makePeer())
        await model.confirmPhrase()
        await model.submitPairingCode("654321")

        guard case .failed = model.pairingState else {
            return XCTFail("an expired session must fail, got \(model.pairingState)")
        }
        XCTAssertLessThan(recorder.confirmCalls, 100_000)
        XCTAssertFalse(model.isPaired)
    }

    func testCancelBeforeTheCodeSavesNothingAndSendsNoConfirm() async {
        let recorder = PairingRecorder()
        let model = makeModel(stub: okStub(recorder: recorder))

        await model.pair(with: makePeer())
        await model.confirmPhrase()
        model.cancelPairing()

        XCTAssertEqual(model.pairingState, .idle)
        XCTAssertEqual(recorder.confirmCalls, 0)
        XCTAssertFalse(model.isPaired)
        XCTAssertFalse(TVServerConfigStore(defaults: defaults, tokens: tokens).load().isConfigured)
    }

    func testCancelAfterPhraseStartsNothingAndSavesNothing() async {
        let recorder = PairingRecorder()
        let model = makeModel(stub: okStub(recorder: recorder))

        await model.pair(with: makePeer())
        model.cancelPairing()
        await model.confirmPhrase()

        XCTAssertEqual(model.pairingState, .idle)
        XCTAssertEqual(recorder.startCalls, 0)
        XCTAssertEqual(recorder.confirmCalls, 0)
        XCTAssertFalse(model.isPaired)
        XCTAssertEqual(model.serverConfig.token, "")
        XCTAssertFalse(TVServerConfigStore(defaults: defaults, tokens: tokens).load().isConfigured)
    }

    func testProbeFailureStartsNothingAndSavesNothing() async {
        let recorder = PairingRecorder()
        let model = makeModel(stub: okStub(recorder: recorder), probe: { _ in throw LANIdentityProbeError.noPresentedPin })

        await model.pair(with: makePeer())
        await model.confirmPhrase()

        if case .failed = model.pairingState {} else { XCTFail("expected a failed state, got \(model.pairingState)") }
        XCTAssertEqual(recorder.startCalls, 0)
        XCTAssertFalse(model.isPaired)
    }

    /// Both the start and the confirm go over a session pinned to the probed key, not an unpinned one.
    func testConfirmedPairingUsesTheProbedPinForStartAndConfirm() async {
        let recorder = PairingRecorder()
        let model = makeModel(stub: okStub(recorder: recorder))

        await model.pair(with: makePeer())
        await model.confirmPhrase()
        await model.submitPairingCode("654321")

        XCTAssertEqual(recorder.startPin, Self.pin)
        XCTAssertEqual(recorder.confirmPin, Self.pin)
    }

    func testStartTransportFailureLeavesNoTokenPersisted() async {
        let stub = StubTVPairingClient(
            startResult: .failure(LANPairingSessionError.transport("host unreachable")),
            confirmResults: []
        )
        let model = makeModel(stub: stub)

        await model.pair(with: makePeer())
        await model.confirmPhrase()

        XCTAssertEqual(model.pairingState, .failed(message: "host unreachable"))
        XCTAssertFalse(model.isPaired)
        XCTAssertEqual(model.serverConfig.token, "")
    }

    func testForgetPairingClearsPersistedTokenAndResetsState() async {
        let model = makeModel(stub: okStub())
        await model.pair(with: makePeer())
        await model.confirmPhrase()
        await model.submitPairingCode("654321")
        XCTAssertTrue(model.isPaired)

        model.forgetPairing()

        XCTAssertFalse(model.isPaired)
        XCTAssertEqual(model.pairingState, .idle)
        XCTAssertFalse(TVServerConfigStore(defaults: defaults, tokens: tokens).load().isConfigured)
    }
}

private struct StubTVPairingClient: TVPairingClient {
    let startResult: Result<LANPairingSession, Error>
    /// Consumed in order by each confirm call; the last entry repeats once the list runs out.
    let confirmResults: [Result<TVPairingConfirmed, Error>]
    var recorder: PairingRecorder?

    init(startResult: Result<LANPairingSession, Error>, confirmResults: [Result<TVPairingConfirmed, Error>], recorder: PairingRecorder? = nil) {
        self.startResult = startResult
        self.confirmResults = confirmResults
        self.recorder = recorder
    }

    func start(baseURL: String, spkiFingerprint: String, deviceId: String, displayName: String) async throws -> LANPairingSession {
        recorder?.recordStart(sessionId: "", deviceId: deviceId, spkiFingerprint: spkiFingerprint)
        let session = try startResult.get()
        recorder?.expiresAt = session.expiresAt
        return session
    }

    func confirm(baseURL: String, spkiFingerprint: String, sessionId: String, code: String, replacementToken: String) async throws -> TVPairingConfirmed {
        let index = recorder?.recordConfirm(code: code, replacementToken: replacementToken, spkiFingerprint: spkiFingerprint) ?? 0
        guard !confirmResults.isEmpty else { throw LANPairingSessionError.transport("no confirm result") }
        return try confirmResults[min(index, confirmResults.count - 1)].get()
    }
}

private final class PairingRecorder: @unchecked Sendable {
    private let lock = NSLock()
    private(set) var startCalls = 0
    private(set) var confirmCalls = 0
    private(set) var deviceId = ""
    private(set) var startPin = ""
    private(set) var confirmPin = ""
    private(set) var code = ""
    private(set) var replacementToken = ""
    var expiresAt = Date()

    func recordStart(sessionId: String, deviceId: String, spkiFingerprint: String) {
        lock.lock(); defer { lock.unlock() }
        startCalls += 1
        self.deviceId = deviceId
        startPin = spkiFingerprint
    }

    /// Returns the zero-based index of this confirm call.
    @discardableResult
    func recordConfirm(code: String, replacementToken: String, spkiFingerprint: String) -> Int {
        lock.lock(); defer { lock.unlock() }
        let index = confirmCalls
        confirmCalls += 1
        self.code = code
        self.replacementToken = replacementToken
        confirmPin = spkiFingerprint
        return index
    }
}

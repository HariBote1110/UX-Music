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
        probe: @escaping (String) async throws -> LANPinProbeResult = { _ in LANPinProbeResult(spkiPin: TVAppModelPairingFlowTests.pin, deviceId: "desktop-1") }
    ) -> TVAppModel {
        TVAppModel(
            pairingClient: stub,
            store: TVServerConfigStore(defaults: defaults, tokens: tokens),
            identityProbe: probe,
            successAdvanceDelayNanoseconds: 0
        )
    }

    private func okStub(recorder: PairingRecorder? = nil) -> StubTVPairingClient {
        StubTVPairingClient(
            startResult: .success(TVPairingStart(sessionId: "s1", code: "", expiresAt: "")),
            confirmResult: .success(TVPairingConfirmed(deviceId: "device-1", token: "tv-token")),
            recorder: recorder
        )
    }

    func testSuccessfulPairingPersistsTokenAndReachesPairedState() async {
        let model = makeModel(stub: okStub())

        await model.pair(with: makePeer(), invitationId: "invite_abc", code: "654321")
        await model.confirmVerifiedPairing()

        XCTAssertEqual(model.pairingState, .paired(hostDisplayName: "Mac mini", deviceId: "device-1"))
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

        await model.pair(with: makePeer(), invitationId: "invite_abc", code: "654321")
        await model.confirmVerifiedPairing()
        XCTAssertEqual(model.pairingState, .paired(hostDisplayName: "Mac mini", deviceId: "device-1"))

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

        await model.pair(with: makePeer(), invitationId: "invite_abc", code: "654321")

        XCTAssertEqual(model.pairingState, .awaitingVerification(hostDisplayName: "Mac mini", phrase: Self.phrase))
        XCTAssertEqual(recorder.startCalls, 0)
        XCTAssertEqual(recorder.confirmCalls, 0)
        XCTAssertFalse(model.isPaired)
    }

    func testCancelAfterPhraseStartsNothingAndSavesNothing() async {
        let recorder = PairingRecorder()
        let model = makeModel(stub: okStub(recorder: recorder))

        await model.pair(with: makePeer(), invitationId: "invite_abc", code: "654321")
        model.cancelVerifiedPairing()
        await model.confirmVerifiedPairing()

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

        await model.pair(with: makePeer(), invitationId: "invite_abc", code: "654321")
        await model.confirmVerifiedPairing()

        if case .failed = model.pairingState {} else { XCTFail("expected a failed state, got \(model.pairingState)") }
        XCTAssertEqual(recorder.startCalls, 0)
        XCTAssertFalse(model.isPaired)
    }

    /// Both the start and the confirm go over a session pinned to the probed key, not an unpinned one.
    func testConfirmedPairingUsesTheProbedPinForStartAndConfirm() async {
        let recorder = PairingRecorder()
        let model = makeModel(stub: okStub(recorder: recorder))

        await model.pair(with: makePeer(), invitationId: "invite_abc", code: "654321")
        await model.confirmVerifiedPairing()

        XCTAssertEqual(recorder.startPin, Self.pin)
        XCTAssertEqual(recorder.confirmPin, Self.pin)
    }

    func testStartFailureLeavesNoTokenPersisted() async {
        let stub = StubTVPairingClient(
            startResult: .failure(TVPairingError.network("host unreachable")),
            confirmResult: .success(TVPairingConfirmed(deviceId: "device-1", token: "tv-token"))
        )
        let model = makeModel(stub: stub)

        await model.pair(with: makePeer(), invitationId: "invite_abc", code: "654321")
        await model.confirmVerifiedPairing()

        XCTAssertEqual(model.pairingState, .failed(message: "host unreachable"))
        XCTAssertFalse(model.isPaired)
        XCTAssertEqual(model.serverConfig.token, "")
    }

    func testConfirmFailureLeavesNoTokenPersisted() async {
        let stub = StubTVPairingClient(
            startResult: .success(TVPairingStart(sessionId: "s1", code: "", expiresAt: "")),
            confirmResult: .failure(TVPairingError.invalidResponse)
        )
        let model = makeModel(stub: stub)

        await model.pair(with: makePeer(), invitationId: "invite_abc", code: "654321")
        await model.confirmVerifiedPairing()

        XCTAssertEqual(model.pairingState, .failed(message: "サーバーからの応答が不正です。"))
        XCTAssertFalse(model.isPaired)
    }

    func testPairingPassesTheInvitationAndTypedCodeToTheClient() async {
        let recorder = PairingRecorder()
        let model = makeModel(stub: okStub(recorder: recorder))

        await model.pair(with: makePeer(), invitationId: "invite_abc", code: "654321")
        await model.confirmVerifiedPairing()

        XCTAssertEqual(recorder.invitationId, "invite_abc")
        XCTAssertEqual(recorder.code, "654321")
        XCTAssertGreaterThanOrEqual(recorder.replacementToken.count, 43, "the TV chooses its own token")
    }

    func testForgetPairingClearsPersistedTokenAndResetsState() async {
        let model = makeModel(stub: okStub())
        await model.pair(with: makePeer(), invitationId: "invite_abc", code: "654321")
        await model.confirmVerifiedPairing()
        XCTAssertTrue(model.isPaired)

        model.forgetPairing()

        XCTAssertFalse(model.isPaired)
        XCTAssertEqual(model.pairingState, .idle)
        XCTAssertFalse(TVServerConfigStore(defaults: defaults, tokens: tokens).load().isConfigured)
    }
}

private struct StubTVPairingClient: TVPairingClient {
    let startResult: Result<TVPairingStart, Error>
    let confirmResult: Result<TVPairingConfirmed, Error>
    var recorder: PairingRecorder?

    func start(baseURL: String, spkiFingerprint: String, invitationId: String, deviceId: String, displayName: String) async throws -> TVPairingStart {
        recorder?.recordStart(invitationId: invitationId, deviceId: deviceId, spkiFingerprint: spkiFingerprint)
        return try startResult.get()
    }

    func confirm(baseURL: String, spkiFingerprint: String, sessionId: String, code: String, replacementToken: String) async throws -> TVPairingConfirmed {
        recorder?.recordConfirm(code: code, replacementToken: replacementToken, spkiFingerprint: spkiFingerprint)
        return try confirmResult.get()
    }
}

private final class PairingRecorder: @unchecked Sendable {
    private let lock = NSLock()
    private(set) var startCalls = 0
    private(set) var confirmCalls = 0
    private(set) var invitationId = ""
    private(set) var deviceId = ""
    private(set) var startPin = ""
    private(set) var confirmPin = ""
    private(set) var code = ""
    private(set) var replacementToken = ""

    func recordStart(invitationId: String, deviceId: String, spkiFingerprint: String) {
        lock.lock(); defer { lock.unlock() }
        startCalls += 1
        self.invitationId = invitationId
        self.deviceId = deviceId
        startPin = spkiFingerprint
    }

    func recordConfirm(code: String, replacementToken: String, spkiFingerprint: String) {
        lock.lock(); defer { lock.unlock() }
        confirmCalls += 1
        self.code = code
        self.replacementToken = replacementToken
        confirmPin = spkiFingerprint
    }
}

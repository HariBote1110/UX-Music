import XCTest
@testable import UX_Music_TV

/// End-to-end (but network-free) exercise of `TVAppModel.pair(with:)`, stubbing
/// `TVPairingClient` so the test never touches a real host — only pure logic and an isolated
/// `UserDefaults` suite are involved.
@MainActor
final class TVAppModelPairingFlowTests: XCTestCase {
    private var defaults: UserDefaults!
    private var suiteName: String!
    private var tokens: TVInMemoryTokenStore!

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

    func testSuccessfulPairingPersistsTokenAndReachesPairedState() async {
        let stub = StubTVPairingClient(
            startResult: .success(TVPairingStart(sessionId: "s1", code: "", expiresAt: "")),
            confirmResult: .success(TVPairingConfirmed(deviceId: "device-1", token: "tv-token"))
        )
        let model = TVAppModel(
            pairingClient: stub,
            store: TVServerConfigStore(defaults: defaults, tokens: tokens)
        )

        await model.pair(with: makePeer(), invitationId: "invite_abc", code: "654321")

        XCTAssertEqual(model.pairingState, .paired(hostDisplayName: "Mac mini", deviceId: "device-1"))
        XCTAssertTrue(model.isPaired)
        XCTAssertEqual(model.serverConfig.token, "tv-token")
        XCTAssertEqual(model.serverConfig.serverDeviceId, "desktop-1")
        XCTAssertEqual(TVServerConfigStore(defaults: defaults, tokens: tokens).load().token, "tv-token")
        XCTAssertEqual(tokens.load(), "tv-token", "the token lives in the token store")
        let persisted = String(decoding: defaults.data(forKey: AppConstants.serverConfigKey) ?? Data(), as: UTF8.self)
        XCTAssertFalse(persisted.contains("tv-token"), "and never in UserDefaults")
    }

    func testSuccessfulPairingAutoAdvancesToIdleAfterSuccessBeat() async {
        let stub = StubTVPairingClient(
            startResult: .success(TVPairingStart(sessionId: "s1", code: "", expiresAt: "")),
            confirmResult: .success(TVPairingConfirmed(deviceId: "device-1", token: "tv-token"))
        )
        let model = TVAppModel(
            pairingClient: stub,
            store: TVServerConfigStore(defaults: defaults, tokens: tokens),
            successAdvanceDelayNanoseconds: 0
        )

        await model.pair(with: makePeer(), invitationId: "invite_abc", code: "654321")
        XCTAssertEqual(model.pairingState, .paired(hostDisplayName: "Mac mini", deviceId: "device-1"))

        // The auto-advance runs as its own zero-delay Task (see `scheduleAutoAdvanceFromPairedState`),
        // scheduled but not yet necessarily run the instant `pair(with:)` returns; give the run loop
        // a turn to execute it.
        try? await Task.sleep(nanoseconds: 50_000_000)

        XCTAssertEqual(model.pairingState, .idle)
        XCTAssertTrue(model.isPaired)
        XCTAssertEqual(model.serverConfig.token, "tv-token")
    }

    func testStartFailureLeavesNoTokenPersisted() async {
        let stub = StubTVPairingClient(
            startResult: .failure(TVPairingError.network("host unreachable")),
            confirmResult: .success(TVPairingConfirmed(deviceId: "device-1", token: "tv-token"))
        )
        let model = TVAppModel(
            pairingClient: stub,
            store: TVServerConfigStore(defaults: defaults, tokens: tokens)
        )

        await model.pair(with: makePeer(), invitationId: "invite_abc", code: "654321")

        XCTAssertEqual(model.pairingState, .failed(message: "host unreachable"))
        XCTAssertFalse(model.isPaired)
        XCTAssertEqual(model.serverConfig.token, "")
    }

    func testConfirmFailureLeavesNoTokenPersisted() async {
        let stub = StubTVPairingClient(
            startResult: .success(TVPairingStart(sessionId: "s1", code: "", expiresAt: "")),
            confirmResult: .failure(TVPairingError.invalidResponse)
        )
        let model = TVAppModel(
            pairingClient: stub,
            store: TVServerConfigStore(defaults: defaults, tokens: tokens)
        )

        await model.pair(with: makePeer(), invitationId: "invite_abc", code: "654321")

        XCTAssertEqual(model.pairingState, .failed(message: "サーバーからの応答が不正です。"))
        XCTAssertFalse(model.isPaired)
    }

    func testPairingPassesTheInvitationAndTypedCodeToTheClient() async {
        let recorder = PairingRecorder()
        let stub = StubTVPairingClient(
            startResult: .success(TVPairingStart(sessionId: "s1", code: "", expiresAt: "")),
            confirmResult: .success(TVPairingConfirmed(deviceId: "device-1", token: "ignored")),
            recorder: recorder
        )
        let model = TVAppModel(pairingClient: stub, store: TVServerConfigStore(defaults: defaults, tokens: tokens))

        await model.pair(with: makePeer(), invitationId: "invite_abc", code: "654321")

        XCTAssertEqual(recorder.invitationId, "invite_abc")
        XCTAssertEqual(recorder.code, "654321")
        XCTAssertGreaterThanOrEqual(recorder.replacementToken.count, 43, "the TV chooses its own token")
    }

    func testForgetPairingClearsPersistedTokenAndResetsState() async {
        let stub = StubTVPairingClient(
            startResult: .success(TVPairingStart(sessionId: "s1", code: "", expiresAt: "")),
            confirmResult: .success(TVPairingConfirmed(deviceId: "device-1", token: "tv-token"))
        )
        let model = TVAppModel(
            pairingClient: stub,
            store: TVServerConfigStore(defaults: defaults, tokens: tokens)
        )
        await model.pair(with: makePeer(), invitationId: "invite_abc", code: "654321")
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

    func start(baseURL: String, invitationId: String, deviceId: String, displayName: String) async throws -> TVPairingStart {
        recorder?.record(invitationId: invitationId, deviceId: deviceId)
        return try startResult.get()
    }

    func confirm(baseURL: String, sessionId: String, code: String, replacementToken: String) async throws -> TVPairingConfirmed {
        recorder?.record(code: code, replacementToken: replacementToken)
        return try confirmResult.get()
    }
}

private final class PairingRecorder: @unchecked Sendable {
    private let lock = NSLock()
    private(set) var invitationId = ""
    private(set) var deviceId = ""
    private(set) var code = ""
    private(set) var replacementToken = ""
    func record(invitationId: String, deviceId: String) { lock.lock(); defer { lock.unlock() }; self.invitationId = invitationId; self.deviceId = deviceId }
    func record(code: String, replacementToken: String) { lock.lock(); defer { lock.unlock() }; self.code = code; self.replacementToken = replacementToken }
}

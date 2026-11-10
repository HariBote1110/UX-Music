import XCTest
@testable import UX_Music_TV

/// Pure transitions of the code-mode pairing machine (`LANCodePairingReducer`), shared by the TV
/// and the iPhone manual entry. No networking involved.
final class TVPairingReducerTests: XCTestCase {
    private static let pin = "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"
    private static let phrase = "2099 9012 1830"
    private let expiry = Date(timeIntervalSince1970: 2_000_000_000)

    private func reduce(_ step: LANCodePairingStep, _ event: LANCodePairingEvent) -> LANCodePairingStep {
        LANCodePairingReducer.reduce(step, event)
    }

    func testBeginStartsProbing() {
        XCTAssertEqual(reduce(.idle, .begin), .probing)
    }

    func testProbedPinAwaitsPhraseConfirmationWithTheDerivedPhrase() {
        XCTAssertEqual(
            reduce(.probing, .probed(spkiPin: Self.pin)),
            .awaitingPhraseConfirmation(spkiPin: Self.pin, phrase: Self.phrase)
        )
    }

    func testMalformedPinFailsTheProbe() {
        guard case .failed = reduce(.probing, .probed(spkiPin: "bad")) else {
            return XCTFail("a malformed pin must fail the probe")
        }
    }

    func testProbeFailureFailsWithItsMessage() {
        XCTAssertEqual(reduce(.probing, .probeFailed(message: "offline")), .failed(message: "offline"))
    }

    func testPhraseMatchStartsTheSessionUnderTheProbedPin() {
        let awaiting = LANCodePairingStep.awaitingPhraseConfirmation(spkiPin: Self.pin, phrase: Self.phrase)
        XCTAssertEqual(reduce(awaiting, .phraseMatched), .starting(spkiPin: Self.pin))
    }

    func testPhraseMatchBeforeTheProbeIsIgnored() {
        XCTAssertEqual(reduce(.idle, .phraseMatched), .idle)
        XCTAssertEqual(reduce(.probing, .phraseMatched), .probing)
    }

    func testSessionStartedAwaitsTheCodeTheMacShows() {
        let starting = LANCodePairingStep.starting(spkiPin: Self.pin)
        XCTAssertEqual(
            reduce(starting, .sessionStarted(sessionId: "pair_1", expiresAt: expiry)),
            .awaitingCode(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry)
        )
    }

    func testStartFailureFailsWithItsMessage() {
        XCTAssertEqual(
            reduce(.starting(spkiPin: Self.pin), .startFailed(message: "Open the code pairing screen on the Mac.")),
            .failed(message: "Open the code pairing screen on the Mac.")
        )
    }

    func testSessionStartedOutsideStartingIsIgnored() {
        let awaiting = LANCodePairingStep.awaitingPhraseConfirmation(spkiPin: Self.pin, phrase: Self.phrase)
        XCTAssertEqual(reduce(awaiting, .sessionStarted(sessionId: "pair_1", expiresAt: expiry)), awaiting)
    }

    func testSubmittingTheCodeStartsTheConfirm() {
        let awaitingCode = LANCodePairingStep.awaitingCode(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry)
        XCTAssertEqual(
            reduce(awaitingCode, .codeSubmitted),
            .confirming(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry)
        )
    }

    func testConfirmSucceededPairsUnderThePin() {
        let confirming = LANCodePairingStep.confirming(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry)
        let paired = reduce(confirming, .confirmSucceeded)
        XCTAssertEqual(paired, .paired(spkiPin: Self.pin))
        XCTAssertEqual(LANCodePairingReducer.pairedPin(paired), Self.pin)
    }

    func testConfirmSucceededBeforeTheCodeIsSubmittedIsIgnored() {
        let awaitingCode = LANCodePairingStep.awaitingCode(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry)
        XCTAssertEqual(reduce(awaitingCode, .confirmSucceeded), awaitingCode)
    }

    func testApprovalPendingMovesToAwaitingApproval() {
        let confirming = LANCodePairingStep.confirming(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry)
        XCTAssertEqual(
            reduce(confirming, .approvalPending),
            .awaitingApproval(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry)
        )
    }

    func testRetryDueReturnsToConfirmingForAnotherAttempt() {
        let approval = LANCodePairingStep.awaitingApproval(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry)
        XCTAssertEqual(
            reduce(approval, .retryDue),
            .confirming(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry)
        )
    }

    func testConfirmFailureFailsWhileConfirmingOrAwaitingApproval() {
        let confirming = LANCodePairingStep.confirming(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry)
        XCTAssertEqual(reduce(confirming, .confirmFailed(message: "rejected")), .failed(message: "rejected"))

        let approval = LANCodePairingStep.awaitingApproval(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry)
        XCTAssertEqual(reduce(approval, .confirmFailed(message: "rejected")), .failed(message: "rejected"))
    }

    func testExpiryFailsWhileWaitingForTheCodeOrApproval() {
        let awaitingCode = LANCodePairingStep.awaitingCode(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry)
        XCTAssertEqual(reduce(awaitingCode, .expired(message: "expired")), .failed(message: "expired"))

        let approval = LANCodePairingStep.awaitingApproval(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry)
        XCTAssertEqual(reduce(approval, .expired(message: "expired")), .failed(message: "expired"))
    }

    func testCancelFromAnyUnfinishedStepCancels() {
        let steps: [LANCodePairingStep] = [
            .probing,
            .awaitingPhraseConfirmation(spkiPin: Self.pin, phrase: Self.phrase),
            .starting(spkiPin: Self.pin),
            .awaitingCode(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry),
            .confirming(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry),
            .awaitingApproval(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry),
        ]
        for step in steps {
            let cancelled = reduce(step, .cancel)
            XCTAssertEqual(cancelled, .cancelled, "cancel from \(step)")
            XCTAssertNil(LANCodePairingReducer.pairedPin(cancelled))
        }
    }

    func testEventsAfterCancelDoNotRevive() {
        let cancelled = LANCodePairingStep.cancelled
        XCTAssertEqual(reduce(cancelled, .sessionStarted(sessionId: "pair_1", expiresAt: expiry)), .cancelled)
        XCTAssertEqual(reduce(cancelled, .confirmSucceeded), .cancelled)
        XCTAssertEqual(reduce(cancelled, .retryDue), .cancelled)
    }

    func testPairedIsFinal() {
        let paired = LANCodePairingStep.paired(spkiPin: Self.pin)
        XCTAssertEqual(reduce(paired, .cancel), paired)
        XCTAssertEqual(reduce(paired, .expired(message: "expired")), paired)
    }

    func testResetReturnsToIdle() {
        XCTAssertEqual(reduce(.failed(message: "x"), .reset), .idle)
        XCTAssertEqual(reduce(.paired(spkiPin: Self.pin), .reset), .idle)
    }

    func testOnlyAPairedStepYieldsAPinToSaveUnder() {
        XCTAssertNil(LANCodePairingReducer.pairedPin(.awaitingPhraseConfirmation(spkiPin: Self.pin, phrase: Self.phrase)))
        XCTAssertNil(LANCodePairingReducer.pairedPin(.awaitingCode(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry)))
        XCTAssertNil(LANCodePairingReducer.pairedPin(.awaitingApproval(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry)))
        XCTAssertNil(LANCodePairingReducer.pairedPin(.failed(message: "x")))
    }

    func testPhraseIsShownOnlyWhileAwaitingConfirmation() {
        XCTAssertEqual(LANCodePairingReducer.phrase(.awaitingPhraseConfirmation(spkiPin: Self.pin, phrase: Self.phrase)), Self.phrase)
        XCTAssertNil(LANCodePairingReducer.phrase(.awaitingCode(spkiPin: Self.pin, sessionId: "pair_1", expiresAt: expiry)))
    }
}

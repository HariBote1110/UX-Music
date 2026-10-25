import Foundation
import Testing
@testable import UX_Music

struct OpticalDiscClassifierTests {
    private func description(kind: String? = "IOCDMedia", whole: Bool? = true) -> [String: Any] {
        var result: [String: Any] = ["DAMediaRemovable": true]
        if let kind { result["DAMediaKind"] = kind }
        if let whole { result["DAMediaWhole"] = whole }
        return result
    }

    @Test func aWholeCDIsAnAppearance() {
        #expect(OpticalDiscClassifier.event(for: description(), appeared: true) == .appeared)
    }

    @Test func aWholeCDLeavingIsADisappearance() {
        #expect(OpticalDiscClassifier.event(for: description(), appeared: false) == .disappeared)
    }

    @Test func aSliceOfTheDiscIsIgnored() {
        #expect(OpticalDiscClassifier.event(for: description(whole: false), appeared: true) == nil)
        #expect(OpticalDiscClassifier.event(for: description(whole: nil), appeared: true) == nil)
    }

    @Test func otherMediaAreIgnored() {
        #expect(OpticalDiscClassifier.event(for: description(kind: "IODVDMedia"), appeared: true) == nil)
        #expect(OpticalDiscClassifier.event(for: description(kind: "IOMedia"), appeared: true) == nil)
        #expect(OpticalDiscClassifier.event(for: description(kind: nil), appeared: false) == nil)
    }
}

struct CDAutoScanPolicyTests {
    @Test func theBackoffFitsInAboutTenSeconds() {
        #expect(CDAutoScanPolicy.settleDelay == 1.5)
        let total = CDAutoScanPolicy.settleDelay + CDAutoScanPolicy.retryDelays.reduce(0, +)
        #expect(total >= 9 && total <= 11)
        #expect(CDAutoScanPolicy.retryDelays == CDAutoScanPolicy.retryDelays.sorted())
    }

    @Test func theDelayAfterAnAttemptRunsOutWithTheList() {
        #expect(CDAutoScanPolicy.retryDelay(afterAttempt: 0) == CDAutoScanPolicy.retryDelays[0])
        #expect(CDAutoScanPolicy.retryDelay(afterAttempt: CDAutoScanPolicy.retryDelays.count) == nil)
        #expect(CDAutoScanPolicy.retryDelay(afterAttempt: -1) == nil)
    }

    @Test func onlyNoDiscAndBusyAreWorthRetrying() {
        #expect(CDAutoScanPolicy.isRetryable(CDRipWording.noDisc))
        #expect(CDAutoScanPolicy.isRetryable(CDRipWording.driveBusy))
        #expect(!CDAutoScanPolicy.isRetryable("読み取れません"))
        #expect(!CDAutoScanPolicy.isRetryable(CDRipWording.ejected))
    }
}

import Foundation
import Testing
@testable import UX_Music

/// The sentences the UX Sync sheet shows for a failed action, mapped from the contract failure code.
struct SyncFailureTextTests {
    private struct UnrelatedError: Error {}

    private func failure(_ code: String) -> ContractError {
        .failure(ContractFailure(code: code, message: "English message from Go", retryable: false))
    }

    private let peerUnreachable = "相手の端末につながりませんでした。同じネットワークにいて、相手の UX Music が起動しているか確かめてください。"

    @Test func aPairingWithAnUnreachableDependencyPointsAtThePeer() {
        #expect(SyncFailureText.message(for: failure("dependency_unavailable"), action: .pairing) == peerUnreachable)
    }

    @Test func aRunSyncWithAnUnreachableDependencyPointsAtThePeer() {
        #expect(SyncFailureText.message(for: failure("dependency_unavailable"), action: .runSync) == peerUnreachable)
    }

    @Test func aRevokeWithAnUnreachableDependencyPointsAtThePeer() {
        #expect(SyncFailureText.message(for: failure("dependency_unavailable"), action: .revoke) == peerUnreachable)
    }

    @Test func aPairingWithAStalePreconditionAsksForANewURI() {
        #expect(SyncFailureText.message(for: failure("precondition_failed"), action: .pairing)
            == "相手の端末を確かめられませんでした。相手の画面で新しい URI を出し直してください。")
    }

    @Test func aPairingWithAMissingInvitationAsksForANewURI() {
        #expect(SyncFailureText.message(for: failure("not_found"), action: .pairing)
            == "この URI は使えません。期限切れか、すでに使われています。相手の画面で新しい URI を出し直してください。")
    }

    @Test func aRevisionConflictSaysTheSettingsChangedAndWereReloaded() {
        #expect(SyncFailureText.message(for: failure("revision_conflict"), action: .cacheSave)
            == "設定がほかで変わりました。読み込み直しました。")
    }

    @Test func insufficientStorageSaysTheRunStopped() {
        #expect(SyncFailureText.message(for: failure("insufficient_storage"), action: .runSync)
            == "空き容量が足りないため止めました。")
    }

    @Test func aCancelledContractErrorSaysItWasCancelled() {
        #expect(SyncFailureText.message(for: ContractError.cancelled, action: .runSync) == "取り消しました。")
        #expect(SyncFailureText.message(for: failure("cancelled"), action: .pairing) == "取り消しました。")
    }

    @Test func aSwiftCancellationSaysItWasCancelled() {
        #expect(SyncFailureText.message(for: CancellationError(), action: .discovery) == "取り消しました。")
    }

    @Test func aBareContractFailureIsMappedToo() {
        let bare = ContractFailure(code: "insufficient_storage", message: "English", retryable: false)
        #expect(SyncFailureText.message(for: bare, action: .runSync) == "空き容量が足りないため止めました。")
    }

    @Test func anUnknownCodeKeepsTheCodeForSupport() {
        #expect(SyncFailureText.message(for: failure("internal_error"), action: .pairing)
            == "ペアリングできませんでした（internal_error）。")
        #expect(SyncFailureText.message(for: failure("rate_limited"), action: .discovery)
            == "端末を探せませんでした（rate_limited）。")
    }

    @Test func eachActionNamesItselfInJapanese() {
        #expect(SyncFailureText.message(for: failure("internal_error"), action: .deviceList)
            == "端末の一覧を取得できませんでした（internal_error）。")
        #expect(SyncFailureText.message(for: failure("internal_error"), action: .revoke)
            == "解除できませんでした（internal_error）。")
        #expect(SyncFailureText.message(for: failure("internal_error"), action: .runSync)
            == "同期できませんでした（internal_error）。")
        #expect(SyncFailureText.message(for: failure("internal_error"), action: .cacheLoad)
            == "保存設定を読み込めませんでした（internal_error）。")
        #expect(SyncFailureText.message(for: failure("internal_error"), action: .cacheSave)
            == "保存設定を保存できませんでした（internal_error）。")
    }

    @Test func aDependencyFailureOutsideThePeerActionsAsksToTryAgain() {
        #expect(SyncFailureText.message(for: failure("dependency_unavailable"), action: .cacheLoad)
            == "保存設定を読み込めませんでした（dependency_unavailable）。少し待ってからもう一度お試しください。")
    }

    @Test func aNonContractErrorNeverShowsEnglishText() {
        #expect(SyncFailureText.message(for: UnrelatedError(), action: .pairing) == "ペアリングできませんでした。")
        #expect(SyncFailureText.message(for: UnrelatedError(), action: .deviceList) == "端末の一覧を取得できませんでした。")
    }

    @Test func anInvalidPairingURITellsTheUserWhereToCopyIt() {
        #expect(SyncFailureText.invalidPairingURI
            == "URI の形式が正しくありません。相手の画面の「URI をコピー」で得た文字列を貼り付けてください。")
    }
}

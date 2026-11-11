import Foundation
import Testing
@testable import UX_Music

/// The `jobs.progress` event of a `runSync` job, and the summary a finished run shows.
struct SyncProgressEventTests {
    private func event(_ progress: String, kind: String = "jobs.progress") -> Data {
        Data(#"{"topic":"jobs","payload":{"kind":"\#(kind)","progress":\#(progress)}}"#.utf8)
    }

    @Test func aSyncTransferProgressEventIsDecodedForItsJob() throws {
        let parsed = try #require(SyncProgressEvent.parse(event(#"{"kind":"syncTransferProgress","jobId":"job_1","stage":"transferring","itemsDone":2,"itemsTotal":5,"bytesDone":"1572864","bytesTotal":"3145728","peerId":"dev_a","transferId":"plan_1","renditionId":"rend_1"}"#)))
        #expect(parsed.jobID == "job_1")
        #expect(parsed.progress == SyncProgressSnapshot(stage: "transferring", itemsDone: 2, itemsTotal: 5, bytesDone: 1_572_864, bytesTotal: 3_145_728))
    }

    @Test func theTotalsAreOptional() throws {
        let parsed = try #require(SyncProgressEvent.parse(event(#"{"kind":"syncTransferProgress","jobId":"job_1","stage":"preparing","itemsDone":0,"peerId":"d","transferId":"t","renditionId":"r"}"#)))
        #expect(parsed.progress == SyncProgressSnapshot(stage: "preparing", itemsDone: 0, itemsTotal: nil, bytesDone: nil, bytesTotal: nil))
    }

    @Test func otherProgressKindsAndOtherEventsAreNotDecoded() {
        #expect(SyncProgressEvent.parse(event(#"{"kind":"mtpTransferProgress","jobId":"j","stage":"preparing","itemsDone":0,"direction":"upload"}"#)) == nil)
        #expect(SyncProgressEvent.parse(event(#"{"kind":"syncTransferProgress","jobId":"","stage":"preparing","itemsDone":0,"peerId":"d","transferId":"t","renditionId":"r"}"#)) == nil)
        #expect(SyncProgressEvent.parse(Data(#"{"topic":"jobs","payload":{"kind":"jobs.completed","jobId":"j","status":"succeeded"}}"#.utf8)) == nil)
    }
}

struct SyncProgressTextTests {
    private func snapshot(_ stage: String, done: Int, total: Int? = nil, bytesDone: Int64? = nil, bytesTotal: Int64? = nil) -> SyncProgressSnapshot {
        SyncProgressSnapshot(stage: stage, itemsDone: done, itemsTotal: total, bytesDone: bytesDone, bytesTotal: bytesTotal)
    }

    @Test func aLineNamesTheStageAndTheItemCountAndAPercentage() {
        #expect(SyncProgressText.line(snapshot("transferring", done: 2, total: 5, bytesDone: 1_572_864, bytesTotal: 3_145_728))
                == "転送中 2 / 5 曲 — 50% (1.5 MB / 3.0 MB)")
    }

    @Test func withoutTotalsOnlyTheCountShows() {
        #expect(SyncProgressText.line(snapshot("preparing", done: 0)) == "準備中 0 曲")
    }

    @Test func smallSizesAreInKilobytesAndZeroIsBytes() {
        #expect(SyncProgressText.line(snapshot("committing", done: 1, total: 1, bytesDone: 2048, bytesTotal: 4096)) == "反映中 1 / 1 曲 — 50% (2.0 KB / 4.0 KB)")
        #expect(SyncProgressText.line(snapshot("verifying", done: 0, bytesDone: 0, bytesTotal: 0)) == "検証中 0 曲")
    }

    @Test func thePercentageNeverPassesAHundred() {
        #expect(SyncProgressText.line(snapshot("transferring", done: 1, total: 1, bytesDone: 9000, bytesTotal: 3000)).hasSuffix("100% (8.8 KB / 2.9 KB)"))
    }

    @Test func anUnknownStageSaysItIsBeingProcessed() {
        #expect(SyncProgressText.stageLabel("zzz") == "処理中")
        #expect(SyncProgressText.line(snapshot("zzz", done: 1)) == "処理中 1 曲")
    }
}

struct SyncRunSummaryTests {
    @Test func theItemCountsAreSummedAndThePauseReasonsListedOnce() {
        let summary = SyncRunSummary(items: [
            SyncItemTally(imported: 3, deferred: 1, rejected: 2, pauseReason: nil),
            SyncItemTally(imported: 4, deferred: 0, rejected: 0, pauseReason: "peerUnreachable"),
            SyncItemTally(imported: 0, deferred: 0, rejected: 0, pauseReason: "peerUnreachable"),
        ])
        #expect(summary.imported == 7)
        #expect(summary.deferred == 1)
        #expect(summary.rejected == 2)
        #expect(summary.pauseReasons == ["peerUnreachable"])
        #expect(summary.importedAny)
    }

    @Test func theTextSaysWhatHappenedAndWhyItStopped() {
        let summary = SyncRunSummary(items: [SyncItemTally(imported: 7, deferred: 1, rejected: 2, pauseReason: "insufficientStorage")])
        #expect(summary.text == "取り込み 7件 / 保留 1件 / 拒否 2件（空き容量が不足したため中断しました）")
    }

    @Test func theImportedCountIsNotLabelledAsTracks() {
        // Go's `imported` counts every applied entity (tracks, albums, playlists, tombstones), not tracks.
        let summary = SyncRunSummary(items: [SyncItemTally(imported: 14, deferred: 0, rejected: 0, pauseReason: nil)])
        #expect(summary.text == "取り込み 14件 / 保留 0件 / 拒否 0件")
        #expect(!summary.text.contains("曲"))
    }

    @Test func aRunWithNoItemsReportsZeros() {
        let summary = SyncRunSummary(items: [])
        #expect(summary.text == "取り込み 0件 / 保留 0件 / 拒否 0件")
        #expect(!summary.importedAny)
    }

    @Test func anUnknownPauseReasonIsShownAsItIs() {
        let summary = SyncRunSummary(items: [SyncItemTally(imported: 0, deferred: 0, rejected: 0, pauseReason: "newReason")])
        #expect(summary.text == "取り込み 0件 / 保留 0件 / 拒否 0件（newReason）")
    }
}

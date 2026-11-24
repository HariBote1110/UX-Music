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

struct ContractSyncAPIRunSyncTests {
    private func api(_ invoker: FakeInvoker, jobStatus: String, items: [String]) -> ContractSyncAPI {
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let operation = request["operationId"] as? String ?? ""
            let result: String
            var status = 200
            switch operation {
            case "runSync":
                status = 202
                result = #"{"jobId":"j1","operationId":"runSync","ownerDeviceId":"dev_1","status":"running","revision":"1","progress":{"stage":"running","itemsDone":0},"resumeCapability":"none"}"#
            case "getJob":
                let errorPart = jobStatus == "succeeded" ? "" : #","error":{"code":"internal_error","message":"peer lost","retryable":false}"#
                result = #"{"jobId":"j1","operationId":"runSync","ownerDeviceId":"dev_1","status":"\#(jobStatus)","revision":"1","progress":{"stage":"completed","itemsDone":\#(items.count)},"resumeCapability":"none"\#(errorPart)}"#
            case "listJobItems":
                result = #"{"items":[\#(items.joined(separator: ","))],"revision":"1","snapshotCursor":"c","eventWatermark":"0"}"#
            default:
                result = "{}"
            }
            let envelope = #"{"requestId":"\#(id)","ok":true,"status":\#(status),"result":{"apiMajor":1,"requestId":"\#(id)","operation":"\#(operation)","result":\#(result),"snapshotCursor":"c","eventWatermark":"0"}}"#
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: contractJSON(envelope)))
        }
        return ContractSyncAPI(transport: transport)
    }

    private let transferItem = #"{"itemId":"i1","status":"succeeded","result":{"kind":"syncTransferItemResult","peerDeviceId":"dev_b","direction":"pull","imported":2,"deferred":1,"rejected":0}}"#

    @Test func aFailedRunThrowsEvenWhenItRecordedItems() async throws {
        let invoker = FakeInvoker()
        let target = api(invoker, jobStatus: "failed", items: [transferItem])
        do {
            _ = try await target.runSync(peerID: "dev_b", direction: .pull, encoding: .original) { _ in }
            Issue.record("a failed run must throw, not return a success summary")
        } catch {
            #expect(ContractError.failure(in: error)?.message == "peer lost")
        }
    }

    @Test func aCancelledRunThrowsEvenWhenItRecordedItems() async throws {
        let invoker = FakeInvoker()
        let target = api(invoker, jobStatus: "cancelled", items: [transferItem])
        do {
            _ = try await target.runSync(peerID: "dev_b", direction: .pull, encoding: .original) { _ in }
            Issue.record("a cancelled run must throw, not return a success summary")
        } catch {
            #expect(ContractError.failure(in: error) != nil)
        }
    }

    @Test func aSucceededRunSummarisesItsItems() async throws {
        let invoker = FakeInvoker()
        let summary = try await api(invoker, jobStatus: "succeeded", items: [transferItem])
            .runSync(peerID: "dev_b", direction: .pull, encoding: .original) { _ in }
        #expect(summary.imported == 2 && summary.deferred == 1 && summary.rejected == 0)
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

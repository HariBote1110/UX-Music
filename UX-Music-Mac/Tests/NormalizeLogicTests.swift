import Foundation
import Testing
@testable import UX_Music

struct NormalizeGainTests {
    @Test func theTargetDefaultsAndItsRange() {
        #expect(NormalizeGain.defaultTarget == -18)
        #expect(NormalizeGain.targetRange == -24 ... -6)
        #expect(NormalizeGain.clamped(-3) == -6)
        #expect(NormalizeGain.clamped(-40) == -24)
        #expect(NormalizeGain.clamped(-18) == -18)
    }

    @Test func formatting() {
        #expect(NormalizeGain.lufsText(-18.456) == "-18.46 LUFS")
        #expect(NormalizeGain.gainText(5.5) == "+5.50 dB")
        #expect(NormalizeGain.gainText(-2) == "-2.00 dB")
        #expect(NormalizeGain.gainText(0) == "0.00 dB")
        #expect(NormalizeGain.targetText(-18) == "-18.0 LUFS")
    }
}

struct NormalizeProgressTests {
    @Test func countsFromZeroAndNeverPassesTheTotal() {
        var progress = NormalizeProgress(total: 3)
        #expect(progress.fraction == 0)
        progress.set(completed: 2)
        #expect(progress.label == "適用中 (2 / 3)")
        progress.set(completed: 9)
        #expect(progress.completed == 3)
        #expect(progress.fraction == 1)
    }

    @Test func anEmptyTotalHasZeroFraction() {
        #expect(NormalizeProgress(total: 0).fraction == 0)
    }
}

struct NormalizeLibrarySourceTests {
    /// The file source (with its audio on this Mac) is chosen by the contract's source kind, never by the path.
    @Test func onlyLocalFileTracksWithAudioHereAreNormalised() throws {
        let songs = try JSONDecoder().decode([Song].self, from: Data(#"""
        [{"id":"t-1","sourceType":"local","hasLocalAudio":true},{"id":"t-2","sourceType":"youtube","hasLocalAudio":true},{"id":"t-3","sourceType":"local","hasLocalAudio":false},{"id":"t-4"}]
        """#.utf8))
        #expect(NormalizeLibrarySource.trackIDs(in: songs) == ["t-1"])
    }
}

struct NormalizeWordingTests {
    @Test func theApplyConfirmationsNameTheirCountsAndTheLossyFormats() {
        #expect(NormalizeWording.clippingMessage(count: 2).contains("2個のWAV/FLACファイル"))
        #expect(NormalizeWording.lossyMessage.contains("MP3・AAC"))
        #expect(NormalizeWording.finishedNotice(succeeded: 2, failed: 0) == "適用が完了しました（2件）")
        #expect(NormalizeWording.finishedNotice(succeeded: 1, failed: 1) == "適用が完了しました（成功 1件、失敗 1件）")
    }
}

// MARK: - The contract mapping (`previewNormalisation` / `normaliseAudio` / jobs / grants)

struct NormalizeContractTests {
    @Test func theBodyCarriesTracksAndGrantsTogetherWithTheTargetAndNoProfile() throws {
        let request = NormalizeRequest(trackIDs: ["t-1"], grantIDs: ["g-a"], preventClipping: true, targetLUFS: -18,
                                       mode: .overwrite, backup: true, outputGrantID: nil)
        let body = ContractNormalizeBackend.body(for: request)
        #expect(body.trackIds == ["t-1"])
        #expect(body.grantIds == ["g-a"])
        #expect(body.preventClipping == true)
        #expect(body.targetMetric == .integratedLufs)
        #expect(body.targetValue == -18)
        #expect(body.outputMode == .overwrite)
        #expect(body.backup == true)
        #expect(body.outputGrantId == nil)
        #expect(body.preserveRelativeHierarchy == true)
        #expect(body.profile == nil)
    }

    @Test func aSeparateBodyNamesTheOutputFolderGrantAndOmitsEmptyLists() throws {
        let request = NormalizeRequest(trackIDs: [], grantIDs: ["g-a"], preventClipping: false, targetLUFS: -14,
                                       mode: .folder, backup: true, outputGrantID: "out-1")
        let body = ContractNormalizeBackend.body(for: request)
        #expect(body.trackIds == nil)
        #expect(body.grantIds == ["g-a"])
        #expect(body.outputMode == .separate)
        #expect(body.outputGrantId == "out-1")
        #expect(body.backup == false)
    }

    @Test func aJobEventNamesItsJobAndEitherTheChangedItemOrTheEnd() throws {
        let changed = try #require(NormalizeJobEvent.parse(Data(#"{"topic":"jobs","kind":"jobs.itemChanged","payload":{"kind":"jobs.itemChanged","jobId":"j1","itemId":"i1","resultKind":"normalisationItemResult"}}"#.utf8)))
        #expect(changed == .itemChanged(jobID: "j1"))
        let finished = try #require(NormalizeJobEvent.parse(Data(#"{"topic":"jobs","kind":"jobs.completed","payload":{"kind":"jobs.completed","jobId":"j1","jobRevision":"3","status":"partiallySucceeded","resultKind":"normalisationResult"}}"#.utf8)))
        #expect(finished == .completed(jobID: "j1", status: "partiallySucceeded"))
        #expect(NormalizeJobEvent.parse(Data(#"{"topic":"library","kind":"library.changed","payload":{"kind":"library.changed"}}"#.utf8)) == nil)
    }

    @Test func droppedPathsPostToGrantDroppedFilesAndGetTheGrantsBack() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let result = #"{"grants":[{"grantId":"g-1","displayName":"a.flac","kind":"file","expiresAt":"2026-11-08T12:00:00Z"}],"status":"selected"}"#
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0,
                                                             json: successCompletion(id, operation: "grantDroppedFiles", result: result)))
        }
        let grants = try await ContractNormalizeBackend(transport: transport).grantDroppedFiles(paths: ["/m/a.flac"])
        #expect(grants == [NormalizeGrant(id: "g-1", name: "a.flac", isFolder: false)])
        let sent = try #require(invoker.sent.first?.request)
        #expect(sent["operationId"] as? String == "grantDroppedFiles")
        let body = (sent["input"] as? [String: Any])?["body"] as? [String: Any]
        #expect(body?["paths"] as? [String] == ["/m/a.flac"])
    }

    @Test func cancelReadsTheJobsRevisionAndPostsCancelJobWithIt() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let operation = request["operationId"] as? String ?? ""
            let job = #"{"jobId":"j1","operationId":"normaliseAudio","ownerDeviceId":"dev","status":"running","revision":"2","progress":{"stage":"running","itemsDone":0},"resumeCapability":"none"}"#
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0,
                                                             json: successCompletion(id, operation: operation, result: job)))
        }
        try await ContractNormalizeBackend(transport: transport).cancelJob("j1")
        let sent = invoker.sent.map { $0.request }
        #expect(sent.map { $0["operationId"] as? String } == ["getJob", "cancelJob"])
        #expect((sent[1]["input"] as? [String: Any])?["path"] as? [String: String] == ["id": "j1"])
        let body = (sent[1]["input"] as? [String: Any])?["body"] as? [String: Any]
        #expect(body?["expectedRevision"] as? String == "2")
    }

    @Test func theNormalisationOperationsAreInTheRouteTable() {
        for operation in ["selectLocalFiles", "grantDroppedFiles", "previewNormalisation", "normaliseAudio", "getJob",
                          "listJobItems", "cancelJob", "getDependencies", "subscribeEvents"] {
            #expect(ContractRoutes.route(for: operation) != nil, "\(operation) has no route")
        }
    }
}

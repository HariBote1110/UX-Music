import Foundation
import Testing
import UXMAPIClient
@testable import UX_Music

// P4-K6-M7: YouTube add and playlist import through the contract. A fake `uxm_invoke` answers each operation; jobs are
// answered `202`, then read back with `getJob` and `listJobItems`.

private let jobOperations: Set<String> = ["resolveYouTube", "importYouTubePlaylist"]

private func jobJSON(_ id: String, operation: String, result: String?) -> String {
    let resultPart = result.map { #","result":\#($0)"# } ?? ""
    return #"{"jobId":"\#(id)","operationId":"\#(operation)","ownerDeviceId":"dev_1","status":"succeeded","revision":"1","progress":{"stage":"completed","itemsDone":0},"resumeCapability":"none"\#(resultPart)}"#
}

private func itemsJSON(_ items: [String]) -> String {
    #"{"items":[\#(items.joined(separator: ","))],"revision":"1","snapshotCursor":"c","eventWatermark":"0"}"#
}

private func youTubeItem(_ itemID: String, videoID: String, status: String, reason: String = "", title: String? = nil) -> String {
    let titlePart = title.map { #","title":"\#($0)""# } ?? ""
    return #"{"itemId":"\#(itemID)","status":"\#(status)","result":{"kind":"youTubeImportItemResult","videoId":"\#(videoID)","skipReason":"\#(reason)"\#(titlePart)}}"#
}

/// A backend over a fake invoker. `reply` answers first; the defaults answer a job as accepted and succeeded.
private func backend(_ invoker: FakeInvoker, reply: @escaping @Sendable (_ operation: String, _ request: [String: Any]) -> String? = { _, _ in nil },
                     jobResult: String?, items: [String] = []) -> ContractYouTubeBackend {
    let transport = ContractTransport(invoker: invoker)
    invoker.respond = { request, handle in
        let id = request["requestId"] as? String ?? ""
        let operation = request["operationId"] as? String ?? ""
        let result: String
        var status = 200
        if let answer = reply(operation, request) {
            result = answer
        } else if operation == "subscribeEvents" {
            result = "{}"
        } else if operation == "getJob" {
            let sent = invoker.sent.compactMap { $0.request["operationId"] as? String }
            let job = sent.last(where: { jobOperations.contains($0) }) ?? "resolveYouTube"
            result = jobJSON("j1", operation: job, result: jobResult)
        } else if operation == "listJobItems" {
            result = itemsJSON(items)
        } else if jobOperations.contains(operation) {
            status = 202
            result = jobJSON("j1", operation: operation, result: nil)
        } else {
            result = #"{"id":"t9","revision":"1","title":"Song","artists":[],"metadata":{"artistText":"","albumArtistText":"","genreText":"","composerText":"","genres":[],"composers":[],"originalTechnicalMetadata":{"format":"mp3","formatLabel":"MP3"}},"source":{"kind":"youtube","videoId":"AAAAAAAAAAA","canonicalUrl":"https://www.youtube.com/watch?v=AAAAAAAAAAA","presentationHint":"video","playback":"officialEmbed"},"availability":{"state":"local","localAudio":false,"remoteDeviceIds":[],"playable":true,"revision":"1"},"statistics":{"playCount":"0"}}"#
        }
        let envelope = #"{"requestId":"\#(id)","ok":true,"status":\#(status),"result":{"apiMajor":1,"requestId":"\#(id)","operation":"\#(operation)","result":\#(result),"snapshotCursor":"c","eventWatermark":"0"}}"#
        transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: contractJSON(envelope)))
    }
    return ContractYouTubeBackend(transport: transport)
}

private let resolution = #"{"kind":"youTubeResolutionResult","videoId":"AAAAAAAAAAA","title":"Hello Video","canonicalUrl":"https://www.youtube.com/watch?v=AAAAAAAAAAA","captions":[]}"#

struct ContractYouTubeBackendTests {
    @Test func addResolvesThenRegistersWithTheResolutionJobID() async throws {
        let invoker = FakeInvoker()
        let outcome = try await backend(invoker, jobResult: resolution).add(url: "https://youtu.be/AAAAAAAAAAA")
        #expect(outcome == YouTubeAddOutcome(trackID: "t9", title: "Hello Video"))
        let sent = invoker.sent.map { $0.request }
        #expect(sent.compactMap { $0["operationId"] as? String }.filter { $0 == "resolveYouTube" || $0 == "registerYouTube" } == ["resolveYouTube", "registerYouTube"])
        let resolve = try #require(sent.first { ($0["operationId"] as? String) == "resolveYouTube" })
        let resolveBody = try #require((resolve["input"] as? [String: Any])?["body"] as? [String: Any])
        #expect(resolveBody["url"] as? String == "https://youtu.be/AAAAAAAAAAA")
        #expect(resolveBody["captionPreference"] == nil)
        let register = try #require(sent.first { ($0["operationId"] as? String) == "registerYouTube" })
        let registerBody = try #require((register["input"] as? [String: Any])?["body"] as? [String: Any])
        #expect(registerBody["resolutionJobId"] as? String == "j1")
    }

    @Test func aFailedResolutionThrowsItsMessageAndRegistersNothing() async throws {
        let invoker = FakeInvoker()
        let failed = #"{"jobId":"j1","operationId":"resolveYouTube","ownerDeviceId":"dev_1","status":"failed","revision":"1","progress":{"stage":"completed","itemsDone":0},"resumeCapability":"none","error":{"code":"internal_error","message":"動画が見つかりません","retryable":false}}"#
        let target = backend(invoker, reply: { operation, _ in operation == "getJob" ? failed : nil }, jobResult: nil)
        do {
            _ = try await target.add(url: "https://youtu.be/AAAAAAAAAAA")
            Issue.record("a failed resolution must throw")
        } catch {
            #expect(ContractError.failure(in: error)?.message == "動画が見つかりません")
        }
        #expect(!invoker.sent.contains { ($0.request["operationId"] as? String) == "registerYouTube" })
    }

    @Test func importCountsSkippedTitlesReasonsAndThePlaylist() async throws {
        let invoker = FakeInvoker()
        let result = #"{"kind":"youTubePlaylistImportResult","importedCount":2,"updatedCount":1,"skippedCount":2,"playlistId":"pl1","playlistTitle":"お気に入り","itemsPageRef":{"cursor":"c","resource":"r","snapshotRevision":"1"}}"#
        let items = [youTubeItem("i1", videoID: "v1", status: "succeeded"),
                     youTubeItem("i2", videoID: "v2", status: "skipped", reason: "private", title: "Hidden"),
                     youTubeItem("i3", videoID: "v3", status: "skipped", reason: "unavailable")]
        let outcome = try await backend(invoker, jobResult: result, items: items).importPlaylist(url: "https://www.youtube.com/playlist?list=PL1")
        #expect(outcome.playlistID == "pl1")
        #expect(outcome.playlistTitle == "お気に入り")
        #expect(outcome.importedCount == 2 && outcome.updatedCount == 1 && outcome.skippedCount == 2)
        // A skipped item without a title is named by its video id.
        #expect(outcome.skipped == [.init(title: "Hidden", reason: "private"), .init(title: "v3", reason: "unavailable")])
        let sent = invoker.sent.compactMap { $0.request["operationId"] as? String }
        #expect(sent.contains("importYouTubePlaylist"))
        #expect(!sent.contains("resolveYouTube"))
    }

    @Test func aFailedItemsReadStillReportsTheImport() async throws {
        let invoker = FakeInvoker()
        let result = #"{"kind":"youTubePlaylistImportResult","importedCount":3,"updatedCount":0,"skippedCount":1,"playlistId":"pl1","playlistTitle":"お気に入り","itemsPageRef":{"cursor":"c","resource":"r","snapshotRevision":"1"}}"#
        // The import itself has finished when its items are read, so a broken items answer loses only
        // the skipped detail, not the outcome (a failure here would invite a duplicate import).
        let outcome = try await backend(invoker, reply: { operation, _ in operation == "listJobItems" ? "broken" : nil },
                                        jobResult: result).importPlaylist(url: "https://www.youtube.com/playlist?list=PL1")
        #expect(outcome.playlistID == "pl1")
        #expect(outcome.importedCount == 3 && outcome.skippedCount == 1)
        #expect(outcome.skipped.isEmpty)
    }

    @Test func aPlaylistImportSendsOnlyTheURL() async throws {
        let invoker = FakeInvoker()
        let result = #"{"kind":"youTubePlaylistImportResult","importedCount":0,"updatedCount":0,"skippedCount":0,"playlistId":"pl1","playlistTitle":"p","itemsPageRef":{"cursor":"c","resource":"r","snapshotRevision":"1"}}"#
        _ = try await backend(invoker, jobResult: result).importPlaylist(url: "https://www.youtube.com/playlist?list=PL1")
        let request = try #require(invoker.sent.first { ($0.request["operationId"] as? String) == "importYouTubePlaylist" })
        let body = try #require((request.request["input"] as? [String: Any])?["body"] as? [String: Any])
        #expect(body["url"] as? String == "https://www.youtube.com/playlist?list=PL1")
        #expect(body["playlistId"] == nil)
    }
}

import Foundation
import Testing
import UXMAPIClient
@testable import UX_Music

// P4-K6-M6: 情報を編集 through the contract. A fake `uxm_invoke` answers each operation. Jobs are answered `202`; their items
// come from `listJobItems`, whose answer the test chooses from the operations sent so far.

private let jobOperations: Set<String> = ["importLocalFiles", "updateTrackMetadata", "reloadTrackTags"]
private let infrastructureOperations: Set<String> = ["subscribeEvents", "getJob", "listJobItems"]

private func snapshotJSON(revision: String = "7", items: [String]) -> String {
    #"{"revision":"\#(revision)","items":[\#(items.joined(separator: ","))]}"#
}

/// One `TrackMetadataItem`. `writable` and `mismatched` are Go's field names.
private func itemJSON(_ trackID: String, artist: String = "Band", releaseDate: String = #"{"precision":"day","year":2001,"month":3,"day":4}"#,
                      writable: [String] = ["title", "albumTitle", "artistText", "albumArtistText", "genreText", "composerText", "releaseDate",
                                            "trackNumber", "trackTotal", "discNumber", "discTotal"],
                      mismatched: [String] = [], tagWritable: Bool = true, reason: String? = nil) -> String {
    let writableJSON = writable.map { "\"\($0)\"" }.joined(separator: ",")
    let mismatchedJSON = mismatched.map { "\"\($0)\"" }.joined(separator: ",")
    let reasonJSON = reason.map { #","unwritableReason":"\#($0)""# } ?? ""
    return #"{"trackId":"\#(trackID)","metadata":{"artistText":"\#(artist)","albumArtistText":"","genreText":"Rock","composerText":"","releaseDate":\#(releaseDate),"trackNumber":3,"trackTotal":0,"discNumber":0,"discTotal":0,"genres":[],"composers":[],"originalTechnicalMetadata":{"format":"mp3","formatLabel":"MP3","byteSize":"8000000","sampleRateHz":44100,"bitDepth":16}},"mixedFields":[],"writableFields":[\#(writableJSON)],"mismatchedFields":[\#(mismatchedJSON)],"tagWritable":\#(tagWritable)\#(reasonJSON),"durationSeconds":201.5,"bitrateBitsPerSecond":320000}"#
}

private func jobJSON(_ operation: String, status: String = "succeeded", error: String? = nil) -> String {
    let errorPart = error.map { #","error":{"code":"internal_error","message":"\#($0)","retryable":false}"# } ?? ""
    return #"{"jobId":"j1","operationId":"\#(operation)","ownerDeviceId":"dev_1","status":"\#(status)","revision":"1","progress":{"stage":"completed","itemsDone":0},"resumeCapability":"none"\#(errorPart)}"#
}

private func itemsJSON(_ items: [String]) -> String {
    #"{"items":[\#(items.joined(separator: ","))],"revision":"1","snapshotCursor":"c","eventWatermark":"0"}"#
}

private func metadataItem(_ itemID: String, track: String, status: String = "succeeded", libraryOnly: Bool = false, error: String? = nil) -> String {
    let errorPart = error.map { #","error":{"code":"internal_error","message":"\#($0)","retryable":false}"# } ?? ""
    return #"{"itemId":"\#(itemID)","status":"\#(status)","result":{"kind":"metadataUpdateItemResult","trackId":"\#(track)","libraryOnly":\#(libraryOnly)}\#(errorPart)}"#
}

private let artworkItem = #"{"itemId":"art","status":"succeeded","result":{"kind":"artworkImportItemResult","artworkId":"art1","assetId":"0123456789abcdef0123456789abcdef","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","byteSize":"10","mediaType":"image/png"}}"#

private func selection(_ grants: [String], status: String = "selected") -> String {
    #"{"grants":[\#(grants.joined(separator: ","))],"status":"\#(status)"}"#
}

private let coverGrant = #"{"grantId":"g1","displayName":"cover.png","kind":"file","expiresAt":"2026-11-09T00:00:00Z"}"#

/// The backend over a fake invoker. `reply` answers first; the defaults answer the read back after an update with revision 8,
/// a job as accepted and succeeded, and an empty item list.
private func backend(_ invoker: FakeInvoker, songs: [Song] = [metadataSong("a"), metadataSong("b"), metadataSong("c")],
                     reply: @escaping @Sendable (_ operation: String, _ sent: [String]) -> String? = { _, _ in nil }) -> ContractMetadataBackend {
    let transport = ContractTransport(invoker: invoker)
    invoker.respond = { request, handle in
        let id = request["requestId"] as? String ?? ""
        let operation = request["operationId"] as? String ?? ""
        let sent = invoker.sent.compactMap { $0.request["operationId"] as? String }
        let result: String
        if let answer = reply(operation, sent) {
            result = answer
        } else if operation == "subscribeEvents" {
            result = "{}"
        } else if operation == "getTrackMetadata" {
            result = snapshotJSON(revision: "8", items: [itemJSON("a")])
        } else if operation == "getJob" {
            result = jobJSON(sent.last(where: { jobOperations.contains($0) }) ?? "updateTrackMetadata")
        } else if operation == "listJobItems" {
            result = itemsJSON([])
        } else if jobOperations.contains(operation) {
            result = jobJSON(operation)
        } else {
            result = "{}"
        }
        let status = jobOperations.contains(operation) ? 202 : 200
        let envelope = #"{"requestId":"\#(id)","ok":true,"status":\#(status),"result":{"apiMajor":1,"requestId":"\#(id)","operation":"\#(operation)","result":\#(result),"snapshotCursor":"c","eventWatermark":"0"}}"#
        transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: contractJSON(envelope)))
    }
    return ContractMetadataBackend(transport: transport, songs: songs)
}

/// The body of the last call to `operation`.
private func body(_ invoker: FakeInvoker, _ operation: String) throws -> [String: Any] {
    let call = try #require(invoker.sent.last { $0.request["operationId"] as? String == operation })
    return try #require((call.request["input"] as? [String: Any])?["body"] as? [String: Any])
}

/// The operations sent, without the event subscription and the job reads.
private func operations(_ invoker: FakeInvoker) -> [String] {
    invoker.sent.compactMap { $0.request["operationId"] as? String }.filter { !infrastructureOperations.contains($0) }
}

private func update(fields: [String: String] = [:], releaseDates: [String: ReleaseDateChange] = [:], artwork: ArtworkChange? = nil,
                    songIDs: [String] = ["a"]) -> SongMetadataUpdateRequest {
    SongMetadataUpdateRequest(songIDs: songIDs, expectedRevision: "7", fields: fields, releaseDates: releaseDates, artwork: artwork)
}

struct ContractMetadataBackendTests {
    // MARK: Reading

    @Test func readFillsTheSheetFromTheItemsAndKeepsWhatGoAcceptsWritable() async throws {
        let invoker = FakeInvoker()
        let json = snapshotJSON(items: [itemJSON("a", writable: ["title", "artistText", "releaseDate"])])
        let snapshot = try await backend(invoker, reply: { operation, _ in operation == "getTrackMetadata" ? json : nil }).snapshot(songIDs: ["a"])
        #expect(snapshot.revision == "7")
        let entry = try #require(snapshot.entries.first)
        #expect(entry.songID == "a")
        #expect(entry.title == "A")
        #expect(entry.value(.title) == "A")
        #expect(entry.value(.artist) == "Band")
        #expect(entry.value(.genre) == "Rock")
        #expect(entry.value(.year) == "2001")
        #expect(entry.value(.trackNumber) == "3")
        #expect(entry.value(.trackTotal) == "")
        #expect(entry.releaseDate == MetadataReleaseDate(precision: "day", year: 2001, month: 3, day: 4))
        #expect(entry.writableFields == [.title, .artist, .year])
        #expect(entry.info.bitrate == 320 && entry.info.duration == 201.5)
        #expect(entry.info.format == "MP3" && entry.info.sampleRate == 44100 && entry.info.bitDepth == 16 && entry.info.fileSize == 8_000_000)
        #expect(invoker.sent.first?.request["operationId"] as? String == "getTrackMetadata")
    }

    @Test func aMismatchNamesTheFieldsAndTheArtwork() async throws {
        let invoker = FakeInvoker()
        let json = snapshotJSON(items: [itemJSON("a", mismatched: ["title", "album", "releaseDate", "artwork"])])
        let snapshot = try await backend(invoker, reply: { operation, _ in operation == "getTrackMetadata" ? json : nil }).snapshot(songIDs: ["a"])
        let entry = try #require(snapshot.entries.first)
        #expect(entry.mismatch == [.title, .album, .year])
        #expect(entry.artworkMismatch)
    }

    @Test func aSongGoCannotWriteToItsFileSaysWhy() async throws {
        let invoker = FakeInvoker()
        let json = snapshotJSON(items: [itemJSON("a", tagWritable: false, reason: "file tags are not writable")])
        let snapshot = try await backend(invoker, reply: { operation, _ in operation == "getTrackMetadata" ? json : nil }).snapshot(songIDs: ["a"])
        let entry = try #require(snapshot.entries.first)
        #expect(!entry.tagWritable)
        #expect(entry.tagReason == "file tags are not writable")
    }

    @Test func aSnapshotSpanningTwoChunksKeepsTheOneRevision() async throws {
        let invoker = FakeInvoker()
        let ids = (0..<201).map { "s\($0)" }
        let snapshot = try await backend(invoker, reply: { operation, _ in
            operation == "getTrackMetadata" ? snapshotJSON(revision: "7", items: [itemJSON("a")]) : nil
        }).snapshot(songIDs: ids)
        #expect(snapshot.revision == "7")
        #expect(snapshot.entries.count == 2)
    }

    @Test func aLibraryChangeBetweenSnapshotChunksFailsTheRead() async throws {
        let invoker = FakeInvoker()
        let ids = (0..<201).map { "s\($0)" }
        let target = backend(invoker, reply: { operation, sent in
            guard operation == "getTrackMetadata" else { return nil }
            // The first chunk reads revision 7, the second one 8: the library moved in between.
            let reads = sent.filter { $0 == "getTrackMetadata" }.count
            return snapshotJSON(revision: reads <= 1 ? "7" : "8", items: [itemJSON("a")])
        })
        do {
            _ = try await target.snapshot(songIDs: ids)
            Issue.record("a snapshot mixing two revisions must fail instead of reporting the newer one")
        } catch {
            #expect(ContractError.failure(in: error)?.code == "conflict")
        }
    }

    @Test func aNumberFieldParsesClearsAndRejectsText() throws {
        let set = try ContractMetadataBackend.patch(fields: ["trackNumber": "5"], releaseDate: nil)
        guard case .set(let value)? = set.trackNumber else { Issue.record("a number must be a set patch"); return }
        #expect(value.value == 5)
        let cleared = try ContractMetadataBackend.patch(fields: ["trackNumber": ""], releaseDate: nil)
        guard case .clear? = cleared.trackNumber else { Issue.record("an empty number must clear"); return }
        do {
            _ = try ContractMetadataBackend.patch(fields: ["trackNumber": "12a"], releaseDate: nil)
            Issue.record("a malformed number must not silently become a clear")
        } catch {
            #expect(error is ContractError)
        }
    }

    // MARK: Updating

    @Test func anAlbumEditSendsTheAlbumTitleAndNoAlbumID() async throws {
        let invoker = FakeInvoker()
        _ = try await backend(invoker).update(update(fields: ["album": "Live"]))
        let sent = try body(invoker, "updateTrackMetadata")
        #expect(sent["expectedRevision"] as? String == "7")
        #expect(sent["writeTags"] as? Bool == true)
        #expect(sent["trackIds"] as? [String] == ["a"])
        #expect(sent["artworkId"] == nil)
        let patch = try #require(sent["patch"] as? [String: Any])
        let album = try #require(patch["albumTitle"] as? [String: Any])
        #expect(album["kind"] as? String == "set" && album["value"] as? String == "Live")
        #expect(patch["albumId"] == nil)
    }

    @Test func aClearedAlbumSendsAClearedAlbumTitle() async throws {
        let invoker = FakeInvoker()
        _ = try await backend(invoker).update(update(fields: ["album": ""]))
        let album = try #require((try body(invoker, "updateTrackMetadata")["patch"] as? [String: Any])?["albumTitle"] as? [String: Any])
        #expect(album["kind"] as? String == "clear")
    }

    @Test func aYearEditSendsTheReleaseDateTheDraftWorkedOut() async throws {
        let invoker = FakeInvoker()
        _ = try await backend(invoker).update(update(releaseDates: ["a": .set(MetadataReleaseDate(precision: "day", year: 1999, month: 3, day: 4))]))
        let date = try #require((try body(invoker, "updateTrackMetadata")["patch"] as? [String: Any])?["releaseDate"] as? [String: Any])
        #expect(date["kind"] as? String == "set")
        let value = try #require(date["value"] as? [String: Any])
        #expect(value["precision"] as? String == "day" && value["year"] as? Int == 1999 && value["month"] as? Int == 3 && value["day"] as? Int == 4)
    }

    @Test func clearingTheYearClearsTheReleaseDate() async throws {
        let invoker = FakeInvoker()
        _ = try await backend(invoker).update(update(releaseDates: ["a": .clear]))
        let date = try #require((try body(invoker, "updateTrackMetadata")["patch"] as? [String: Any])?["releaseDate"] as? [String: Any])
        #expect(date["kind"] as? String == "clear")
    }

    @Test func aMixedYearIsSentPerDateWithTheRevisionReadBetweenUpdates() async throws {
        let invoker = FakeInvoker()
        _ = try await backend(invoker).update(update(releaseDates: ["a": .set(MetadataReleaseDate(precision: "year", year: 1999)),
                                                                    "b": .set(MetadataReleaseDate(precision: "year", year: 2000))],
                                                     songIDs: ["a", "b"]))
        let updates = invoker.sent.filter { $0.request["operationId"] as? String == "updateTrackMetadata" }
        #expect(updates.count == 2)
        let trackIDs = updates.compactMap { (($0.request["input"] as? [String: Any])?["body"] as? [String: Any])?["trackIds"] as? [String] }
        #expect(trackIDs == [["a"], ["b"]])
        let revisions = updates.compactMap { (($0.request["input"] as? [String: Any])?["body"] as? [String: Any])?["expectedRevision"] as? String }
        #expect(revisions == ["7", "8"])
    }

    @Test func aReplacedArtworkIsImportedFirstAndItsIDGoesWithTheUpdate() async throws {
        let invoker = FakeInvoker()
        _ = try await backend(invoker, reply: { operation, sent in
            operation == "listJobItems" ? itemsJSON([sent.contains("updateTrackMetadata") ? metadataItem("m1", track: "a") : artworkItem]) : nil
        }).update(update(fields: ["title": "X"], artwork: .replace(ArtworkGrant(id: "g9", name: "cover.png"))))
        #expect(operations(invoker) == ["importLocalFiles", "updateTrackMetadata", "getTrackMetadata"])
        let imported = try body(invoker, "importLocalFiles")
        #expect(imported["grantIds"] as? [String] == ["g9"])
        #expect(imported["purpose"] as? String == "artwork")
        let artwork = try #require(try body(invoker, "updateTrackMetadata")["artworkId"] as? [String: Any])
        #expect(artwork["kind"] as? String == "set" && artwork["value"] as? String == "art1")
    }

    @Test func aRemovedArtworkSendsAClearedArtworkID() async throws {
        let invoker = FakeInvoker()
        _ = try await backend(invoker).update(update(artwork: .remove))
        #expect(operations(invoker) == ["updateTrackMetadata", "getTrackMetadata"])
        let artwork = try #require(try body(invoker, "updateTrackMetadata")["artworkId"] as? [String: Any])
        #expect(artwork["kind"] as? String == "clear")
    }

    @Test func theResultSplitsUpdatedLibraryOnlyAndFailedByTrackID() async throws {
        let invoker = FakeInvoker()
        let result = try await backend(invoker, reply: { operation, _ in
            operation == "listJobItems" ? itemsJSON([metadataItem("i1", track: "a"),
                                                     metadataItem("i2", track: "b", status: "failed", libraryOnly: true, error: "tag writeback unavailable"),
                                                     metadataItem("i3", track: "c", status: "failed", error: "busy")]) : nil
        }).update(update(fields: ["title": "X"], songIDs: ["a", "b", "c"]))
        // A library-only song carries an error too, but it is not a failure.
        #expect(result.updated == ["a"])
        #expect(result.libraryOnly == ["b"])
        #expect(result.failed == [SongMetadataFailure(songID: "c", title: "C", error: "busy")])
        #expect(result.revision == "8")
    }

    @Test func aJobThatFailedWithoutItemsThrowsItsError() async throws {
        let invoker = FakeInvoker()
        let target = backend(invoker, reply: { operation, _ in operation == "getJob" ? jobJSON("updateTrackMetadata", status: "failed", error: "disk full") : nil })
        do {
            _ = try await target.update(update(fields: ["title": "X"]))
            Issue.record("a failed job must throw")
        } catch {
            #expect(ContractError.failure(in: error)?.message == "disk full")
        }
    }

    // MARK: Reloading and artwork choice

    @Test func reloadingTagsSendsReloadTrackTagsForTheSongs() async throws {
        let invoker = FakeInvoker()
        let result = try await backend(invoker, reply: { operation, _ in
            operation == "listJobItems" ? itemsJSON([metadataItem("i1", track: "a")]) : nil
        }).reloadTags(songIDs: ["a"])
        #expect(operations(invoker) == ["reloadTrackTags"])
        #expect(try body(invoker, "reloadTrackTags")["trackIds"] as? [String] == ["a"])
        #expect(result.updated == ["a"] && result.failed.isEmpty)
    }

    @Test func choosingArtworkUsesTheArtworkSelection() async throws {
        let invoker = FakeInvoker()
        let chosen = try await backend(invoker, reply: { operation, _ in
            operation == "selectLocalFiles" ? selection([coverGrant]) : nil
        }).chooseArtwork()
        #expect(chosen == ArtworkGrant(id: "g1", name: "cover.png"))
        let asked = try body(invoker, "selectLocalFiles")
        #expect(asked["kind"] as? String == "file" && asked["purpose"] as? String == "artwork")
    }

    @Test func aCancelledArtworkDialogChoosesNothing() async throws {
        let invoker = FakeInvoker()
        let chosen = try await backend(invoker, reply: { operation, _ in
            operation == "selectLocalFiles" ? selection([], status: "cancelled") : nil
        }).chooseArtwork()
        #expect(chosen == nil)
    }

    @Test func aDroppedImageIsGrantedByItsPath() async throws {
        let invoker = FakeInvoker()
        let grant = try await backend(invoker, reply: { operation, _ in
            operation == "grantDroppedFiles" ? selection([coverGrant]) : nil
        }).grantDroppedArtwork(path: "/Users/a/cover.png")
        #expect(grant == ArtworkGrant(id: "g1", name: "cover.png"))
        #expect(try body(invoker, "grantDroppedFiles")["paths"] as? [String] == ["/Users/a/cover.png"])
    }

    // MARK: Legacy channels

    @Test func noLegacyMetadataChannelIsLeft() {
        let names = CoreClient.methodNames.map(\.name)
        #expect(!names.contains("GetSongMetadata"))
        #expect(!names.contains("UpdateSongMetadata"))
        #expect(!names.contains("ReloadSongTagsFromFile"))
    }
}

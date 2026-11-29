import Foundation
import Testing
@testable import UX_Music

private func json(_ literal: String) throws -> JSONValue { try JSONDecoder().decode(JSONValue.self, from: Data(literal.utf8)) }

struct MTPConnectionParsingTests {
    @Test func aConnectedPayloadCarriesTheNameAndStorages() throws {
        let connection = try #require(MTPConnection.parse(try json("""
        {"device":{"name":"NW-A306","mtpDeviceInfo":{"Model":"NW-A306"}},
         "storages":[{"id":65537,"free":1073741824,"total":4294967296,"description":"内部ストレージ"},
                     {"id":65538,"free":0,"total":0,"description":"SD"}]}
        """)))
        #expect(connection.name == "NW-A306")
        #expect(connection.storages.count == 2)
        #expect(connection.primaryStorage == MTPStorage(id: 65537, free: 1_073_741_824, total: 4_294_967_296, description: "内部ストレージ"))
    }

    @Test func getMTPDevicesWithoutADeviceMeansNothingIsConnected() throws {
        #expect(MTPConnection.parse(try json(#"{"device":null,"storages":[]}"#)) == nil)
        #expect(MTPConnection.parse(.null) == nil)
        #expect(MTPConnection.parse(try json(#"{"storages":[]}"#)) == nil)
    }

    @Test func aMissingOrEmptyNameFallsBackToGosDefault() throws {
        #expect(MTPConnection.parse(try json(#"{"device":{},"storages":[]}"#))?.name == "MTP Device")
        #expect(MTPConnection.parse(try json(#"{"device":{"name":""},"storages":[]}"#))?.name == "MTP Device")
    }

    @Test func missingStoragesAreAnEmptyList() throws {
        let connection = try #require(MTPConnection.parse(try json(#"{"device":{"name":"X"}}"#)))
        #expect(connection.storages.isEmpty)
        #expect(connection.primaryStorage == nil)
    }

    @Test func aBrokenStorageEntryIsSkippedWithoutLosingTheDevice() throws {
        let connection = try #require(MTPConnection.parse(try json("""
        {"device":{"name":"X"},"storages":[{"free":1},{"id":7,"free":5.0,"total":10,"description":null}]}
        """)))
        #expect(connection.storages == [MTPStorage(id: 7, free: 5, total: 10, description: "")])
    }

    @Test func eventDataParsesLikeAReturnValue() {
        let data = Data(#"{"device":{"name":"Walkman"},"storages":[]}"#.utf8)
        #expect(MTPConnection.parse(data: data)?.name == "Walkman")
        #expect(MTPConnection.parse(data: Data("null".utf8)) == nil)
        #expect(MTPConnection.parse(data: Data("garbage".utf8)) == nil)
    }
}

struct MTPWalkParsingTests {
    @Test func walkResultsAreReadFromTheDataArray() throws {
        let entries = MTPFileEntry.parseWalk(try json("""
        {"data":[{"name":"Music","path":"/Music","size":0,"isFolder":true,"date":"2026-01-02T03:04:05Z"},
                 {"name":"a.flac","path":"/a.flac","size":1234,"isFolder":false,"date":""}]}
        """))
        #expect(entries.count == 2)
        #expect(entries[0].isFolder)
        #expect(entries[0].id == "/Music")
        #expect(entries[1].size == 1234)
    }

    @Test func aNullDataArrayIsAnEmptyFolder() throws {
        #expect(MTPFileEntry.parseWalk(try json(#"{"data":null}"#)).isEmpty)
        #expect(MTPFileEntry.parseWalk(.null).isEmpty)
    }

    @Test func anEntryWithoutANameIsSkipped() throws {
        let entries = MTPFileEntry.parseWalk(try json(#"{"data":[{"path":"/x"},{"name":"ok","path":"/ok"}]}"#))
        #expect(entries.map(\.name) == ["ok"])
    }
}

struct MTPUntransferredParsingTests {
    @Test func theResultListsSongsAndDeviceFiles() throws {
        let result = MTPUntransferredResult.parse(try json("""
        {"untransferredSongs":[{"id":"s1","path":"/lib/a.flac","title":"A","artist":"X","album":"Y","_reason":"名前不一致: \\"a.flac\\"","_normalizedName":"a.flac"}],
         "deviceFilesList":[{"name":"b.flac","normalizedName":"b.flac","size":2048,"path":"/Music/b.flac"}]}
        """))
        #expect(result.songs.count == 1)
        #expect(result.songs[0].path == "/lib/a.flac")
        #expect(result.songs[0].artist == "X")
        #expect(result.songs[0].reason == "名前不一致: \"a.flac\"")
        #expect(result.deviceFiles == [MTPDeviceFile(name: "b.flac", normalizedName: "b.flac", size: 2048, path: "/Music/b.flac")])
    }

    @Test func songsWithoutAUsableIDAreKeyedByTheirPath() throws {
        let result = MTPUntransferredResult.parse(try json("""
        {"untransferredSongs":[{"path":"/lib/a.flac"},{"id":"","path":"/lib/b.flac"},
                               {"id":"s1","path":"/lib/c.flac"},{"id":"s1","path":"/lib/d.flac"}]}
        """))
        // Missing, empty and repeated ids fall back to the file, so no two rows share one identity.
        #expect(result.songs.map(\.id) == ["/lib/a.flac", "/lib/b.flac", "s1", "/lib/d.flac"])
    }

    @Test func aSongWithoutAReasonReadsAsUnknown() throws {
        let result = MTPUntransferredResult.parse(try json(#"{"untransferredSongs":[{"path":"/lib/a.flac"}],"deviceFilesList":[]}"#))
        #expect(result.songs[0].reason == "理由不明")
    }

    @Test func aSongWithoutAPathCannotBeTransferred() throws {
        #expect(MTPUntransferredResult.parse(try json(#"{"untransferredSongs":[{"title":"x"}]}"#)).songs.isEmpty)
    }

    @Test func titleFallsBackToTheFileName() throws {
        let result = MTPUntransferredResult.parse(try json(#"{"untransferredSongs":[{"path":"/lib/dir/a.flac"},{"path":"/lib/b.flac","title":""}]}"#))
        #expect(result.songs.map(\.displayTitle) == ["a.flac", "b.flac"])
    }

    @Test func nothingMeansAnEmptyResult() {
        let result = MTPUntransferredResult.parse(.null)
        #expect(result.songs.isEmpty)
        #expect(result.deviceFiles.isEmpty)
    }
}

struct MTPUploadResultTests {
    @Test func countsAreRead() throws {
        #expect(MTPUploadResult.parse(try json(#"{"successCount":3,"errorCount":1}"#)) == MTPUploadResult(successCount: 3, errorCount: 1))
        #expect(MTPUploadResult.parse(try json(#"{"successCount":2.0}"#)) == MTPUploadResult(successCount: 2, errorCount: 0))
        #expect(MTPUploadResult.parse(.null) == MTPUploadResult(successCount: 0, errorCount: 0))
    }

    @Test func failureReasonsAreRead() throws {
        let parsed = MTPUploadResult.parse(try json(#"{"successCount":1,"errorCount":1,"errors":["a.flac: no space left","b.flac: stalled"]}"#))
        #expect(parsed.errors == ["a.flac: no space left", "b.flac: stalled"])
        #expect(MTPUploadResult.parse(try json(#"{"successCount":1,"errorCount":0,"errors":[1,true]}"#)).errors.isEmpty)
    }
}

struct MTPEventPayloadTests {
    @Test func progressCarriesTheFileAndItsBytes() {
        let data = Data(#"{"name":"a.flac","fullPath":"/lib/a.flac","bytesTransferred":512,"totalBytes":2048}"#.utf8)
        #expect(MTPTransferProgress.parse(data) == MTPTransferProgress(name: "a.flac", fullPath: "/lib/a.flac", bytesTransferred: 512, totalBytes: 2048))
        #expect(MTPTransferProgress.parse(Data("null".utf8)) == nil)
    }

    @Test func preprocessCarriesTheSourceCount() {
        #expect(MTPPreprocess.count(from: Data(#"{"count":5}"#.utf8)) == 5)
        #expect(MTPPreprocess.count(from: Data(#"{"count":5.0}"#.utf8)) == 5)
        #expect(MTPPreprocess.count(from: Data("{}".utf8)) == nil)
    }

    @Test func eventsAreNamedAfterTheirDirection() {
        let progress = Data(#"{"name":"a","fullPath":"/a","bytesTransferred":1,"totalBytes":2}"#.utf8)
        #expect(CoreEvent(name: "mtp-upload-progress", data: progress).mtpProgress()?.direction == .upload)
        #expect(CoreEvent(name: "mtp-download-progress", data: progress).mtpProgress()?.direction == .download)
        #expect(CoreEvent(name: "queue-state-changed", data: progress).mtpProgress() == nil)
        #expect(CoreEvent(name: "mtp-upload-preprocess", data: Data(#"{"count":2}"#.utf8)).mtpPreprocess()?.count == 2)
        #expect(CoreEvent(name: "mtp-download-preprocess", data: Data(#"{"count":2}"#.utf8)).mtpPreprocess()?.direction == .download)
        #expect(CoreEvent(name: "mtp-device-connected", data: Data(#"{"device":{"name":"W"},"storages":[]}"#.utf8)).mtpConnected()?.name == "W")
        #expect(CoreEvent(name: "mtp-device-disconnected", data: Data("null".utf8)).isMTPDisconnected)
        #expect(!CoreEvent(name: "mtp-device-connected", data: Data("null".utf8)).isMTPDisconnected)
    }
}

struct MTPGradientBarPercentTests {
    @Test func ordinaryFractionsRenderAsPercents() {
        #expect(MTPGradientBar.percentText(for: 0) == "0%")
        #expect(MTPGradientBar.percentText(for: 0.42) == "42%")
        #expect(MTPGradientBar.percentText(for: 1) == "100%")
    }

    @Test func outOfRangeAndNonFiniteFractionsAreClampedLikeTheBar() {
        #expect(MTPGradientBar.percentText(for: 1.5) == "100%")
        #expect(MTPGradientBar.percentText(for: -0.25) == "0%")
        #expect(MTPGradientBar.percentText(for: .nan) == "0%")
        #expect(MTPGradientBar.percentText(for: .infinity) == "0%")
        #expect(MTPGradientBar.percentText(for: -.infinity) == "0%")
    }
}

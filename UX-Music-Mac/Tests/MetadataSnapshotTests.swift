import Foundation
import Testing
@testable import UX_Music

/// `GetSongMetadata`, `UpdateSongMetadata` and the metadata events as Go sends them.
struct MetadataSnapshotTests {
    private func parse(_ json: String) throws -> MetadataSnapshot {
        MetadataSnapshot.parse(try JSONDecoder().decode(JSONValue.self, from: Data(json.utf8)))
    }

    private let full = """
    {"songs":[{"songId":"s1",
      "library":{"title":"曲","artist":"歌手","album":"","albumArtist":"","year":"2020","genre":"","trackNumber":"3","trackTotal":"12","discNumber":"","discTotal":"","composer":""},
      "fileTags":{"title":"曲(旧)","artist":"歌手","year":"2020"},
      "artwork":"art-1","fileHasArtwork":true,"tagWritable":true,"reason":"",
      "mismatch":{"title":true,"artist":false,"artwork":true},
      "fileInfo":{"format":"MP3","bitrate":320,"sampleRate":44100,"bitDepth":16,"duration":201.5,"path":"/m/a.mp3","fileSize":8123456}}],
     "merged":{"title":{"value":"曲","mixed":false}}}
    """

    @Test func aSongEntryCarriesValuesFlagsAndFileInfo() throws {
        let entry = try #require(try parse(full).entries.first)
        #expect(entry.songID == "s1" && entry.title == "曲")
        #expect(entry.value(.trackTotal) == "12" && entry.value(.genre) == "")
        #expect(entry.fileValues?[.title] == "曲(旧)")
        #expect(entry.mismatch == [.title])
        #expect(entry.artworkMismatch)
        #expect(entry.tagWritable && entry.tagReason == nil)
        #expect(entry.artworkID == "art-1")
        #expect(entry.info == MetadataFileInfo(format: "MP3", bitrate: 320, sampleRate: 44100, bitDepth: 16, duration: 201.5, path: "/m/a.mp3", fileSize: 8123456))
    }

    @Test func aLibraryOnlySongKeepsTheReason() throws {
        let json = #"{"songs":[{"songId":"w","library":{"title":"W"},"fileTags":{},"tagWritable":false,"reason":"この曲は UX Music の中だけで変更します。","mismatch":{},"fileInfo":{"path":"/m/w.wav","fileSize":10}}]}"#
        let entry = try #require(try parse(json).entries.first)
        #expect(!entry.tagWritable)
        #expect(entry.tagReason == "この曲は UX Music の中だけで変更します。")
        #expect(entry.fileValues == nil)
        #expect(entry.info.bitrate == nil && entry.info.path == "/m/w.wav")
    }

    @Test func numbersInTheLibraryMapReadAsText() throws {
        let json = #"{"songs":[{"songId":"n","library":{"year":2021,"trackNumber":4},"tagWritable":true}]}"#
        let entry = try #require(try parse(json).entries.first)
        #expect(entry.value(.year) == "2021" && entry.value(.trackNumber) == "4")
    }

    @Test func missingOrBrokenPartsNeverFailTheWholeSnapshot() throws {
        #expect(try parse("{}").entries.isEmpty)
        #expect(try parse(#"{"songs":null}"#).entries.isEmpty)
        let json = #"{"songs":[{"library":{"title":"no id"}},{"songId":"ok"}]}"#
        let entries = try parse(json).entries
        #expect(entries.map(\.songID) == ["ok"])
        #expect(entries[0].tagWritable)
    }

    @Test func aResultReadsNullListsAsEmpty() throws {
        let json = #"{"updated":["a"],"libraryOnly":null,"failed":[{"songId":"b","title":"B","error":"busy"}]}"#
        let result = try JSONDecoder().decode(SongMetadataResult.self, from: Data(json.utf8))
        #expect(result.updated == ["a"] && result.libraryOnly.isEmpty)
        #expect(result.failed == [SongMetadataFailure(songID: "b", title: "B", error: "busy")])
    }

    @Test func progressEventsParse() {
        #expect(MetadataProgress.parse(Data(#"{"current":2,"total":5,"title":"曲"}"#.utf8)) == MetadataProgress(current: 2, total: 5, title: "曲"))
        #expect(MetadataProgress.parse(Data(#"{"current":1,"total":0}"#.utf8)) == nil)
        #expect(MetadataProgress.parse(Data("[]".utf8)) == nil)
    }
}

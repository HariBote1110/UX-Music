import Foundation
import Testing
@testable import UX_Music

private func decode<T: Decodable>(_ type: T.Type, _ literal: String) throws -> T {
    try JSONDecoder().decode(type, from: Data(literal.utf8))
}

struct CDTrackTests {
    @Test func decodesTheGoShapeWithOptionalFields() throws {
        let track = try decode(CDTrack.self, #"{"number":3,"title":"夜に駆ける","artist":"YOASOBI","album":"THE BOOK","sectors":18750,"length":"4:10","year":2020}"#)
        #expect(track == CDTrack(number: 3, title: "夜に駆ける", artist: "YOASOBI", album: "THE BOOK", sectors: 18750, length: "4:10", year: 2020))
    }

    @Test func missingFieldsFallBackToEmptyValues() throws {
        let track = try decode(CDTrack.self, #"{"number":1}"#)
        #expect(track == CDTrack(number: 1))
        #expect(track.year == nil && track.length == nil)
    }

    @Test func aStringYearIsRead() throws {
        #expect(try decode(CDTrack.self, #"{"number":1,"year":"2019"}"#).year == 2019)
        #expect(try decode(CDTrack.self, #"{"number":1,"year":0}"#).year == nil)
    }

    @Test func encodingOmitsWhatIsNotSet() throws {
        let data = try JSONEncoder().encode(CDTrack(number: 2, title: "T", artist: "A", album: "B", sectors: 75))
        let object = try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
        #expect(object["number"] as? Int == 2)
        #expect(object["sectors"] as? Int == 75)
        #expect(object["year"] == nil && object["length"] == nil)
        let withYear = try JSONEncoder().encode(CDTrack(number: 2, year: 1999))
        #expect((try JSONSerialization.jsonObject(with: withYear) as? [String: Any])?["year"] as? Int == 1999)
    }

    @Test func theAlbumArtistRoundTripsWhenGoSendsIt() throws {
        let track = try decode(CDTrack.self, #"{"number":1,"artist":"Feat. X","albumArtist":"Band"}"#)
        #expect(track.albumArtist == "Band")
        let object = try #require(JSONSerialization.jsonObject(with: JSONEncoder().encode(track)) as? [String: Any])
        #expect(object["albumArtist"] as? String == "Band")
        #expect(try decode(CDTrack.self, #"{"number":1}"#).albumArtist == nil)
    }

    @Test func durationComesFromLengthThenSectors() {
        #expect(CDTrack(number: 1, sectors: 75 * 125, length: "2:05").durationText == "2:05")
        #expect(CDTrack(number: 1, sectors: 75 * 125).durationText == "2:05")
        #expect(CDTrack(number: 1, sectors: 75 * 61).durationText == "1:01")
        #expect(CDTrack(number: 1).durationText == "--:--")
    }
}

struct CDCandidateTests {
    @Test func decodesWithAndWithoutTheNewFields() throws {
        let full = try decode(CDCandidate.self, #"{"id":"abc","title":"Album","artist":"Artist","date":"2020-03-04","year":2020,"artwork":"https://x/y.jpg"}"#)
        #expect(full == CDCandidate(id: "abc", title: "Album", artist: "Artist", date: "2020-03-04", year: 2020, artwork: "https://x/y.jpg"))
        let old = try decode(CDCandidate.self, #"{"id":"1","title":"T","artist":"A"}"#)
        #expect(old.date == "" && old.year == nil && old.artwork == nil)
        #expect(try decode(CDCandidate.self, #"{"id":"1","year":0}"#).year == nil)
    }

    @Test func presentationShowsArtistAndYearInsteadOfPlaceholders() {
        let shown = CDCandidateDisplay(CDCandidate(id: "1", title: "Album", artist: "宇多田ヒカル", date: "1999-12-09", year: 1999, artwork: nil))
        #expect(shown.title == "Album")
        #expect(shown.artist == "宇多田ヒカル")
        #expect(shown.when == "1999-12-09")
    }

    @Test func presentationFallsBackToYearThenDashes() {
        #expect(CDCandidateDisplay(CDCandidate(id: "1", title: "T", artist: "A", date: "", year: 2001, artwork: nil)).when == "2001")
        #expect(CDCandidateDisplay(CDCandidate(id: "1", title: "T", artist: "A", date: "", year: nil, artwork: nil)).when == "----")
        #expect(CDCandidateDisplay(CDCandidate(id: "1", title: "", artist: "", date: "", year: nil, artwork: nil)).artist == "Unknown Artist")
        #expect(CDCandidateDisplay(CDCandidate(id: "1", title: "", artist: "", date: "", year: nil, artwork: nil)).title == "(タイトルなし)")
    }

    @Test func aCandidateYearComesFromTheDateWhenTheFieldIsMissing() {
        #expect(CDCandidate(id: "1", title: "", artist: "", date: "2015-06", year: nil, artwork: nil).resolvedYear == 2015)
        #expect(CDCandidate(id: "1", title: "", artist: "", date: "2015", year: 2016, artwork: nil).resolvedYear == 2016)
        #expect(CDCandidate(id: "1", title: "", artist: "", date: "abc", year: nil, artwork: nil).resolvedYear == nil)
    }
}

struct CDMetadataResultTests {
    @Test func readsAlbumArtistArtworkAndYear() throws {
        let result = try decode(CDMetadataResult.self, #"{"tracks":[{"number":1,"title":"A","artist":"X","album":"Al","sectors":1}],"album":"Al","artist":"X","artwork":"https://a/b.jpg","year":2011}"#)
        #expect(result.tracks.count == 1)
        #expect(result.album == "Al" && result.artist == "X" && result.artwork == "https://a/b.jpg" && result.year == 2011)
    }

    @Test func goReleaseInfoUsesTitleForTheAlbum() throws {
        let result = try decode(CDMetadataResult.self, #"{"id":"r","title":"Album","artist":"Y","tracks":[],"artwork":"","date":"2010-01-01","year":0}"#)
        #expect(result.album == "Album")
        #expect(result.artwork == nil)
        #expect(result.year == 2010)
    }

    @Test func nullTracksAreAnEmptyList() throws {
        #expect(try decode(CDMetadataResult.self, #"{"tracks":null,"album":"A","artist":"B"}"#).tracks.isEmpty)
    }
}

struct CDRipOptionsTests {
    @Test func formatsMatchTheWebSelectAndOnlyLossyOnesTakeABitrate() {
        #expect(CDRipFormat.allCases.map(\.rawValue) == ["flac", "alac", "wav", "aac", "mp3"])
        #expect(CDRipFormat.allCases.filter(\.usesBitrate) == [.aac, .mp3])
        #expect(CDRipFormat.flac.label == "FLAC" && CDRipFormat.alac.label == "ALAC (m4a)" && CDRipFormat.aac.label == "AAC (m4a)")
        #expect(CDBitrate.allCases.map(\.rawValue) == ["320k", "256k", "192k", "128k"])
        #expect(CDBitrate.k320.label == "320 kbps")
        #expect(CDRipFormat(saved: "mp3") == .mp3 && CDRipFormat(saved: "ogg") == nil && CDRipFormat(saved: nil) == nil)
    }

    @Test func artworkSourcesMapToTheirOwnOption() throws {
        func object(_ artwork: CDArtwork) throws -> [String: Any] {
            let data = try JSONEncoder().encode(CDRipOptions(format: .flac, bitrate: .k320, artwork: artwork))
            return try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
        }
        let none = try object(.none)
        #expect(none["format"] as? String == "flac" && none["bitrate"] as? String == "320k")
        #expect(none["artworkUrl"] == nil && none["artworkPath"] == nil && none["artworkData"] == nil)
        #expect(try object(.remote("https://x/y.jpg"))["artworkUrl"] as? String == "https://x/y.jpg")
        #expect(try object(.file("/Users/me/cover.png"))["artworkPath"] as? String == "/Users/me/cover.png")
        #expect(try object(.embedded("data:image/png;base64,AAAA"))["artworkData"] as? String == "data:image/png;base64,AAAA")
    }

    @Test func candidateArtworkIsClassifiedByItsScheme() {
        #expect(CDArtwork(candidate: nil) == .none)
        #expect(CDArtwork(candidate: "") == .none)
        #expect(CDArtwork(candidate: "https://coverartarchive.org/a.jpg") == .remote("https://coverartarchive.org/a.jpg"))
        #expect(CDArtwork(candidate: "data:image/png;base64,AAAA") == .embedded("data:image/png;base64,AAAA"))
    }

    @Test func theRequestCarriesTracksToRipAndOptions() throws {
        let request = CDRipRequest(tracksToRip: [CDTrack(number: 2, title: "B")], options: CDRipOptions(format: .mp3, bitrate: .k192, artwork: .none))
        let object = try #require(JSONSerialization.jsonObject(with: JSONEncoder().encode(request)) as? [String: Any])
        #expect((object["tracksToRip"] as? [[String: Any]])?.first?["number"] as? Int == 2)
        #expect((object["options"] as? [String: Any])?["bitrate"] as? String == "192k")
    }
}

struct CDRipResultTests {
    @Test func readsTheFullResult() throws {
        let result = try decode(CDRipResult.self, #"{"count":8,"outputDir":"/Music/CD Rips/A/B","failed":[{"trackNumber":3,"title":"T3","error":"read error"}],"cancelled":false,"artworkWarning":"画像を取得できませんでした"}"#)
        #expect(result.count == 8 && result.outputDir == "/Music/CD Rips/A/B" && !result.cancelled)
        #expect(result.failed == [CDRipFailure(trackNumber: 3, title: "T3", error: "read error")])
        #expect(result.artworkWarning == "画像を取得できませんでした")
    }

    @Test func anOlderCoreReturnsOnlyCountAndDirectory() throws {
        let result = try decode(CDRipResult.self, #"{"count":2,"outputDir":"/m"}"#)
        #expect(result.failed.isEmpty && !result.cancelled && result.artworkWarning == nil)
        #expect(try decode(CDRipResult.self, #"{"count":1,"failed":null}"#).failed.isEmpty)
    }

    @Test func progressEventsKnowTheirStatuses() throws {
        let event = try #require(CDRipProgressEvent.parse(Data(#"{"trackNumber":2,"status":"ripping","percent":42.7}"#.utf8)))
        #expect(event.trackNumber == 2 && event.status == .ripping && event.percent == 42.7)
        let failed = try #require(CDRipProgressEvent.parse(Data(#"{"trackNumber":2,"status":"error","percent":0,"error":"bad sector"}"#.utf8)))
        #expect(failed.status == .error && failed.error == "bad sector")
        #expect(CDRipProgressEvent.parse(Data(#"{"trackNumber":2,"status":"cancelled"}"#.utf8))?.status == .cancelled)
        #expect(CDRipProgressEvent.parse(Data(#"{"trackNumber":2,"status":"mystery"}"#.utf8)) == nil)
        #expect(CDRipProgressEvent.parse(Data("junk".utf8)) == nil)
    }

    @Test func theFinishedEventAcceptsAListOrACountOfFailures() throws {
        let listed = try #require(CDRipFinished.parse(Data(#"{"count":5,"failed":[{"trackNumber":1,"title":"x","error":"e"}],"cancelled":true,"outputDir":"/o","updatedSongIds":["a","b"]}"#.utf8)))
        #expect(listed.count == 5 && listed.failedCount == 1 && listed.cancelled && listed.outputDir == "/o" && listed.updatedSongIDs == ["a", "b"])
        let counted = try #require(CDRipFinished.parse(Data(#"{"count":5,"failed":2}"#.utf8)))
        #expect(counted.failedCount == 2 && !counted.cancelled && counted.updatedSongIDs.isEmpty)
        #expect(CDRipFinished.parse(Data("junk".utf8)) == nil)
    }
}

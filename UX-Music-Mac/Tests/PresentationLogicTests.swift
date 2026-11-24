import Foundation
import Testing
@testable import UX_Music

struct TimeFormatTests {
    @Test func formatsMinutesAndSeconds() {
        #expect(TimeFormat.string(0) == "0:00")
        #expect(TimeFormat.string(5.9) == "0:05")
        #expect(TimeFormat.string(65) == "1:05")
        #expect(TimeFormat.string(338.69) == "5:38")
    }

    @Test func formatsHours() {
        #expect(TimeFormat.string(3600) == "1:00:00")
        #expect(TimeFormat.string(3725) == "1:02:05")
    }

    @Test func invalidValuesShowZero() {
        #expect(TimeFormat.string(-3) == "0:00")
        #expect(TimeFormat.string(.nan) == "0:00")
        #expect(TimeFormat.string(.infinity) == "0:00")
        // Finite but far outside Int's range: converting it would trap.
        #expect(TimeFormat.string(1e300) == "0:00")
        #expect(TimeFormat.string(-1e300) == "0:00")
    }
}

struct GridDensityTests {
    @Test func mapsToTheWebItemWidths() {
        #expect(GridDensity.compact.minItemWidth == 120)
        #expect(GridDensity.standard.minItemWidth == 160)
        #expect(GridDensity.large.minItemWidth == 220)
        #expect(GridDensity.allCases.map(\.label) == ["小", "標準", "大"])
    }

    @Test func unknownStoredValuesFallBackToStandard() {
        #expect(GridDensity(storedValue: "large") == .large)
        #expect(GridDensity(storedValue: "huge") == .standard)
        #expect(GridDensity(storedValue: "") == .standard)
    }
}

struct LoopModeTests {
    @Test func cyclesOffAllOne() {
        #expect(QueueLoopMode.off.next == .all)
        #expect(QueueLoopMode.all.next == .one)
        #expect(QueueLoopMode.one.next == .off)
    }
}

struct VolumeLevelTests {
    @Test func readsAndClampsTheSavedVolume() {
        #expect(VolumeLevel.initial(defaultVolume: 0.4) == 0.4)
        #expect(VolumeLevel.initial(defaultVolume: 3) == 1)
        #expect(VolumeLevel.initial(defaultVolume: -1) == 0)
    }

    @Test func picksTheWebVolumeGlyph() {
        #expect(VolumeLevel.glyph(for: 0) == .mute)
        #expect(VolumeLevel.glyph(for: 0.2) == .small)
        #expect(VolumeLevel.glyph(for: 0.49) == .small)
        #expect(VolumeLevel.glyph(for: 0.5) == .big)
        #expect(VolumeLevel.glyph(for: 1) == .big)
    }
}

struct PlaybackPositionFilterTests {
    private func snapshot(_ position: Double, generation: UInt64, duration: Double = 200) -> PlaybackSnapshot {
        PlaybackSnapshot(position: position, duration: duration, generation: generation)
    }

    @Test func passesThroughWithoutASeek() {
        var filter = PlaybackPositionFilter()
        #expect(filter.position(for: snapshot(12, generation: 3)) == 12)
    }

    @Test func holdsTheSeekTargetUntilTheGenerationChanges() {
        var filter = PlaybackPositionFilter()
        filter.beginSeek(to: 100, currentGeneration: 3)
        #expect(filter.position(for: snapshot(12.5, generation: 3)) == 100)
        #expect(filter.position(for: snapshot(13, generation: 3)) == 100)
        #expect(filter.position(for: snapshot(100.02, generation: 4)) == 100.02)
        #expect(filter.position(for: snapshot(14, generation: 4)) == 14)
    }

    @Test func aSeekThatChangedNothingIsReleasedWhenTheCallReturns() {
        var filter = PlaybackPositionFilter()
        filter.beginSeek(to: 50, currentGeneration: 7)
        filter.finishSeek(currentGeneration: 7)
        #expect(filter.position(for: snapshot(10, generation: 7)) == 10)
    }

    @Test func finishingAfterTheGenerationMovedKeepsFollowingTheSnapshot() {
        var filter = PlaybackPositionFilter()
        filter.beginSeek(to: 50, currentGeneration: 7)
        filter.finishSeek(currentGeneration: 8)
        #expect(filter.position(for: snapshot(50.1, generation: 8)) == 50.1)
    }

    @Test func positionIsClampedToTheDuration() {
        var filter = PlaybackPositionFilter()
        #expect(filter.position(for: snapshot(250, generation: 1, duration: 200)) == 200)
        #expect(filter.position(for: snapshot(-1, generation: 1)) == 0)
        filter.beginSeek(to: 500, currentGeneration: 1)
        #expect(filter.position(for: snapshot(3, generation: 1, duration: 200)) == 200)
    }
}

struct QueueRowsTests {
    private func item(_ id: String) -> QueueItem {
        QueueItem(id: id, type: "local", path: "/\(id)", title: id, artist: "", album: "", artworkId: "")
    }

    @Test func marksTheCurrentItemAndKeepsDuplicatesDistinct() {
        let state = QueueState(items: [item("a"), item("b"), item("a")], index: 2, shuffled: false, loopMode: .off, active: true)
        let rows = QueueRows.rows(from: state)
        #expect(rows.map(\.id) == [0, 1, 2])
        #expect(rows.map(\.isCurrent) == [false, false, true])
        #expect(QueueRows.currentItem(in: state)?.id == "a")
    }

    @Test func emptyOrOutOfRangeStatesHaveNoCurrentItem() {
        #expect(QueueRows.rows(from: nil).isEmpty)
        let state = QueueState(items: [item("a")], index: -1, shuffled: false, loopMode: .off, active: false)
        #expect(QueueRows.rows(from: state).map(\.isCurrent) == [false])
        #expect(QueueRows.currentItem(in: state) == nil)
        #expect(QueueRows.currentItem(in: nil) == nil)
    }
}

struct LibraryIndexTests {
    @Test func lookupStorageKeepsOffsetsRatherThanCopiesOfTheLibraryRecords() {
        let storage = Mirror(reflecting: index).children
        #expect(storage.first { $0.label == "songOffsetsByID" }?.value is [String: Int])
        #expect(storage.first { $0.label == "albumOffsetsByKey" }?.value is [String: Int])
        #expect(storage.first { $0.label == "artistOffsetsByName" }?.value is [String: Int])
    }

    @Test func offsetLookupsPreserveTheFirstDuplicateAndRequestedOrder() {
        let songs = [song("same", title: "First"), song("same", title: "Second"), song("other", title: "Other")]
        let albums = [LibraryAlbum(key: "same", title: "First", artist: "A", artworkId: "", songIds: ["same"]),
                      LibraryAlbum(key: "same", title: "Second", artist: "A", artworkId: "", songIds: ["other"])]
        let artists = [LibraryArtist(name: "A", artworkId: "first", songIds: ["same"], albumKeys: ["same"]),
                       LibraryArtist(name: "A", artworkId: "second", songIds: ["other"], albumKeys: [])]
        let library = LibraryIndex(songs: songs, collections: LibraryCollections(albums: albums, artists: artists), playlists: [])
        #expect(library.songs.map(\.title) == songs.map(\.title))
        #expect(library.songs(for: ["other", "same", "missing", "same"]).map(\.title)
                == [songs[2].title, songs[0].title, songs[0].title])
        #expect(library.album(forKey: "same")?.title == albums[0].title)
        #expect(library.artist(named: "A")?.artworkId == artists[0].artworkId)
        #expect(library.albumKey(forSongID: "other") == albums[1].key)
        #expect(library.song(forID: "missing") == nil)
        #expect(library.album(forKey: "missing") == nil)
        #expect(library.artist(named: "missing") == nil)
    }

    @Test func artworkFallsBackToTheAlbumsFirstTrackThatHasOne() {
        let songs = [song("t1", title: "One"), song("t2", title: "Two", artworkId: "art2"),
                     song("t3", title: "Three", artworkId: "art3"), song("t4", title: "Four"),
                     song("solo", title: "Solo", album: "Lonely")]
        let albums = [LibraryAlbum(key: "alb", title: "Album", artist: "Artist", artworkId: "", songIds: ["t1", "t2", "t3", "t4"]),
                      LibraryAlbum(key: "lonely", title: "Lonely", artist: "Artist", artworkId: "", songIds: ["solo"])]
        let library = LibraryIndex(songs: songs, collections: LibraryCollections(albums: albums, artists: []), playlists: [])
        #expect(library.artworkID(forSongID: "t2") == "art2")
        #expect(library.artworkID(forSongID: "t3") == "art3")
        #expect(library.artworkID(forSongID: "t1") == "art2")
        #expect(library.artworkID(forSongID: "t4") == "art2")
        #expect(library.artworkID(forSongID: "solo") == "")
        #expect(library.artworkID(forSongID: "missing") == "")
    }

    @Test func albumArtworkFallsBackToTheFirstTrackThatHasOne() {
        let songs = [song("t1", title: "One"), song("t2", title: "Two", artworkId: "art2"),
                     song("t3", title: "Three", artworkId: "art3"), song("solo", title: "Solo", album: "Lonely")]
        let albums = [LibraryAlbum(key: "alb", title: "Album", artist: "Artist", artworkId: "", songIds: ["t1", "t2", "t3"]),
                      LibraryAlbum(key: "own", title: "Own", artist: "Artist", artworkId: "artOwn", songIds: ["t2"]),
                      LibraryAlbum(key: "lonely", title: "Lonely", artist: "Artist", artworkId: "", songIds: ["solo"])]
        let artists = [LibraryArtist(name: "Artist", artworkId: "", songIds: ["t1", "t2"], albumKeys: ["alb"]),
                       LibraryArtist(name: "Quiet", artworkId: "", songIds: ["solo"], albumKeys: ["lonely"])]
        let library = LibraryIndex(songs: songs, collections: LibraryCollections(albums: albums, artists: artists), playlists: [])
        #expect(library.artworkID(forAlbum: albums[0]) == "art2")
        #expect(library.artworkID(forAlbum: albums[1]) == "artOwn")
        #expect(library.artworkID(forAlbum: albums[2]) == "")
        #expect(library.artworkID(forArtist: artists[0]) == "art2")
        #expect(library.artworkID(forArtist: artists[1]) == "")
    }

    private func song(_ id: String, title: String, artist: String = "Artist", album: String = "Album", artworkId: String? = nil) -> Song {
        Song(id: id, path: nil, title: title, artist: artist, album: album, albumArtist: nil, year: nil, genre: nil,
             duration: 60, trackNumber: nil, discNumber: nil, fileSize: nil, fileType: nil, sampleRate: nil, bitDepth: nil,
             artworkId: artworkId, sourceType: .local, sourceURL: nil, hasLocalAudio: true, customOrder: nil, isHiRes: nil)
    }

    private var index: LibraryIndex {
        LibraryIndex(
            songs: [song("1", title: "Alpha", artworkId: ""), song("2", title: "Beta", artist: "Ｃｈｏｉｒ", artworkId: "art2"), song("3", title: "Gamma", album: "Other")],
            collections: LibraryCollections(
                albums: [LibraryAlbum(key: "k1", title: "Album", artist: "Artist", artworkId: "a1", songIds: ["2", "1", "missing"]),
                         LibraryAlbum(key: "k2", title: "Other", artist: "Artist", artworkId: "", songIds: ["3"])],
                artists: [LibraryArtist(name: "Artist", artworkId: "a1", songIds: ["1", "3"], albumKeys: ["k2", "nope", "k1"])]
            ),
            playlists: [PlaylistSummary(name: "Mix", songIds: ["missing", "1", "2"], pathsNotInLibrary: nil)]
        )
    }

    @Test func resolvesSongIdsInTheGivenOrderSkippingUnknownOnes() {
        #expect(index.songs(for: ["2", "missing", "1"]).map(\.id) == ["2", "1"])
        #expect(index.album(forKey: "k1")?.title == "Album")
        #expect(index.artist(named: "Artist")?.songIds == ["1", "3"])
    }

    @Test func artistAlbumsFollowAlbumKeys() {
        let artist = index.artist(named: "Artist")!
        #expect(index.albums(for: artist).map(\.key) == ["k2", "k1"])
    }

    @Test func songsKnowTheAlbumGoGroupedThemInto() {
        #expect(index.albumKey(forSongID: "1") == "k1")
        #expect(index.albumKey(forSongID: "3") == "k2")
        #expect(index.albumKey(forSongID: "unknown") == "")
        #expect(index.song(forID: "2")?.title == "Beta")
    }

    @Test func searchMatchesTitleArtistAndAlbumIgnoringCaseAndWidth() {
        let songs = index.songs
        #expect(LibrarySearch.filter(songs, query: "").map(\.id) == ["1", "2", "3"])
        #expect(LibrarySearch.filter(songs, query: "  ").map(\.id) == ["1", "2", "3"])
        #expect(LibrarySearch.filter(songs, query: "alpha").map(\.id) == ["1"])
        #expect(LibrarySearch.filter(songs, query: "choir").map(\.id) == ["2"])
        #expect(LibrarySearch.filter(songs, query: "other").map(\.id) == ["3"])
        #expect(LibrarySearch.matches(["Foo", nil, "Bar"], query: "BAR"))
        #expect(!LibrarySearch.matches([nil], query: "x"))
    }
}

struct CollectionSummaryTests {
    private func song(_ id: String, duration: Double?) -> Song {
        Song(id: id, path: nil, title: id, artist: nil, album: nil, albumArtist: nil, year: nil, genre: nil,
             duration: duration, trackNumber: nil, discNumber: nil, fileSize: nil, fileType: nil, sampleRate: nil, bitDepth: nil,
             artworkId: nil, sourceType: nil, sourceURL: nil, hasLocalAudio: nil, customOrder: nil, isHiRes: nil)
    }

    @Test func countsSongsAndTotalLength() {
        #expect(CollectionSummary.text(for: [song("a", duration: 60), song("b", duration: 65.5), song("c", duration: nil)]) == "3 曲, 2:05")
        #expect(CollectionSummary.text(for: []) == "0 曲, 0:00")
    }

    @Test func longCollectionsCountMinutesPastAnHourLikeTheWebUI() {
        #expect(CollectionSummary.text(for: [song("a", duration: 3932)]) == "1 曲, 65:32")
    }
}

struct NowPlayingDisplayTests {
    @Test func remainingTimeCountsDownWithAMinusSign() {
        #expect(TimeFormat.remaining(position: 60, duration: 338.7) == "-4:38")
        #expect(TimeFormat.remaining(position: 400, duration: 338.7) == "-0:00")
        #expect(TimeFormat.remaining(position: 0, duration: 0) == "-0:00")
    }

    @Test func seekBarFractionMapsToSecondsWithinTheTrack() {
        #expect(SeekBarMath.seconds(forFraction: 0.5, duration: 200) == 100)
        #expect(SeekBarMath.seconds(forFraction: -0.2, duration: 200) == 0)
        #expect(SeekBarMath.seconds(forFraction: 1.4, duration: 200) == 200)
        #expect(SeekBarMath.seconds(forFraction: 0.5, duration: 0) == 0)
    }

    @Test func progressFractionIsClampedAndSafeWithoutADuration() {
        #expect(SeekBarMath.fraction(position: 50, duration: 200) == 0.25)
        #expect(SeekBarMath.fraction(position: 300, duration: 200) == 1)
        #expect(SeekBarMath.fraction(position: 10, duration: 0) == 0)
    }

    @Test func keyboardStepsMoveTenSecondsWithinTheTrack() {
        #expect(SeekBarMath.stepped(from: 50, by: 1, duration: 200) == 60)
        #expect(SeekBarMath.stepped(from: 5, by: -1, duration: 200) == 0)
        #expect(SeekBarMath.stepped(from: 195, by: 1, duration: 200) == 200)
    }
}

struct SidebarSectionTests {
    @Test func everySectionHasAUniqueShortcut() {
        #expect(Set(SidebarSection.allCases.map(\.shortcut)).count == SidebarSection.allCases.count)
    }
}

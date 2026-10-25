import Foundation
import Testing
@testable import UX_Music

/// The working copy behind 情報を編集: what is shown, what counts as changed, what is sent.
struct MetadataDraftTests {
    private func single(_ values: [MetadataField: String] = [:], format: String = "mp3") -> MetadataDraft {
        MetadataDraft(entries: [metadataEntry("a", title: "Song", values: values, format: format)])
    }

    private func pair(_ first: [MetadataField: String], _ second: [MetadataField: String]) -> MetadataDraft {
        MetadataDraft(entries: [metadataEntry("a", values: first), metadataEntry("b", values: second)])
    }

    // MARK: Presentation

    @Test func aSingleSongShowsItsValuesAndNothingIsChanged() {
        let draft = single([.artist: "Band", .year: "2020"])
        #expect(draft.text(.title) == "Song")
        #expect(draft.text(.artist) == "Band")
        #expect(draft.text(.genre) == "")
        #expect(MetadataField.allCases.allSatisfy { !draft.isEdited($0) && !draft.isMixed($0) })
        #expect(!draft.hasChanges && !draft.canSave)
    }

    @Test func equalValuesAcrossSongsShowTheCommonValue() {
        let draft = pair([.album: "Same"], [.album: "Same"])
        #expect(!draft.isMixed(.album))
        #expect(draft.text(.album) == "Same")
    }

    @Test func differingValuesAreMixedAndShownEmpty() {
        let draft = pair([.artist: "A"], [.artist: "B"])
        #expect(draft.isMixed(.artist))
        #expect(draft.text(.artist) == "")
        #expect(!draft.isEdited(.artist))
    }

    @Test func aValueOneSongLacksIsMixedToo() {
        let draft = pair([.genre: "Rock"], [:])
        #expect(draft.isMixed(.genre))
    }

    // MARK: Diff to request

    @Test func onlyEditedFieldsAreSent() {
        var draft = single([.artist: "Band"])
        draft.setText("New title", for: .title)
        let request = draft.request(songIDs: ["a"])
        #expect(request.fields == ["title": "New title"])
        #expect(request.songIDs == ["a"])
        #expect(request.artwork == nil)
    }

    @Test func settingTheSameTextBackIsNotAChange() {
        var draft = single()
        draft.setText("Other", for: .title)
        #expect(draft.isEdited(.title))
        draft.setText("Song", for: .title)
        #expect(!draft.isEdited(.title) && !draft.hasChanges)
        #expect(draft.request(songIDs: ["a"]).fields.isEmpty)
    }

    @Test func emptyingAFilledFieldSendsTheEmptyStringToClearIt() {
        var draft = single([.genre: "Rock"])
        draft.setText("", for: .genre)
        #expect(draft.isEdited(.genre))
        #expect(draft.request(songIDs: ["a"]).fields == ["genre": ""])
    }

    @Test func leavingAnEmptyFieldEmptyIsNotAChange() {
        var draft = single()
        draft.setText("   ", for: .genre)
        #expect(!draft.isEdited(.genre))
    }

    @Test func textIsTrimmedBeforeItIsSent() {
        var draft = single()
        draft.setText("  New  ", for: .title)
        #expect(draft.request(songIDs: ["a"]).fields["title"] == "New")
    }

    @Test func aMixedFieldIsUntouchedUntilTyped() {
        var draft = pair([.artist: "A"], [.artist: "B"])
        #expect(draft.request(songIDs: ["a", "b"]).fields.isEmpty)
        draft.setText("Both", for: .artist)
        #expect(draft.isEdited(.artist))
        #expect(draft.request(songIDs: ["a", "b"]).fields == ["artist": "Both"])
    }

    @Test func typingThenEmptyingAMixedFieldGoesBackToUntouched() {
        var draft = pair([.artist: "A"], [.artist: "B"])
        draft.setText("x", for: .artist)
        draft.setText("", for: .artist)
        #expect(!draft.isEdited(.artist))
    }

    @Test func aMixedFieldCanBeClearedExplicitly() {
        var draft = pair([.genre: "A"], [.genre: "B"])
        draft.clear(.genre)
        #expect(draft.isEdited(.genre))
        #expect(draft.request(songIDs: ["a", "b"]).fields == ["genre": ""])
    }

    @Test func revertingAFieldRestoresItsOriginalState() {
        var draft = pair([.genre: "A", .title: "T"], [.genre: "B", .title: "T"])
        draft.clear(.genre)
        draft.setText("Other", for: .title)
        draft.revert(.genre)
        draft.revert(.title)
        #expect(!draft.hasChanges)
        #expect(draft.text(.title) == "T")
        #expect(draft.isMixed(.genre))
    }

    @Test func numbersAreNormalisedBeforeComparingAndSending() {
        var draft = single([.trackNumber: "5"])
        draft.setText("05", for: .trackNumber)
        #expect(!draft.isEdited(.trackNumber))
        draft.setText("007", for: .discNumber)
        #expect(draft.request(songIDs: ["a"]).fields == ["discNumber": "7"])
    }

    @Test func everyFieldKeyMatchesTheGoAPI() {
        #expect(MetadataField.allCases.map(\.rawValue) ==
                ["title", "artist", "album", "albumArtist", "year", "genre", "trackNumber", "trackTotal", "discNumber", "discTotal", "composer"])
    }

    // MARK: Validation

    @Test func numberFieldsTakePositiveWholeNumbersOrNothing() {
        for field in [MetadataField.trackNumber, .trackTotal, .discNumber, .discTotal] {
            var draft = single()
            for bad in ["0", "-1", "abc", "1.5", "1 2"] {
                draft.setText(bad, for: field)
                #expect(draft.errors[field] != nil, "\(field) \(bad)")
                #expect(!draft.canSave)
            }
            draft.setText("3", for: field)
            #expect(draft.errors[field] == nil)
            draft.setText("", for: field)
            #expect(draft.errors[field] == nil)
        }
    }

    @Test func theYearIsAWholeNumberOfAtMostFourDigits() {
        var draft = single()
        for bad in ["20x0", "0", "-2000", "20201", "2020.5"] {
            draft.setText(bad, for: .year)
            #expect(draft.errors[.year] != nil, "\(bad)")
        }
        for good in ["2020", "1999", "900", ""] {
            draft.setText(good, for: .year)
            #expect(draft.errors[.year] == nil, "\(good)")
        }
    }

    @Test func aTotalBelowItsNumberIsAnError() {
        var draft = single()
        draft.setText("5", for: .trackNumber)
        draft.setText("4", for: .trackTotal)
        #expect(draft.errors[.trackTotal] != nil)
        #expect(!draft.canSave)
        draft.setText("5", for: .trackTotal)
        #expect(draft.errors[.trackTotal] == nil)
        draft.setText("2", for: .discNumber)
        draft.setText("1", for: .discTotal)
        #expect(draft.errors[.discTotal] != nil)
    }

    @Test func aTotalWithoutANumberOrTheOtherWayRoundIsFine() {
        var draft = single()
        draft.setText("3", for: .trackTotal)
        #expect(draft.errors.isEmpty)
        draft.setText("", for: .trackTotal)
        draft.setText("9", for: .trackNumber)
        #expect(draft.errors.isEmpty)
    }

    @Test func theTotalIsComparedWithTheStoredNumberWhenOnlyTheTotalIsEdited() {
        var draft = single([.trackNumber: "8"])
        draft.setText("6", for: .trackTotal)
        #expect(draft.errors[.trackTotal] != nil)
    }

    @Test func aMixedNumberIsNotComparedAndAnUntouchedInconsistencyDoesNotBlock() {
        var mixed = pair([.trackNumber: "1"], [.trackNumber: "9"])
        mixed.setText("3", for: .trackTotal)
        #expect(mixed.errors.isEmpty)
        var stale = single([.trackNumber: "8", .trackTotal: "2"])
        stale.setText("New", for: .title)
        #expect(stale.errors.isEmpty && stale.canSave)
    }

    // MARK: Artwork

    @Test func replacingArtworkAloneIsSavable() {
        var draft = single()
        draft.artwork = .replace(path: "/tmp/cover.jpg")
        #expect(draft.hasChanges && draft.canSave)
        #expect(draft.request(songIDs: ["a"]).artwork == .replace(path: "/tmp/cover.jpg"))
        #expect(draft.request(songIDs: ["a"]).fields.isEmpty)
    }

    @Test func removingArtworkIsSent() {
        var draft = single()
        draft.artwork = .remove
        #expect(draft.request(songIDs: ["a"]).artwork == .remove)
    }

    @Test func removalIsOfferedUnlessAWritableSongIsM4A() {
        #expect(single(format: "mp3").artworkRemovalSupported)
        #expect(!single(format: "m4a").artworkRemovalSupported)
        #expect(!MetadataDraft(entries: [metadataEntry("a", format: "flac"), metadataEntry("b", format: "m4a")]).artworkRemovalSupported)
        // A song that is only changed inside the library never touches a file.
        #expect(MetadataDraft(entries: [metadataEntry("a", tagWritable: false, format: "m4a")]).artworkRemovalSupported)
    }

    @Test func theSnapshotCanSayRemovalIsUnsupportedItself() {
        var entry = metadataEntry("a", format: "mp3")
        entry.artworkRemovable = false
        #expect(!MetadataDraft(entries: [entry]).artworkRemovalSupported)
        var yes = metadataEntry("a", format: "m4a")
        yes.artworkRemovable = true
        #expect(MetadataDraft(entries: [yes]).artworkRemovalSupported)
    }

    // MARK: Wire format

    @Test func theRequestEncodesToTheGoShape() throws {
        var draft = single()
        draft.setText("X", for: .title)
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        let plain = String(decoding: try encoder.encode(draft.request(songIDs: ["a"])), as: UTF8.self)
        #expect(plain == #"{"artwork":null,"fields":{"title":"X"},"songIds":["a"]}"#)
        draft.artwork = .replace(path: "/c.jpg")
        let withArt = String(decoding: try encoder.encode(draft.request(songIDs: ["a"])), as: UTF8.self)
        #expect(withArt == #"{"artwork":{"mode":"replace","path":"\/c.jpg"},"fields":{"title":"X"},"songIds":["a"]}"#)
        draft.artwork = .remove
        let removal = String(decoding: try encoder.encode(draft.request(songIDs: ["a"])), as: UTF8.self)
        #expect(removal == #"{"artwork":{"mode":"remove"},"fields":{"title":"X"},"songIds":["a"]}"#)
    }

    // MARK: Notices

    @Test func songsThatOnlyChangeInsideTheLibraryAreNamed() {
        #expect(MetadataDraft(entries: [metadataEntry("a")]).libraryOnlyCount == 0)
        let draft = MetadataDraft(entries: [metadataEntry("a"), metadataEntry("b", tagWritable: false), metadataEntry("c", tagWritable: false)])
        #expect(draft.libraryOnlyCount == 2)
        #expect(!draft.allLibraryOnly)
        #expect(MetadataDraft(entries: [metadataEntry("b", tagWritable: false)]).allLibraryOnly)
    }
}

struct MetadataEditTargetsTests {
    @Test func remoteSongsAreNeverEditable() {
        let songs = [metadataSong("a"), metadataSong("r", remote: true), metadataSong("y", type: "youtube")]
        #expect(MetadataEditTargets.editable(songs).map(\.id) == ["a", "y"])
        #expect(!MetadataEditTargets.canEdit(metadataSong("r", remote: true)))
        #expect(MetadataEditTargets.canEdit(metadataSong("y", type: "youtube")))
    }

    @Test func anAlbumRequestCoversEveryEditableSongInTheListOrder() {
        let album = [metadataSong("c"), metadataSong("a"), metadataSong("r", remote: true), metadataSong("b")]
        #expect(MetadataEditTargets.songIDs(for: album) == ["c", "a", "b"])
    }

    @Test func aSelectionIsEditedInListOrder() {
        let list = [metadataSong("a"), metadataSong("b"), metadataSong("c")]
        let targets = MetadataEditTargets.selection(["c", "a", "zzz"], in: list)
        #expect(targets.map(\.id) == ["a", "c"])
    }

    @Test func theSheetTitleNamesTheSongOrTheCount() {
        #expect(MetadataEditTargets.sheetTitle(for: [metadataSong("a")]) == "A")
        #expect(MetadataEditTargets.sheetTitle(for: [metadataSong("a"), metadataSong("b")]) == "2曲の情報を編集")
        #expect(MetadataEditTargets.sheetTitle(for: [metadataSong("a"), metadataSong("b")], albumTitle: "Album") == "Album")
    }
}

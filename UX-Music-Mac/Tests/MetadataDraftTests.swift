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
        let request = draft.request(songIDs: ["a"], expectedRevision: "7")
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
        #expect(draft.request(songIDs: ["a"], expectedRevision: "7").fields.isEmpty)
    }

    @Test func emptyingAFilledFieldSendsTheEmptyStringToClearIt() {
        var draft = single([.genre: "Rock"])
        draft.setText("", for: .genre)
        #expect(draft.isEdited(.genre))
        #expect(draft.request(songIDs: ["a"], expectedRevision: "7").fields == ["genre": ""])
    }

    @Test func leavingAnEmptyFieldEmptyIsNotAChange() {
        var draft = single()
        draft.setText("   ", for: .genre)
        #expect(!draft.isEdited(.genre))
    }

    @Test func textIsTrimmedBeforeItIsSent() {
        var draft = single()
        draft.setText("  New  ", for: .title)
        #expect(draft.request(songIDs: ["a"], expectedRevision: "7").fields["title"] == "New")
    }

    @Test func aMixedFieldIsUntouchedUntilTyped() {
        var draft = pair([.artist: "A"], [.artist: "B"])
        #expect(draft.request(songIDs: ["a", "b"], expectedRevision: "7").fields.isEmpty)
        draft.setText("Both", for: .artist)
        #expect(draft.isEdited(.artist))
        #expect(draft.request(songIDs: ["a", "b"], expectedRevision: "7").fields == ["artist": "Both"])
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
        #expect(draft.request(songIDs: ["a", "b"], expectedRevision: "7").fields == ["genre": ""])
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
        #expect(draft.request(songIDs: ["a"], expectedRevision: "7").fields == ["discNumber": "7"])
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
        draft.artwork = .replace(ArtworkGrant(id: "g1", name: "cover.jpg"))
        #expect(draft.hasChanges && draft.canSave)
        #expect(draft.request(songIDs: ["a"], expectedRevision: "7").artwork == .replace(ArtworkGrant(id: "g1", name: "cover.jpg")))
        #expect(draft.request(songIDs: ["a"], expectedRevision: "7").fields.isEmpty)
    }

    @Test func removingArtworkIsSent() {
        var draft = single()
        draft.artwork = .remove
        #expect(draft.request(songIDs: ["a"], expectedRevision: "7").artwork == .remove)
    }

    @Test func theYearEditKeepsTheMonthAndDayAndTheClearedYearClearsTheDate() {
        let dated = MetadataReleaseDate(precision: "day", year: 2001, month: 3, day: 4)
        var draft = MetadataDraft(entries: [metadataEntry("a", values: [.year: "2001"], releaseDate: dated)])
        draft.setText("1999", for: .year)
        #expect(draft.request(songIDs: ["a"], expectedRevision: "7").releaseDates["a"] == .set(MetadataReleaseDate(precision: "day", year: 1999, month: 3, day: 4)))
        #expect(draft.request(songIDs: ["a"], expectedRevision: "7").fields["year"] == nil)
        draft.clear(.year)
        #expect(draft.request(songIDs: ["a"], expectedRevision: "7").releaseDates["a"] == .clear)
    }

    @Test func aSongWithoutADateGetsAYearOnly() {
        var draft = MetadataDraft(entries: [metadataEntry("a")])
        draft.setText("1999", for: .year)
        #expect(draft.request(songIDs: ["a"], expectedRevision: "7").releaseDates["a"] == .set(MetadataReleaseDate(precision: "year", year: 1999)))
    }

    @Test func anAlbumEditIsAFieldOfItsOwn() {
        var draft = MetadataDraft(entries: [metadataEntry("a")])
        draft.setText("Live", for: .album)
        #expect(draft.request(songIDs: ["a"], expectedRevision: "7").fields == ["album": "Live"])
    }

    @Test func aFieldGoDoesNotAcceptIsReadOnly() {
        let draft = MetadataDraft(entries: [metadataEntry("a", writable: [.title])])
        #expect(draft.isWritable(.title) && !draft.isWritable(.artist))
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

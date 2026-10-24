import Foundation
import Testing
@testable import UX_Music

private func tracks(_ count: Int) -> [CDTrack] {
    (1...count).map { CDTrack(number: $0, title: "Track \($0)", artist: "Old", album: "Old Album", sectors: 75 * 180) }
}

struct CDAiPromptTests {
    @Test func promptIsTheWebPromptWithTheTrackCount() {
        let prompt = CDAiMetadata.prompt(trackCount: 2)
        let expected = """
        あなたはCDのメタデータ抽出の専門家です。
        添付した画像（CDジャケット・帯・ブックレット等）から以下のJSONスキーマに従いメタデータを抽出してください。

        ルール:
        - tracksは必ず2件にしてください
        - 不明な値は空文字にしてください（nullや省略は不可）
        - コードブロックなし・JSONのみを返してください
        - 日本語の情報があれば日本語を優先してください

        スキーマ:
        {
          "artist": "アーティスト名",
          "album": "アルバム名",
          "year": 2024,
          "tracks": [
            {
              "number": 1,
              "title": "曲名",
              "artist": "アーティスト名（アルバムアーティストと同じ場合も明記）"
            },
            {
              "number": 2,
              "title": "曲名",
              "artist": "アーティスト名（アルバムアーティストと同じ場合も明記）"
            }
          ]
        }
        """
        #expect(prompt == expected)
    }

    @Test func withoutTracksTheSchemaStillShowsOneAndTheRuleSaysZero() {
        let prompt = CDAiMetadata.prompt(trackCount: 0)
        #expect(prompt.contains("- tracksは必ず0件にしてください"))
        #expect(prompt.components(separatedBy: "\"number\"").count == 2)
    }
}

struct CDAiParseTests {
    private func parsed(_ raw: String) throws -> CDAiMetadata {
        switch CDAiMetadata.parse(raw) {
        case .success(let value): return value
        case .failure(let error): throw error
        }
    }

    @Test func readsAPlainJSONReply() throws {
        let value = try parsed(#"{"artist":"A","album":"B","year":2020,"tracks":[{"number":1,"title":"T1","artist":"X"},{"number":2,"title":"T2","artist":""}]}"#)
        #expect(value.artist == "A" && value.album == "B" && value.year == 2020)
        #expect(value.tracks == [CDAiMetadata.Track(number: 1, title: "T1", artist: "X"), CDAiMetadata.Track(number: 2, title: "T2", artist: "")])
    }

    @Test func stripsACodeFenceWithOrWithoutALanguage() throws {
        let body = #"{"tracks":[{"number":1,"title":"T","artist":"A"}]}"#
        #expect(try parsed("```json\n\(body)\n```").tracks.count == 1)
        #expect(try parsed("```\n\(body)\n```").tracks.count == 1)
        #expect(try parsed("  ```JSON\n\(body)```  ").tracks.count == 1)
    }

    @Test func missingOptionalFieldsBecomeEmpty() throws {
        let value = try parsed(#"{"tracks":[]}"#)
        #expect(value.artist == "" && value.album == "" && value.year == nil && value.tracks.isEmpty)
    }

    @Test func numbersAndYearsMayBeStrings() throws {
        let value = try parsed(#"{"year":"2019","tracks":[{"number":"2","title":"T","artist":"A"}]}"#)
        #expect(value.year == 2019)
        #expect(value.tracks.first?.number == 2)
    }

    @Test func anImpossibleYearIsDropped() throws {
        #expect(try parsed(#"{"year":3000,"tracks":[]}"#).year == nil)
        #expect(try parsed(#"{"year":"","tracks":[]}"#).year == nil)
    }

    @Test func entriesWithoutANumberAreSkipped() throws {
        let value = try parsed(#"{"tracks":[{"title":"no number"},"junk",{"number":4,"title":"ok"}]}"#)
        #expect(value.tracks.map(\.number) == [4])
    }

    @Test func failuresNameTheirReason() {
        #expect(CDAiMetadata.parse("   ") == .failure(.empty))
        #expect(CDAiMetadata.parse("これはJSONではありません") == .failure(.invalidJSON))
        #expect(CDAiMetadata.parse("[1,2]") == .failure(.invalidJSON))
        #expect(CDAiMetadata.parse(#"{"artist":"A"}"#) == .failure(.missingTracks))
        #expect(CDAiMetadata.parse(#"{"tracks":"x"}"#) == .failure(.missingTracks))
        #expect(CDAiMetadataError.empty.message == "JSONをペーストしてください。")
        #expect(CDAiMetadataError.invalidJSON.message == "JSONの解析に失敗しました。AIの返答をそのままペーストしてください。")
        #expect(CDAiMetadataError.missingTracks.message == "tracks フィールドが見つかりません。")
    }
}

struct CDAiApplyTests {
    private let reply = CDAiMetadata(artist: "AI Artist", album: "AI Album", year: 2022, tracks: [
        .init(number: 1, title: "New 1", artist: "Singer 1"),
        .init(number: 2, title: "", artist: ""),
        .init(number: 9, title: "Ghost", artist: "Nobody")
    ])

    @Test func titlesAndArtistsFillMatchingTracksAndEmptyValuesKeepTheOldOnes() {
        let result = reply.apply(to: tracks(3), albumOverride: "", artistOverride: "")
        #expect(result.tracks[0].title == "New 1" && result.tracks[0].artist == "Singer 1")
        #expect(result.tracks[1].title == "Track 2" && result.tracks[1].artist == "Old")
        #expect(result.tracks[2].title == "Track 3")
        #expect(result.tracks.allSatisfy { $0.album == "AI Album" })
        #expect(result.album == CDAlbumInfo(title: "AI Album", artist: "AI Artist", year: 2022))
    }

    @Test func theYearIsAppliedToEveryTrack() {
        let result = reply.apply(to: tracks(3), albumOverride: "", artistOverride: "")
        #expect(result.tracks.allSatisfy { $0.year == 2022 })
    }

    @Test func overridesWinOverTheReply() {
        let result = reply.apply(to: tracks(3), albumOverride: "My Album", artistOverride: "My Artist")
        #expect(result.album.title == "My Album" && result.album.artist == "My Artist")
        #expect(result.tracks.allSatisfy { $0.album == "My Album" })
        #expect(result.tracks[0].artist == "My Artist")
        #expect(result.tracks[1].artist == "My Artist")
    }

    @Test func aReplyWithoutAlbumLeavesTheAlbumAndYearAlone() {
        let bare = CDAiMetadata(artist: "", album: "", year: nil, tracks: [.init(number: 1, title: "Only", artist: "")])
        let result = bare.apply(to: tracks(2), albumOverride: "", artistOverride: "")
        #expect(result.tracks[0].album == "Old Album" && result.tracks[0].year == nil)
        #expect(result.album == CDAlbumInfo(title: "", artist: "", year: nil))
    }
}

struct CDManualMetadataTests {
    @Test func appliesAlbumArtistAndYearToEveryTrack() throws {
        let result = try CDManualMetadata.apply(album: " 新譜 ", artist: "歌手", yearText: "2024", to: tracks(2)).get()
        #expect(result.tracks.allSatisfy { $0.album == "新譜" && $0.artist == "歌手" && $0.year == 2024 })
        #expect(result.album == CDAlbumInfo(title: "新譜", artist: "歌手", year: 2024))
    }

    @Test func theTypedArtistBecomesTheAlbumArtistToo() throws {
        let result = try CDManualMetadata.apply(album: "", artist: "歌手", yearText: "", to: tracks(2)).get()
        #expect(result.tracks.allSatisfy { $0.albumArtist == "歌手" })
    }

    @Test func emptyFieldsKeepWhatIsThere() throws {
        let result = try CDManualMetadata.apply(album: "", artist: "歌手", yearText: "", to: tracks(2)).get()
        #expect(result.tracks.allSatisfy { $0.album == "Old Album" && $0.artist == "歌手" && $0.year == nil })
        #expect(result.album == CDAlbumInfo(title: "", artist: "歌手", year: nil))
    }

    @Test func albumOrArtistIsRequired() {
        #expect(CDManualMetadata.apply(album: " ", artist: "", yearText: "2020", to: tracks(1)) == .failure(.missingNames))
        #expect(CDManualMetadataError.missingNames.message == "アルバム名またはアーティスト名を入力してください。")
    }

    @Test func theYearMustBeBetween1900And2099() {
        for bad in ["abc", "1899", "2100", "20.5", "-1"] {
            #expect(CDManualMetadata.apply(album: "A", artist: "", yearText: bad, to: tracks(1)) == .failure(.invalidYear), "\(bad)")
        }
        #expect(CDManualMetadata.apply(album: "A", artist: "", yearText: "1900", to: tracks(1)) != .failure(.invalidYear))
        #expect(CDManualMetadataError.invalidYear.message == "年は 1900〜2099 の数字で入力してください。")
    }
}

struct CDSelectionTests {
    private func rows(_ selected: [Bool]) -> [CDRipRow] {
        selected.enumerated().map { index, isSelected in
            var row = CDRipRow(track: CDTrack(number: index + 1, title: "T\(index + 1)"))
            row.isSelected = isSelected
            return row
        }
    }

    @Test func everyTrackIsSelectedByDefault() {
        #expect(CDRipRow(track: CDTrack(number: 1)).isSelected)
    }

    @Test func onlySelectedTracksAreRippedInDiscOrder() {
        let plan = CDRipPlan.tracksToRip(rows([true, false, true, true]))
        #expect(plan.map(\.number) == [1, 3, 4])
        #expect(CDRipPlan.tracksToRip(rows([false, false])).isEmpty)
    }

    @Test func theSelectionStateDrivesTheHeaderCheckbox() {
        #expect(CDRipPlan.selection(of: rows([])) == .none)
        #expect(CDRipPlan.selection(of: rows([true, true])) == .all)
        #expect(CDRipPlan.selection(of: rows([false, false])) == .none)
        #expect(CDRipPlan.selection(of: rows([true, false])) == .some)
    }

    @Test func theImportButtonSaysHowManyTracks() {
        #expect(CDRipWording.importButton(selected: 12, total: 12) == "CDを取り込む")
        #expect(CDRipWording.importButton(selected: 3, total: 12) == "選択した 3 曲を取り込む")
    }
}

struct CDProgressTests {
    private func event(_ number: Int, _ status: CDRipTrackStatus, _ percent: Double = 0, error: String? = nil) -> CDRipProgressEvent {
        CDRipProgressEvent(trackNumber: number, status: status, percent: percent, error: error)
    }

    @Test func startsEmptyAndWaiting() {
        let progress = CDRipProgress(trackNumbers: [1, 3])
        #expect(progress.fraction == 0 && progress.completedCount == 0 && progress.total == 2)
        #expect(progress.statusLine == "準備中…")
        #expect(progress.countText == "0 / 2 曲")
    }

    @Test func aRippingTrackCountsByItsPercentAndCompletedTracksCountFully() {
        var progress = CDRipProgress(trackNumbers: [1, 2])
        progress.apply(event(1, .completed))
        progress.apply(event(2, .ripping, 50))
        #expect(abs(progress.fraction - 0.725) < 1e-9)
        #expect(progress.completedCount == 1)
        #expect(progress.statusLine == "Track 2 を吸出し中… (50%)")
    }

    @Test func thePercentIsFlooredAndClamped() {
        var progress = CDRipProgress(trackNumbers: [1])
        progress.apply(event(1, .ripping, 99.9))
        #expect(progress.statusLine == "Track 1 を吸出し中… (99%)")
        progress.apply(event(1, .ripping, 180))
        #expect(progress.statusLine == "Track 1 を吸出し中… (100%)")
        progress.apply(event(1, .ripping, -4))
        #expect(progress.statusLine == "Track 1 を吸出し中… (0%)")
    }

    @Test func encodingIsNearlyDoneAndFailuresAndCancelsAreSettled() {
        var progress = CDRipProgress(trackNumbers: [1, 2, 3])
        progress.apply(event(1, .encoding))
        #expect(progress.statusLine == "Track 1 を変換中…")
        #expect(progress.fraction > 0.3 && progress.fraction < 0.34)
        progress.apply(event(1, .error, error: "bad"))
        progress.apply(event(2, .cancelled))
        #expect(progress.completedCount == 2)
        #expect(abs(progress.fraction - 2.0 / 3.0) < 1e-9)
    }

    @Test func eventsForTracksNotInTheJobAreIgnoredAndTheFractionNeverExceedsOne() {
        var progress = CDRipProgress(trackNumbers: [2])
        progress.apply(event(7, .completed))
        #expect(progress.fraction == 0)
        progress.apply(event(2, .completed))
        progress.apply(event(2, .completed))
        #expect(progress.fraction == 1 && progress.completedCount == 1)
    }

    @Test func rowStatusesFollowTheEvents() {
        #expect(CDTrackStatus(event: event(1, .ripping, 12.9)) == .ripping(12))
        #expect(CDTrackStatus(event: event(1, .encoding)) == .encoding)
        #expect(CDTrackStatus(event: event(1, .completed)) == .completed)
        #expect(CDTrackStatus(event: event(1, .error, error: "x")) == .failed("x"))
        #expect(CDTrackStatus(event: event(1, .cancelled)) == .cancelled)
        #expect(CDTrackStatus.waiting.label == "待機中")
        #expect(CDTrackStatus.ripping(12).label == "吸出し中… 12%")
        #expect(CDTrackStatus.encoding.label == "変換中…")
        #expect(CDTrackStatus.completed.label == "完了")
        #expect(CDTrackStatus.failed(nil).label == "エラー")
        #expect(CDTrackStatus.cancelled.label == "中止")
        #expect(CDTrackStatus.skipped.label == "対象外")
    }
}

struct CDRipWordingTests {
    @Test func theSummaryNamesWhatHappened() {
        func result(_ count: Int, failed: Int = 0, cancelled: Bool = false) -> CDRipResult {
            CDRipResult(count: count, outputDir: "/m", failed: (0..<failed).map { CDRipFailure(trackNumber: $0 + 1, title: "t", error: "e") }, cancelled: cancelled, artworkWarning: nil)
        }
        #expect(CDRipWording.summary(result(10)) == "10 曲を取り込みました")
        #expect(CDRipWording.summary(result(8, failed: 2)) == "8 曲を取り込みました（失敗 2 曲）")
        #expect(CDRipWording.summary(result(0, failed: 3)) == "取り込みに失敗しました（失敗 3 曲）")
        #expect(CDRipWording.summary(result(4, cancelled: true)) == "取り込みを中止しました（4 曲は取り込み済み）")
        #expect(CDRipWording.summary(result(0, cancelled: true)) == "取り込みを中止しました")
    }

    @Test func aFailureLineNamesTheTrackAndTheReason() {
        #expect(CDRipWording.failureLine(CDRipFailure(trackNumber: 3, title: "夜に駆ける", error: "読み取りエラー")) == "Track 3「夜に駆ける」: 読み取りエラー")
        #expect(CDRipWording.failureLine(CDRipFailure(trackNumber: 3, title: "", error: "")) == "Track 3: 原因不明のエラーです")
    }
}

import Foundation
import Testing
@testable import UX_Music

struct YouTubeAddPayloadTests {
    private func json(_ payload: YouTubeAddPayload) throws -> [String: String] {
        try JSONDecoder().decode([String: String].self, from: JSONEncoder().encode(payload))
    }

    @Test func autoChoiceSendsTheWebShapeWithEmbedRegistration() throws {
        let body = try json(YouTubeAddPayload(url: "https://youtu.be/abc", choice: .auto))
        #expect(body == ["url": "https://youtu.be/abc", "captionMode": "auto", "registrationMode": "embed"])
    }

    @Test func noneChoiceTurnsCaptionsOff() throws {
        let body = try json(YouTubeAddPayload(url: "u", choice: .none))
        #expect(body["captionMode"] == "none")
        #expect(body["captionLanguageCode"] == nil)
    }

    @Test func aChosenTrackCarriesLanguageAndVssId() throws {
        let track = YouTubeCaptionTrack(languageCode: "ja", label: "日本語", isAuto: false, vssId: ".ja")
        let body = try json(YouTubeAddPayload(url: "u", choice: .track(track)))
        #expect(body["captionMode"] == "language")
        #expect(body["captionLanguageCode"] == "ja")
        #expect(body["captionVssId"] == ".ja")
        #expect(body["registrationMode"] == "embed")
    }

    @Test func aTrackMissingFieldsSendsEmptyStringsLikeTheWeb() throws {
        let body = try json(YouTubeAddPayload(url: "u", choice: .track(YouTubeCaptionTrack(languageCode: nil, label: nil, isAuto: nil, vssId: nil))))
        #expect(body["captionLanguageCode"] == "")
        #expect(body["captionVssId"] == "")
    }
}

struct YouTubeCaptionChoiceTests {
    @Test func theInfoDecodesFromGoJSON() throws {
        let data = Data(#"{"id":"x","title":"曲名","captionTracks":[{"index":0,"vssId":".ja","languageCode":"ja","label":"日本語","isAuto":false,"priority":1},{"languageCode":"en","label":"English (auto)","isAuto":true}],"formats":[]}"#.utf8)
        let info = try JSONDecoder().decode(YouTubeVideoInfo.self, from: data)
        #expect(info.title == "曲名")
        #expect(info.captionTracks.count == 2)
        #expect(info.captionTracks[1].isAuto == true)
    }

    @Test func infoWithoutTracksDecodesToNoChoice() throws {
        let info = try JSONDecoder().decode(YouTubeVideoInfo.self, from: Data(#"{"title":"t"}"#.utf8))
        #expect(info.captionTracks.isEmpty)
        #expect(!info.needsCaptionChoice)
    }

    @Test func choicesListAutoAndNoneBeforeTheTracks() {
        let tracks = [YouTubeCaptionTrack(languageCode: "ja", label: "日本語", isAuto: false, vssId: ".ja"),
                      YouTubeCaptionTrack(languageCode: "en", label: "English", isAuto: true, vssId: "a.en")]
        let info = YouTubeVideoInfo(title: "t", captionTracks: tracks)
        #expect(info.needsCaptionChoice)
        #expect(info.captionChoices.map(\.label) == ["🔤 自動選択（推奨）", "🚫 字幕を使用しない", "[ja] 日本語  (字幕)", "[en] English  (自動生成)"])
    }

    @Test func missingLabelsFallBackToTheWebPlaceholders() {
        let track = YouTubeCaptionTrack(languageCode: nil, label: nil, isAuto: nil, vssId: nil)
        #expect(YouTubeCaptionChoice.track(track).label == "[unknown] Unknown  (字幕)")
    }
}

struct YouTubeURLInputTests {
    @Test func trimsAndRejectsBlank() {
        #expect(YouTubeURLInput.trimmed("  https://youtu.be/a \n") == "https://youtu.be/a")
        #expect(YouTubeURLInput.trimmed("   ") == nil)
        #expect(YouTubeURLInput.trimmed("") == nil)
    }
}

struct NetworkFolderPathTests {
    @Test func acceptsAnExistingDirectory() {
        #expect(NetworkFolderPath.validate("  /Volumes/share/music ", isDirectory: { _ in true }) == .success("/Volumes/share/music"))
    }

    @Test func rejectsBlank() {
        #expect(NetworkFolderPath.validate("  ", isDirectory: { _ in true }) == .failure(.empty))
    }

    @Test func rejectsWindowsSharePathsWithAHint() {
        #expect(NetworkFolderPath.validate(#"\\Server\Share"#, isDirectory: { _ in true }) == .failure(.notAbsolute))
        #expect(NetworkFolderPath.validate("music", isDirectory: { _ in true }) == .failure(.notAbsolute))
    }

    @Test func rejectsMissingAndNonDirectoryPaths() {
        #expect(NetworkFolderPath.validate("/Volumes/x", isDirectory: { _ in nil }) == .failure(.missing("/Volumes/x")))
        #expect(NetworkFolderPath.validate("/Volumes/x.mp3", isDirectory: { _ in false }) == .failure(.notDirectory("/Volumes/x.mp3")))
    }

    @Test func messagesAreJapanese() {
        #expect(NetworkFolderPath.Failure.empty.message == "フォルダのパスを入力してください。")
        #expect(NetworkFolderPath.Failure.missing("/a").message == "フォルダが見つかりません: /a")
        #expect(NetworkFolderPath.Failure.notDirectory("/a").message == "フォルダではありません: /a")
        #expect(NetworkFolderPath.Failure.notAbsolute.message.contains("/Volumes/"))
    }
}

struct PlaylistImportTests {
    @Test func resultAndProgressDecodeFromGoJSON() throws {
        let result = try JSONDecoder().decode(PlaylistImportResult.self, from: Data(#"{"playlistName":"お気に入り","total":5,"added":2,"updated":1,"skipped":[{"title":"A","reason":"非公開"},{"title":"B","reason":"削除済み"}]}"#.utf8))
        #expect(result.playlistName == "お気に入り")
        #expect(result.total == 5 && result.added == 2 && result.updated == 1)
        #expect(result.skipped == [.init(title: "A", reason: "非公開"), .init(title: "B", reason: "削除済み")])
        let progress = try JSONDecoder().decode(PlaylistImportProgress.self, from: Data(#"{"current":3,"total":10,"title":"曲"}"#.utf8))
        #expect(progress.text == "取り込み中 3/10 — 曲")
    }

    @Test func nullSkippedMeansNone() throws {
        let result = try JSONDecoder().decode(PlaylistImportResult.self, from: Data(#"{"playlistName":"p","total":1,"added":1,"updated":0,"skipped":null}"#.utf8))
        #expect(result.skipped.isEmpty)
    }

    @Test func summaryWithoutSkippedIsOneLine() {
        let result = PlaylistImportResult(playlistName: "p", total: 3, added: 2, updated: 1, skipped: [])
        #expect(result.summary == "プレイリスト「p」を取り込みました（追加 2・更新 1 / 全 3 曲）。")
    }

    @Test func summaryListsSkippedEntriesAndCapsThem() {
        let skipped = (1...5).map { PlaylistImportResult.Skipped(title: "T\($0)", reason: "r") }
        let result = PlaylistImportResult(playlistName: "p", total: 7, added: 2, updated: 0, skipped: skipped)
        #expect(result.summary == """
        プレイリスト「p」を取り込みました（追加 2・更新 0・スキップ 5 / 全 7 曲）。
        ・T1 — r
        ・T2 — r
        ・T3 — r
        ほか 2 件
        """)
    }

    @Test func progressTextHandlesAnEmptyTitle() {
        #expect(PlaylistImportProgress(current: 1, total: 4, title: "").text == "取り込み中 1/4")
    }
}

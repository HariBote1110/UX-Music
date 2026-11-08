import Foundation
import Testing
@testable import UX_Music

// P4-K6-M7: the messages and inputs of the YouTube add and playlist import.

struct YouTubeURLInputTests {
    @Test func trimsTheInputAndRejectsBlank() {
        #expect(YouTubeURLInput.trimmed("  https://youtu.be/a \n") == "https://youtu.be/a")
        #expect(YouTubeURLInput.trimmed("   ") == nil)
        #expect(YouTubeURLInput.trimmed("") == nil)
    }
}

struct YouTubeAddMessageTests {
    @Test func aNewTrackIsReportedAsAdded() {
        #expect(YouTubeImportMessage.addedMessage(title: "Hello", alreadyInLibrary: false) == "追加しました: Hello")
    }

    @Test func aTrackAlreadyInTheLibraryIsSaidSo() {
        #expect(YouTubeImportMessage.addedMessage(title: "Hello", alreadyInLibrary: true) == "既にライブラリにあります: Hello")
    }

    @Test func aTrackAlreadyInTheLibraryIsDetectedFromTheIDsBeforeTheAdd() {
        #expect(YouTubeImportMessage.isAlreadyInLibrary(trackID: "t1", knownIDs: ["t0", "t1"]))
        #expect(!YouTubeImportMessage.isAlreadyInLibrary(trackID: "t9", knownIDs: ["t0", "t1"]))
    }
}

struct PlaylistImportMessageTests {
    private func outcome(skipped: [YouTubePlaylistOutcome.Skipped]) -> YouTubePlaylistOutcome {
        YouTubePlaylistOutcome(playlistID: "pl1", playlistTitle: "p", importedCount: 2, updatedCount: 1, skippedCount: skipped.count, skipped: skipped)
    }

    @Test func skipReasonsAreShownInJapanese() {
        #expect(YouTubeImportMessage.skipReasonLabel("private") == "非公開")
        #expect(YouTubeImportMessage.skipReasonLabel("unavailable") == "再生できない")
        #expect(YouTubeImportMessage.skipReasonLabel("duplicate") == "重複")
        #expect(YouTubeImportMessage.skipReasonLabel("novel-reason") == "novel-reason")
    }

    @Test func summaryWithoutSkippedIsOneLine() {
        #expect(YouTubeImportMessage.summary(outcome(skipped: [])) == "プレイリスト「p」を取り込みました（追加 2・更新 1）。")
    }

    @Test func summaryListsSkippedEntriesWithTheirReasonsAndCapsThem() {
        let skipped = (1...4).map { YouTubePlaylistOutcome.Skipped(title: "T\($0)", reason: "private") }
        #expect(YouTubeImportMessage.summary(outcome(skipped: skipped)) == """
        プレイリスト「p」を取り込みました（追加 2・更新 1・スキップ 4）。
        ・T1 — 非公開
        ・T2 — 非公開
        ・T3 — 非公開
        ほか 1 件
        """)
    }
}

struct NetworkFolderPathTests {
    @Test func messagesNameThePath() {
        #expect(NetworkFolderPath.Failure.missing("/a").message == "フォルダが見つかりません: /a")
        #expect(NetworkFolderPath.Failure.notDirectory("/a").message == "フォルダではありません: /a")
        #expect(NetworkFolderPath.Failure.notAbsolute.message.contains("/Volumes/"))
    }
}

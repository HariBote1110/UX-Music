import Testing
@testable import UX_Music

/// `processDroppedPaths` (init-listeners.ts): 歌詞ファイル（.lrc / .txt）以外はそのままスキャンへ渡す。
struct DroppedPathsTests {
    @Test func splitsLyricsFromMusicByExtension() {
        let split = DroppedPaths.split(["/m/a.flac", "/m/a.LRC", "/m/b.txt", "/m/Album", "/m/c.mp3"])
        #expect(split.music == ["/m/a.flac", "/m/Album", "/m/c.mp3"])
        #expect(split.lyrics == ["/m/a.LRC", "/m/b.txt"])
    }

    @Test func trimsAndDropsEmptyEntries() {
        let split = DroppedPaths.split(["  /m/a.flac  ", "", "   "])
        #expect(split.music == ["/m/a.flac"])
        #expect(split.lyrics.isEmpty)
    }

    @Test func aPathWithoutADotIsMusic() {
        #expect(DroppedPaths.split(["/m/folder"]).music == ["/m/folder"])
    }

    @Test func nothingToScanWhenOnlyLyricsAreDropped() {
        #expect(DroppedPaths.split(["/m/a.lrc"]).music.isEmpty)
    }
}

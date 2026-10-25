import Foundation
import Testing
@testable import UX_Music

/// The 「ファイル」 tab: read-only rows, one song or several.
struct MetadataFileSummaryTests {
    private func info(_ format: String? = "MP3", bitrate: Int? = 320, sampleRate: Int? = 44100, bitDepth: Int? = 16,
                      duration: Double? = 200, path: String? = "/m/a.mp3", size: Int? = 8_000_000) -> MetadataFileInfo {
        MetadataFileInfo(format: format, bitrate: bitrate, sampleRate: sampleRate, bitDepth: bitDepth, duration: duration, path: path, fileSize: size)
    }

    private func value(_ rows: [MetadataFileSummary.Row], _ label: String) -> String? { rows.first { $0.label == label }?.value }

    @Test func oneSongShowsEveryFact() {
        let rows = MetadataFileSummary.rows(for: [info()])
        #expect(rows.map(\.label) == ["形式", "ビットレート", "サンプリングレート", "ビット数", "長さ", "ファイルサイズ", "場所"])
        #expect(value(rows, "形式") == "MP3")
        #expect(value(rows, "ビットレート") == "320 kbps")
        #expect(value(rows, "サンプリングレート") == "44.1 kHz")
        #expect(value(rows, "ビット数") == "16 bit")
        #expect(value(rows, "長さ") == "3:20")
        #expect(value(rows, "場所") == "/m/a.mp3")
        #expect(value(rows, "ファイルサイズ")?.contains("MB") == true)
    }

    @Test func unknownFactsReadAsADash() {
        let rows = MetadataFileSummary.rows(for: [info(nil, bitrate: nil, sampleRate: nil, bitDepth: nil, duration: nil, path: nil, size: nil)])
        #expect(rows.allSatisfy { $0.value == "-" })
    }

    @Test func severalSongsShowCommonFactsAndTotals() {
        let rows = MetadataFileSummary.rows(for: [info(), info("FLAC", bitrate: 900, duration: 100, path: "/m/b.flac", size: 2_000_000)])
        #expect(value(rows, "形式") == "複数の値")
        #expect(value(rows, "サンプリングレート") == "44.1 kHz")
        #expect(value(rows, "ビットレート") == "複数の値")
        #expect(value(rows, "長さ") == "合計 5:00")
        #expect(value(rows, "場所") == "2 個のファイル")
    }

    @Test func revealPathsSkipSongsWithoutAFile() {
        #expect(MetadataFileSummary.revealPaths(for: [info(), info(path: nil), info(path: "https://youtu.be/x")]) == ["/m/a.mp3"])
    }

    @Test func kilohertzDropsATrailingZero() {
        #expect(MetadataFileSummary.kilohertz(48000) == "48 kHz")
        #expect(MetadataFileSummary.kilohertz(96000) == "96 kHz")
        #expect(MetadataFileSummary.kilohertz(88200) == "88.2 kHz")
    }
}

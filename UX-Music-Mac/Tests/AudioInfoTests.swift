import Foundation
import Testing
@testable import UX_Music

/// Mirrors `formatSampleRate` / `formatBitDepth` / `formatAudioFormat` / the hi-res rule of `player-ui.ts`.
struct AudioInfoTests {
    private func song(rate: Int? = nil, depth: Int? = nil, type: String? = nil, path: String? = nil) -> Song {
        Song(id: "s", path: path, title: nil, artist: nil, album: nil, albumArtist: nil, year: nil, genre: nil, duration: nil,
             trackNumber: nil, discNumber: nil, fileSize: nil, fileType: type, sampleRate: rate, bitDepth: depth, artworkId: nil,
             sourceType: nil, sourceURL: nil, hasLocalAudio: nil, customOrder: nil, isHiRes: nil)
    }

    @Test func noSongShowsDashesAndIsNotHiRes() {
        #expect(AudioInfo(song: nil) == AudioInfo(sampleRate: "-", bitDepth: "-", format: "-", isHiRes: false))
    }

    @Test func sampleRateIsInKilohertzWithoutATrailingZero() {
        #expect(AudioInfo(song: song(rate: 44100)).sampleRate == "44.1 kHz")
        #expect(AudioInfo(song: song(rate: 48000)).sampleRate == "48 kHz")
        #expect(AudioInfo(song: song(rate: 96000)).sampleRate == "96 kHz")
        #expect(AudioInfo(song: song(rate: 88200)).sampleRate == "88.2 kHz")
        #expect(AudioInfo(song: song(rate: 176400)).sampleRate == "176.4 kHz")
        #expect(AudioInfo(song: song(rate: 0)).sampleRate == "-")
        #expect(AudioInfo(song: song(rate: nil)).sampleRate == "-")
    }

    @Test func bitDepthIsWholeBits() {
        #expect(AudioInfo(song: song(depth: 16)).bitDepth == "16 bit")
        #expect(AudioInfo(song: song(depth: 24)).bitDepth == "24 bit")
        #expect(AudioInfo(song: song(depth: 0)).bitDepth == "-")
        #expect(AudioInfo(song: song(depth: nil)).bitDepth == "-")
    }

    @Test func formatIsTheUppercasedFileTypeWithoutALeadingDot() {
        #expect(AudioInfo(song: song(type: ".flac")).format == "FLAC")
        #expect(AudioInfo(song: song(type: " mp3 ")).format == "MP3")
        #expect(AudioInfo(song: song(type: nil, path: nil)).format == "-")
    }

    /// The contract's technical metadata is the only source; a song's path is never read for its format.
    @Test func formatNeverComesFromThePath() {
        #expect(AudioInfo(song: song(type: "", path: "/music/a/b.m4a")).format == "-")
        #expect(AudioInfo(song: song(type: nil, path: "/music/a/b.m4a")).format == "-")
    }

    @Test func hiResNeedsALosslessFormatAndEitherTheRateOrTheDepth() {
        #expect(AudioInfo(song: song(rate: 96000, depth: 24, type: "flac")).isHiRes)
        #expect(AudioInfo(song: song(rate: 44100, depth: 24, type: "flac")).isHiRes) // depth > 16
        #expect(AudioInfo(song: song(rate: 88200, depth: 16, type: "wav")).isHiRes) // rate >= 88.2 kHz
        #expect(!AudioInfo(song: song(rate: 44100, depth: 16, type: "flac")).isHiRes)
        #expect(!AudioInfo(song: song(rate: 96000, depth: 32, type: "mp3")).isHiRes) // lossy formats never count
        #expect(!AudioInfo(song: song(rate: 96000, depth: 24, type: nil)).isHiRes)
        for format in ["FLAC", "WAV", "DSD", "DSF", "DFF", "ALAC", "AIFF", "AIF"] {
            #expect(AudioInfo(song: song(rate: 96000, depth: 24, type: format.lowercased())).isHiRes, "\(format)")
        }
    }

    @Test func theRowsReadAsTheTooltipLabelsDo() {
        let info = AudioInfo(song: song(rate: 96000, depth: 24, type: "flac"))
        #expect(info.rows.map(\.label) == ["サンプリングレート", "ビット数", "ファイル形式"])
        #expect(info.rows.map(\.value) == ["96 kHz", "24 bit", "FLAC"])
    }
}

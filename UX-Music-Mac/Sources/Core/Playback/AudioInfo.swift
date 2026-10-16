import Foundation

/// The three rows of the playback bar's audio-info tooltip and its hi-res flag, as
/// `updateAudioInfoTooltip` (`player-ui.ts`) derives them from the playing song.
struct AudioInfo: Equatable, Sendable {
    var sampleRate = ""
    var bitDepth = ""
    var format = ""
    var isHiRes = false

    static let empty = AudioInfo(sampleRate: "-", bitDepth: "-", format: "-", isHiRes: false)

    init(sampleRate: String, bitDepth: String, format: String, isHiRes: Bool) {
        self.sampleRate = sampleRate
        self.bitDepth = bitDepth
        self.format = format
        self.isHiRes = isHiRes
    }

    init(song: Song?) { self = .empty }

    struct Row: Equatable, Sendable { let label: String; let value: String }
    var rows: [Row] { [] }
}

import Foundation

/// The three rows of the playback bar's audio-info tooltip and its hi-res flag, as
/// `updateAudioInfoTooltip` (`player-ui.ts`) derives them from the playing song.
struct AudioInfo: Equatable, Sendable {
    var sampleRate = ""
    var bitDepth = ""
    var format = ""
    var isHiRes = false

    static let empty = AudioInfo(sampleRate: "-", bitDepth: "-", format: "-", isHiRes: false)

    /// The formats the web UI counts as lossless for the hi-res badge (lossy ones are sometimes
    /// reported as 32 bit, so they never qualify).
    private static let losslessFormats: Set<String> = ["FLAC", "WAV", "DSD", "DSF", "DFF", "ALAC", "AIFF", "AIF"]

    init(sampleRate: String, bitDepth: String, format: String, isHiRes: Bool) {
        self.sampleRate = sampleRate
        self.bitDepth = bitDepth
        self.format = format
        self.isHiRes = isHiRes
    }

    init(song: Song?) {
        guard let song else { self = .empty; return }
        let rate = song.sampleRate.flatMap { $0 > 0 ? $0 : nil }
        let depth = song.bitDepth.flatMap { $0 > 0 ? $0 : nil }
        let format = Self.format(of: song)
        self.init(sampleRate: rate.map(Self.kilohertz) ?? "-",
                  bitDepth: depth.map { "\($0) bit" } ?? "-",
                  format: format,
                  isHiRes: Self.losslessFormats.contains(format.uppercased()) && ((rate ?? 0) >= 88200 || (depth ?? 0) > 16))
    }

    struct Row: Equatable, Sendable { let label: String; let value: String }

    /// The tooltip's rows, labelled as in `index.html`.
    var rows: [Row] {
        [Row(label: "サンプリングレート", value: sampleRate), Row(label: "ビット数", value: bitDepth), Row(label: "ファイル形式", value: format)]
    }

    /// `44.1 kHz`, `48 kHz` (one decimal at most, no trailing `.0`).
    private static func kilohertz(_ hertz: Int) -> String {
        let value = Double(hertz) / 1000
        if value == value.rounded() { return String(format: "%.0f kHz", value) }
        let text = String(format: "%.1f", value)
        return (text.hasSuffix(".0") ? String(text.dropLast(2)) : text) + " kHz"
    }

    /// `fileType` without its leading dot, upper-cased; the path's extension when it is empty.
    private static func format(of song: Song) -> String {
        if let type = song.fileType?.trimmingCharacters(in: .whitespacesAndNewlines), !type.isEmpty {
            return (type.hasPrefix(".") ? String(type.dropFirst()) : type).uppercased()
        }
        if let path = song.path, let dot = path.lastIndex(of: "."), path.index(after: dot) < path.endIndex {
            return path[path.index(after: dot)...].uppercased()
        }
        return "-"
    }
}

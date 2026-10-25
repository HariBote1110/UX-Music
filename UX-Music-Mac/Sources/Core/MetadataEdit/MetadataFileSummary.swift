import Foundation

/// The rows of the 「ファイル」 tab. With several songs a fact that differs reads 「複数の値」; length and size are totals.
enum MetadataFileSummary {
    struct Row: Equatable, Sendable { let label: String; let value: String }

    static let mixed = "複数の値"
    static let unknown = "-"

    static func rows(for infos: [MetadataFileInfo]) -> [Row] {
        guard !infos.isEmpty else { return [] }
        let several = infos.count > 1
        func common<T: Hashable>(_ key: (MetadataFileInfo) -> T?, _ format: (T) -> String) -> String {
            let values = Set(infos.map { key($0) })
            guard values.count == 1, let only = values.first, let value = only else { return values.count > 1 ? mixed : unknown }
            return format(value)
        }
        var rows = [
            Row(label: "形式", value: common({ $0.format }, { $0 })),
            Row(label: "ビットレート", value: common({ $0.bitrate }, { "\($0) kbps" })),
            Row(label: "サンプリングレート", value: common({ $0.sampleRate }, kilohertz)),
            Row(label: "ビット数", value: common({ $0.bitDepth }, { "\($0) bit" }))
        ]
        let durations = infos.compactMap(\.duration)
        let sizes = infos.compactMap(\.fileSize)
        let duration = durations.isEmpty ? unknown : (several ? "合計 " : "") + TimeFormat.string(durations.reduce(0, +))
        let size = sizes.isEmpty ? unknown : (several ? "合計 " : "") + ByteCountFormatter.string(fromByteCount: Int64(sizes.reduce(0, +)), countStyle: .file)
        rows.append(Row(label: "長さ", value: duration))
        rows.append(Row(label: "ファイルサイズ", value: size))
        rows.append(Row(label: "場所", value: several ? "\(infos.count) 個のファイル" : (infos[0].path ?? unknown)))
        return rows
    }

    /// Local files only: a YouTube song's "path" is a link.
    static func revealPaths(for infos: [MetadataFileInfo]) -> [String] {
        infos.compactMap(\.path).filter { $0.hasPrefix("/") }
    }

    /// `44.1 kHz`, `48 kHz` (one decimal at most).
    static func kilohertz(_ hertz: Int) -> String {
        let value = Double(hertz) / 1000
        if value == value.rounded() { return String(format: "%.0f kHz", value) }
        let text = String(format: "%.1f", value)
        return (text.hasSuffix(".0") ? String(text.dropLast(2)) : text) + " kHz"
    }
}

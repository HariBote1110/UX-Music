import CoreGraphics
import Foundation

/// The song list's columns (`ALL_COLUMNS` in `column-config.ts`).
enum SongColumn: String, CaseIterable, Identifiable {
    case index, artwork, title, artist, album, hires, duration, playCount

    var id: String { rawValue }

    var label: String {
        switch self {
        case .index: "#"
        case .artwork: ""
        case .title: "タイトル"
        case .artist: "アーティスト"
        case .album: "アルバム"
        case .hires: "HR"
        case .duration: "時間"
        case .playCount: "回数"
        }
    }

    /// Locked columns cannot be hidden.
    var isLocked: Bool { self == .index || self == .artwork || self == .title }

    /// Fixed pixel width, or `nil` for the `fr` columns.
    var fixedWidth: CGFloat? {
        switch self {
        case .index: 40
        case .artwork: 56
        case .hires: 40
        case .duration: 70
        case .playCount: 60
        case .title, .artist, .album: nil
        }
    }

    /// `fr` weight (`5fr 4fr 4fr`).
    var weight: CGFloat {
        switch self {
        case .title: 5
        case .artist, .album: 4
        default: 0
        }
    }

    /// Smallest readable width of a flexible column.
    var floorWidth: CGFloat {
        switch self {
        case .title: 90
        case .artist, .album: 56
        default: 0
        }
    }
}

/// Resolves the grid of `.song-item` (`grid-template-columns`, `column-gap: 10px`, `padding: 0 16px`).
/// The web UI lets the `fr` columns shrink to nothing in a narrow window; here, when the flexible
/// columns would fall under a readable width, the least important columns (HR, 回数, アルバム, アーティスト,
/// 画像, #) are left out until they fit. The title always stays, and the row never exceeds the width it is
/// given (a wide right pane can leave the list only ~130pt).
enum SongColumnLayout {
    struct Placed: Equatable {
        let column: SongColumn
        let width: CGFloat
    }

    static let gap: CGFloat = 10
    static let horizontalPadding: CGFloat = 16
    private static let dropOrder: [SongColumn] = [.hires, .playCount, .album, .artist, .artwork, .index]

    static func resolve(availableWidth: CGFloat, visible: [SongColumn]) -> [Placed] {
        var columns = visible
        func required(_ columns: [SongColumn]) -> CGFloat {
            columns.reduce(0) { $0 + ($1.fixedWidth ?? $1.floorWidth) }
                + gap * CGFloat(max(0, columns.count - 1)) + horizontalPadding * 2
        }
        for candidate in dropOrder where required(columns) > availableWidth {
            columns.removeAll { $0 == candidate }
        }
        let fixed = columns.compactMap(\.fixedWidth).reduce(0, +)
        let free = max(0, availableWidth - horizontalPadding * 2 - gap * CGFloat(max(0, columns.count - 1)) - fixed)

        // Share `free` by weight; a column whose share is under its floor is pinned at the floor and the
        // rest is shared again. If even the floors do not fit (title alone, very narrow), shrink to fit.
        var flexible = columns.filter { $0.fixedWidth == nil }
        var widths: [SongColumn: CGFloat] = [:]
        var remaining = free
        while !flexible.isEmpty {
            let weights = flexible.reduce(0) { $0 + $1.weight }
            guard let short = flexible.first(where: { remaining * $0.weight / weights < $0.floorWidth }),
                  flexible.count > 1 else { break }
            widths[short] = short.floorWidth
            remaining -= short.floorWidth
            flexible.removeAll { $0 == short }
        }
        let weights = flexible.reduce(0) { $0 + $1.weight }
        for column in flexible { widths[column] = max(0, remaining) * column.weight / weights }

        return columns.map { Placed(column: $0, width: $0.fixedWidth ?? widths[$0] ?? 0) }
    }
}

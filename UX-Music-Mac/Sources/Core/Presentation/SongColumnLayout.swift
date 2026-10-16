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
/// columns would fall under a readable width, the least important columns (HR, 回数, then アルバム)
/// are left out until they fit.
enum SongColumnLayout {
    struct Placed: Equatable {
        let column: SongColumn
        let width: CGFloat
    }

    static let gap: CGFloat = 10
    static let horizontalPadding: CGFloat = 16
    private static let dropOrder: [SongColumn] = [.hires, .playCount, .album]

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
        let weights = columns.reduce(0) { $0 + $1.weight }
        let free = max(0, availableWidth - horizontalPadding * 2 - gap * CGFloat(max(0, columns.count - 1)) - fixed)
        return columns.map { column in
            if let width = column.fixedWidth { return Placed(column: column, width: width) }
            return Placed(column: column, width: max(column.floorWidth, free * column.weight / weights))
        }
    }
}

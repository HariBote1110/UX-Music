import Foundation

/// Working copy behind the album song-order modal (`album-order-editor.ts`): a number per song,
/// confirmed as the ids sorted by those numbers.
struct AlbumOrderEditor: Equatable {
    struct Row: Identifiable, Equatable {
        let id: String
        let title: String
        let subtitle: String
        var order: Int
    }

    private(set) var rows: [Row]

    /// `songs` in the order the album page shows them.
    init(songs: [Song]) {
        rows = songs.enumerated().map { offset, song in
            Row(id: song.id, title: song.title ?? "", subtitle: "\(song.artist ?? "") · \(TimeFormat.string(song.duration ?? 0))",
                order: song.customOrder ?? (offset + 1))
        }
    }

    /// Accepts whole numbers of 1 or more; anything else leaves the number as it was.
    mutating func setOrder(_ text: String, for id: String) {
        guard let value = Int(text.trimmingCharacters(in: .whitespaces)), value >= 1,
              let index = rows.firstIndex(where: { $0.id == id }) else { return }
        rows[index].order = value
    }

    mutating func reset() {
        for index in rows.indices { rows[index].order = index + 1 }
    }

    /// Song ids for `SaveAlbumSongOrder`; equal numbers keep their list order.
    var orderedIDs: [String] {
        rows.enumerated().sorted { ($0.element.order, $0.offset) < ($1.element.order, $1.offset) }.map(\.element.id)
    }
}

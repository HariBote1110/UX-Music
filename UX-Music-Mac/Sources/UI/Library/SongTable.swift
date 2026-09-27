import SwiftUI

/// Native song table used by 曲 and every detail page. Double-click or Return plays from the row,
/// with the table's visible order as the queue.
struct SongTable: View {
    let songs: [Song]
    /// `QueuePlaySongIDs` context: "" / "album" / "playlist".
    var kind = ""
    var key = ""

    @Environment(AppModel.self) private var model
    @State private var selection = Set<SongRow.ID>()

    private struct SongRow: Identifiable {
        let number: Int
        let song: Song
        var id: String { song.id }
    }

    var body: some View {
        let rows = songs.enumerated().map { SongRow(number: $0.offset + 1, song: $0.element) }
        let currentID = model.player.currentItem?.id
        Table(rows, selection: $selection) {
            TableColumn("#") { row in
                Group {
                    if row.song.id == currentID {
                        Image(systemName: model.player.isPlaying ? "speaker.wave.2.fill" : "speaker.fill")
                            .foregroundStyle(Theme.highlightPink)
                            .accessibilityLabel("再生中")
                    } else {
                        Text("\(row.number)").foregroundStyle(Theme.textMuted)
                    }
                }
                .font(.system(size: 12).monospacedDigit())
                .frame(maxWidth: .infinity, alignment: .trailing)
            }
            .width(min: 28, ideal: 36, max: 56)

            TableColumn("") { row in
                ArtworkView(artworkId: row.song.artworkId, pointSize: 36)
                    .frame(width: 36, height: 36)
            }
            .width(44)

            TableColumn("タイトル") { row in
                Text(row.song.title ?? "不明なタイトル")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(row.song.id == currentID ? Theme.highlightPink : Theme.textPrimary)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .help(row.song.title ?? "")
            }
            .width(min: 120, ideal: 220)

            TableColumn("アーティスト") { row in
                Text(row.song.artist ?? "").foregroundStyle(Theme.textSecondary).lineLimit(1).truncationMode(.tail)
            }
            .width(min: 80, ideal: 130)

            TableColumn("アルバム") { row in
                Text(row.song.album ?? "").foregroundStyle(Theme.textSecondary).lineLimit(1).truncationMode(.tail)
            }
            .width(min: 80, ideal: 150)

            TableColumn("長さ") { row in
                Text(TimeFormat.string(row.song.duration ?? 0))
                    .font(.system(size: 12).monospacedDigit())
                    .foregroundStyle(Theme.textMuted)
                    .frame(maxWidth: .infinity, alignment: .trailing)
            }
            .width(min: 44, ideal: 56, max: 72)
        }
        .tableStyle(.inset(alternatesRowBackgrounds: false))
        .scrollContentBackground(.hidden)
        .environment(\.defaultMinListRowHeight, 44)
        .contextMenu(forSelectionType: SongRow.ID.self) { ids in
            if let id = ids.first {
                Button("再生") { play(from: id, rows: rows) }
            }
        } primaryAction: { ids in
            if let id = ids.first { play(from: id, rows: rows) }
        }
        .accessibilityLabel("曲の一覧")
    }

    private func play(from id: String, rows: [SongRow]) {
        guard let start = rows.firstIndex(where: { $0.id == id }) else { return }
        model.player.play(songIDs: rows.map(\.song.id), startIndex: start, kind: kind, key: key)
    }
}

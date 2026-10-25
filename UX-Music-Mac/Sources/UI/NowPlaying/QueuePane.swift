import SwiftUI

struct QueuePane: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let rows = model.player.rows
        if rows.isEmpty {
            EmptyStateView(title: "再生キューは空です")
        } else {
            WindowedScrollView(itemIDs: rows.map { String($0.id) }, page: "queue", rowHeight: 32 + 2 * 6,
                               leadingPadding: 24, trailingPadding: 16,
                               scrollTarget: model.player.queue.map { String($0.index) }) { index in
                let row = rows[index]
                QueueRowView(row: row) { model.player.jump(to: row.index) }
            }
        }
    }
}

/// `.queue-item`: 32px thumbnail, 14px title (500) and 12px grey artist; the playing row is
/// `rgba(255, 255, 255, 0.1)`.
private struct QueueRowView: View {
    let row: QueueRow
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 12) {
                ArtworkView(artworkId: row.item.artworkId, pointSize: 32)
                    .frame(width: 32, height: 32)
                VStack(alignment: .leading, spacing: 0) {
                    Text(row.item.title.nonEmpty ?? "不明なタイトル")
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(Theme.textPrimary)
                        .lineLimit(1).truncationMode(.tail)
                    Text(row.item.artist)
                        .font(.system(size: 12))
                        .foregroundStyle(Theme.textSecondary)
                        .lineLimit(1).truncationMode(.tail)
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 6)
        }
        .buttonStyle(HoverHighlightStyle(isSelected: row.isCurrent, hovered: Theme.bgLight, selected: Theme.currentRowBackground))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(row.item.title)、\(row.item.artist)")
        .accessibilityValue(row.isCurrent ? "再生中" : "")
        .accessibilityHint("この曲へ移動します")
    }
}

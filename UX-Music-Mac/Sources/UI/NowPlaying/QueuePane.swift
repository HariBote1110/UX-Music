import SwiftUI

struct QueuePane: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let rows = model.player.rows
        if rows.isEmpty {
            EmptyStateView(title: "再生キューは空です")
        } else {
            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(rows) { row in
                            QueueRowView(row: row) { model.player.jump(to: row.index) }
                                .id(String(row.id))
                        }
                    }
                    .scrollTargetLayout()
                    .padding(.leading, 24).padding(.trailing, 16)
                    .padding(.bottom, Theme.Metrics.footerHeight)
                }
                .rememberedScrollPosition("queue", itemIDs: rows.map { String($0.id) })
                .onAppear {
                    if model.scrollAnchors.recall("queue") == nil { scrollToCurrent(proxy, animated: false) }
                }
                .onChange(of: model.player.queue?.index) { scrollToCurrent(proxy, animated: true) }
            }
        }
    }

    private func scrollToCurrent(_ proxy: ScrollViewProxy, animated: Bool) {
        guard let index = model.player.queue?.index, index >= 0 else { return }
        if animated {
            withAnimation(.easeInOut(duration: 0.3)) { proxy.scrollTo(String(index), anchor: .center) }
        } else {
            proxy.scrollTo(String(index), anchor: .center)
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

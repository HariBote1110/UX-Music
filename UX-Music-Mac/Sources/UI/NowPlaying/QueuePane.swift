import SwiftUI

struct QueuePane: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let rows = model.player.rows
        if rows.isEmpty {
            EmptyStateView(systemImage: "list.bullet", title: "再生キューは空です")
        } else {
            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(spacing: 2) {
                        ForEach(rows) { row in
                            QueueRowView(row: row) { model.player.jump(to: row.index) }
                                .id(row.id)
                        }
                    }
                    .padding(.vertical, 12)
                }
                .onAppear { scrollToCurrent(proxy, animated: false) }
                .onChange(of: model.player.queue?.index) { scrollToCurrent(proxy, animated: true) }
            }
        }
    }

    private func scrollToCurrent(_ proxy: ScrollViewProxy, animated: Bool) {
        guard let index = model.player.queue?.index, index >= 0 else { return }
        if animated {
            withAnimation(.easeInOut(duration: 0.3)) { proxy.scrollTo(index, anchor: .center) }
        } else {
            proxy.scrollTo(index, anchor: .center)
        }
    }
}

private struct QueueRowView: View {
    let row: QueueRow
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 12) {
                ArtworkView(artworkId: row.item.artworkId, pointSize: 32)
                    .frame(width: 32, height: 32)
                VStack(alignment: .leading, spacing: 1) {
                    Text(row.item.title.nonEmpty ?? "不明なタイトル")
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(row.isCurrent ? Theme.highlightPink : Theme.textPrimary)
                        .lineLimit(1).truncationMode(.tail)
                    Text(row.item.artist)
                        .font(.system(size: 11))
                        .foregroundStyle(Theme.textSecondary)
                        .lineLimit(1).truncationMode(.tail)
                }
                Spacer(minLength: 0)
                if row.isCurrent {
                    Image(systemName: "speaker.wave.2.fill").font(.system(size: 11)).foregroundStyle(Theme.highlightPink)
                }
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

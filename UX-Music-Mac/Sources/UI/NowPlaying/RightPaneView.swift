import SwiftUI

/// The web UI's right sidebar: large artwork, title / artist, and the 歌詞 / 再生キュー / EQ tabs.
struct RightPaneView: View {
    @Environment(AppModel.self) private var model
    @Namespace private var tabUnderline

    var body: some View {
        let item = model.player.currentItem
        GeometryReader { proxy in
            content(item: item, artworkSide: Self.artworkSide(for: proxy.size))
        }
        .padding(.horizontal, 24)
        .padding(.vertical, 20)
    }

    /// Full pane width like the web UI, but never more than ~42% of the height so the tabs keep room.
    private static func artworkSide(for size: CGSize) -> CGFloat {
        max(80, min(size.width, size.height * 0.42))
    }

    private func content(item: QueueItem?, artworkSide: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            ArtworkView(artworkId: item?.artworkId, pointSize: Theme.Metrics.rightPaneMaxWidth, shape: .rounded(8))
                .frame(width: artworkSide, height: artworkSide)
                .shadow(color: .black.opacity(0.35), radius: 18, y: 6)
                .frame(maxWidth: .infinity)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: 4) {
                Text(item?.title.nonEmpty ?? (item == nil ? "曲を選択してください" : "不明なタイトル"))
                    .font(.system(size: 20, weight: .bold))
                    .lineLimit(2)
                    .truncationMode(.tail)
                    .help(item?.title ?? "")
                if let artist = item?.artist.nonEmpty {
                    Text(artist)
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(Theme.textSecondary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
            }
            .padding(.top, 18)
            .accessibilityElement(children: .combine)

            tabBar.padding(.top, 20)

            Group {
                switch model.rightPaneTab {
                case .lyrics: LyricsPane(songID: item?.id)
                case .queue: QueuePane()
                case .equaliser: EmptyStateView(systemImage: "slider.vertical.3", title: "準備中", message: "イコライザーはネイティブ版ではまだ準備中です。")
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    private var tabBar: some View {
        HStack(spacing: 0) {
            ForEach(RightPaneTab.allCases) { tab in
                let selected = model.rightPaneTab == tab
                Button {
                    withAnimation(.easeOut(duration: 0.2)) { model.rightPaneTab = tab }
                } label: {
                    VStack(spacing: 8) {
                        Text(tab.title)
                            .font(.system(size: 13, weight: .bold))
                            .foregroundStyle(selected ? Theme.textPrimary : Theme.textSecondary)
                            .lineLimit(1)
                        ZStack {
                            Color.clear.frame(height: 2)
                            if selected {
                                Theme.highlightPink.frame(height: 2).matchedGeometryEffect(id: "underline", in: tabUnderline)
                            }
                        }
                    }
                    .frame(maxWidth: .infinity)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(selected ? [.isSelected] : [])
            }
        }
        .overlay(alignment: .bottom) { Theme.bgLight.frame(height: 1) }
    }
}

extension String {
    var nonEmpty: String? { trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : self }
}

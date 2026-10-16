import SwiftUI

/// The web UI's right sidebar (`.right-sidebar`): `#1a1a1c`, 24px padding, large artwork,
/// title / artist and the 歌詞 / 再生キュー / EQ tabs.
struct RightPaneView: View {
    @Environment(AppModel.self) private var model
    @Namespace private var tabUnderline

    var body: some View {
        let item = model.player.currentItem
        GeometryReader { proxy in
            content(item: item, artworkSide: Self.artworkSide(for: proxy.size), windowHeight: proxy.size.height + 56)
        }
        .padding(24)
        .padding(.bottom, 0)
        .background(Theme.sidebarBackground)
        .overlay(alignment: .leading) { Theme.bgLight.frame(width: 1) }
    }

    /// Full pane width like the web UI, but never more than ~55% of the height so the tabs keep room.
    private static func artworkSide(for size: CGSize) -> CGFloat {
        max(80, min(size.width, size.height * 0.55))
    }

    private func content(item: QueueItem?, artworkSide: CGFloat, windowHeight: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            ArtworkView(artworkId: item?.artworkId, pointSize: Theme.Metrics.rightPaneMaxWidth, shape: .rounded(8))
                .frame(width: artworkSide, height: artworkSide)
                .shadow(color: .black.opacity(0.5), radius: 30, y: 4)
                .frame(maxWidth: .infinity)
                .padding(.bottom, 24)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: 8) {
                Text(item?.title.nonEmpty ?? (item == nil ? "曲を選択してください" : "不明なタイトル"))
                    .font(.system(size: 24, weight: .bold))
                    .foregroundStyle(.white)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .help(item?.title ?? "")
                if let artist = item?.artist.nonEmpty {
                    Text(artist)
                        .font(.system(size: 16))
                        .foregroundStyle(Color(hex: 0xB3B3B3))
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .frame(height: 24, alignment: .leading)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            // `#hub-link-container { margin-top: 20px }` plus the line the web UI keeps for the artist.
            .padding(.bottom, 27)
            .accessibilityElement(children: .combine)

            tabBar.padding(.top, 24)

            Group {
                switch model.rightPaneTab {
                case .lyrics: LyricsPane(songID: item?.id)
                case .queue: QueuePane()
                case .equaliser: EqualiserPane(windowHeight: windowHeight)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    /// `.sidebar-tabs`: equal-width bold tabs, 1px `--bg-light` rule, the active one white with a
    /// 1px pink line on that rule.
    private var tabBar: some View {
        HStack(spacing: 0) {
            ForEach(RightPaneTab.allCases) { tab in
                let selected = model.rightPaneTab == tab
                Button {
                    withAnimation(.easeOut(duration: 0.2)) { model.rightPaneTab = tab }
                } label: {
                    Text(tab.title)
                        .font(.system(size: 16, weight: .bold))
                        .foregroundStyle(selected ? Theme.textPrimary : Theme.textSecondary)
                        .lineLimit(1)
                        .padding(.horizontal, 5).padding(.vertical, 10)
                        .frame(maxWidth: .infinity)
                        .overlay(alignment: .bottom) {
                            if selected {
                                Theme.highlightPink.frame(height: 1).offset(y: 1)
                                    .matchedGeometryEffect(id: "underline", in: tabUnderline)
                            }
                        }
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(selected ? [.isSelected] : [])
            }
        }
        .overlay(alignment: .bottom) { Theme.bgLight.frame(height: 1) }
    }
}

/// `#equalizer-view`: the shared equaliser, scrolling, with the footer's height left free at the bottom.
private struct EqualiserPane: View {
    let windowHeight: CGFloat

    var body: some View {
        ScrollView {
            EqualiserView(layout: .sidebar, windowHeight: windowHeight)
                .padding(.top, 12)
                .padding(.bottom, Theme.Metrics.footerHeight)
        }
        .scrollIndicators(.hidden)
    }
}

extension String {
    var nonEmpty: String? { trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : self }
}

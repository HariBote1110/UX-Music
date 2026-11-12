import SwiftUI

/// The web UI's right sidebar (`.right-sidebar`): `#1a1a1c`, 24px padding, large artwork,
/// title / artist and the 歌詞 / 再生キュー / EQ tabs.
struct RightPaneView: View {
    @Environment(AppModel.self) private var model
    @Namespace private var tabUnderline
    @State private var artworkHovered = false

    var body: some View {
        let item = model.player.currentItem
        GeometryReader { proxy in
            // `proxy` measures inside the padding, so add the horizontal padding back to get the whole pane.
            let paneSize = CGSize(width: proxy.size.width + 2 * Self.horizontalPadding, height: proxy.size.height)
            content(item: item, artworkSide: Self.artworkSide(for: paneSize), paneWidth: proxy.size.width, windowHeight: proxy.size.height + 56)
        }
        .padding(24)
        .padding(.bottom, 0)
        .clipped()
        .background(Theme.sidebarBackground)
        .overlay(alignment: .leading) { Theme.bgLight.frame(width: 1) }
    }

    /// `.right-sidebar` in Wails (border-box, `border-left: 1px`, `padding: 24px`): the artwork is the
    /// content width, square, with no height cap. A short window clips what lies below it, as `overflow: hidden` does.
    /// `size` is the whole pane (divider included); its height is deliberately ignored.
    static func artworkSide(for size: CGSize) -> CGFloat {
        max(0, size.width - Self.dividerWidth - 2 * Self.horizontalPadding)
    }

    private static let horizontalPadding: CGFloat = 24
    private static let dividerWidth: CGFloat = 1

    private func content(item: QueueItem?, artworkSide: CGFloat, paneWidth: CGFloat, windowHeight: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            mediaArea(item: item, artworkSide: artworkSide, paneWidth: paneWidth)
                .shadow(color: .black.opacity(0.5), radius: 30, y: 4)
                .frame(maxWidth: .infinity)
                .overlay(alignment: .topTrailing) { ArtworkFullscreenButton(isVisible: artworkHovered && item != nil) }
                .onHover { hovering in
                    artworkHovered = hovering
                    // The menu lists the paired devices as of the last refresh: take a fresh look as the pointer arrives.
                    if hovering { Task { await model.sidecar.refresh() } }
                }
                .contextMenu { ArtworkMenu(showsSidecar: true) }
                .padding(.bottom, 24)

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
            .overlay(alignment: .bottomLeading) { HubLinkButton().offset(y: 30) }
            // `#hub-link-container { margin-top: 20px }` plus the line the web UI keeps for the artist.
            .padding(.bottom, 27)
            .accessibilityElement(children: .combine)

            tabBar.padding(.top, 24)

            Group {
                switch model.rightPaneTab {
                case .lyrics: LyricsPane()
                case .queue: QueuePane()
                case .equaliser: EqualiserPane(windowHeight: windowHeight)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    /// The artwork, or (an official YouTube embed with video) the 16:9 video area — `#now-playing-artwork-container.video-mode`.
    @ViewBuilder
    private func mediaArea(item: QueueItem?, artworkSide: CGFloat, paneWidth: CGFloat) -> some View {
        if model.embed.showsVideo(for: item) {
            // Full pane width like the artwork, but never taller than the artwork would be.
            let width = min(paneWidth, artworkSide * 16 / 9)
            EmbedVideoSlot(session: model.embed, cornerRadius: 8)
                .frame(width: width, height: width * 9 / 16)
        } else {
            ArtworkView(artworkId: item?.artworkId, pointSize: artworkSide, shape: .rounded(8))
                .frame(width: artworkSide, height: artworkSide)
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

/// `#now-playing-fullscreen-btn`: a 34px dark square on the artwork's corner, shown on hover.
private struct ArtworkFullscreenButton: View {
    let isVisible: Bool
    @Environment(AppModel.self) private var model
    @State private var isHovered = false

    var body: some View {
        Button { model.fullscreen.open() } label: {
            ExpandGlyph().fill(.white).frame(width: 20, height: 20)
                .frame(width: 34, height: 34)
                .background(RoundedRectangle(cornerRadius: 8).fill(.black.opacity(isHovered ? 0.8 : 0.55)))
                .contentShape(RoundedRectangle(cornerRadius: 8))
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
        .padding(10)
        .opacity(isVisible ? 1 : 0)
        .animation(.easeOut(duration: 0.2), value: isVisible)
        .allowsHitTesting(isVisible)
        .help("フルスクリーンで表示")
        .accessibilityLabel("フルスクリーンで表示")
        .accessibilityHidden(!isVisible)
    }
}

private struct ExpandGlyph: Shape {
    func path(in rect: CGRect) -> Path {
        SVGPathParser.fit(SVGPathParser.path(from: "M7 14H5v5h5v-2H7v-3zm-2-4h2V7h3V5H5v5zm12 7h-3v2h5v-5h-2v3zM14 5v2h3v3h2V5h-5z"),
                          viewBox: CGSize(width: 24, height: 24), into: rect)
    }
}

/// `.hub-link-button-small`: opens the song's `hubUrl` in the browser (`open-external-link`).
struct HubLinkButton: View {
    @Environment(AppModel.self) private var model
    @State private var isHovered = false

    var body: some View {
        if let item = model.player.currentItem, let url = HubLink.url(from: model.library.index.song(forID: item.id)?.hubUrl) {
            Button { NSWorkspace.shared.open(url) } label: {
                Text(HubLink.title)
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(Theme.textPrimary)
                    .padding(.horizontal, 10).padding(.vertical, 4)
                    .background(Capsule().fill(isHovered ? Theme.bgHover : Theme.bgLight))
                    .contentShape(Capsule())
            }
            .buttonStyle(.plain)
            .onHover { isHovered = $0 }
            .help(url.absoluteString)
            .accessibilityLabel(HubLink.title)
        }
    }
}

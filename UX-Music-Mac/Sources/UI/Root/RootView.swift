import SwiftUI

/// Native window laid out like the web UI (`index.html`): a 32px title strip on top, then the flat
/// left sidebar | main content | resizer | right pane, with the floating playback bar over the
/// bottom edge. The content fades out towards the window's bottom edge (`.container` mask).
struct RootView: View {
    @Environment(AppModel.self) private var model
    @AppStorage("rightPaneWidth") private var rightPaneWidth = Double(Theme.Metrics.rightPaneDefaultWidth)
    @State private var keyMonitor = KeyCommandMonitor()

    var body: some View {
        ZStack(alignment: .bottom) {
            VStack(spacing: 0) {
                // Drawn above the columns: their backgrounds reach up into the title-bar safe area.
                TitleBarStrip().zIndex(1)
                HStack(spacing: 0) {
                    SidebarView()
                    ContentRouter()
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .background(Theme.bgDark)
                        .foregroundStyle(Theme.textPrimary)
                    PaneResizeHandle(width: $rightPaneWidth)
                    RightPaneView()
                        .frame(width: clampedPaneWidth)
                }
            }
            .modifier(BottomFade())

            PlaybackBar()
                .padding(.horizontal, 20)
                .padding(.bottom, 20)

            if model.isLibraryPopupOpen {
                Color.black.opacity(0.001)
                    .contentShape(Rectangle())
                    .onTapGesture { model.isLibraryPopupOpen = false }
                LibraryActionsPopup()
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomLeading)
                    .padding(.leading, 20)
                    // Above "+ ライブラリを管理": footer, two 40px buttons and the 8px gaps.
                    .padding(.bottom, Theme.Metrics.footerHeight + 96)
            }
        }
        .background(Theme.bgDark)
        .background(WindowChrome())
        .ignoresSafeArea()
        .onAppear { keyMonitor.install(model: model) }
        .frame(minWidth: 960, minHeight: 640)
    }

    private var clampedPaneWidth: CGFloat {
        min(Theme.Metrics.rightPaneMaxWidth, max(Theme.Metrics.rightPaneMinWidth, CGFloat(rightPaneWidth)))
    }
}

/// The web's `.container` mask fades the content out towards the bottom edge. Not on macOS 26: the
/// playback bar is Liquid Glass there and needs the content to stay visible underneath to refract it.
private struct BottomFade: ViewModifier {
    func body(content: Content) -> some View {
        if #available(macOS 26.0, *) {
            content
        } else {
            content.mask {
                VStack(spacing: 0) {
                    Rectangle().fill(.black)
                    LinearGradient(colors: [.black, .clear], startPoint: .top, endPoint: .bottom)
                        .frame(height: Theme.Metrics.footerHeight * 0.6)
                }
            }
        }
    }
}

/// `.resizer-vertical`: a 5px `--bg-darkest` bar between two 1px `--bg-light` rules, widened
/// invisibly for dragging; pink → blue on hover.
private struct PaneResizeHandle: View {
    @Binding var width: Double
    @State private var startWidth: Double?
    @State private var isHovered = false

    var body: some View {
        HStack(spacing: 0) {
            Theme.bgLight.frame(width: 1)
            Rectangle()
                .fill(isHovered || startWidth != nil
                      ? AnyShapeStyle(LinearGradient(colors: [Theme.highlightPink, Theme.highlightBlue], startPoint: .top, endPoint: .bottom))
                      : AnyShapeStyle(Theme.bgDarkest))
                .frame(width: 5)
            Theme.bgLight.frame(width: 1)
        }
        .overlay {
            Color.clear
                .frame(width: 11)
                .contentShape(Rectangle())
                .onHover { hovering in
                    isHovered = hovering
                    if hovering { NSCursor.resizeLeftRight.push() } else { NSCursor.pop() }
                }
                .gesture(
                    DragGesture(minimumDistance: 1, coordinateSpace: .global)
                        .onChanged { value in
                            let base = startWidth ?? width
                            if startWidth == nil { startWidth = width }
                            width = min(Double(Theme.Metrics.rightPaneMaxWidth),
                                        max(Double(Theme.Metrics.rightPaneMinWidth), base - value.translation.width))
                        }
                        .onEnded { _ in startWidth = nil }
                )
        }
        .animation(.easeOut(duration: 0.2), value: isHovered)
        .accessibilityHidden(true)
    }
}

/// The section page stays mounted underneath a detail page (hidden), so returning from an album,
/// artist or playlist finds the list or grid where it was scrolled to.
private struct ContentRouter: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let detail = detailRoute
        ZStack {
            sectionPage(model.baseSection)
                .id(model.baseSection)
                .opacity(detail == nil ? 1 : 0)
                .allowsHitTesting(detail == nil)
                .accessibilityHidden(detail != nil)
            if let detail {
                detailPage(detail)
                    .id(detail)
                    .background(Theme.bgDark)
            }
        }
    }

    private var detailRoute: Route? {
        if case .section = model.route { return nil }
        return model.route
    }

    @ViewBuilder
    private func sectionPage(_ section: SidebarSection) -> some View {
        switch section {
        case .songs: SongsView()
        case .albums: AlbumsView()
        case .artists: ArtistsView()
        case .playlists: PlaylistsView()
        case .forYou: ComingSoonView(title: "For You")
        }
    }

    @ViewBuilder
    private func detailPage(_ route: Route) -> some View {
        switch route {
        case .album(let key): AlbumDetailView(albumKey: key)
        case .artist(let name): ArtistDetailView(artistName: name)
        case .playlist(let name): PlaylistDetailView(playlistName: name)
        case .section: EmptyView()
        }
    }
}

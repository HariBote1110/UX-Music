import SwiftUI

/// Web UI layout: left sidebar | main content | right now-playing pane, with the rounded player bar
/// floating along the bottom across the full width.
struct RootView: View {
    @Environment(AppModel.self) private var model
    @AppStorage("rightPaneWidth") private var rightPaneWidth = Double(Theme.Metrics.rightPaneDefaultWidth)

    var body: some View {
        HStack(spacing: 0) {
            SidebarView()
                .frame(width: Theme.Metrics.sidebarWidth)
                .background(Theme.sidebarBackground.ignoresSafeArea())
            ContentRouter()
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(Theme.bgDark.ignoresSafeArea())
            PaneResizeHandle(width: $rightPaneWidth)
            RightPaneView()
                .frame(width: clampedPaneWidth)
                .background(Theme.bgDark.ignoresSafeArea())
        }
        .safeAreaInset(edge: .bottom, spacing: 0) {
            PlayerBar()
                .padding(.horizontal, 20)
                .padding(.bottom, 20)
                .padding(.top, 8)
        }
        .background(Theme.bgDark.ignoresSafeArea())
        .foregroundStyle(Theme.textPrimary)
        .frame(minWidth: 960, minHeight: 640)
    }

    private var clampedPaneWidth: CGFloat {
        min(Theme.Metrics.rightPaneMaxWidth, max(Theme.Metrics.rightPaneMinWidth, CGFloat(rightPaneWidth)))
    }
}

/// The 1px border between the main content and the right pane, widened invisibly for dragging.
private struct PaneResizeHandle: View {
    @Binding var width: Double
    @State private var startWidth: Double?
    @State private var isHovered = false

    var body: some View {
        Rectangle()
            .fill(isHovered || startWidth != nil ? Theme.bgHover : Theme.bgLight)
            .frame(width: 1)
            .ignoresSafeArea()
            .overlay {
                Color.clear
                    .frame(width: 9)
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
            .accessibilityHidden(true)
    }
}

private struct ContentRouter: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        Group {
            switch model.route {
            case .section(.songs): SongsView()
            case .section(.albums): AlbumsView()
            case .section(.artists): ArtistsView()
            case .section(.playlists): PlaylistsView()
            case .section(.forYou): ComingSoonView(title: "For You")
            case .settings: ComingSoonView(title: "設定")
            case .album(let key): AlbumDetailView(albumKey: key)
            case .artist(let name): ArtistDetailView(artistName: name)
            case .playlist(let name): PlaylistDetailView(playlistName: name)
            }
        }
        .id(model.route)
    }
}

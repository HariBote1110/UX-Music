import SwiftUI

/// Native window: `NavigationSplitView` sidebar | detail (main content + the web UI's right pane),
/// with the transport and now-playing display in the unified window toolbar (like Music.app).
struct RootView: View {
    @Environment(AppModel.self) private var model
    @AppStorage("rightPaneWidth") private var rightPaneWidth = Double(Theme.Metrics.rightPaneDefaultWidth)

    var body: some View {
        @Bindable var model = model
        NavigationSplitView(columnVisibility: $model.sidebarVisibility) {
            SidebarView()
                .navigationSplitViewColumnWidth(min: 180, ideal: 200, max: 280)
        } detail: {
            HStack(spacing: 0) {
                ContentRouter()
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                PaneResizeHandle(width: $rightPaneWidth)
                RightPaneView()
                    .frame(width: clampedPaneWidth)
            }
            .background(Theme.bgDark)
            .foregroundStyle(Theme.textPrimary)
        }
        .searchable(text: $model.searchText, placement: .sidebar, prompt: "検索")
        .modifier(SearchFocusShortcut())
        .toolbar { PlayerToolbar() }
        .modifier(HiddenWindowTitle())
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width in
            if abs(model.windowWidth - width) >= 1 { model.windowWidth = width }
        }
        .frame(minWidth: 960, minHeight: 640)
    }

    private var clampedPaneWidth: CGFloat {
        min(Theme.Metrics.rightPaneMaxWidth, max(Theme.Metrics.rightPaneMinWidth, CGFloat(rightPaneWidth)))
    }
}

/// ⌘F focuses the sidebar search field (`searchFocused` needs macOS 15; on 14 the field is clicked).
private struct SearchFocusShortcut: ViewModifier {
    func body(content: Content) -> some View {
        if #available(macOS 15.0, *) {
            SearchFocusShortcutBody(content: content)
        } else {
            content
        }
    }
}

@available(macOS 15.0, *)
private struct SearchFocusShortcutBody<Content: View>: View {
    let content: Content
    @FocusState private var searchFocused: Bool

    var body: some View {
        content
            .searchFocused($searchFocused)
            .background {
                Button("") { searchFocused = true }
                    .keyboardShortcut("f", modifiers: .command)
                    .hidden()
            }
    }
}

/// Music.app shows no window title in its toolbar; the centre belongs to the now-playing display.
private struct HiddenWindowTitle: ViewModifier {
    func body(content: Content) -> some View {
        if #available(macOS 15.0, *) {
            content.toolbar(removing: .title)
        } else {
            content
        }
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
            case .album(let key): AlbumDetailView(albumKey: key)
            case .artist(let name): ArtistDetailView(artistName: name)
            case .playlist(let name): PlaylistDetailView(playlistName: name)
            }
        }
        .id(model.route)
    }
}

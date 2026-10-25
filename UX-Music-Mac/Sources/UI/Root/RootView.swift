import SwiftUI
import UniformTypeIdentifiers

/// Native window laid out like the web UI (`index.html`): a 32px title strip on top, then the flat
/// left sidebar | main content | resizer | right pane, with the floating playback bar over the
/// bottom edge. The content fades out towards the window's bottom edge (`.container` mask).
struct RootView: View {
    @Environment(AppModel.self) private var model
    @AppStorage("rightPaneWidth") private var rightPaneWidth = Double(Theme.Metrics.rightPaneDefaultWidth)
    @State private var keyMonitor = KeyCommandMonitor()
    @State private var isDropTargeted = false

    var body: some View {
        ZStack(alignment: .bottom) {
            if model.fullscreen.isOpen {
                // Replaces the page, sidebar and bar while open: nothing underneath keeps drawing or polling.
                FullscreenView().transition(.opacity)
            } else {
            VStack(spacing: 0) {
                // Drawn above the columns: their backgrounds reach up into the title-bar safe area.
                TitleBarStrip().zIndex(1)
                HStack(spacing: 0) {
                    SidebarView()
                    Group {
                        if let editor = model.lrcEditor {
                            // The editor already keeps the bar's height free inside its padding, so its scrollers need no inset.
                            LrcEditorView(editor: editor)
                        } else {
                            ContentRouter().scrollIndicatorsAboveFloatingBar()
                        }
                    }
                        // `minWidth: 0` + clipping: whatever the page asks for, it never pushes the columns around it.
                        .frame(minWidth: 0, maxWidth: .infinity, minHeight: 0, maxHeight: .infinity, alignment: .topLeading)
                        .clipped()
                        .background(Theme.bgDark)
                        .foregroundStyle(Theme.textPrimary)
                    PaneResizeHandle(width: $rightPaneWidth, isCollapsed: Binding(get: { model.isRightPaneCollapsed }, set: { model.isRightPaneCollapsed = $0 }))
                    RightPaneView()
                        .scrollIndicatorsAboveFloatingBar()
                        .frame(width: model.isRightPaneCollapsed ? 0 : clampedPaneWidth)
                        .clipped()
                }
            }
            .modifier(BottomFade())
            }

            if !model.fullscreen.isOpen && model.isDevicePopupOpen {
                Color.black.opacity(0.001)
                    .contentShape(Rectangle())
                    .onTapGesture { model.isDevicePopupOpen = false }
            }

            if !model.fullscreen.isOpen && model.mtp.isPopupOpen {
                Color.black.opacity(0.001)
                    .contentShape(Rectangle())
                    .onTapGesture { model.mtp.isPopupOpen = false }
            }

            if !model.fullscreen.isOpen {
                PlaybackBar()
                    .padding(.horizontal, 20)
                    .padding(.bottom, 20)
            }

            if !model.fullscreen.isOpen && model.isLibraryPopupOpen {
                Color.black.opacity(0.001)
                    .contentShape(Rectangle())
                    .onTapGesture { model.isLibraryPopupOpen = false }
                LibraryActionsPopup()
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomLeading)
                    .padding(.leading, 20)
                    // Above "+ ライブラリを管理": footer, two 40px buttons and the 8px gaps.
                    .padding(.bottom, Theme.Metrics.footerHeight + 96)
            }

            if isDropTargeted && model.route != .normalize { DropOverlay() }
            #if DEBUG
            if model.debugShowDropOverlay { DropOverlay() }
            #endif

            if model.isSettingsOpen { SettingsOverlay() }
            if model.sync.isSheetOpen { UXSyncSheet() }

            ToastHost()

            if model.route == .cdRip, let sheet = model.cdRip.sheet {
                Group {
                    switch sheet {
                    case .metadata: CDMetadataSheet(store: model.cdRip)
                    case .ai: CDAISheet()
                    }
                }
                .id(sheet == .ai)
                .transition(.opacity)
            }
            if let request = model.modals.albumOrder {
                AlbumOrderEditorHost(request: request).id(request.id).transition(.opacity)
            }
            if let request = model.modals.metadataEdit {
                MetadataEditHost(store: request.store).id(request.id).transition(.opacity)
            }
            if let request = model.modals.translationPaste {
                TranslationPasteHost(request: request).id(request.id).transition(.opacity)
            }
            if let request = model.modals.captionChooser {
                CaptionChooserHost(request: request).id(request.id).transition(.opacity)
            }
            if let request = model.modals.input {
                InputModalHost(request: request).id(request.id).transition(.opacity)
            }
        }
        .animation(.easeOut(duration: 0.35), value: model.fullscreen.isOpen)
        .animation(.easeOut(duration: 0.25), value: model.isRightPaneCollapsed)
        .animation(.easeOut(duration: 0.15), value: model.isSettingsOpen)
        .animation(.easeOut(duration: 0.15), value: model.sync.isSheetOpen)
        .animation(.easeOut(duration: 0.15), value: model.modals.input?.id)
        .animation(.easeOut(duration: 0.15), value: model.cdRip.sheet)
        .animation(.easeOut(duration: 0.15), value: model.modals.albumOrder?.id)
        .animation(.easeOut(duration: 0.15), value: model.modals.metadataEdit?.id)
        .animation(.easeOut(duration: 0.15), value: model.modals.captionChooser?.id)
        .animation(.easeOut(duration: 0.15), value: model.modals.translationPaste?.id)
        .onDrop(of: [.fileURL], isTargeted: $isDropTargeted) { providers in
            // The normalise page takes its own drops; they must not also be imported into the library.
            if model.route == .normalize || model.modals.isPresenting { return false }
            DroppedFiles.load(from: providers) { model.importDropped($0) }
            return true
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
    /// `collapseSidebar` / `expandSidebar`: under 150pt while dragging folds the pane, a press on the edge reopens it.
    @Binding var isCollapsed: Bool
    @State private var startWidth: Double?
    @State private var isDragFinished = false
    @State private var isHovered = false
    private static let collapseThreshold = 150.0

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
                    DragGesture(minimumDistance: 0, coordinateSpace: .global)
                        .onChanged { value in
                            if startWidth == nil {
                                // Press: a folded pane reopens straight away and ignores the rest of the drag.
                                startWidth = width
                                isDragFinished = isCollapsed
                                if isCollapsed { isCollapsed = false; return }
                            }
                            guard !isDragFinished, let base = startWidth else { return }
                            let raw = base - value.translation.width
                            if raw < Self.collapseThreshold {
                                isCollapsed = true
                                isDragFinished = true
                                return
                            }
                            width = min(Double(Theme.Metrics.rightPaneMaxWidth), max(Double(Theme.Metrics.rightPaneMinWidth), raw))
                        }
                        .onEnded { _ in startWidth = nil; isDragFinished = false }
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
        ZStack(alignment: .topLeading) {
            sectionPage(model.baseSection)
                // `minWidth: 0`: a page that asks for more than it is offered must not widen the stack (and with it
                // the detail page above) beyond the column.
                .frame(minWidth: 0, maxWidth: .infinity, minHeight: 0, maxHeight: .infinity, alignment: .topLeading)
                .id(model.baseSection)
                .opacity(detail == nil ? 1 : 0)
                .allowsHitTesting(detail == nil)
                .accessibilityHidden(detail != nil)
            if let detail {
                detailPage(detail)
                    .frame(minWidth: 0, maxWidth: .infinity, minHeight: 0, maxHeight: .infinity, alignment: .topLeading)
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
        case .forYou: SituationView()
        }
    }

    @ViewBuilder
    private func detailPage(_ route: Route) -> some View {
        switch route {
        case .album(let key): AlbumDetailView(albumKey: key)
        case .artist(let name): ArtistDetailView(artistName: name)
        case .playlist(let name): PlaylistDetailView(playlistName: name)
        case .situation(let key): SituationDetailView(key: key)
        case .mtpTransfer: MTPTransferView()
        case .mtpBrowser: MTPBrowserView()
        case .normalize: NormalizeView()
        case .cdRip: CDRipView()
        case .section: EmptyView()
        }
    }
}

/// Feedback while files are dragged over the window: the web UI's `#drop-zone.drag-over` rule, a 2px
/// dashed `--highlight-pink` border (it fades in over 0.3s there).
private struct DropOverlay: View {
    @State private var isShown = false

    var body: some View {
        Rectangle()
            .strokeBorder(Theme.highlightPink, style: StrokeStyle(lineWidth: 2, dash: [6, 4]))
            .padding(.top, Theme.Metrics.titleBarHeight)
            .opacity(isShown ? 1 : 0)
            .allowsHitTesting(false)
            .onAppear { withAnimation(.easeOut(duration: 0.3)) { isShown = true } }
            .accessibilityHidden(true)
    }
}

/// Turns the dropped items into file paths.
@MainActor
enum DroppedFiles {
    static func load(from providers: [NSItemProvider], then handle: @escaping @MainActor ([String]) -> Void) {
        Task {
            var paths: [String] = []
            for provider in providers where provider.hasItemConformingToTypeIdentifier(UTType.fileURL.identifier) {
                if let url = await fileURL(from: provider) { paths.append(url.path) }
            }
            handle(paths)
        }
    }

    private static func fileURL(from provider: NSItemProvider) async -> URL? {
        await withCheckedContinuation { continuation in
            provider.loadItem(forTypeIdentifier: UTType.fileURL.identifier, options: nil) { item, _ in
                if let data = item as? Data { continuation.resume(returning: URL(dataRepresentation: data, relativeTo: nil)) }
                else if let url = item as? URL { continuation.resume(returning: url) }
                else { continuation.resume(returning: nil) }
            }
        }
    }
}

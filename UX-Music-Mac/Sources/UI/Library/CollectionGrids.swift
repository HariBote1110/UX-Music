import AppKit
import SwiftUI

/// AppKit owns tooltip presentation without copying help styles through each card's view tree.
struct CollectionToolTip: NSViewRepresentable {
    let text: String

    func makeNSView(context: Context) -> ToolTipView { ToolTipView() }
    func updateNSView(_ view: ToolTipView, context: Context) { view.update(text: text) }

    final class ToolTipView: NSView {
        func update(text: String) {
            let value = text.isEmpty ? nil : text
            if toolTip != value { toolTip = value }
        }

        override func hitTest(_ point: NSPoint) -> NSView? { nil }
    }
}

/// One card of the album / artist / playlist grids (`.album-grid-item` in views.css): `--bg-medium`
/// tile, 8px radius, 16px padding, bold 16px title and a bold grey 14px subtitle.
struct CollectionCard<Artwork: View>: View {
    let title: String
    var subtitle: String?
    let action: () -> Void
    @ViewBuilder let artwork: Artwork

    var body: some View {
        Button(action: action) {
            VStack(alignment: .leading, spacing: 0) {
                artwork.padding(.bottom, 12)
                Text(title.isEmpty ? "不明" : title)
                    .font(.system(size: 16, weight: .bold))
                    .foregroundStyle(Theme.textPrimary)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .frame(maxWidth: .infinity, alignment: .leading)
                if let subtitle {
                    Text(subtitle)
                        .font(.system(size: 14, weight: .bold))
                        .foregroundStyle(Theme.textSecondary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .padding(16)
        }
        .buttonStyle(HoverHighlightStyle(normal: Theme.bgMedium, hovered: Theme.bgLight, cornerRadius: 8))
        .background(CollectionToolTip(text: subtitle.map { "\(title) — \($0)" } ?? title))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(subtitle.map { "\(title)、\($0)" } ?? title)
        .accessibilityAddTraits(.isButton)
    }
}

extension CollectionCard where Artwork == CollectionArtwork {
    init(title: String, subtitle: String? = nil, artworkId: String?, circular: Bool = false,
         artworkPointSize: CGFloat = 220, action: @escaping () -> Void) {
        self.init(title: title, subtitle: subtitle, action: action) {
            CollectionArtwork(artworkId: artworkId, pointSize: artworkPointSize, circular: circular)
        }
    }
}

struct CollectionArtwork: View {
    let artworkId: String?
    let pointSize: CGFloat
    let circular: Bool

    var body: some View {
        if circular {
            ArtworkView(artworkId: artworkId, pointSize: pointSize, shape: .circle)
                .shadow(color: .black.opacity(0.4), radius: 15, y: 4)
        } else {
            ArtworkView(artworkId: artworkId, pointSize: pointSize, shape: .rounded(4))
        }
    }
}

/// Scrollable adaptive grid whose minimum item width follows the 小 / 標準 / 大 setting
/// (`repeat(auto-fill, minmax(var(--grid-item-min), 1fr))`, gap 24px).
struct CollectionGrid<Item: Identifiable, Card: View>: View where Item.ID == String {
    let items: [Item]
    let scrollKey: String
    var heading: String?
    var windowRows = true
    @ViewBuilder let card: (Item, GridDensity) -> Card
    @Environment(AppModel.self) private var model
    @State private var rowMeasurement: CollectionRowMeasurement?

    var body: some View {
        let density = model.settings.values.gridDensity
        GeometryReader { proxy in
            let layout = CollectionGridLayout(width: proxy.size.width, minimum: density.minItemWidth,
                                              padding: Theme.Metrics.contentPadding, spacing: Theme.Metrics.gridSpacing)
            let measuredHeight = rowMeasurement.flatMap { $0.width == layout.cardWidth ? $0.height : nil }
            if windowRows {
                WindowedScrollView(itemIDs: items.map(\.id), page: scrollKey,
                                   rowHeight: measuredHeight ?? layout.cardWidth + 50,
                                   columns: layout.columns, spacing: Theme.Metrics.gridSpacing, overscan: 1,
                                   leadingPadding: Theme.Metrics.contentPadding,
                                   trailingPadding: Theme.Metrics.contentPadding, isLayoutReady: measuredHeight != nil) {
                    if let heading {
                        Text(heading)
                            .font(.system(size: 24, weight: .bold))
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.bottom, 20)
                            .accessibilityAddTraits(.isHeader)
                    }
                } row: { row in
                    HStack(alignment: .top, spacing: Theme.Metrics.gridSpacing) {
                        ForEach(Array(layout.items(in: row, count: items.count)), id: \.self) { index in
                            card(items[index], density).frame(width: layout.cardWidth)
                        }
                        if layout.items(in: row, count: items.count).count < layout.columns { Spacer(minLength: 0) }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .fixedSize(horizontal: false, vertical: true)
                    .background {
                        GeometryReader { geometry in
                            Color.clear.preference(key: CollectionRowHeight.self,
                                                   value: CollectionRowMeasurement(width: layout.cardWidth, height: geometry.size.height))
                        }
                    }
                }
                .onPreferenceChange(CollectionRowHeight.self) { measurement in
                    if let measurement, measurement.height > 0, rowMeasurement != measurement { rowMeasurement = measurement }
                }
            } else {
                // Situation descriptions wrap to different heights; retain their intrinsic layout.
                ScrollView {
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: min(density.minItemWidth, max(1, proxy.size.width - 2 * Theme.Metrics.contentPadding))),
                                                 spacing: Theme.Metrics.gridSpacing, alignment: .top)], spacing: Theme.Metrics.gridSpacing) {
                        ForEach(items) { card($0, density) }
                    }
                    .scrollTargetLayout()
                    .padding(.horizontal, Theme.Metrics.contentPadding)
                    .padding(.bottom, Theme.Metrics.footerHeight)
                }
                .rememberedScrollPosition(scrollKey, itemIDs: items.map(\.id))
            }
        }
    }
}

private struct CollectionRowMeasurement: Equatable {
    let width: CGFloat
    let height: CGFloat
}

private struct CollectionRowHeight: PreferenceKey {
    static let defaultValue: CollectionRowMeasurement? = nil
    static func reduce(value: inout CollectionRowMeasurement?, nextValue: () -> CollectionRowMeasurement?) {
        if let next = nextValue(), value == nil || next.height > value!.height { value = next }
    }
}

extension LibraryAlbum: Identifiable { var id: String { key } }
extension LibraryArtist: Identifiable { var id: String { name } }

struct AlbumsView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let albums = model.library.index.collections.albums.filter { LibrarySearch.matches([$0.title, $0.artist], query: model.searchText) }
        VStack(spacing: 0) {
            ViewHeader(title: "アルバム") { GridDensityPicker() }
            if model.library.phase != .loaded {
                LibraryStatusView(phase: model.library.phase)
            } else if albums.isEmpty {
                EmptyStateView(title: model.searchText.isEmpty ? "アルバムがありません" : "一致するアルバムはありません")
            } else {
                CollectionGrid(items: albums, scrollKey: "albums") { album, _ in
                    CollectionCard(title: album.title, subtitle: album.artist, artworkId: model.library.index.artworkID(forAlbum: album)) {
                        model.open(.album(key: album.key))
                    }
                    .contextMenu { AlbumContextMenu(album: album) }
                }
            }
        }
    }
}

/// `grid-renderer.ts` album menu: プレイリストに追加 ▸ / 曲順を編集... / アルバム情報を編集... / 既定のシャッフル ▸ / アートワークを変更...,
/// plus デバイスへ転送 while an MTP device is connected.
private struct AlbumContextMenu: View {
    let album: LibraryAlbum
    @Environment(AppModel.self) private var model

    var body: some View {
        let playlists = model.library.index.playlists
        if model.mtp.isConnected {
            Button("デバイスへ転送") { model.transferToDevice(model.albumSongs(album)) }
            Divider()
        }
        Menu("プレイリストに追加") {
            if playlists.isEmpty {
                Button("（追加可能なプレイリスト無し）") {}.disabled(true)
            } else {
                ForEach(playlists) { playlist in
                    Button(playlist.name) { model.addAlbum(album, to: playlist) }
                }
            }
        }
        Divider()
        Button("曲順を編集...") { model.openAlbumOrderEditor(album) }
        if !MetadataEditTargets.editable(model.albumSongs(album)).isEmpty {
            Button("アルバム情報を編集...") { model.openMetadataEditor(album: album) }
        }
        Menu("既定のシャッフル") { ShufflePreferencePicker(ref: CollectionRef(kind: .album, key: album.key)) }
        Button("アートワークを変更...") { model.changeArtwork(of: album) }
    }
}

struct ArtistsView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let artists = model.library.index.collections.artists.filter { LibrarySearch.matches([$0.name], query: model.searchText) }
        VStack(spacing: 0) {
            ViewHeader(title: "アーティスト") { GridDensityPicker() }
            if model.library.phase != .loaded {
                LibraryStatusView(phase: model.library.phase)
            } else if artists.isEmpty {
                EmptyStateView(title: model.searchText.isEmpty ? "アーティストがいません" : "一致するアーティストはいません")
            } else {
                CollectionGrid(items: artists, scrollKey: "artists") { artist, _ in
                    CollectionCard(title: artist.name, artworkId: model.library.index.artworkID(forArtist: artist), circular: true) {
                        model.open(.artist(name: artist.name))
                    }
                }
            }
        }
    }
}

struct PlaylistsView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let index = model.library.index
        let playlists = index.playlists.filter { LibrarySearch.matches([$0.name], query: model.searchText) }
        VStack(spacing: 0) {
            ViewHeader(title: "プレイリスト") {
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 12) {
                        CreatePlaylistButton()
                        GridDensityPicker()
                    }
                    VStack(alignment: .leading, spacing: 8) {
                        CreatePlaylistButton()
                        GridDensityPicker()
                    }
                }
            }
            if model.library.phase != .loaded {
                LibraryStatusView(phase: model.library.phase)
            } else if playlists.isEmpty {
                EmptyStateView(title: model.searchText.isEmpty ? "プレイリストはまだありません。「+ 新規作成」から作成できます。" : "一致するプレイリストはありません")
            } else {
                CollectionGrid(items: playlists, scrollKey: "playlists") { playlist, _ in
                    CollectionCard(title: playlist.name) {
                        model.open(.playlist(id: playlist.id))
                    } artwork: {
                        PlaylistArtworkView(layout: PlaylistCollage.layout(for: index.songs(for: playlist.songIds)))
                    }
                    .contextMenu {
                        Button("名前を変更") { model.promptRenamePlaylist(playlist) }
                        Menu("既定のシャッフル") { ShufflePreferencePicker(ref: CollectionRef(kind: .playlist, key: playlist.id)) }
                        Button("削除") { model.promptDeletePlaylist(playlist) }
                    }
                }
            }
        }
    }
}

/// `#create-playlist-btn-main` (`.header-button`): `#333` pill, bold 14px, `#444` on hover.
private struct CreatePlaylistButton: View {
    @Environment(AppModel.self) private var model
    @State private var isHovered = false

    var body: some View {
        Button { model.promptCreatePlaylist() } label: {
            Text("+ 新規作成")
                .font(.system(size: 14, weight: .bold))
                .foregroundStyle(Theme.textPrimary)
                .lineLimit(1)
                .fixedSize()
                .padding(.horizontal, 16).padding(.vertical, 8)
                .readableGlass(in: Capsule(), interactive: true, fallback: Color(hex: isHovered ? 0x444444 : 0x333333))
                .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
        .accessibilityLabel("プレイリストを新規作成")
    }
}

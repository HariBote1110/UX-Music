import SwiftUI

/// One card of the album / artist / playlist grids (`.album-grid-item` in views.css).
struct CollectionCard: View {
    let title: String
    var subtitle: String?
    let artworkId: String?
    var circular = false
    var artworkPointSize: CGFloat = 220
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            VStack(alignment: circular ? .center : .leading, spacing: 0) {
                ArtworkView(artworkId: artworkId, pointSize: artworkPointSize, shape: circular ? .circle : .rounded(4))
                    .shadow(color: circular ? .black.opacity(0.4) : .clear, radius: 15, y: 4)
                    .padding(.bottom, 12)
                Text(title.isEmpty ? "不明" : title)
                    .font(.system(size: 14, weight: .bold))
                    .foregroundStyle(Theme.textPrimary)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .frame(maxWidth: .infinity, alignment: circular ? .center : .leading)
                if let subtitle {
                    Text(subtitle)
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundStyle(Theme.textSecondary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .frame(maxWidth: .infinity, alignment: circular ? .center : .leading)
                        .padding(.top, 2)
                }
            }
            .padding(16)
        }
        .buttonStyle(HoverHighlightStyle(normal: Theme.bgMedium, hovered: Theme.bgLight, cornerRadius: 8))
        .help(subtitle.map { "\(title) — \($0)" } ?? title)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(subtitle.map { "\(title)、\($0)" } ?? title)
        .accessibilityAddTraits(.isButton)
    }
}

/// Scrollable adaptive grid whose minimum item width follows the 小 / 標準 / 大 setting.
struct CollectionGrid<Item: Identifiable, Card: View>: View {
    let items: [Item]
    @ViewBuilder let card: (Item, GridDensity) -> Card
    @AppStorage("gridDensity") private var storedDensity = GridDensity.standard.rawValue

    var body: some View {
        let density = GridDensity(storedValue: storedDensity)
        ScrollView {
            LazyVGrid(columns: [GridItem(.adaptive(minimum: density.minItemWidth), spacing: Theme.Metrics.gridSpacing, alignment: .top)],
                      spacing: Theme.Metrics.gridSpacing) {
                ForEach(items) { card($0, density) }
            }
            .padding(.horizontal, Theme.Metrics.contentPadding)
            .padding(.bottom, Theme.Metrics.contentPadding)
        }
    }
}

extension LibraryAlbum: Identifiable { var id: String { key } }
extension LibraryArtist: Identifiable { var id: String { name } }
extension PlaylistSummary: Identifiable { var id: String { name } }

struct AlbumsView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let albums = model.library.index.collections.albums.filter { LibrarySearch.matches([$0.title, $0.artist], query: model.searchText) }
        VStack(spacing: 0) {
            ViewHeader(title: "アルバム") { GridDensityPicker() }
            if model.library.phase != .loaded {
                LibraryStatusView(phase: model.library.phase)
            } else if albums.isEmpty {
                EmptyStateView(systemImage: "square.stack", title: model.searchText.isEmpty ? "アルバムがありません" : "一致するアルバムはありません")
            } else {
                CollectionGrid(items: albums) { album, density in
                    CollectionCard(title: album.title, subtitle: album.artist, artworkId: album.artworkId,
                                   artworkPointSize: density.minItemWidth * 1.4) {
                        model.open(.album(key: album.key))
                    }
                }
            }
        }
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
                EmptyStateView(systemImage: "music.mic", title: model.searchText.isEmpty ? "アーティストがいません" : "一致するアーティストはいません")
            } else {
                CollectionGrid(items: artists) { artist, density in
                    CollectionCard(title: artist.name, artworkId: artist.artworkId, circular: true,
                                   artworkPointSize: density.minItemWidth * 1.4) {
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
            ViewHeader(title: "プレイリスト") { GridDensityPicker() }
            if model.library.phase != .loaded {
                LibraryStatusView(phase: model.library.phase)
            } else if playlists.isEmpty {
                EmptyStateView(systemImage: "music.note.list", title: model.searchText.isEmpty ? "プレイリストがありません" : "一致するプレイリストはありません")
            } else {
                CollectionGrid(items: playlists) { playlist, density in
                    CollectionCard(title: playlist.name, subtitle: "\(playlist.songIds.count)曲",
                                   artworkId: index.artworkId(for: playlist),
                                   artworkPointSize: density.minItemWidth * 1.4) {
                        model.open(.playlist(name: playlist.name))
                    }
                }
            }
        }
    }
}

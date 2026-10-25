import SwiftUI

/// Shared frame of the album / artist / playlist pages: back button, header, then content.
private struct DetailPage<Header: View, Content: View>: View {
    @ViewBuilder let header: Header
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            DetailBackButton()
                .padding(.top, Theme.Metrics.contentPadding)
                .padding(.bottom, 16)
                .padding(.horizontal, Theme.Metrics.contentPadding)
            header
            content
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }
}

private struct MissingDetailView: View {
    let title: String

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            DetailBackButton().padding(Theme.Metrics.contentPadding)
            EmptyStateView(title: title)
        }
    }
}

struct AlbumDetailView: View {
    let albumKey: String
    @Environment(AppModel.self) private var model

    var body: some View {
        if let album = model.library.index.album(forKey: albumKey) {
            let songs = TrackListOrdering.ordered(model.library.index.songs(for: album.songIds)) { _ in album.key }
            let ids = songs.map(\.id)
            DetailPage {
                CollectionDetailHeader(title: album.title, lines: [album.artist, CollectionSummary.text(for: songs)],
                                       onPlay: { model.player.play(songIDs: ids, startIndex: 0, kind: "album", key: album.key) },
                                       shuffleRef: CollectionRef(kind: .album, key: album.key)) {
                    ArtworkView(artworkId: album.artworkId, pointSize: 200, shape: .rounded(8))
                }
            } content: {
                SongList(songs: songs, kind: "album", key: album.key).padding(.horizontal, Theme.Metrics.contentPadding)
            }
        } else {
            MissingDetailView(title: "アルバムが見つかりません")
        }
    }
}

/// As in the web UI, an artist page is the header and the artist's albums (no song list, no play
/// buttons); songs are played from the albums.
struct ArtistDetailView: View {
    let artistName: String
    @Environment(AppModel.self) private var model

    var body: some View {
        let index = model.library.index
        if let artist = index.artist(named: artistName) {
            let songs = index.songs(for: artist.songIds)
            let albums = index.albums(for: artist)
            let density = model.settings.values.gridDensity
            DetailPage {
                CollectionDetailHeader(title: artist.name, lines: ["\(albums.count)枚のアルバム, \(songs.count)曲"]) {
                    ArtworkView(artworkId: artist.artworkId, pointSize: 200, shape: .circle)
                }
            } content: {
                GeometryReader { proxy in
                ScrollView {
                    VStack(alignment: .leading, spacing: 0) {
                        Text("アルバム")
                            .font(.system(size: 24, weight: .bold))
                            .padding(.bottom, 20)
                            .accessibilityAddTraits(.isHeader)
                        if albums.isEmpty {
                            EmptyStateView(title: "このアーティストのアルバムは見つかりません")
                        } else {
                            LazyVGrid(columns: [GridItem(.adaptive(minimum: max(1, min(density.minItemWidth, proxy.size.width - 2 * Theme.Metrics.contentPadding))), spacing: Theme.Metrics.gridSpacing, alignment: .top)],
                                      spacing: Theme.Metrics.gridSpacing) {
                                ForEach(albums) { album in
                                    CollectionCard(title: album.title, subtitle: album.artist, artworkId: album.artworkId,
                                                   artworkPointSize: density.minItemWidth * 1.4) {
                                        model.open(.album(key: album.key))
                                    }
                                }
                            }
                            .scrollTargetLayout()
                        }
                    }
                    .padding(.horizontal, Theme.Metrics.contentPadding)
                    .padding(.bottom, Theme.Metrics.footerHeight)
                }
                .rememberedScrollPosition(ScrollAnchorStore.page(kind: "artist", key: artistName), itemIDs: albums.map(\.id))
                }
            }
        } else {
            MissingDetailView(title: "アーティストが見つかりません")
        }
    }
}

struct PlaylistDetailView: View {
    let playlistName: String
    @Environment(AppModel.self) private var model

    var body: some View {
        let index = model.library.index
        if let playlist = index.playlist(named: playlistName) {
            let songs = index.songs(for: playlist.songIds)
            let ids = songs.map(\.id)
            let missing = playlist.pathsNotInLibrary?.count ?? 0
            DetailPage {
                CollectionDetailHeader(title: playlist.name,
                                       lines: [CollectionSummary.text(for: songs) + (missing > 0 ? " · ライブラリにない曲 \(missing)件" : "")],
                                       onPlay: { model.player.play(songIDs: ids, startIndex: 0, kind: "playlist", key: playlist.name) },
                                       shuffleRef: CollectionRef(kind: .playlist, key: playlist.name)) {
                    PlaylistArtworkView(layout: PlaylistCollage.layout(for: songs), pointSize: 200, cornerRadius: 8)
                }
            } content: {
                if songs.isEmpty {
                    EmptyStateView(title: "このプレイリストに曲はありません")
                } else {
                    SongList(songs: songs, kind: "playlist", key: playlist.name).padding(.horizontal, Theme.Metrics.contentPadding)
                }
            }
        } else {
            MissingDetailView(title: "プレイリストが見つかりません")
        }
    }
}

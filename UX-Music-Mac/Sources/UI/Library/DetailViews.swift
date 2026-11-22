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
            let generation = model.library.generation
            let songs = model.library.albumSongs(album)
            let ids = songs.map(\.id)
            DetailPage {
                CollectionDetailHeader(title: album.title, lines: [album.artist, CollectionSummary.text(for: songs)],
                                       onPlay: { model.player.play(songIDs: ids, startIndex: 0, collection: CollectionRef(kind: .album, key: album.key)) },
                                       shuffleRef: CollectionRef(kind: .album, key: album.key)) {
                    ArtworkView(artworkId: model.library.index.artworkID(forAlbum: album), pointSize: 200, shape: .rounded(8))
                }
            } content: {
                SongList(songs: songs, kind: "album", key: album.key).padding(.horizontal, Theme.Metrics.contentPadding)
            }
            .task(id: generation) { await model.library.loadAlbumOrder(album) }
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
            DetailPage {
                CollectionDetailHeader(title: artist.name, lines: ["\(albums.count)枚のアルバム, \(songs.count)曲"]) {
                    ArtworkView(artworkId: index.artworkID(forArtist: artist), pointSize: 200, shape: .circle)
                }
            } content: {
                if albums.isEmpty {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 0) {
                            Text("アルバム")
                                .font(.system(size: 24, weight: .bold))
                                .padding(.bottom, 20)
                                .accessibilityAddTraits(.isHeader)
                            EmptyStateView(title: "このアーティストのアルバムは見つかりません")
                        }
                        .padding(.horizontal, Theme.Metrics.contentPadding)
                        .padding(.bottom, Theme.Metrics.footerHeight)
                    }
                } else {
                    CollectionGrid(items: albums, scrollKey: ScrollAnchorStore.page(kind: "artist", key: artistName),
                                   heading: "アルバム") { album, _ in
                        CollectionCard(title: album.title, subtitle: album.artist, artworkId: index.artworkID(forAlbum: album)) {
                            model.open(.album(key: album.key))
                        }
                    }
                }
            }
        } else {
            MissingDetailView(title: "アーティストが見つかりません")
        }
    }
}

struct PlaylistDetailView: View {
    let playlistID: String
    @Environment(AppModel.self) private var model

    var body: some View {
        let index = model.library.index
        if let playlist = index.playlist(id: playlistID) {
            let songs = index.songs(for: playlist.songIds)
            let ids = songs.map(\.id)
            let missing = playlist.pathsNotInLibrary?.count ?? 0
            DetailPage {
                CollectionDetailHeader(title: playlist.name,
                                       lines: [CollectionSummary.text(for: songs) + (missing > 0 ? " · ライブラリにない曲 \(missing)件" : "")],
                                       onPlay: { model.player.play(songIDs: ids, startIndex: 0, collection: CollectionRef(kind: .playlist, key: playlist.id)) },
                                       shuffleRef: CollectionRef(kind: .playlist, key: playlist.id)) {
                    PlaylistArtworkView(layout: PlaylistCollage.layout(for: songs), pointSize: 200, cornerRadius: 8)
                }
            } content: {
                if songs.isEmpty {
                    EmptyStateView(title: "このプレイリストに曲はありません")
                } else {
                    SongList(songs: songs, kind: "playlist", key: playlist.id).padding(.horizontal, Theme.Metrics.contentPadding)
                }
            }
        } else {
            MissingDetailView(title: "プレイリストが見つかりません")
        }
    }
}

import SwiftUI

/// Shared frame of the album / artist / playlist pages: back button, header, then content.
private struct DetailPage<Header: View, Content: View>: View {
    @ViewBuilder let header: Header
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            DetailBackButton()
                .padding(.top, 24)
                .padding(.bottom, 12)
                .padding(.horizontal, Theme.Metrics.contentPadding)
            header
                .padding(.horizontal, Theme.Metrics.contentPadding)
                .padding(.bottom, 20)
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
            EmptyStateView(systemImage: "questionmark.square.dashed", title: title)
        }
    }
}

struct AlbumDetailView: View {
    let albumKey: String
    @Environment(AppModel.self) private var model

    var body: some View {
        if let album = model.library.index.album(forKey: albumKey) {
            let songs = model.library.index.songs(for: album.songIds)
            let ids = songs.map(\.id)
            DetailPage {
                CollectionDetailHeader(kindLabel: "アルバム", title: album.title, subtitle: album.artist,
                                       meta: CollectionMeta.summary(for: songs), artworkId: album.artworkId,
                                       onPlay: { model.player.play(songIDs: ids, startIndex: 0, kind: "album", key: album.key) },
                                       onShuffle: { model.player.shufflePlay(songIDs: ids, kind: "album", key: album.key) })
            } content: {
                SongTable(songs: songs, kind: "album", key: album.key).padding(.horizontal, 8)
            }
        } else {
            MissingDetailView(title: "アルバムが見つかりません")
        }
    }
}

struct ArtistDetailView: View {
    let artistName: String
    @Environment(AppModel.self) private var model

    var body: some View {
        let index = model.library.index
        if let artist = index.artist(named: artistName) {
            let songs = index.songs(for: artist.songIds)
            let albums = index.albums(for: artist)
            let ids = songs.map(\.id)
            DetailPage {
                CollectionDetailHeader(kindLabel: "アーティスト", title: artist.name,
                                       meta: "\(albums.count)枚のアルバム · \(CollectionMeta.summary(for: songs))",
                                       artworkId: artist.artworkId, circular: true,
                                       onPlay: { model.player.play(songIDs: ids, startIndex: 0) },
                                       onShuffle: { model.player.shufflePlay(songIDs: ids, kind: "", key: "") })
            } content: {
                VStack(alignment: .leading, spacing: 8) {
                    if !albums.isEmpty {
                        sectionTitle("アルバム")
                        ScrollView(.horizontal) {
                            LazyHStack(spacing: 16) {
                                ForEach(albums) { album in
                                    CollectionCard(title: album.title, subtitle: album.artist, artworkId: album.artworkId, artworkPointSize: 140) {
                                        model.open(.album(key: album.key))
                                    }
                                    .frame(width: 150)
                                }
                            }
                            .padding(.horizontal, Theme.Metrics.contentPadding)
                        }
                        .scrollIndicators(.visible)
                        .frame(height: 226)
                    }
                    sectionTitle("曲")
                    SongTable(songs: songs).padding(.horizontal, 8)
                }
            }
        } else {
            MissingDetailView(title: "アーティストが見つかりません")
        }
    }

    private func sectionTitle(_ title: String) -> some View {
        Text(title)
            .font(.system(size: 18, weight: .bold))
            .padding(.horizontal, Theme.Metrics.contentPadding)
            .accessibilityAddTraits(.isHeader)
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
                CollectionDetailHeader(kindLabel: "プレイリスト", title: playlist.name,
                                       meta: CollectionMeta.summary(for: songs) + (missing > 0 ? " · ライブラリにない曲 \(missing)件" : ""),
                                       artworkId: index.artworkId(for: playlist),
                                       onPlay: { model.player.play(songIDs: ids, startIndex: 0, kind: "playlist", key: playlist.name) },
                                       onShuffle: { model.player.shufflePlay(songIDs: ids, kind: "playlist", key: playlist.name) })
            } content: {
                if songs.isEmpty {
                    EmptyStateView(systemImage: "music.note.list", title: "このプレイリストに曲はありません")
                } else {
                    SongTable(songs: songs, kind: "playlist", key: playlist.name).padding(.horizontal, 8)
                }
            }
        } else {
            MissingDetailView(title: "プレイリストが見つかりません")
        }
    }
}

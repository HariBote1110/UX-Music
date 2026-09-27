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
                                       meta: CollectionSummary.text(for: songs), artworkId: album.artworkId,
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

/// Artist pages scroll as one column (header, album strip, songs) so the song list keeps its room
/// even in a short window; the song rows are lightweight rows rather than a second `Table`.
struct ArtistDetailView: View {
    let artistName: String
    @Environment(AppModel.self) private var model

    var body: some View {
        let index = model.library.index
        if let artist = index.artist(named: artistName) {
            let songs = index.songs(for: artist.songIds)
            let albums = index.albums(for: artist)
            let ids = songs.map(\.id)
            ScrollView {
                VStack(alignment: .leading, spacing: 0) {
                    DetailBackButton()
                        .padding(.top, 24)
                        .padding(.bottom, 12)
                    CollectionDetailHeader(kindLabel: "アーティスト", title: artist.name,
                                           meta: "\(albums.count)枚のアルバム · \(CollectionSummary.text(for: songs))",
                                           artworkId: artist.artworkId, circular: true,
                                           onPlay: { model.player.play(songIDs: ids, startIndex: 0) },
                                           onShuffle: { model.player.shufflePlay(songIDs: ids, kind: "", key: "") })
                        .padding(.bottom, 28)
                    if !albums.isEmpty {
                        sectionTitle("アルバム")
                        ScrollView(.horizontal) {
                            LazyHStack(alignment: .top, spacing: 16) {
                                ForEach(albums) { album in
                                    CollectionCard(title: album.title, subtitle: album.artist, artworkId: album.artworkId, artworkPointSize: 140) {
                                        model.open(.album(key: album.key))
                                    }
                                    .frame(width: 150)
                                }
                            }
                            .padding(.bottom, 8)
                        }
                        .padding(.bottom, 24)
                    }
                    sectionTitle("曲")
                    LazyVStack(spacing: 0) {
                        ForEach(Array(songs.enumerated()), id: \.element.id) { offset, song in
                            SongListRow(number: offset + 1, song: song, isCurrent: song.id == model.player.currentItem?.id) {
                                model.player.play(songIDs: ids, startIndex: offset)
                            }
                        }
                    }
                }
                .padding(.horizontal, Theme.Metrics.contentPadding)
                .padding(.bottom, Theme.Metrics.contentPadding)
            }
        } else {
            MissingDetailView(title: "アーティストが見つかりません")
        }
    }

    private func sectionTitle(_ title: String) -> some View {
        Text(title)
            .font(.system(size: 18, weight: .bold))
            .padding(.bottom, 12)
            .accessibilityAddTraits(.isHeader)
    }
}

/// A song row for scrolling pages: double-click (or the accessibility action) plays from it.
private struct SongListRow: View {
    let number: Int
    let song: Song
    let isCurrent: Bool
    let play: () -> Void
    @State private var isHovered = false

    var body: some View {
        HStack(spacing: 12) {
            Text("\(number)")
                .font(.system(size: 12).monospacedDigit())
                .foregroundStyle(Theme.textMuted)
                .frame(width: 28, alignment: .trailing)
            ArtworkView(artworkId: song.artworkId, pointSize: 36).frame(width: 36, height: 36)
            Text(song.title ?? "不明なタイトル")
                .font(.system(size: 13, weight: .medium))
                .foregroundStyle(isCurrent ? Theme.highlightPink : Theme.textPrimary)
                .lineLimit(1).truncationMode(.tail)
                .frame(maxWidth: .infinity, alignment: .leading)
            Text(song.album ?? "")
                .font(.system(size: 13))
                .foregroundStyle(Theme.textSecondary)
                .lineLimit(1).truncationMode(.tail)
                .frame(maxWidth: .infinity, alignment: .leading)
            Text(TimeFormat.string(song.duration ?? 0))
                .font(.system(size: 12).monospacedDigit())
                .foregroundStyle(Theme.textMuted)
                .frame(width: 48, alignment: .trailing)
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 4)
        .background(RoundedRectangle(cornerRadius: 6).fill(isCurrent ? Theme.currentRowBackground : (isHovered ? Theme.bgMedium : .clear)))
        .contentShape(Rectangle())
        .onHover { isHovered = $0 }
        .onTapGesture(count: 2, perform: play)
        .contextMenu { Button("再生", action: play) }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isButton)
        .accessibilityAction(named: "再生", play)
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
                                       meta: CollectionSummary.text(for: songs) + (missing > 0 ? " · ライブラリにない曲 \(missing)件" : ""),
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

import SwiftUI

/// For You (`renderSituationView`): a grid of generated playlist cards, or the empty-state card.
struct SituationView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        VStack(spacing: 0) {
            ViewHeader(title: "For You")
            let cards = model.situation.playlists
            if model.library.phase != .loaded || !model.situation.isLoaded {
                LibraryStatusView(phase: model.library.phase)
            } else if cards.isEmpty {
                ScrollView { SituationEmptyCard().padding(.horizontal, Theme.Metrics.contentPadding) }
            } else {
                CollectionGrid(items: cards, scrollKey: "forYou", windowRows: false) { card, _ in
                    SituationCard(playlist: card)
                }
            }
        }
        .task(id: model.library.phase == .loaded) {
            if model.library.phase == .loaded { await model.situation.reload() }
        }
    }
}

/// `.playlist-grid-item` with a `.playlist-description` under the title (two lines at most).
private struct SituationCard: View {
    let playlist: SituationPlaylist
    @Environment(AppModel.self) private var model

    var body: some View {
        let songs = model.library.index.songs(for: playlist.songIDs)
        Button { model.open(.situation(key: playlist.key)) } label: {
            VStack(alignment: .leading, spacing: 0) {
                PlaylistArtworkView(layout: PlaylistCollage.layout(for: songs))
                    .padding(.bottom, 12)
                Text(playlist.title.isEmpty ? "不明" : playlist.title)
                    .font(.system(size: 16, weight: .bold))
                    .foregroundStyle(Theme.textPrimary)
                    .lineLimit(1).truncationMode(.tail)
                    .frame(maxWidth: .infinity, alignment: .leading)
                if let description = playlist.description {
                    Text(description)
                        .font(.system(size: 12))
                        .foregroundStyle(Theme.textSecondary)
                        .lineLimit(2).truncationMode(.tail)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.top, 4)
                }
            }
            .padding(16)
        }
        .buttonStyle(HoverHighlightStyle(normal: Theme.bgMedium, hovered: Theme.bgLight, cornerRadius: 8))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel([playlist.title, playlist.description].compactMap { $0 }.joined(separator: "、"))
        .accessibilityAddTraits(.isButton)
    }
}

/// `.situation-empty-card`: shown while Go has nothing to recommend yet.
private struct SituationEmptyCard: View {
    var body: some View {
        VStack(spacing: 8) {
            Text("まだおすすめできる曲がありません")
                .font(.system(size: 16, weight: .bold))
                .foregroundStyle(Theme.textPrimary)
            Text("ライブラリに曲が増えたり、実際に曲を再生していくと、「最近追加した曲」や「よく聴く曲」などのおすすめプレイリストがここに表示されます。")
                .font(.system(size: 16))
                .lineSpacing(6)
                .foregroundStyle(Theme.textSecondary)
                .multilineTextAlignment(.center)
                .frame(maxWidth: 40 * 9)
        }
        .padding(.horizontal, 24).padding(.vertical, 48)
        .frame(maxWidth: .infinity)
        .background(RoundedRectangle(cornerRadius: 8).fill(Theme.bgMedium))
        .accessibilityElement(children: .combine)
    }
}

/// A card's page: the same header and list as a playlist's, with 「▶ すべて再生」. The web passes the
/// card's name as a playlist key; there is no shuffle button because the name is not a playlist.
struct SituationDetailView: View {
    let key: String
    @Environment(AppModel.self) private var model

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            DetailBackButton()
                .padding(.top, Theme.Metrics.contentPadding)
                .padding(.bottom, 16)
                .padding(.horizontal, Theme.Metrics.contentPadding)
            if let playlist = model.situation.playlist(forKey: key) {
                let songs = model.library.index.songs(for: playlist.songIDs)
                let ids = songs.map(\.id)
                let card = PlaybackCollection(kind: .recommendation, id: playlist.key, revision: playlist.revision)
                CollectionDetailHeader(title: playlist.title, lines: [CollectionSummary.text(for: songs)],
                                       onPlay: { model.player.play(songIDs: ids, startIndex: 0, recommendation: card) }) {
                    PlaylistArtworkView(layout: PlaylistCollage.layout(for: songs), pointSize: 200, cornerRadius: 8)
                }
                if songs.isEmpty {
                    EmptyStateView(title: "このプレイリストに曲はありません")
                } else {
                    SongList(songs: songs, kind: "situation", key: playlist.title,
                             scrollKey: ScrollAnchorStore.page(kind: "situation", key: key),
                             recommendation: PlaybackCollection(kind: .recommendation, id: playlist.key, revision: playlist.revision))
                        .padding(.horizontal, Theme.Metrics.contentPadding)
                }
            } else {
                EmptyStateView(title: "プレイリストが見つかりません")
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }
}

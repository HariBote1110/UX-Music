import SwiftUI

struct SongsView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let index = model.library.index
        let all = index.songs
        let query = model.searchText.trimmingCharacters(in: .whitespacesAndNewlines)
        let ordered = TrackListOrdering.ordered(all) { index.albumKey(forSongID: $0.id) }
        let songs = LibrarySearch.filter(ordered, query: query)
        VStack(spacing: 0) {
            ViewHeader(title: "曲")
            if model.library.phase != .loaded {
                LibraryStatusView(phase: model.library.phase)
            } else if all.isEmpty {
                EmptyStateView(title: "曲がありません",
                               message: "「+ ライブラリを管理」から音楽フォルダを選ぶと、ここに曲が並びます。")
            } else if songs.isEmpty {
                EmptyStateView(title: "「\(query)」に一致する曲はありません")
            } else {
                SongList(songs: songs)
                    .padding(.horizontal, Theme.Metrics.contentPadding)
            }
        }
    }
}

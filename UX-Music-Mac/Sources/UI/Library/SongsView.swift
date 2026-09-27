import SwiftUI

struct SongsView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let all = model.library.index.songs
        let query = model.searchText.trimmingCharacters(in: .whitespacesAndNewlines)
        let songs = LibrarySearch.filter(all, query: query)
        VStack(spacing: 0) {
            ViewHeader(title: "曲", subtitle: model.library.phase == .loaded && !all.isEmpty ? "\(songs.count)曲" : nil)
            if model.library.phase != .loaded {
                LibraryStatusView(phase: model.library.phase)
            } else if all.isEmpty {
                EmptyStateView(systemImage: "music.note.list", title: "曲がありません",
                               message: "「+ ライブラリを管理」から音楽フォルダを選ぶと、ここに曲が並びます。")
            } else if songs.isEmpty {
                EmptyStateView(systemImage: "magnifyingglass", title: "「\(query)」に一致する曲はありません")
            } else {
                SongTable(songs: songs)
                    .padding(.horizontal, 8)
            }
        }
    }
}

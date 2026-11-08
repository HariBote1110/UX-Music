import Foundation

/// Body of `AddSongsToPlaylist`: Go reads every field of every song, so none may be missing.
struct PlaylistAddPayload: Encodable, Equatable {
    struct Item: Encodable, Equatable {
        let path: String
        let duration: Double
        let artist: String
        let title: String
    }

    let playlistName: String
    let songs: [Item]

    init(playlistName: String, songs: [Song]) {
        self.playlistName = playlistName
        self.songs = songs.compactMap { song in
            guard let path = song.path, !path.isEmpty else { return nil }
            return Item(path: path, duration: song.duration ?? 0, artist: song.artist ?? "", title: song.title ?? "")
        }
    }

    var isEmpty: Bool { songs.isEmpty }
}

/// Body of `AddAlbumToPlaylist`: Go looks the songs up by path.
struct AlbumAddPayload: Encodable, Equatable {
    let playlistName: String
    let songPaths: [String]

    init(playlistName: String, songs: [Song]) {
        self.playlistName = playlistName
        songPaths = SongActionTargets.paths(of: songs)
    }
}

/// The toast texts of `addSongsToPlaylistFromMenu` and of the album menu (`grid-renderer.ts`).
enum PlaylistAddMessage {
    static let nothingToAdd = "プレイリストへ追加できる曲がありません。"
    static let albumFailure = "プレイリストへの追加に失敗しました。"
    private static let allExist = "すべての曲が既にプレイリストに存在します。"

    static func songs(added: Int, playlist: String) -> String {
        added > 0 ? "\(added)曲をプレイリスト「\(playlist)」に追加しました。" : allExist
    }

    static func failure(detail: String) -> String { "プレイリストへの追加に失敗しました: \(detail)" }

    static func album(title: String, added: Int, playlist: String) -> String {
        added > 0 ? "「\(title)」の \(added) 曲をプレイリスト「\(playlist)」に追加しました。" : allExist
    }
}

/// What the playlist modals accept (`grid-renderer.ts` `onOk`).
enum PlaylistNaming {
    /// Creation needs some input and passes it on untouched.
    static func newName(from input: String) -> String? { input.isEmpty ? nil : input }

    /// Renaming ignores a blank or unchanged name; the entered text is passed on untouched.
    static func renamedName(old: String, input: String) -> String? {
        input.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || input == old ? nil : input
    }

    static func deleteMessage(name: String) -> String { "プレイリスト「\(name)」を削除しますか？\nこの操作は元に戻せません。" }
}

/// ⌘V (`init-listeners.ts`): copied songs go into the playlist page that is open.
enum SongPaste {
    /// The id of the open playlist, when the route is one.
    static func targetPlaylist(copied: [String], route: Route) -> String? {
        guard !copied.isEmpty, case .playlist(let id) = route else { return nil }
        return id
    }
}

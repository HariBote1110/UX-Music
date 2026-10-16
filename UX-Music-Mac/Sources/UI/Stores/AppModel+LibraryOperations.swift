import Foundation

/// The library operations of the web UI (playlists, deleting songs, album order and artwork, default
/// shuffle, importing dropped files). Each one is a call into Go; the lists refresh from the events
/// Go emits afterwards (`playlists-updated`, `songs-deleted`, `album-order-saved`, `artwork-changed`).
extension AppModel {
    private var client: CoreClient { CoreClient() }

    private func fail(_ prefix: String, _ error: Error) {
        guard !(error is CancellationError) else { return }
        toasts.show("\(prefix): \(error.localizedDescription)", duration: 4)
    }

    // MARK: - Playlists

    func promptCreatePlaylist() {
        modals.present(InputModalRequest(title: "新規プレイリスト", placeholder: "プレイリスト名") { [self] input in
            guard let name = PlaylistNaming.newName(from: input) else { return }
            Task { do { try await client.createPlaylist(name) } catch { fail("プレイリストを作成できませんでした", error) } }
        })
    }

    func promptRenamePlaylist(_ playlist: PlaylistSummary) {
        modals.present(InputModalRequest(title: "プレイリスト名を変更", placeholder: "新しい名前") { [self] input in
            guard let newName = PlaylistNaming.renamedName(old: playlist.name, input: input) else { return }
            Task {
                do {
                    try await client.renamePlaylist(from: playlist.name, to: newName)
                    if case .playlist(let open) = route, open == playlist.name { replaceRoute(.playlist(name: newName)) }
                } catch { fail("名前を変更できませんでした", error) }
            }
        })
    }

    func promptDeletePlaylist(_ playlist: PlaylistSummary) {
        modals.present(InputModalRequest(title: "プレイリストを削除", message: PlaylistNaming.deleteMessage(name: playlist.name),
                                         requiresInput: false, okText: "削除") { [self] _ in
            Task { do { try await client.deletePlaylist(playlist.name) } catch { fail("プレイリストを削除できませんでした", error) } }
        })
    }

    func addSongs(_ songs: [Song], toPlaylist name: String) {
        let payload = PlaylistAddPayload(playlistName: name, songs: songs)
        guard !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, !payload.isEmpty else {
            toasts.show(PlaylistAddMessage.nothingToAdd, duration: 3)
            return
        }
        Task {
            do {
                let added = try await client.addSongsToPlaylist(payload)
                toasts.show(PlaylistAddMessage.songs(added: added, playlist: name), duration: 3)
            } catch {
                toasts.show(PlaylistAddMessage.failure(detail: error.localizedDescription), duration: 4)
            }
        }
    }

    func addAlbum(_ album: LibraryAlbum, songs: [Song], toPlaylist name: String) {
        guard !songs.isEmpty else { return }
        let payload = AlbumAddPayload(playlistName: name, songs: songs)
        Task {
            do {
                let added = try await client.addAlbumToPlaylist(payload)
                toasts.show(PlaylistAddMessage.album(title: album.title, added: added, playlist: name), duration: 3)
            } catch {
                toasts.show(PlaylistAddMessage.albumFailure, duration: 3)
            }
        }
    }

    // MARK: - Songs

    /// Context-menu / Delete-key removal from the library. Never deletes the files (see `SongDeletionPrompt`).
    func confirmDelete(_ songs: [Song], fromKeyboard: Bool = false) {
        let paths = SongActionTargets.paths(of: songs)
        guard !paths.isEmpty else { return }
        let message = fromKeyboard ? SongDeletionPrompt.keyboardMessage(count: paths.count) : SongDeletionPrompt.contextMenuMessage(count: paths.count)
        let ids = Set(songs.map(\.id))
        modals.present(InputModalRequest(title: SongDeletionPrompt.title, message: message, requiresInput: false,
                                         okText: SongDeletionPrompt.okText) { [self] _ in
            Task {
                do {
                    _ = try await client.deleteSongs(paths: paths, deleteFiles: SongDeletionPrompt.deleteFiles)
                    selectedSongIDs.subtract(ids)
                } catch { fail("曲を削除できませんでした", error) }
            }
        })
    }

    func confirmDeleteSelection() {
        let songs = SongActionTargets.selectedSongs(selection: selectedSongIDs, in: library.index.songs)
        confirmDelete(songs, fromKeyboard: true)
    }

    /// ⌘C: remembers the selection (`state.copiedSongIds`).
    func copySelection() {
        if !selectedSongIDs.isEmpty { copiedSongIDs = Array(selectedSongIDs) }
    }

    /// ⌘V: adds the copied songs to the playlist page that is open.
    func pasteIntoOpenPlaylist() {
        guard let name = SongPaste.targetPlaylist(copied: copiedSongIDs, route: route) else { return }
        addSongs(library.index.songs(for: copiedSongIDs), toPlaylist: name)
    }

    // MARK: - Albums

    func albumSongs(_ album: LibraryAlbum) -> [Song] {
        TrackListOrdering.ordered(library.index.songs(for: album.songIds)) { _ in album.key }
    }

    func openAlbumOrderEditor(_ album: LibraryAlbum) {
        let songs = albumSongs(album)
        guard !songs.isEmpty else { return }
        modals.presentAlbumOrder(AlbumOrderRequest(albumKey: album.key, albumTitle: album.title, songs: songs))
    }

    /// Returns whether the order was saved (the editor stays open when it was not).
    func saveAlbumOrder(albumKey: String, orderedIDs: [String]) async -> Bool {
        do {
            try await client.saveAlbumSongOrder(albumKey: albumKey, orderedSongIDs: orderedIDs)
            toasts.show("曲順を保存しました。", duration: 2.5)
            modals.closeAlbumOrder()
            return true
        } catch {
            toasts.show("保存に失敗しました: \(error.localizedDescription)", duration: 4)
            return false
        }
    }

    func changeArtwork(of album: LibraryAlbum) {
        Task {
            do { try await client.selectAndChangeAlbumArtwork(albumKey: album.key) }
            catch { toasts.show("アートワークの変更に失敗しました: \(error.localizedDescription)", duration: 4) }
        }
    }

    // MARK: - Default shuffle

    func setShufflePreference(_ preference: ShufflePreference, for ref: CollectionRef) {
        Task {
            do { try await shuffle.set(preference, for: ref) }
            catch { toasts.show("既定のシャッフル設定を保存できませんでした: \(error.localizedDescription)", duration: 4) }
        }
    }

    // MARK: - Import

    /// Files and folders dropped on the window go to the library scan, as in the web UI. Lyrics files
    /// (.lrc / .txt) are not handled by the native app yet.
    func importDropped(_ paths: [String]) {
        let split = DroppedPaths.split(paths)
        if split.music.isEmpty {
            if !split.lyrics.isEmpty { toasts.show("歌詞ファイルの取り込みはネイティブ版ではまだ対応していません。", duration: 4) }
            return
        }
        Task {
            if let failure = await library.scan(split.music) { toasts.show(failure, duration: 4) }
        }
    }
}

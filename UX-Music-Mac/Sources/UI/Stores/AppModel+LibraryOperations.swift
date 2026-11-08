import Foundation

/// The library operations of the web UI (playlists, deleting songs, album order and artwork, default
/// shuffle, importing dropped files). Playlists, album order and default shuffle are written through the
/// contract (`library.collections`); the lists refresh from the contract's `library.*` events. Artwork is still a legacy call.
extension AppModel {
    private func fail(_ prefix: String, _ error: Error) {
        guard !(error is CancellationError) else { return }
        toasts.show("\(prefix): \(error.localizedDescription)", duration: 4)
    }

    // MARK: - Playlists

    func promptCreatePlaylist() {
        modals.present(InputModalRequest(title: "新規プレイリスト", placeholder: "プレイリスト名") { [self] input in
            guard let name = PlaylistNaming.newName(from: input) else { return }
            Task { do { try await library.collections?.createPlaylist(title: name) } catch { fail("プレイリストを作成できませんでした", error) } }
        })
    }

    func promptRenamePlaylist(_ playlist: PlaylistSummary) {
        modals.present(InputModalRequest(title: "プレイリスト名を変更", placeholder: "新しい名前") { [self] input in
            guard let newName = PlaylistNaming.renamedName(old: playlist.name, input: input) else { return }
            Task {
                do {
                    try await library.collections?.renamePlaylist(playlist, to: newName)
                } catch { fail("名前を変更できませんでした", error) }
            }
        })
    }

    func promptDeletePlaylist(_ playlist: PlaylistSummary) {
        modals.present(InputModalRequest(title: "プレイリストを削除", message: PlaylistNaming.deleteMessage(name: playlist.name),
                                         requiresInput: false, okText: "削除") { [self] _ in
            Task { do { try await library.collections?.deletePlaylist(playlist) } catch { fail("プレイリストを削除できませんでした", error) } }
        })
    }

    /// The songs go by id; the playlist is the one the user picked, by its id.
    func addSongs(_ songs: [Song], to playlist: PlaylistSummary) {
        guard !songs.isEmpty else {
            toasts.show(PlaylistAddMessage.nothingToAdd, duration: 3)
            return
        }
        Task {
            do {
                let added = try await library.collections?.addTracks(songs.map(\.id), to: playlist) ?? 0
                toasts.show(PlaylistAddMessage.songs(added: added, playlist: playlist.name), duration: 3)
            } catch {
                toasts.show(PlaylistAddMessage.failure(detail: error.localizedDescription), duration: 4)
            }
        }
    }

    func addAlbum(_ album: LibraryAlbum, to playlist: PlaylistSummary) {
        guard !album.songIds.isEmpty else { return }
        Task {
            do {
                let added = try await library.collections?.addAlbum(album.key, to: playlist) ?? 0
                toasts.show(PlaylistAddMessage.album(title: album.title, added: added, playlist: playlist.name), duration: 3)
            } catch {
                toasts.show(PlaylistAddMessage.albumFailure, duration: 3)
            }
        }
    }

    // MARK: - Songs

    /// Context-menu / Delete-key removal from the library. Never deletes the files (see `SongDeletionPrompt`).
    func confirmDelete(_ songs: [Song], fromKeyboard: Bool = false) {
        guard !songs.isEmpty else { return }
        let message = fromKeyboard ? SongDeletionPrompt.keyboardMessage(count: songs.count) : SongDeletionPrompt.contextMenuMessage(count: songs.count)
        let ids = songs.map(\.id)
        modals.present(InputModalRequest(title: SongDeletionPrompt.title, message: message, requiresInput: false,
                                         okText: SongDeletionPrompt.okText) { [self] _ in
            Task {
                do {
                    try await library.deleteTracks(ids: ids, deleteFiles: SongDeletionPrompt.deleteFiles)
                    selectedSongIDs.subtract(Set(ids))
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
        guard let id = SongPaste.targetPlaylist(copied: copiedSongIDs, route: route),
              let playlist = library.index.playlist(id: id) else { return }
        addSongs(library.index.songs(for: copiedSongIDs), to: playlist)
    }

    // MARK: - Albums

    func albumSongs(_ album: LibraryAlbum) -> [Song] {
        library.albumSongs(album)
    }

    func openAlbumOrderEditor(_ album: LibraryAlbum) {
        let songs = albumSongs(album)
        guard !songs.isEmpty else { return }
        modals.presentAlbumOrder(AlbumOrderRequest(albumKey: album.key, albumTitle: album.title, songs: songs))
    }

    /// Returns whether the order was saved (the editor stays open when it was not). The album is re-read from the contract afterwards.
    func saveAlbumOrder(albumKey: String, orderedIDs: [String]) async -> Bool {
        guard let collections = library.collections else { return false }
        do {
            try await collections.setAlbumTrackOrder(albumID: albumKey, trackIDs: orderedIDs)
            await library.reload()
            toasts.show("曲順を保存しました。", duration: 2.5)
            modals.closeAlbumOrder()
            return true
        } catch {
            toasts.show("保存に失敗しました: \(error.localizedDescription)", duration: 4)
            return false
        }
    }

    /// 「アルバムの画像を変更」 through the contract. A cancelled choice does nothing; on success the old artwork leaves the
    /// cache and the library is read again, so the album shows the new image.
    func changeArtwork(of album: LibraryAlbum) {
        guard let collections = library.collections else { return }
        Task {
            do {
                guard try await collections.changeAlbumArtwork(albumID: album.key) != nil else { return }
                ArtworkStore.shared.invalidate(artworkId: album.artworkId)
                await library.reload()
            } catch { toasts.show("アートワークの変更に失敗しました: \(error.localizedDescription)", duration: 4) }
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

    /// Files and folders dropped on the window go to the library (audio as tracks, folders scanned); lyrics files
    /// (.lrc / .txt) are imported by name. All of it goes through the contract.
    func importDropped(_ paths: [String]) {
        Task {
            if let message = await library.importDropped(paths) { toasts.show(message, duration: 4) }
            // Dropped lyrics files change the lyrics of the playing song; Go no longer announces them.
            if !DroppedPaths.split(paths).lyrics.isEmpty { lyrics.reload() }
        }
    }
}

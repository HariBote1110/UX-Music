import Foundation

/// Entry points of 情報を編集: the song menu, the album menu and ⌘I. Remote (UX Sync) songs are left out everywhere.
extension AppModel {
    /// ⌘I is on when songs are selected and nothing else is covering the window.
    var canEditSelectionMetadata: Bool {
        !selectedSongIDs.isEmpty && !modals.isPresenting && !fullscreen.isOpen && !isSettingsOpen
    }

    func openMetadataEditorForSelection() {
        guard canEditSelectionMetadata else { return }
        let songs = MetadataEditTargets.selection(selectedSongIDs, in: library.index.songs)
        if songs.isEmpty {
            toasts.show("UX Sync の曲は編集できません。", duration: 3)
        } else {
            openMetadataEditor(songs: songs)
        }
    }

    func openMetadataEditor(album: LibraryAlbum) {
        openMetadataEditor(songs: albumSongs(album), albumTitle: album.title)
    }

    func openMetadataEditor(songs: [Song], albumTitle: String? = nil) {
        let editable = MetadataEditTargets.editable(songs)
        guard !editable.isEmpty, !modals.isPresenting else { return }
        let contract = ContractMetadataBackend(transport: UXCore.shared.transport, songs: editable)
        #if DEBUG
        let backend: MetadataEditBackend = debugMetadataBackend?(editable) ?? contract
        #else
        let backend: MetadataEditBackend = contract
        #endif
        let store = MetadataEditStore(songIDs: editable.map(\.id), title: MetadataEditTargets.sheetTitle(for: editable, albumTitle: albumTitle),
                                      backend: backend)
        store.onClose = { [modals] in modals.closeMetadataEdit() }
        store.notify = { [toasts] message in toasts.show(message, duration: 4) }
        modals.present(MetadataEditRequest(store: store))
    }
}

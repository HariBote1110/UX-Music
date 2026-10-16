import Foundation
import Observation

/// One request of the generic modal (`showModalAdvanced`): a title, an optional message and input,
/// and OK / cancel buttons.
struct InputModalRequest: Identifiable {
    let id = UUID()
    var title: String
    var message: String?
    var placeholder = ""
    var requiresInput = true
    var okText = "OK"
    var cancelText = "キャンセル"
    var onOK: @MainActor (String) -> Void
    var onCancel: (@MainActor () -> Void)?
}

/// The album song-order editor's input: the album and its songs in the order the album page shows.
struct AlbumOrderRequest: Identifiable {
    let id = UUID()
    let albumKey: String
    let albumTitle: String
    let songs: [Song]
}

/// The modals above the window. Only one of each kind is open at a time.
@MainActor
@Observable
final class ModalCentre {
    private(set) var input: InputModalRequest?
    private(set) var albumOrder: AlbumOrderRequest?

    var isPresenting: Bool { input != nil || albumOrder != nil }

    func present(_ request: InputModalRequest) { input = request }
    func presentAlbumOrder(_ request: AlbumOrderRequest) { albumOrder = request }
    func closeAlbumOrder() { albumOrder = nil }

    /// OK: a modal that needs input ignores an empty value; otherwise the callback runs, then it closes.
    func submit(_ text: String) {
        guard let request = input else { return }
        if request.requiresInput && text.isEmpty { return }
        input = nil
        request.onOK(text)
    }

    func cancelInput() {
        guard let request = input else { return }
        input = nil
        request.onCancel?()
    }

    /// Esc: closes whichever modal is open.
    func dismissTopmost() {
        if albumOrder != nil { albumOrder = nil } else { cancelInput() }
    }
}

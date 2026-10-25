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
    /// An extra button beside the input that fills it (e.g. a folder picker); returns the text to put in, or nil.
    var browseTitle: String?
    var browse: (@MainActor () -> String?)?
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

/// The 情報を編集 sheet: its store holds the draft, so the key monitor can ask it to cancel (Esc) without a view.
struct MetadataEditRequest: Identifiable {
    let id = UUID()
    let store: MetadataEditStore
}

/// The 和訳の貼り付け modal (`#lyrics-translation-modal-overlay`): how many lines the paste must have.
struct TranslationPasteRequest: Identifiable {
    let id = UUID()
    let expectedCount: Int

    /// `lyrics-translation-paste-hint` when the modal opens.
    var openingHint: String { "英語歌詞 \(expectedCount) 行分の和訳に合わせて貼り付けます。" }
}

/// The 字幕トラックを選択 dialog (`.caption-selection-dialog`): the video title and one button per choice.
struct CaptionChooserRequest: Identifiable {
    let id = UUID()
    let videoTitle: String?
    let choices: [YouTubeCaptionChoice]
    var onChoose: @MainActor (YouTubeCaptionChoice) -> Void
}

/// The modals above the window. Only one of each kind is open at a time.
@MainActor
@Observable
final class ModalCentre {
    private(set) var input: InputModalRequest?
    private(set) var albumOrder: AlbumOrderRequest?
    private(set) var translationPaste: TranslationPasteRequest?
    private(set) var captionChooser: CaptionChooserRequest?
    private(set) var metadataEdit: MetadataEditRequest?

    var isPresenting: Bool { input != nil || albumOrder != nil || translationPaste != nil || captionChooser != nil || metadataEdit != nil }

    func present(_ request: MetadataEditRequest) { metadataEdit = request }
    func closeMetadataEdit() { metadataEdit = nil }

    func present(_ request: CaptionChooserRequest) { captionChooser = request }
    func closeCaptionChooser() { captionChooser = nil }
    func chooseCaption(_ choice: YouTubeCaptionChoice) {
        guard let request = captionChooser else { return }
        captionChooser = nil
        request.onChoose(choice)
    }

    func present(_ request: InputModalRequest) { input = request }
    func presentAlbumOrder(_ request: AlbumOrderRequest) { albumOrder = request }
    func closeAlbumOrder() { albumOrder = nil }
    func present(_ request: TranslationPasteRequest) { translationPaste = request }
    func closeTranslationPaste() { translationPaste = nil }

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
        if captionChooser != nil { captionChooser = nil } else if translationPaste != nil { translationPaste = nil } else if albumOrder != nil { albumOrder = nil } else if let metadataEdit { metadataEdit.store.requestCancel() } else { cancelInput() }
    }
}

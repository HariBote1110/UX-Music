import AppKit
import Foundation
import UniformTypeIdentifiers

/// The request of a `selectLocalFiles` dialog: the JSON Go hands the host is the operation's input (`{"body": …}`).
struct FileSelectionRequest: Decodable, Equatable, Sendable {
    enum Kind: String, Decodable, Sendable { case file, files, folder }
    enum Purpose: String, Decodable, Sendable { case `import`, export, libraryRoot, artwork, lyrics }

    let kind: Kind
    let purpose: Purpose
    let filters: [String]?

    private struct Envelope: Decodable { let body: FileSelectionRequest }

    static func decode(_ json: Data) -> FileSelectionRequest? {
        try? JSONDecoder().decode(Envelope.self, from: json).body
    }

    /// The filters are file extensions, written plainly (`flac`), with a dot (`.flac`) or as a pattern (`*.flac`).
    var allowedExtensions: [String] {
        (filters ?? []).compactMap { filter in
            var value = filter.trimmingCharacters(in: .whitespaces).lowercased()
            if value.hasPrefix("*") { value.removeFirst() }
            if value.hasPrefix(".") { value.removeFirst() }
            return value.isEmpty ? nil : value
        }
    }
}

/// The native panel behind a dialog. `completion` gets the chosen URLs, or `nil` when the user cancelled; the
/// returned closure dismisses the panel (Go closed the dialog first).
@MainActor
protocol FilePanelPresenting {
    func present(_ request: FileSelectionRequest, completion: @escaping @MainActor ([URL]?) -> Void) -> @MainActor () -> Void
}

/// Answers `selectLocalFiles` dialogs: opens the panel when Go opens a dialog, answers with the chosen paths under the
/// dialog's request handle, and dismisses the panel (answering nothing) when Go closes the dialog. Go mints and
/// registers the file grants itself, so the host answers with paths only.
@MainActor
final class FileSelectionDialogs {
    /// `{"status":"selected","paths":[…]}` or `{"status":"cancelled"}`; `paths` is left out when cancelled.
    private struct Answer: Encodable {
        let status: String
        let paths: [String]?
    }

    private let presenter: any FilePanelPresenting
    private let send: (UInt64, Data) -> Void
    private var open: [UInt64: (dismiss: @MainActor () -> Void, request: FileSelectionRequest)] = [:]

    init(presenter: any FilePanelPresenting, send: @escaping (UInt64, Data) -> Void) {
        self.presenter = presenter
        self.send = send
    }

    func open(handle: UInt64, json: Data) {
        guard let request = FileSelectionRequest.decode(json) else {
            answer(handle, urls: nil, request: nil)
            return
        }
        let dismiss = presenter.present(request) { [weak self] urls in
            guard let self, self.open[handle] != nil else { return }
            self.open[handle] = nil
            self.answer(handle, urls: urls, request: request)
        }
        open[handle] = (dismiss, request)
    }

    func close(handle: UInt64) {
        guard let entry = open.removeValue(forKey: handle) else { return }
        entry.dismiss()
    }

    private func answer(_ handle: UInt64, urls: [URL]?, request: FileSelectionRequest?) {
        guard let urls, !urls.isEmpty, let request else {
            send(handle, Self.encode(Answer(status: "cancelled", paths: nil)))
            return
        }
        // A `files` dialog answers every choice; `file` and `folder` dialogs answer exactly one.
        let chosen = request.kind == .files ? urls : Array(urls.prefix(1))
        // Go requires absolute, non-empty paths without NUL. A file URL's path is absolute; the rest is guarded here.
        let paths = chosen.map(\.path).filter { !$0.isEmpty && $0.hasPrefix("/") && !$0.contains("\0") }
        guard !paths.isEmpty else {
            send(handle, Self.encode(Answer(status: "cancelled", paths: nil)))
            return
        }
        send(handle, Self.encode(Answer(status: "selected", paths: paths)))
    }

    private static func encode(_ answer: Answer) -> Data {
        (try? JSONEncoder().encode(answer)) ?? Data(#"{"status":"cancelled"}"#.utf8)
    }
}

/// The AppKit panel: a save panel for an exported file, an open panel for everything else.
@MainActor
struct AppKitFilePanel: FilePanelPresenting {
    func present(_ request: FileSelectionRequest, completion: @escaping @MainActor ([URL]?) -> Void) -> @MainActor () -> Void {
        let types = request.allowedExtensions.compactMap { UTType(filenameExtension: $0) }
        if request.purpose == .export, request.kind == .file {
            let panel = NSSavePanel()
            if !types.isEmpty { panel.allowedContentTypes = types }
            panel.begin { result in
                let urls = result == .OK ? panel.url.map { [$0] } : nil
                Task { @MainActor in completion(urls) }
            }
            return { panel.cancel(nil) }
        }
        let panel = NSOpenPanel()
        panel.canChooseDirectories = request.kind == .folder
        panel.canChooseFiles = request.kind != .folder
        panel.allowsMultipleSelection = request.kind == .files
        panel.canCreateDirectories = request.purpose == .export
        if !types.isEmpty { panel.allowedContentTypes = types }
        panel.begin { result in
            let urls = result == .OK ? panel.urls : nil
            Task { @MainActor in completion(urls) }
        }
        return { panel.cancel(nil) }
    }
}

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

/// The paths behind the grants the host has answered with. A grant names a choice; this keeps what it stands for.
/// Gap: Go does not register a host-minted grant in its own grant table, so no operation can resolve one yet.
@MainActor
final class FileGrantRegistry {
    private var urls: [String: URL] = [:]

    func mint(for url: URL) -> String {
        let id = "grant_" + UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased()
        urls[id] = url
        return id
    }

    func url(forGrant id: String) -> URL? { urls[id] }
}

/// Answers `selectLocalFiles` dialogs: opens the panel when Go opens a dialog, answers with a `FileSelection`
/// under the dialog's request handle, and dismisses the panel (answering nothing) when Go closes the dialog.
@MainActor
final class FileSelectionDialogs {
    /// Go's grants last this long (`internal/platformservice`); the host's carry the same expiry.
    static let grantLifetime: TimeInterval = 12 * 3600

    private struct Answer: Encodable {
        struct Grant: Encodable {
            let grantId: String
            let displayName: String
            let kind: String
            let expiresAt: String
        }
        let status: String
        let grants: [Grant]
    }

    private let presenter: any FilePanelPresenting
    private let grants: FileGrantRegistry
    private let now: () -> Date
    private let send: (UInt64, Data) -> Void
    private var open: [UInt64: (dismiss: @MainActor () -> Void, request: FileSelectionRequest)] = [:]

    init(presenter: any FilePanelPresenting, grants: FileGrantRegistry, now: @escaping () -> Date = Date.init, send: @escaping (UInt64, Data) -> Void) {
        self.presenter = presenter
        self.grants = grants
        self.now = now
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
            send(handle, Self.encode(Answer(status: "cancelled", grants: [])))
            return
        }
        let chosen = request.kind == .files ? urls : Array(urls.prefix(1))
        let expires = ISO8601DateFormatter().string(from: now().addingTimeInterval(Self.grantLifetime))
        let granted = chosen.map { url in
            Answer.Grant(grantId: grants.mint(for: url), displayName: url.lastPathComponent,
                         kind: request.kind == .folder ? "directory" : "file", expiresAt: expires)
        }
        send(handle, Self.encode(Answer(status: "selected", grants: granted)))
    }

    private static func encode(_ answer: Answer) -> Data {
        (try? JSONEncoder().encode(answer)) ?? Data(#"{"status":"cancelled","grants":[]}"#.utf8)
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

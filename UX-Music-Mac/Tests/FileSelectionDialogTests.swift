import Foundation
import Testing
@testable import UX_Music

/// `selectLocalFiles` over the contract ABI: Go sends the request as the dialog's JSON, the host opens the
/// panel and answers with paths only (Go mints and registers the grants itself); Go closes the dialog itself on
/// timeout, cancellation or shutdown.
@MainActor
private final class FakePanel: FilePanelPresenting {
    private(set) var requests: [FileSelectionRequest] = []
    private(set) var cancelled = 0
    private var completions: [@MainActor ([URL]?) -> Void] = []

    func present(_ request: FileSelectionRequest, completion: @escaping @MainActor ([URL]?) -> Void) -> @MainActor () -> Void {
        requests.append(request)
        completions.append(completion)
        return { [weak self] in self?.cancelled += 1 }
    }

    func finish(with urls: [URL]?, at index: Int = 0) { completions[index](urls) }
}

@MainActor
private struct Rig {
    let panel = FakePanel()
    let sent = Sent()
    let dialogs: FileSelectionDialogs

    final class Sent: @unchecked Sendable { var answers: [(handle: UInt64, json: Data)] = [] }

    init() {
        let sent = sent
        dialogs = FileSelectionDialogs(presenter: panel, send: { sent.answers.append(($0, $1)) })
    }

    func request(kind: String, purpose: String = "import", filters: [String]? = nil) -> Data {
        let filterJSON = filters.map { #","filters":[\#($0.map { "\"\($0)\"" }.joined(separator: ","))]"# } ?? ""
        return Data(#"{"body":{"kind":"\#(kind)","purpose":"\#(purpose)"\#(filterJSON)}}"#.utf8)
    }

    func answer(_ index: Int = 0) throws -> [String: Any] {
        try #require(JSONSerialization.jsonObject(with: sent.answers[index].json) as? [String: Any])
    }
}

@MainActor
struct FileSelectionDialogTests {
    @Test func theRequestIsReadFromTheDialogsJSON() throws {
        let request = try #require(FileSelectionRequest.decode(Data(#"{"body":{"kind":"files","purpose":"libraryRoot","filters":["flac",".MP3","*.wav",""],"timeoutMilliseconds":1000}}"#.utf8)))
        #expect(request.kind == .files)
        #expect(request.purpose == .libraryRoot)
        #expect(request.allowedExtensions == ["flac", "mp3", "wav"])
        #expect(FileSelectionRequest.decode(Data("{}".utf8)) == nil)
        #expect(FileSelectionRequest.decode(Data(#"{"body":{"kind":"zip","purpose":"import"}}"#.utf8)) == nil)
    }

    @Test func aChosenFileIsAnsweredWithItsPathOnly() throws {
        let rig = Rig()
        rig.dialogs.open(handle: 11, json: rig.request(kind: "file"))
        #expect(rig.panel.requests.first?.kind == .file)
        rig.panel.finish(with: [URL(fileURLWithPath: "/Music/track.flac")])
        #expect(rig.sent.answers.map(\.handle) == [11])
        let answer = try rig.answer()
        #expect(Set(answer.keys) == ["status", "paths"])
        #expect(answer["status"] as? String == "selected")
        #expect(answer["paths"] as? [String] == ["/Music/track.flac"])
    }

    @Test func aChosenFolderIsAnsweredWithOneDirectoryPath() throws {
        let rig = Rig()
        rig.dialogs.open(handle: 12, json: rig.request(kind: "folder", purpose: "libraryRoot"))
        rig.panel.finish(with: [URL(fileURLWithPath: "/Music", isDirectory: true)])
        let answer = try rig.answer()
        #expect(Set(answer.keys) == ["status", "paths"])
        #expect(answer["status"] as? String == "selected")
        #expect(answer["paths"] as? [String] == ["/Music"])
    }

    @Test func manyFilesAreAnsweredWithEveryPathInOrder() throws {
        let rig = Rig()
        rig.dialogs.open(handle: 13, json: rig.request(kind: "files"))
        rig.panel.finish(with: [URL(fileURLWithPath: "/a.flac"), URL(fileURLWithPath: "/b.flac")])
        let answer = try rig.answer()
        #expect(answer["status"] as? String == "selected")
        #expect(answer["paths"] as? [String] == ["/a.flac", "/b.flac"])
    }

    @Test func aSingleFileRequestNeverAnswersMoreThanOnePath() throws {
        let rig = Rig()
        rig.dialogs.open(handle: 14, json: rig.request(kind: "file"))
        rig.panel.finish(with: [URL(fileURLWithPath: "/a.flac"), URL(fileURLWithPath: "/b.flac")])
        #expect(try rig.answer()["paths"] as? [String] == ["/a.flac"])
    }

    @Test func aFolderRequestNeverAnswersMoreThanOnePath() throws {
        let rig = Rig()
        rig.dialogs.open(handle: 18, json: rig.request(kind: "folder", purpose: "libraryRoot"))
        rig.panel.finish(with: [URL(fileURLWithPath: "/Music", isDirectory: true), URL(fileURLWithPath: "/Other", isDirectory: true)])
        #expect(try rig.answer()["paths"] as? [String] == ["/Music"])
    }

    @Test func cancellingThePanelIsAnsweredWithStatusOnly() throws {
        let rig = Rig()
        rig.dialogs.open(handle: 15, json: rig.request(kind: "file"))
        rig.panel.finish(with: nil)
        let answer = try rig.answer()
        #expect(Set(answer.keys) == ["status"])
        #expect(answer["status"] as? String == "cancelled")
    }

    @Test func aPanelThatReturnsNoURLsIsAnsweredAsCancelled() throws {
        let rig = Rig()
        rig.dialogs.open(handle: 19, json: rig.request(kind: "files"))
        rig.panel.finish(with: [])
        #expect(try rig.answer()["status"] as? String == "cancelled")
    }

    @Test func goClosingTheDialogDismissesThePanelAndSendsNothing() {
        let rig = Rig()
        rig.dialogs.open(handle: 16, json: rig.request(kind: "file"))
        rig.dialogs.close(handle: 16)
        #expect(rig.panel.cancelled == 1)
        rig.panel.finish(with: nil)
        #expect(rig.sent.answers.isEmpty)
    }

    @Test func aRequestThatCannotBeReadIsAnsweredAsCancelledWithoutAPanel() throws {
        let rig = Rig()
        rig.dialogs.open(handle: 17, json: Data("garbage".utf8))
        #expect(rig.panel.requests.isEmpty)
        #expect(try rig.answer()["status"] as? String == "cancelled")
    }

    @Test func eachDialogIsAnsweredOnceUnderItsOwnHandle() throws {
        let rig = Rig()
        rig.dialogs.open(handle: 20, json: rig.request(kind: "file"))
        rig.dialogs.open(handle: 21, json: rig.request(kind: "folder"))
        rig.panel.finish(with: nil, at: 1)
        rig.panel.finish(with: [URL(fileURLWithPath: "/x.flac")], at: 0)
        #expect(rig.sent.answers.map(\.handle) == [21, 20])
    }
}

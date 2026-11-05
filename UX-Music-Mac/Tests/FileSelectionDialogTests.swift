import Foundation
import Testing
@testable import UX_Music

/// `selectLocalFiles` over the contract ABI: Go sends the request as the dialog's JSON, the host opens the
/// panel and answers with a `FileSelection`; Go closes the dialog itself on timeout, cancellation or shutdown.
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
    let grants = FileGrantRegistry()
    let sent = Sent()
    let dialogs: FileSelectionDialogs
    static let now = Date(timeIntervalSince1970: 1_800_000_000)

    final class Sent: @unchecked Sendable { var answers: [(handle: UInt64, json: Data)] = [] }

    init() {
        let sent = sent
        dialogs = FileSelectionDialogs(presenter: panel, grants: grants, now: { Rig.now }, send: { sent.answers.append(($0, $1)) })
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

    @Test func aChosenFileIsAnsweredAsOneFileGrant() throws {
        let rig = Rig()
        rig.dialogs.open(handle: 11, json: rig.request(kind: "file"))
        #expect(rig.panel.requests.first?.kind == .file)
        let url = URL(fileURLWithPath: "/Music/track.flac")
        rig.panel.finish(with: [url])
        #expect(rig.sent.answers.map(\.handle) == [11])
        let answer = try rig.answer()
        #expect(answer["status"] as? String == "selected")
        let grant = try #require((answer["grants"] as? [[String: Any]])?.first)
        #expect(grant["kind"] as? String == "file")
        #expect(grant["displayName"] as? String == "track.flac")
        let grantID = try #require(grant["grantId"] as? String)
        #expect(!grantID.isEmpty)
        #expect(rig.grants.url(forGrant: grantID) == url)
        let expires = try #require(grant["expiresAt"] as? String)
        #expect(ISO8601DateFormatter().date(from: expires) == Rig.now.addingTimeInterval(12 * 3600))
    }

    @Test func aChosenFolderIsADirectoryGrant() throws {
        let rig = Rig()
        rig.dialogs.open(handle: 12, json: rig.request(kind: "folder", purpose: "libraryRoot"))
        rig.panel.finish(with: [URL(fileURLWithPath: "/Music", isDirectory: true)])
        let grant = try #require((try rig.answer()["grants"] as? [[String: Any]])?.first)
        #expect(grant["kind"] as? String == "directory")
        #expect(grant["displayName"] as? String == "Music")
    }

    @Test func manyFilesGetOneGrantEachWithDistinctIds() throws {
        let rig = Rig()
        rig.dialogs.open(handle: 13, json: rig.request(kind: "files"))
        rig.panel.finish(with: [URL(fileURLWithPath: "/a.flac"), URL(fileURLWithPath: "/b.flac")])
        let grants = try #require(try rig.answer()["grants"] as? [[String: Any]])
        #expect(grants.count == 2)
        #expect(Set(grants.compactMap { $0["grantId"] as? String }).count == 2)
    }

    @Test func aSingleFileRequestNeverGrantsMoreThanOne() throws {
        let rig = Rig()
        rig.dialogs.open(handle: 14, json: rig.request(kind: "file"))
        rig.panel.finish(with: [URL(fileURLWithPath: "/a.flac"), URL(fileURLWithPath: "/b.flac")])
        #expect((try rig.answer()["grants"] as? [[String: Any]])?.count == 1)
    }

    @Test func cancellingThePanelIsAnsweredAsCancelled() throws {
        let rig = Rig()
        rig.dialogs.open(handle: 15, json: rig.request(kind: "file"))
        rig.panel.finish(with: nil)
        let answer = try rig.answer()
        #expect(answer["status"] as? String == "cancelled")
        #expect((answer["grants"] as? [Any])?.isEmpty == true)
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

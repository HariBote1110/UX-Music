#if DEBUG
import Foundation

/// A drive that exists only in the Swift store (`--debug-cdrip`), for visual checks without a disc. It answers the store's calls
/// from canned data and plays rip progress back through the same handlers Go's events use. It never reaches Go, never reads a
/// drive and never writes a file.
@MainActor
final class FakeCDRipBackend: CDRipBackend {
    static let tracks = [
        ("夜に駆ける", 261), ("あの夢をなぞって", 233), ("ハルジオン", 252), ("群青", 243),
        ("ハルカ", 226), ("海のまにまに", 214), ("怪物", 235), ("優しい彗星", 248)
    ].enumerated().map { index, entry in CDTrack(number: index + 1, title: "Track \(index + 1)", sectors: entry.1 * 75) }

    weak var store: CDRipStore?
    var noDisc = false
    var candidates = 0
    var failTrack: Int?
    /// Seconds between two progress events.
    var step = 0.25
    private var cancelled = false

    func scan() async throws -> [CDTrack] {
        try await Task.sleep(for: .milliseconds(300))
        if noDisc { throw CoreError(code: "error", message: CDRipWording.noDisc) }
        return Self.tracks
    }

    func searchTOC(_ tracks: [CDTrack]) async throws -> [CDCandidate] { Self.canned(candidates) }
    func searchText(_ query: String) async throws -> [CDCandidate] { Self.canned(3) }
    func searchVocaDB(_ query: String) async throws -> [CDCandidate] { Self.canned(1) }

    private static func canned(_ count: Int) -> [CDCandidate] {
        let all = [
            CDCandidate(id: "fake-1", title: "THE BOOK", artist: "YOASOBI", date: "2021-01-06", year: 2021, artwork: nil),
            CDCandidate(id: "fake-2", title: "THE BOOK (初回限定盤)", artist: "YOASOBI", date: "2021-01-06", year: 2021, artwork: nil),
            CDCandidate(id: "fake-3", title: "THE BOOK 2", artist: "YOASOBI", date: "", year: nil, artwork: nil)
        ]
        return Array(all.prefix(count))
    }

    func applyMetadata(tracks: [CDTrack], releaseID: String) async throws -> CDMetadataResult {
        CDMetadataResult(tracks: tracks.map { var t = $0; t.title = "\(Self.tracks[t.number - 1].title)"; t.artist = "YOASOBI"; t.album = "THE BOOK"; return t },
                         album: "THE BOOK", artist: "YOASOBI", artwork: nil, year: 2021)
    }
    func applyVocaDBMetadata(tracks: [CDTrack], releaseID: String) async throws -> CDMetadataResult { try await applyMetadata(tracks: tracks, releaseID: releaseID) }

    func startRip(_ request: CDRipRequest) async throws -> CDRipResult {
        cancelled = false
        var failed: [CDRipFailure] = []
        var done = 0
        for track in request.tracksToRip {
            if cancelled {
                store?.handle(progress: CDRipProgressEvent(trackNumber: track.number, status: .cancelled, percent: 0, error: nil))
                continue
            }
            for percent in stride(from: 0.0, through: 100, by: 25) where !cancelled {
                store?.handle(progress: CDRipProgressEvent(trackNumber: track.number, status: .ripping, percent: percent, error: nil))
                try await Task.sleep(for: .milliseconds(Int(step * 1000)))
            }
            if track.number == failTrack {
                failed.append(CDRipFailure(trackNumber: track.number, title: track.title, error: "読み取りエラー（セクタ 1042）"))
                store?.handle(progress: CDRipProgressEvent(trackNumber: track.number, status: .error, percent: 0, error: "読み取りエラー（セクタ 1042）"))
            } else if cancelled {
                store?.handle(progress: CDRipProgressEvent(trackNumber: track.number, status: .cancelled, percent: 0, error: nil))
            } else {
                store?.handle(progress: CDRipProgressEvent(trackNumber: track.number, status: .encoding, percent: 100, error: nil))
                try await Task.sleep(for: .milliseconds(Int(step * 500)))
                store?.handle(progress: CDRipProgressEvent(trackNumber: track.number, status: .completed, percent: 100, error: nil))
                done += 1
            }
        }
        return CDRipResult(count: done, outputDir: "/tmp/fake-library/CD Rips/YOASOBI/THE BOOK", failed: failed, cancelled: cancelled, artworkWarning: nil)
    }

    func cancelRip() async throws { cancelled = true }
    func eject() async throws {}
    func chooseArtwork() -> String? { nil }
    func savedFormat() -> CDRipFormat? { nil }
    func saveFormat(_ format: CDRipFormat) {}
}

extension DebugLaunch {
    /// `--debug-cdrip ready|candidates|ai|metadata|ripping|done|nodisc` puts the fake drive in the store and opens the page.
    /// `ripping` starts a (fake) rip with `--debug-cdrip-step <seconds>` between events; `done` finishes one with a failed track 3;
    /// `--debug-cdrip-format mp3` shows the bitrate row.
    static func applyCDRip(to model: AppModel, arguments: [String]) {
        guard let index = arguments.firstIndex(of: "--debug-cdrip"), arguments.indices.contains(index + 1) else { return }
        func value(_ flag: String) -> String? {
            guard let at = arguments.firstIndex(of: flag), arguments.indices.contains(at + 1) else { return nil }
            return arguments[at + 1]
        }
        let scenario = arguments[index + 1]
        let fake = FakeCDRipBackend()
        fake.store = model.cdRip
        fake.noDisc = scenario == "nodisc"
        fake.candidates = scenario == "candidates" ? 3 : 0
        if let step = value("--debug-cdrip-step").flatMap(Double.init) { fake.step = step }
        if scenario == "done" { fake.failTrack = 3; fake.step = 0.01 }
        model.cdRip.backend = fake
        model.openCDRip()
        if let format = value("--debug-cdrip-format").flatMap({ CDRipFormat(rawValue: $0) }) { model.cdRip.setFormat(format) }
        Task {
            try? await Task.sleep(for: .seconds(1))
            switch scenario {
            case "metadata": model.cdRip.openMetadataSheet()
            case "ai": model.cdRip.openAISheet()
            case "ripping", "done":
                model.cdRip.setSelected(2, false)
                await model.cdRip.startRip()
            default: break
            }
        }
    }
}
#endif

#if DEBUG
import Foundation

/// A Go that exists only in the Swift store (`--debug-metadata`): it answers the 情報を編集 sheet from the library's own song values
/// and canned file facts, and "saves" nothing. It never reaches Go and never writes a file.
@MainActor
final class FakeMetadataBackend: MetadataEditBackend {
    let songs: [Song]
    /// "single", "multi", "libraryonly", "partial", "mismatch" or "slow".
    let scenario: String

    init(songs: [Song], scenario: String) {
        self.songs = songs
        self.scenario = scenario
    }

    func snapshot(songIDs: [String]) async throws -> MetadataSnapshot {
        MetadataSnapshot(revision: "debug", entries: songs.enumerated().map { offset, song in
            var values: [MetadataField: String] = [
                .title: song.title ?? "", .artist: song.artist ?? "", .album: song.album ?? "", .albumArtist: song.albumArtist ?? "",
                .year: song.year.map(String.init) ?? "", .genre: song.genre ?? "",
                .trackNumber: song.trackNumber.map(String.init) ?? "", .discNumber: song.discNumber.flatMap { $0 > 0 ? String($0) : nil } ?? ""
            ]
            if scenario == "multi" || scenario == "partial" {
                values[.trackTotal] = "12"
                values[.composer] = offset == 0 ? "作曲者 A" : "作曲者 B"
            }
            let libraryOnly = scenario == "libraryonly" && offset == 0
            let ext = libraryOnly ? "wav" : "m4a"
            return SongMetadataEntry(songID: song.id, title: song.title ?? "", values: values, writableFields: Set(MetadataField.allCases),
                                     tagWritable: !libraryOnly,
                                     tagReason: libraryOnly ? "この曲は UX Music の中だけで変更します。" : nil,
                                     mismatch: scenario == "mismatch" && offset == 0 ? [.title, .year] : [], artworkID: song.artworkId,
                                     releaseDate: nil,
                                     info: MetadataFileInfo(format: ext.uppercased(), bitrate: libraryOnly ? nil : 256, sampleRate: song.sampleRate ?? 44100,
                                                            bitDepth: song.bitDepth ?? 16, duration: song.duration,
                                                            fileSize: song.fileSize ?? 7_300_000))
        })
    }

    func update(_ request: SongMetadataUpdateRequest) async throws -> SongMetadataResult {
        if scenario == "slow" {
            for _ in request.songIDs { try await Task.sleep(for: .seconds(1)) }
        }
        if scenario == "partial", request.songIDs.count > 1 {
            let failed = SongMetadataFailure(songID: request.songIDs[1], title: songs.first { $0.id == request.songIDs[1] }?.title ?? "",
                                             error: "ファイルを書き込めませんでした: 別の処理が使用中です。")
            return SongMetadataResult(updated: [request.songIDs[0]] + request.songIDs.dropFirst(2), libraryOnly: [], failed: [failed], revision: "debug")
        }
        return SongMetadataResult(updated: request.songIDs, libraryOnly: [], failed: [], revision: "debug")
    }

    func reloadTags(songIDs: [String]) async throws -> SongMetadataResult { SongMetadataResult(updated: songIDs, libraryOnly: [], failed: []) }
    func chooseArtwork() async throws -> ArtworkGrant? { nil }
    func grantDroppedArtwork(path: String) async throws -> ArtworkGrant {
        ArtworkGrant(id: "debug", name: (path as NSString).lastPathComponent)
    }
}

extension DebugLaunch {
    /// `--debug-metadata real` uses Go on a fixture library (`--debug-metadata-songs id,id`, `--debug-metadata-artwork <path|remove>`, `--debug-metadata-save`).
    /// `--debug-metadata single|multi|libraryonly|partial|mismatch|slow` opens the sheet on the first song(s) with the fake backend;
    /// `--debug-metadata-file-tab` opens on the ファイル tab, `--debug-metadata-edit title=X,genre=Y` types into fields first.
    private static func value(after flag: String, in arguments: [String]) -> String? {
        guard let at = arguments.firstIndex(of: flag), arguments.indices.contains(at + 1) else { return nil }
        return arguments[at + 1]
    }

    static func applyMetadata(to model: AppModel, arguments: [String]) {
        guard let index = arguments.firstIndex(of: "--debug-metadata"), arguments.indices.contains(index + 1) else { return }
        let scenario = arguments[index + 1]
        let songs = model.library.index.songs.filter { !$0.isRemote }
        let chosen = scenario == "single" || scenario == "mismatch" ? Array(songs.prefix(1)) : Array(songs.prefix(3))
        guard !chosen.isEmpty else { return }
        // "real" keeps Go behind the sheet (it writes files), so it is limited to a throw-away fixture library.
        if scenario == "real" {
            guard DebugSafety.isFixtureData else {
                FileHandle.standardError.write(Data("[debug] --debug-metadata real refused: UXM_USER_DATA_PATH is not a fixture-data directory\n".utf8))
                return
            }
        } else {
            model.debugMetadataBackend = { FakeMetadataBackend(songs: $0, scenario: scenario) }
        }
        let wanted = value(after: "--debug-metadata-songs", in: arguments).map { Set($0.split(separator: ",").map(String.init)) }
        let targets = wanted.map { ids in songs.filter { ids.contains($0.id) } } ?? chosen
        model.openMetadataEditor(songs: targets)
        if let at = arguments.firstIndex(of: "--debug-metadata-edit"), arguments.indices.contains(at + 1) {
            Task {
                try? await Task.sleep(for: .milliseconds(600))
                guard let store = model.modals.metadataEdit?.store else { return }
                for pair in arguments[at + 1].split(separator: ",") {
                    let parts = pair.split(separator: "=", maxSplits: 1).map(String.init)
                    if parts.count == 2, let field = MetadataField(rawValue: parts[0]) { store.draft.setText(parts[1], for: field) }
                }
                if let art = value(after: "--debug-metadata-artwork", in: arguments) {
                    store.draft.artwork = art == "remove" ? .remove : .replace(ArtworkGrant(id: "debug", name: (art as NSString).lastPathComponent))
                }
                if arguments.contains("--debug-metadata-save") {
                    await store.save()
                    FileHandle.standardError.write(Data("[metadata] saved: failures=\(store.failures.map { "\($0.title): \($0.error)" }) error=\(store.errorMessage ?? "-") toast=\(model.toasts.current?.message ?? "-")\n".utf8))
                }
            }
        }
    }
}
#endif

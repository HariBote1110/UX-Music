import Foundation
import UXMAPIClient
import UXMAPITypes

// 情報を編集 through the contract (P4-K6-M6): `getTrackMetadata` reads, `updateTrackMetadata` and `reloadTrackTags` write
// and answer with a job, and a cover goes `selectLocalFiles` or `grantDroppedFiles` → `importLocalFiles` → `artworkId`.

/// The sheet's calls into Go. `ContractMetadataBackend` is the app's; tests and the debug harness stand in for it.
protocol MetadataEditBackend: Sendable {
    func snapshot(songIDs: [String]) async throws -> MetadataSnapshot
    func update(_ request: SongMetadataUpdateRequest) async throws -> SongMetadataResult
    func reloadTags(songIDs: [String]) async throws -> SongMetadataResult
    /// `selectLocalFiles` for one cover image; nil when the user cancelled.
    func chooseArtwork() async throws -> ArtworkGrant?
    /// `grantDroppedFiles` for one dropped image.
    func grantDroppedArtwork(path: String) async throws -> ArtworkGrant
}

struct ContractMetadataBackend: MetadataEditBackend {
    /// `getTrackMetadata` takes at most this many tracks per call.
    private static let snapshotChunk = 200
    private static let imageFilters = ["jpg", "jpeg", "png", "gif", "bmp", "tif", "tiff", "webp", "heic"]

    private let client: Client
    private let transport: ContractTransport
    private let waiter: ContractJobWaiter
    /// The songs the sheet edits. Their titles, albums and covers come from the library: Go's metadata item does not carry them.
    private let songs: [String: Song]

    init(transport: ContractTransport, songs: [Song] = []) {
        self.transport = transport
        client = ContractClient.make(transport: transport)
        waiter = ContractJobWaiter(client: client, transport: transport)
        self.songs = Dictionary(songs.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
    }

    // MARK: Reading

    func snapshot(songIDs: [String]) async throws -> MetadataSnapshot {
        try await contractCall {
            var revision = ""
            var entries: [SongMetadataEntry] = []
            for chunk in Self.chunks(songIDs, size: Self.snapshotChunk) {
                let result = try await client.getTrackMetadata(.init(body: .json(Components.Schemas.TrackMetadataQuery(trackIds: chunk))))
                    .ok.body.json.result
                revision = result.revision
                entries += result.items.map { SongMetadataEntry(item: $0, song: songs[$0.trackId]) }
            }
            return MetadataSnapshot(revision: revision, entries: entries)
        }
    }

    // MARK: Writing

    func update(_ request: SongMetadataUpdateRequest) async throws -> SongMetadataResult {
        try await contractCall {
            let artworkID = try await artworkPatch(request.artwork)
            var total = SongMetadataResult(updated: [], libraryOnly: [], failed: [])
            var revision = request.expectedRevision
            // A year edit differs per song, so each distinct date is its own update. Each update moves the library revision on,
            // so the next one quotes the revision read after the last.
            for group in Self.groups(of: request.songIDs, dates: request.releaseDates) {
                let body = Components.Schemas.TrackMetadataUpdate(expectedRevision: revision, trackIds: group.ids,
                                                                  patch: try Self.patch(fields: request.fields, releaseDate: group.date),
                                                                  artworkId: artworkID, writeTags: true)
                let job = try await client.updateTrackMetadata(.init(body: .json(body))).accepted.body.json.result
                let outcome = Self.outcome(of: try await finish(job), songs: songs)
                total.updated += outcome.updated
                total.libraryOnly += outcome.libraryOnly
                total.failed += outcome.failed
                revision = try await currentRevision(of: group.ids[0])
            }
            total.revision = revision
            return total
        }
    }

    func reloadTags(songIDs: [String]) async throws -> SongMetadataResult {
        try await contractCall {
            let body = Components.Schemas.TrackSelection(trackIds: songIDs)
            let job = try await client.reloadTrackTags(.init(body: .json(body))).accepted.body.json.result
            return Self.outcome(of: try await finish(job), songs: songs)
        }
    }

    // MARK: Covers

    func chooseArtwork() async throws -> ArtworkGrant? {
        try await contractCall {
            let request = Components.Schemas.FileSelectionRequest(kind: .file, purpose: .artwork, filters: Self.imageFilters, timeoutMilliseconds: nil)
            let selection = try await client.selectLocalFiles(.init(body: .json(request))).ok.body.json.result
            return selection.grants.first.map { ArtworkGrant(id: $0.grantId, name: $0.displayName) }
        }
    }

    func grantDroppedArtwork(path: String) async throws -> ArtworkGrant {
        try await contractCall {
            let selection = try await client.grantDroppedFiles(.init(body: .json(Components.Schemas.DroppedFiles(paths: [path])))).ok.body.json.result
            guard let grant = selection.grants.first else {
                throw ContractFailure(code: "invalid_request", message: "画像ファイルを読み込めませんでした", retryable: false)
            }
            return ArtworkGrant(id: grant.grantId, name: grant.displayName)
        }
    }

    /// The patch for the cover: a replacement is imported first, and its id is sent with the update.
    private func artworkPatch(_ artwork: ArtworkChange?) async throws -> Components.Schemas.IdPatch? {
        switch artwork {
        case nil: nil
        case .remove: .clear(.init(kind: .clear))
        case .replace(let grant): .set(.init(kind: .set, value: try await importArtwork(grantID: grant.id)))
        }
    }

    private func importArtwork(grantID: String) async throws -> String {
        let body = Components.Schemas.LocalFileImport(grantIds: [grantID], purpose: .artwork)
        let job = try await client.importLocalFiles(.init(body: .json(body))).accepted.body.json.result
        let items = try await finish(job)
        for item in items where item.status.rawValue == "succeeded" {
            if case .artworkImportItemResult(let imported)? = item.result { return imported.artworkId }
        }
        throw ContractFailure(code: "internal_error", message: items.first?.error?.message ?? "画像を読み込めませんでした", retryable: false)
    }

    // MARK: Jobs

    /// Waits for a job and returns its items. A job that failed or was cancelled with no items throws its error; with items,
    /// the items say which songs failed.
    private func finish(_ job: Components.Schemas.Job) async throws -> [Components.Schemas.JobItem] {
        let ended = try await waiter.wait(job.jobId)
        let items = try await waiter.items(of: job.jobId)
        if items.isEmpty, ["failed", "cancelled", "interrupted"].contains(ended.status.rawValue) {
            throw ContractFailure(code: ended.error?.code.rawValue ?? ended.status.rawValue,
                                  message: ended.error?.message ?? "処理に失敗しました",
                                  retryable: ended.error?.retryable ?? false)
        }
        return items
    }

    /// The library revision now, read through one of the songs.
    private func currentRevision(of songID: String) async throws -> String {
        try await client.getTrackMetadata(.init(body: .json(Components.Schemas.TrackMetadataQuery(trackIds: [songID])))).ok.body.json.result.revision
    }

    // MARK: Mapping

    /// Items with a library-only change are not failures, even though they carry an error. A song whose item is not a metadata
    /// result (a reload's, for instance) is named by its title only.
    static func outcome(of items: [Components.Schemas.JobItem], songs: [String: Song]) -> SongMetadataResult {
        var result = SongMetadataResult(updated: [], libraryOnly: [], failed: [])
        for item in items {
            var trackID = ""
            var libraryOnly = false
            if case .metadataUpdateItemResult(let update)? = item.result {
                trackID = update.trackId
                libraryOnly = update.libraryOnly
            }
            if libraryOnly {
                result.libraryOnly.append(trackID)
            } else if item.status.rawValue == "succeeded" {
                result.updated.append(trackID)
            } else {
                result.failed.append(SongMetadataFailure(songID: trackID, title: songs[trackID]?.title ?? "",
                                                         error: item.error?.message ?? item.status.rawValue))
            }
        }
        return result
    }

    /// The songs that take the same release date change, in the order given. Only a year edit gives songs different dates.
    static func groups(of songIDs: [String], dates: [String: ReleaseDateChange]) -> [(ids: [String], date: ReleaseDateChange?)] {
        var order: [ReleaseDateChange?] = []
        var ids: [ReleaseDateChange?: [String]] = [:]
        for songID in songIDs {
            let date = dates[songID]
            if ids[date] == nil { order.append(date) }
            ids[date, default: []].append(songID)
        }
        return order.map { (ids[$0] ?? [], $0) }
    }

    /// The `TrackMetadataPatch` for the changed fields. "" clears; an absent field is left alone.
    static func patch(fields: [String: String], releaseDate: ReleaseDateChange?) throws -> Components.Schemas.TrackMetadataPatch {
        var patch = Components.Schemas.TrackMetadataPatch()
        for (key, value) in fields {
            guard let field = MetadataField(rawValue: key) else { continue }
            switch field {
            case .title: patch.title = text(value)
            case .album: patch.albumTitle = text(value)
            case .artist: patch.artistText = text(value)
            case .albumArtist: patch.albumArtistText = text(value)
            case .genre: patch.genreText = text(value)
            case .composer: patch.composerText = text(value)
            case .trackNumber: patch.trackNumber = number(value)
            case .trackTotal: patch.trackTotal = number(value)
            case .discNumber: patch.discNumber = number(value)
            case .discTotal: patch.discTotal = number(value)
            case .year: break // a year edit arrives as the song's release date
            }
        }
        switch releaseDate {
        case nil: break
        case .clear?: patch.releaseDate = .clear(.init(kind: .clear))
        case .set(let date)?:
            guard let precision = Components.Schemas.PartialDate.precisionPayload(rawValue: date.precision) else {
                throw ContractError.malformed("release date precision \(date.precision)")
            }
            let value = Components.Schemas.PartialDate(precision: precision, year: date.year, month: date.month, day: date.day)
            patch.releaseDate = .set(.init(kind: .set, value: value))
        }
        return patch
    }

    private static func text(_ value: String) -> Components.Schemas.StringPatch {
        value.isEmpty ? .clear(.init(kind: .clear)) : .set(.init(kind: .set, value: value))
    }

    private static func number(_ value: String) -> Components.Schemas.IntegerPatch {
        guard let number = Int(value) else { return .clear(.init(kind: .clear)) }
        return .set(.init(kind: .set, value: number))
    }

    private static func chunks(_ ids: [String], size: Int) -> [[String]] {
        stride(from: 0, to: ids.count, by: size).map { Array(ids[$0..<min($0 + size, ids.count)]) }
    }
}

extension SongMetadataEntry {
    /// One `TrackMetadataItem`, with the library's title, album and cover for the song.
    init(item: Components.Schemas.TrackMetadataItem, song: Song?) {
        let metadata = item.metadata
        let technical = metadata.originalTechnicalMetadata
        var values: [MetadataField: String] = [
            .title: song?.title ?? "", .album: song?.album ?? "",
            .artist: metadata.artistText, .albumArtist: metadata.albumArtistText,
            .genre: metadata.genreText, .composer: metadata.composerText,
            .year: metadata.releaseDate.map { String($0.year) } ?? "",
            .trackNumber: Self.count(metadata.trackNumber), .trackTotal: Self.count(metadata.trackTotal),
            .discNumber: Self.count(metadata.discNumber), .discTotal: Self.count(metadata.discTotal)
        ]
        let mismatched = item.mismatchedFields ?? []
        self.init(songID: item.trackId, title: song?.title ?? "", values: values,
                  writableFields: Set(item.writableFields.compactMap(MetadataField.init(writableKey:))),
                  tagWritable: item.tagWritable ?? true, tagReason: item.unwritableReason?.rawValue,
                  mismatch: Set(mismatched.compactMap(MetadataField.init(mismatchKey:))), artworkID: song?.artworkId.flatMap { $0.isEmpty ? nil : $0 },
                  releaseDate: metadata.releaseDate.map {
                      MetadataReleaseDate(precision: $0.precision.rawValue, year: $0.year, month: $0.month, day: $0.day)
                  },
                  info: MetadataFileInfo(format: technical.formatLabel, bitrate: item.bitrateBitsPerSecond.map { $0 / 1000 },
                                         sampleRate: technical.sampleRateHz, bitDepth: technical.bitDepth,
                                         duration: item.durationSeconds, fileSize: technical.byteSize.flatMap { Int($0) }),
                  artworkMismatch: mismatched.contains("artwork"))
    }

    /// Go's zero means no number.
    private static func count(_ value: Int?) -> String {
        guard let value, value > 0 else { return "" }
        return String(value)
    }
}

extension MetadataField {
    /// The name Go gives a field in `writableFields` (and in a patch).
    init?(writableKey key: String) {
        switch key {
        case "title": self = .title
        case "albumTitle": self = .album
        case "artistText": self = .artist
        case "albumArtistText": self = .albumArtist
        case "genreText": self = .genre
        case "composerText": self = .composer
        case "releaseDate": self = .year
        case "trackNumber": self = .trackNumber
        case "trackTotal": self = .trackTotal
        case "discNumber": self = .discNumber
        case "discTotal": self = .discTotal
        default: return nil
        }
    }

    /// The name Go gives a field in `mismatchedFields`. The list fields (`genres`, `composers`) count as their text field.
    init?(mismatchKey key: String) {
        switch key {
        case "title": self = .title
        case "album": self = .album
        case "artistText": self = .artist
        case "albumArtistText": self = .albumArtist
        case "genreText", "genres": self = .genre
        case "composerText", "composers": self = .composer
        case "releaseDate": self = .year
        case "trackNumber": self = .trackNumber
        case "trackTotal": self = .trackTotal
        case "discNumber": self = .discNumber
        case "discTotal": self = .discTotal
        default: return nil
        }
    }
}

/// Waits for a job through the `jobs` topic. The subscription is opened before the job is read, so an end in between is not
/// missed.
struct ContractJobWaiter {
    static let terminalStatuses: Set<String> = ["succeeded", "partiallySucceeded", "failed", "cancelled", "interrupted"]

    let client: Client
    let transport: ContractTransport

    /// Waits until the job ends and returns it, whatever its outcome.
    func wait(_ id: String) async throws -> Components.Schemas.Job {
        while true {
            let subscription = try await transport.subscribe(topics: ["jobs"])
            let job = try await client.getJob(.init(path: .init(id: id))).ok.body.json.result
            if Self.terminalStatuses.contains(job.status.rawValue) { return job }
            var completed = false
            for await frame in subscription.frames {
                if case .data(let data) = frame, case .completed(let jobID, _)? = NormalizeJobEvent.parse(data), jobID == id {
                    completed = true
                    break
                }
            }
            try Task.checkCancellation()
            // The subscription closed without this job ending: read it again after a moment.
            if !completed { try await Task.sleep(for: .seconds(1)) }
        }
    }

    /// Every item of a job, through all pages.
    func items(of id: String) async throws -> [Components.Schemas.JobItem] {
        var items: [Components.Schemas.JobItem] = []
        var cursor: String?
        repeat {
            let page = try await client.listJobItems(.init(path: .init(id: id), query: .init(cursor: cursor, limit: 200))).ok.body.json.result
            items += page.items
            cursor = page.nextCursor
        } while cursor != nil
        return items
    }
}

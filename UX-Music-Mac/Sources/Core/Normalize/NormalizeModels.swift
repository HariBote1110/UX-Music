import Foundation

/// A row's settled state. What is happening right now is `NormalizeRow.busy`, so a cancelled job leaves the old state.
enum NormalizeRowStatus: String, Equatable, Sendable { case pending, analysed, done, error }
enum NormalizeBusy: Equatable, Sendable { case analysing, applying }

/// One file of the 音量をノーマライズ list (`normalizeFiles` in `normalize-view.ts`).
struct NormalizeRow: Identifiable, Equatable, Sendable {
    let id: String
    var path: String
    var name: String
    var loudness: Double?
    var truePeak: Double?
    var status: NormalizeRowStatus = .pending
    var busy: NormalizeBusy?
    var isSelected = true
    /// The failure text, or the note after an apply; the list shows it beside the status.
    var message: String?

    init(id: String, path: String) {
        self.id = id
        self.path = path
        self.name = path.split(separator: "/").last.map(String.init) ?? path
    }
}

/// Loudness values Go keeps (`GetAllLoudnessData`): a plain number (legacy) or `{loudness, truePeak}`.
struct NormalizeStoredLoudness: Equatable, Sendable {
    struct Entry: Equatable, Sendable {
        var loudness: Double
        var truePeak: Double?
    }

    static let empty = NormalizeStoredLoudness(entries: [:])
    private let entries: [String: Entry]

    static func parse(_ value: JSONValue) -> NormalizeStoredLoudness {
        guard case .object(let object) = value else { return .empty }
        var entries: [String: Entry] = [:]
        for (path, raw) in object {
            switch raw {
            case .number(let loudness):
                entries[path] = Entry(loudness: loudness, truePeak: nil)
            case .object(let fields):
                guard case .number(let loudness)? = fields["loudness"] else { continue }
                var peak: Double?
                if case .number(let value)? = fields["truePeak"] { peak = value }
                entries[path] = Entry(loudness: loudness, truePeak: peak)
            default:
                continue
            }
        }
        return NormalizeStoredLoudness(entries: entries)
    }

    /// Go stores a value under several spellings of the path (cleaned, NFC, NFD); try the same here.
    func entry(for path: String) -> Entry? {
        let cleaned = (path as NSString).standardizingPath
        let candidates = [path, path.precomposedStringWithCanonicalMapping, path.decomposedStringWithCanonicalMapping,
                          cleaned, cleaned.precomposedStringWithCanonicalMapping, cleaned.decomposedStringWithCanonicalMapping]
        for candidate in candidates { if let entry = entries[candidate] { return entry } }
        return nil
    }
}

/// `GetLibraryForNormalize` returns the library's songs; only the local ones are files (YouTube songs carry their link as the path).
enum NormalizeLibraryPaths {
    static func paths(from value: JSONValue) -> [String] {
        guard case .array(let songs) = value else { return [] }
        return songs.compactMap { song in
            guard case .object(let fields) = song, case .string(let path)? = fields["path"], path.hasPrefix("/") else { return nil }
            return path
        }
    }
}

/// Which files can be normalised: the formats the Go side lists (`SelectFolderForNormalize`), no hidden files.
enum NormalizeFileFilter {
    static let extensions: Set<String> = ["mp3", "flac", "wav", "m4a", "ogg"]

    static func isSupported(_ path: String) -> Bool {
        let name = (path as NSString).lastPathComponent
        guard !name.hasPrefix(".") else { return false }
        return extensions.contains((name as NSString).pathExtension.lowercased())
    }

    private static func realPath(_ path: String) -> String {
        guard let resolved = realpath(path, nil) else { return path }
        defer { free(resolved) }
        return String(cString: resolved)
    }

    /// Dropped or chosen items: files as they are, folders walked recursively (hidden entries skipped), sorted, no repeats.
    static func collect(from urls: [URL], fileManager: FileManager = .default) -> [String] {
        var found = Set<String>()
        for url in urls {
            var isDirectory: ObjCBool = false
            guard fileManager.fileExists(atPath: url.path, isDirectory: &isDirectory) else { continue }
            if isDirectory.boolValue {
                // The walker reports symlink-resolved paths; keep the spelling the caller gave for the folder.
                let resolvedRoot = Self.realPath(url.path)
                let walker = fileManager.enumerator(at: url, includingPropertiesForKeys: [.isDirectoryKey], options: [.skipsHiddenFiles])
                while let entry = walker?.nextObject() as? URL {
                    guard isSupported(entry.path), (try? entry.resourceValues(forKeys: [.isDirectoryKey]).isDirectory) != true else { continue }
                    found.insert(entry.path.hasPrefix(resolvedRoot) ? url.path + entry.path.dropFirst(resolvedRoot.count) : entry.path)
                }
            } else if isSupported(url.path) {
                found.insert(url.path)
            }
        }
        return found.sorted()
    }
}

/// What the Go worker reports for one file (`result` of `normalize-worker-result`).
struct NormalizeOutcome: Equatable, Sendable, Decodable {
    var success: Bool
    var loudness: Double?
    var truePeak: Double?
    var outputPath: String?
    var error: String?
}

enum NormalizeOutputMode: String, Equatable, Sendable, CaseIterable { case overwrite, folder }

/// The list the view shows, with the rules for merging stored values and worker results into rows.
struct NormalizeRowList: Equatable, Sendable {
    enum SelectionState: Equatable { case none, some, all }

    var rows: [NormalizeRow] = []

    @discardableResult
    mutating func add(paths: [String], stored: NormalizeStoredLoudness = .empty, newID: () -> String = { UUID().uuidString }) -> Int {
        var known = Set(rows.map(\.path))
        var added = 0
        for path in paths where !path.isEmpty {
            let name = (path as NSString).lastPathComponent
            guard !name.hasPrefix("."), known.insert(path).inserted else { continue }
            var row = NormalizeRow(id: newID(), path: path)
            if let entry = stored.entry(for: path) {
                row.status = .analysed
                row.loudness = entry.loudness
                row.truePeak = entry.truePeak
            }
            rows.append(row)
            added += 1
        }
        return added
    }

    mutating func removeAll() { rows.removeAll() }

    /// The row a worker result belongs to: by id, else by path (the id has been coerced on the Wails bridge before).
    func index(id: String?, path: String?) -> Int? {
        if let id, !id.isEmpty, let found = rows.firstIndex(where: { $0.id == id }) { return found }
        if let path, !path.isEmpty { return rows.firstIndex { $0.path == path } }
        return nil
    }

    // MARK: Selection

    mutating func setSelected(_ id: String, _ value: Bool) {
        if let index = rows.firstIndex(where: { $0.id == id }) { rows[index].isSelected = value }
    }
    mutating func setAllSelected(_ value: Bool) {
        for index in rows.indices { rows[index].isSelected = value }
    }
    var selectionState: SelectionState {
        let selected = rows.filter(\.isSelected).count
        if selected == 0 { return .none }
        return selected == rows.count ? .all : .some
    }

    // MARK: Targets of the buttons

    private func idle(_ test: (NormalizeRow) -> Bool) -> [NormalizeRow] { rows.filter { $0.isSelected && $0.busy == nil && test($0) } }
    /// 解析: the selected rows nothing is known about yet, and those whose last attempt failed.
    var analyseCandidates: [NormalizeRow] { idle { $0.status == .pending || $0.status == .error } }
    /// 再解析: rows that already have a value.
    var reanalyseCandidates: [NormalizeRow] { idle { $0.status == .analysed || $0.status == .done } }
    /// 適用: rows with a measured loudness.
    var applyCandidates: [NormalizeRow] { idle { ($0.status == .analysed || $0.status == .done) && $0.loudness != nil } }

    // MARK: Job state

    mutating func markBusy(ids: [String], _ busy: NormalizeBusy) {
        let wanted = Set(ids)
        for index in rows.indices where wanted.contains(rows[index].id) { rows[index].busy = busy }
    }
    mutating func clearBusy() {
        for index in rows.indices { rows[index].busy = nil }
    }

    mutating func record(analysis outcome: NormalizeOutcome, at index: Int) {
        guard rows.indices.contains(index) else { return }
        rows[index].busy = nil
        if Self.isCancelled(outcome) { return }
        if outcome.success, let loudness = outcome.loudness {
            rows[index].status = .analysed
            rows[index].loudness = loudness
            rows[index].truePeak = outcome.truePeak
            rows[index].message = nil
        } else {
            rows[index].status = .error
            rows[index].message = Self.failureText(outcome)
        }
    }

    /// `gain` is what the job applied; `refreshedLoudness` is Go's stored value read back after an in-place apply.
    mutating func record(normalisation outcome: NormalizeOutcome, at index: Int, mode: NormalizeOutputMode, gain: Double?, refreshedLoudness: Double?) {
        guard rows.indices.contains(index) else { return }
        rows[index].busy = nil
        if Self.isCancelled(outcome) { return }
        guard outcome.success else {
            rows[index].status = .error
            rows[index].message = Self.failureText(outcome)
            return
        }
        switch mode {
        case .overwrite:
            // The file itself changed, so it is measured again at its new level (Go moves the stored value by the same gain).
            rows[index].status = .analysed
            if let refreshedLoudness {
                rows[index].loudness = refreshedLoudness
            } else if let gain, let old = rows[index].loudness {
                rows[index].loudness = old + gain
            }
            if let gain, let peak = rows[index].truePeak { rows[index].truePeak = peak + gain }
            rows[index].message = gain.map(NormalizeWording.appliedNote(gain:)) ?? NormalizeWording.appliedNoteWithoutGain
        case .folder:
            rows[index].status = .done
            rows[index].message = outcome.outputPath.flatMap { $0.isEmpty ? nil : NormalizeWording.savedNote(path: $0) }
        }
    }

    /// 中止: Go reports each file it did not get to as a failure with this text; the row simply stays as it was.
    private static func isCancelled(_ outcome: NormalizeOutcome) -> Bool {
        !outcome.success && outcome.error == NormalizeWording.cancelledError
    }

    private static func failureText(_ outcome: NormalizeOutcome) -> String {
        let text = outcome.error?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return text.isEmpty ? NormalizeWording.unknownError : text
    }
}

// MARK: - The contract's view of the list (previewNormalisation / normaliseAudio, grants, jobs)

/// A file or folder the user granted (`FileGrant`), as Go names it: `displayName` is the base name only.
struct NormalizeGrant: Equatable, Sendable {
    let id: String
    let name: String
    let isFolder: Bool

    init(id: String, name: String, isFolder: Bool) {
        self.id = id
        self.name = name
        self.isFolder = isFolder
    }
}

/// One source of the list: a library track, or a grant. The request sends `trackIds` for the first and `grantIds` for the rest.
struct NormalizeSource: Equatable, Sendable {
    enum Kind: Equatable, Sendable { case track, file, folder }
    let id: String
    let kind: Kind
}

/// One item of a preview or apply job, read from `listJobItems`. Preview items carry the measured values; apply items carry
/// `gainDb` as `appliedGainDb` and no measurement. Go decides every number here; the page only shows them.
struct NormalizeItem: Equatable, Sendable {
    enum Status: Equatable, Sendable { case succeeded, failed, skipped }

    let sourceID: String
    let sourcePath: String
    let outputPath: String
    let measuredValue: Double?
    let appliedGainDb: Double
    let clips: Bool
    let reencodesLossy: Bool
    let status: Status
    let error: String?

    init(sourceID: String, sourcePath: String, outputPath: String? = nil, measuredValue: Double? = nil, appliedGainDb: Double = 0,
         clips: Bool = false, reencodesLossy: Bool = false, status: Status = .succeeded, error: String? = nil) {
        self.sourceID = sourceID
        self.sourcePath = sourcePath
        self.outputPath = outputPath ?? sourcePath
        self.measuredValue = measuredValue
        self.appliedGainDb = appliedGainDb
        self.clips = clips
        self.reencodesLossy = reencodesLossy
        self.status = status
        self.error = error
    }
}

/// How a job ended (`jobs.completed`, or the job's status once it is terminal).
struct NormalizeJobEnd: Equatable, Sendable {
    let status: String

    var succeeded: Bool { status == "succeeded" || status == "partiallySucceeded" }
    var cancelled: Bool { status == "cancelled" }
}

/// A `jobs` topic event, for the job it names.
enum NormalizeJobEvent: Equatable, Sendable {
    case itemChanged(jobID: String)
    case completed(jobID: String, status: String)

    /// The event envelope as delivered on the `jobs` topic; other events and other jobs' payloads are not decoded.
    static func parse(_ data: Data) -> NormalizeJobEvent? {
        guard let envelope = try? JSONDecoder().decode(Envelope.self, from: data), let payload = envelope.payload,
              let jobID = payload.jobId, !jobID.isEmpty else { return nil }
        switch payload.kind {
        case "jobs.itemChanged": return .itemChanged(jobID: jobID)
        case "jobs.completed": return .completed(jobID: jobID, status: payload.status ?? "")
        default: return nil
        }
    }

    private struct Envelope: Decodable { let payload: Payload? }
    private struct Payload: Decodable {
        let kind: String
        let jobId: String?
        let status: String?
    }
}

enum NormalizeEntryState: Equatable, Sendable {
    /// Measured by the latest preview; nothing applied yet.
    case measured
    case applied
    case failed
}

/// One row of the list, built from one preview (or apply) item. The id is the source plus the file, since a folder grant
/// yields several rows under one source.
struct NormalizeEntry: Identifiable, Equatable, Sendable {
    let id: String
    let sourceID: String
    let sourcePath: String
    let outputPath: String
    var loudness: Double?
    var gainDb: Double
    var clips: Bool
    var reencodesLossy: Bool
    var state: NormalizeEntryState
    var busy = false
    var message: String?

    init(item: NormalizeItem) {
        id = Self.key(sourceID: item.sourceID, sourcePath: item.sourcePath)
        sourceID = item.sourceID
        sourcePath = item.sourcePath
        outputPath = item.outputPath
        loudness = item.measuredValue
        gainDb = item.appliedGainDb
        clips = item.clips
        reencodesLossy = item.reencodesLossy
        if item.status == .succeeded {
            state = .measured
        } else {
            state = .failed
            message = item.error.flatMap { $0.isEmpty ? nil : $0 } ?? NormalizeWording.unknownError
        }
    }

    static func key(sourceID: String, sourcePath: String) -> String { sourceID + "\n" + sourcePath }

    var name: String { (sourcePath as NSString).lastPathComponent }

    /// Takes the result of this file's apply item. A cancelled item (no result) is left as it was.
    mutating func applied(_ item: NormalizeItem, mode: NormalizeOutputMode) {
        busy = false
        switch item.status {
        case .succeeded:
            state = .applied
            gainDb = item.appliedGainDb
            message = mode == .overwrite ? NormalizeWording.appliedNote(gain: item.appliedGainDb) : NormalizeWording.savedNote(path: item.outputPath)
        case .failed, .skipped:
            state = .failed
            message = item.error.flatMap { $0.isEmpty ? nil : $0 } ?? NormalizeWording.unknownError
        }
    }
}

extension NormalizeWording {
    static let lossyTitle = "再エンコードの警告"
    static let lossyMessage =
        "警告: リストに再エンコードされる形式（MP3・AAC など）のファイルが含まれています。\n\n" +
        "これらの形式の音量調整は再エンコードを伴うため、音質がわずかに劣化する可能性があります。\n" +
        "上書きの場合、この操作は元に戻せません（バックアップ作成時を除く）。\n\n続行しますか？"
    static func previewFailed(_ status: String) -> String { "音量を計算できませんでした（\(status)）" }
    static func jobFailed(_ status: String) -> String { "ノーマライズを完了できませんでした（\(status)）" }
    static func removeTitle(isFolder: Bool, count: Int) -> String {
        isFolder ? "フォルダ全体をリストから削除（\(count)件）" : "リストから削除"
    }
}

/// The tracks of the library that can be normalised (local files; a YouTube song's path is its link).
enum NormalizeLibrarySource {
    static func trackIDs(in songs: [Song]) -> [String] {
        songs.filter { ($0.path ?? "").hasPrefix("/") }.map(\.id)
    }
}

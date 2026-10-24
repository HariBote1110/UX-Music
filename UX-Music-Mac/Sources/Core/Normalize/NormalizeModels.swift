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

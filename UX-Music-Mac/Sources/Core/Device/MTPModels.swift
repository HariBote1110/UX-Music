import Foundation

/// Which way a transfer runs. Go names its events after it (`mtp-upload-*` / `mtp-download-*`).
enum MTPDirection: Equatable, Sendable {
    case upload, download

    /// The verb the progress label and the toasts use.
    var verb: String { self == .upload ? "転送" : "ダウンロード" }
}

/// One storage of a device (`GetMTPDevices` / `mtp-device-connected`: `id`, `free`, `total`, `description`).
struct MTPStorage: Equatable, Sendable, Identifiable {
    let id: UInt32
    let free: Int64
    let total: Int64
    let description: String
}

/// The connected device. The web UI and Go's untransferred scan both use the first storage.
struct MTPConnection: Equatable, Sendable {
    static let fallbackName = "MTP Device"

    var name: String
    var storages: [MTPStorage]

    var primaryStorage: MTPStorage? { storages.first }

    /// `GetMTPDevices` (`device` is null while nothing is connected) and the `mtp-device-connected` payload share one shape.
    static func parse(_ value: JSONValue) -> MTPConnection? {
        guard case .object(let fields) = value, case .object(let device)? = fields["device"] else { return nil }
        let name = MTPJSON.text(device["name"])
        let storages: [MTPStorage]
        if case .array(let items)? = fields["storages"] {
            storages = items.compactMap { item -> MTPStorage? in
                guard case .object(let storage) = item, let id = MTPJSON.integer(storage["id"]), id >= 0, id <= Int64(UInt32.max) else { return nil }
                return MTPStorage(id: UInt32(id), free: MTPJSON.integer(storage["free"]) ?? 0, total: MTPJSON.integer(storage["total"]) ?? 0,
                                  description: MTPJSON.text(storage["description"]) ?? "")
            }
        } else {
            storages = []
        }
        return MTPConnection(name: name.flatMap { $0.isEmpty ? nil : $0 } ?? fallbackName, storages: storages)
    }

    static func parse(data: Data) -> MTPConnection? {
        (try? JSONDecoder().decode(JSONValue.self, from: data)).flatMap { parse($0) }
    }
}

/// One row of an `MTPWalk` result (`FileInfo`: `name`, `path`, `size`, `isFolder`, `date`).
struct MTPFileEntry: Equatable, Sendable, Identifiable {
    var name: String
    var path: String
    var size: Int64
    var isFolder: Bool
    var date: String

    var id: String { path.isEmpty ? name : path }

    /// `{data: [...]}`; Go sends `null` for an empty folder.
    static func parseWalk(_ value: JSONValue) -> [MTPFileEntry] {
        guard case .object(let fields) = value, case .array(let items)? = fields["data"] else { return [] }
        return items.compactMap { item in
            guard case .object(let entry) = item, let name = MTPJSON.text(entry["name"]), !name.isEmpty else { return nil }
            return MTPFileEntry(name: name, path: MTPJSON.text(entry["path"]) ?? "", size: MTPJSON.integer(entry["size"]) ?? 0,
                                isFolder: MTPJSON.flag(entry["isFolder"]), date: MTPJSON.text(entry["date"]) ?? "")
        }
    }
}

/// A library song Go found missing on the device (`untransferredSongs`: the song as sent plus `_reason`).
struct MTPTransferSong: Equatable, Sendable, Identifiable {
    static let unknownReason = "理由不明"

    var id: String?
    var path: String
    var title: String?
    var artist: String?
    var album: String?
    var reason: String

    /// Songs are keyed by their file: that is what Go matches on and what a transfer sends.
    var identity: String { path }
    /// `song.title || path.split('/').pop()`.
    var displayTitle: String {
        if let title, !title.isEmpty { return title }
        return (path as NSString).lastPathComponent
    }
}

/// A file Go found on the device while scanning `/Music/`.
struct MTPDeviceFile: Equatable, Sendable, Identifiable {
    var name: String
    var normalizedName: String
    var size: Int64
    var path: String
    var id: String { path.isEmpty ? name : path }
}

struct MTPUntransferredResult: Equatable, Sendable {
    var songs: [MTPTransferSong]
    var deviceFiles: [MTPDeviceFile]

    static func parse(_ value: JSONValue) -> MTPUntransferredResult {
        guard case .object(let fields) = value else { return MTPUntransferredResult(songs: [], deviceFiles: []) }
        var songs: [MTPTransferSong] = []
        if case .array(let items)? = fields["untransferredSongs"] {
            // The rows are keyed by their file (see `identity`), so a song whose id Go omitted, left empty or
            // repeated falls back to its path: two rows must never share one `Identifiable` id.
            var seenIDs: Set<String> = []
            songs = items.compactMap { item in
                guard case .object(let song) = item, let path = MTPJSON.text(song["path"]), !path.isEmpty else { return nil }
                let reason = MTPJSON.text(song["_reason"]).flatMap { $0.isEmpty ? nil : $0 }
                var id = MTPJSON.text(song["id"]).flatMap { $0.isEmpty ? nil : $0 }
                if id == nil || seenIDs.contains(id!) { id = path }
                seenIDs.insert(id!)
                return MTPTransferSong(id: id, path: path, title: MTPJSON.text(song["title"]), artist: MTPJSON.text(song["artist"]),
                                       album: MTPJSON.text(song["album"]), reason: reason ?? MTPTransferSong.unknownReason)
            }
        }
        var files: [MTPDeviceFile] = []
        if case .array(let items)? = fields["deviceFilesList"] {
            files = items.compactMap { item in
                guard case .object(let file) = item, let name = MTPJSON.text(file["name"]) else { return nil }
                return MTPDeviceFile(name: name, normalizedName: MTPJSON.text(file["normalizedName"]) ?? name,
                                     size: MTPJSON.integer(file["size"]) ?? 0, path: MTPJSON.text(file["path"]) ?? "")
            }
        }
        return MTPUntransferredResult(songs: songs, deviceFiles: files)
    }
}

/// `MTPUploadFilesWithStructure`: how many files went across and how many did not, plus Go's
/// per-file failure reasons (`errors`, at most 20). The reasons used to be dropped here, which
/// left a failed transfer with nothing to show but the counts.
struct MTPUploadResult: Equatable, Sendable {
    var successCount: Int
    var errorCount: Int
    var errors: [String] = []

    static func parse(_ value: JSONValue) -> MTPUploadResult {
        guard case .object(let fields) = value else { return MTPUploadResult(successCount: 0, errorCount: 0) }
        var errors: [String] = []
        if case .array(let items)? = fields["errors"] {
            errors = items.compactMap { MTPJSON.text($0) }
        }
        return MTPUploadResult(successCount: Int(MTPJSON.integer(fields["successCount"]) ?? 0), errorCount: Int(MTPJSON.integer(fields["errorCount"]) ?? 0), errors: errors)
    }
}

/// `mtp-upload-progress` / `mtp-download-progress`: the file in flight and its bytes.
struct MTPTransferProgress: Equatable, Sendable {
    var name: String
    var fullPath: String
    var bytesTransferred: Int64
    var totalBytes: Int64

    static func parse(_ data: Data) -> MTPTransferProgress? {
        guard case .object(let fields)? = try? JSONDecoder().decode(JSONValue.self, from: data) else { return nil }
        let path = MTPJSON.text(fields["fullPath"]) ?? ""
        let name = MTPJSON.text(fields["name"]) ?? (path as NSString).lastPathComponent
        guard !path.isEmpty || !name.isEmpty else { return nil }
        return MTPTransferProgress(name: name, fullPath: path, bytesTransferred: MTPJSON.integer(fields["bytesTransferred"]) ?? 0,
                                   totalBytes: MTPJSON.integer(fields["totalBytes"]) ?? 0)
    }
}

enum MTPPreprocess {
    /// `mtp-*-preprocess` carries `{count}`: how many sources the coming call has.
    static func count(from data: Data) -> Int? {
        guard case .object(let fields)? = try? JSONDecoder().decode(JSONValue.self, from: data) else { return nil }
        return MTPJSON.integer(fields["count"]).map(Int.init)
    }
}

struct MTPProgressEvent: Equatable, Sendable {
    var direction: MTPDirection
    var progress: MTPTransferProgress
}

struct MTPPreprocessEvent: Equatable, Sendable {
    var direction: MTPDirection
    var count: Int
}

/// Tolerant readers: a field of an unexpected kind reads as absent instead of failing the whole payload.
private enum MTPJSON {
    static func text(_ value: JSONValue?) -> String? {
        if case .string(let text)? = value { return text }
        return nil
    }

    static func integer(_ value: JSONValue?) -> Int64? {
        if case .number(let number)? = value, number.isFinite, abs(number) < 9.0e18 { return Int64(number) }
        return nil
    }

    static func flag(_ value: JSONValue?) -> Bool {
        if case .bool(let flag)? = value { return flag }
        return false
    }
}

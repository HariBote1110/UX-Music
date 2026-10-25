import Foundation

/// Reads `GetSongMetadata`'s JSON (`{songs:[{songId, library, fileTags, mismatch, tagWritable, reason, fileInfo, artwork, fileHasArtwork}], merged}`).
/// The values are read one by one so a missing or oddly typed key never fails the whole sheet. `merged` is not used: the draft
/// works out what differs from the library values itself.
extension MetadataSnapshot {
    static func parse(_ value: JSONValue) -> MetadataSnapshot {
        guard case .object(let root) = value, case .array(let songs)? = root["songs"] else { return MetadataSnapshot(entries: []) }
        return MetadataSnapshot(entries: songs.compactMap(entry))
    }

    private static func entry(_ value: JSONValue) -> SongMetadataEntry? {
        guard case .object(let song) = value, let id = text(song["songId"]), !id.isEmpty else { return nil }
        let library = fields(song["library"])
        var info = MetadataFileInfo()
        if case .object(let raw)? = song["fileInfo"] {
            info = MetadataFileInfo(format: text(raw["format"]).flatMap { $0.isEmpty ? nil : $0 },
                                    bitrate: whole(raw["bitrate"]), sampleRate: whole(raw["sampleRate"]), bitDepth: whole(raw["bitDepth"]),
                                    duration: number(raw["duration"]), path: text(raw["path"]).flatMap { $0.isEmpty ? nil : $0 },
                                    fileSize: whole(raw["fileSize"]))
        }
        var mismatch = Set<MetadataField>()
        var artworkMismatch = false
        if case .object(let flags)? = song["mismatch"] {
            for (key, flag) in flags {
                guard case .bool(true) = flag else { continue }
                if key == "artwork" { artworkMismatch = true } else if let field = MetadataField(rawValue: key) { mismatch.insert(field) }
            }
        }
        var fileValues: [MetadataField: String]?
        if case .object(let raw)? = song["fileTags"], !raw.isEmpty { fileValues = fields(song["fileTags"]) }
        var writable = true
        if case .bool(let flag)? = song["tagWritable"] { writable = flag }
        var removable: Bool?
        if case .bool(let flag)? = song["artworkRemovable"] { removable = flag }
        return SongMetadataEntry(songID: id, title: library[.title] ?? "", values: library, fileValues: fileValues, tagWritable: writable,
                                 tagReason: text(song["reason"]).flatMap { $0.isEmpty ? nil : $0 }, mismatch: mismatch,
                                 artworkRemovable: removable, artworkID: text(song["artwork"]).flatMap { $0.isEmpty ? nil : $0 },
                                 info: info, artworkMismatch: artworkMismatch)
    }

    private static func fields(_ value: JSONValue?) -> [MetadataField: String] {
        guard case .object(let raw)? = value else { return [:] }
        var result: [MetadataField: String] = [:]
        for (key, item) in raw {
            if let field = MetadataField(rawValue: key), let item = text(item) { result[field] = item }
        }
        return result
    }

    private static func text(_ value: JSONValue?) -> String? {
        switch value {
        case .string(let text): text
        case .number(let number): number == number.rounded() ? String(Int(number)) : String(number)
        default: nil
        }
    }

    private static func number(_ value: JSONValue?) -> Double? {
        if case .number(let number)? = value, number.isFinite { return number }
        return nil
    }

    private static func whole(_ value: JSONValue?) -> Int? {
        guard let number = number(value), number > 0 else { return nil }
        return Int(number)
    }
}

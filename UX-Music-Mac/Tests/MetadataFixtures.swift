import Foundation
@testable import UX_Music

/// Builders shared by the metadata-edit tests.
func metadataEntry(_ id: String, title: String = "", values: [MetadataField: String] = [:], tagWritable: Bool = true,
                   reason: String? = nil, mismatch: Set<MetadataField> = [], format: String = "mp3", artworkID: String? = nil,
                   releaseDate: MetadataReleaseDate? = nil, writable: Set<MetadataField> = Set(MetadataField.allCases)) -> SongMetadataEntry {
    var all: [MetadataField: String] = [.title: title]
    for (field, value) in values { all[field] = value }
    return SongMetadataEntry(songID: id, title: title, values: all, writableFields: writable, tagWritable: tagWritable, tagReason: reason,
                             mismatch: mismatch, artworkID: artworkID, releaseDate: releaseDate,
                             info: MetadataFileInfo(format: format.uppercased(), bitrate: nil, sampleRate: nil, bitDepth: nil, duration: nil, fileSize: nil))
}

func metadataSong(_ id: String, remote: Bool = false, type: String? = nil) -> Song {
    var object: [String: Any] = ["id": id, "title": id.uppercased(), "artist": "Art", "duration": 61]
    if remote { object["syncAvailability"] = "remote" }
    if let type { object["type"] = type }
    // swiftlint:disable:next force_try
    return try! JSONDecoder().decode(Song.self, from: JSONSerialization.data(withJSONObject: object))
}

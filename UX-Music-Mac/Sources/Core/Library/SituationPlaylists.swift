import Foundation

/// A card of the For You page: one generated playlist from Go's `GetSituationPlaylists`.
struct SituationPlaylist: Equatable, Sendable, Identifiable {
    let key: String
    let title: String
    let description: String?
    let songIDs: [String]
    var id: String { key }
}

enum SituationPlaylists {
    /// Go answers with an object keyed by bucket (`recently_added`, `most_played`, …).
    ///
    /// The cards come out in key order: Go's JSON encoder sorts a map's keys, and the web UI lists the
    /// object in that order.
    static func parse(_ data: Data) -> [SituationPlaylist] {
        guard let entries = try? JSONDecoder().decode([String: Entry].self, from: data) else { return [] }
        return entries.keys.sorted().compactMap { key in
            entries[key].map { entry in
                SituationPlaylist(key: key,
                                  title: entry.title ?? entry.name ?? "",
                                  description: entry.description.flatMap { $0.isEmpty ? nil : $0 },
                                  songIDs: (entry.songs ?? []).compactMap(\.id))
            }
        }
    }

    /// One bucket as Go writes it. The web UI accepts both `{name, songs}` and `{title, songs}`.
    private struct Entry: Decodable {
        let title: String?
        let name: String?
        let description: String?
        let songs: [SongRef]?
    }
    private struct SongRef: Decodable { let id: String? }
}

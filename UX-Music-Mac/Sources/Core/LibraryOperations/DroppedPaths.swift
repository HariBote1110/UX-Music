import Foundation

/// Files dropped on the window (`processDroppedPaths`, init-listeners.ts): lyrics files (.lrc, .txt)
/// are told apart by extension; everything else, folders included, goes to the library scan.
enum DroppedPaths {
    struct Split: Equatable {
        var music: [String] = []
        var lyrics: [String] = []
    }

    private static let lyricsExtensions: Set<String> = [".lrc", ".txt"]

    static func split(_ paths: [String]) -> Split {
        var result = Split()
        for path in paths.map({ $0.trimmingCharacters(in: .whitespacesAndNewlines) }) where !path.isEmpty {
            let ext = path.lastIndex(of: ".").map { String(path[$0...]).lowercased() } ?? ""
            if lyricsExtensions.contains(ext) { result.lyrics.append(path) } else { result.music.append(path) }
        }
        return result
    }
}

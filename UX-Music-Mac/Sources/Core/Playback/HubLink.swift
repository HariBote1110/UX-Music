import Foundation

/// The 「🔗 公式リンクを開く」 button of the now-playing area (`now-playing.ts`): shown when the song has a `hubUrl`.
enum HubLink {
    static let title = "🔗 公式リンクを開く"

    /// Web addresses only: the link is handed to the system browser.
    static func url(from hubUrl: String?) -> URL? {
        guard let text = hubUrl?.trimmingCharacters(in: .whitespacesAndNewlines), !text.isEmpty,
              let url = URL(string: text), let scheme = url.scheme?.lowercased(), scheme == "http" || scheme == "https",
              url.host?.isEmpty == false else { return nil }
        return url
    }
}

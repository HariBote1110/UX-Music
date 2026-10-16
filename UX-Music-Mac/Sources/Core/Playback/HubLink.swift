import Foundation

/// The 「🔗 公式リンクを開く」 button of the now-playing area (`now-playing.ts`): shown when the song has a `hubUrl`.
enum HubLink {
    static let title = ""

    static func url(from hubUrl: String?) -> URL? { nil }
}

import Foundation

/// The album header the page shows above the tracks (`#cd-album-title`, `#cd-album-artist`) and the year the web page never applied.
struct CDAlbumInfo: Equatable, Sendable {
    var title: String
    var artist: String
    var year: Int?

    static let empty = CDAlbumInfo(title: "", artist: "", year: nil)
}

/// A header and the tracks after a metadata source (manual fields, the AI reply) was applied.
/// Empty header fields mean "not given": the store keeps what it had.
struct CDMetadataApplication: Equatable, Sendable {
    var tracks: [CDTrack]
    var album: CDAlbumInfo
}

// MARK: - Rows

/// Where one track of the table stands. The web page had only 待機中 / 吸出し中 / 変換中 / 完了 / エラー; a track left out of the
/// rip and one that a cancel never reached are told apart here.
enum CDTrackStatus: Equatable, Sendable {
    case waiting
    case ripping(Int)
    case encoding
    case completed
    case failed(String?)
    case cancelled
    /// Not selected for this rip.
    case skipped

    init(event: CDRipProgressEvent) {
        switch event.status {
        case .ripping: self = .ripping(Int(max(0, min(100, event.percent)).rounded(.down)))
        case .encoding: self = .encoding
        case .completed: self = .completed
        case .error: self = .failed(event.error)
        case .cancelled: self = .cancelled
        }
    }

    var label: String {
        switch self {
        case .waiting: "待機中"
        case .ripping(let percent): "吸出し中… \(percent)%"
        case .encoding: "変換中…"
        case .completed: "完了"
        case .failed: "エラー"
        case .cancelled: "中止"
        case .skipped: "対象外"
        }
    }

    var isSettled: Bool {
        switch self {
        case .completed, .failed, .cancelled, .skipped: true
        case .waiting, .ripping, .encoding: false
        }
    }
}

/// One line of the table: the track, whether it is part of the rip (the web page always ripped every track), and how it went.
struct CDRipRow: Identifiable, Equatable, Sendable {
    var track: CDTrack
    var isSelected = true
    var status: CDTrackStatus = .waiting

    var id: Int { track.number }
}

enum CDRipPlan {
    enum SelectionState: Equatable { case none, some, all }

    /// `tracksToRip`: the selected tracks in disc order.
    static func tracksToRip(_ rows: [CDRipRow]) -> [CDTrack] {
        rows.filter(\.isSelected).map(\.track).sorted { $0.number < $1.number }
    }

    static func selection(of rows: [CDRipRow]) -> SelectionState {
        let selected = rows.filter(\.isSelected).count
        if selected == 0 { return .none }
        return selected == rows.count ? .all : .some
    }
}

// MARK: - Progress

/// How far the rip is, from the per-track events. A ripping track counts by its percent (up to 90%: the encode still follows),
/// an encoding one is nearly done, and a track that ended in any way counts fully.
struct CDRipProgress: Equatable, Sendable {
    private(set) var states: [Int: CDTrackStatus]
    private var active: (number: Int, status: CDTrackStatus)?

    init(trackNumbers: [Int]) {
        states = Dictionary(trackNumbers.map { ($0, CDTrackStatus.waiting) }, uniquingKeysWith: { first, _ in first })
    }

    static func == (lhs: CDRipProgress, rhs: CDRipProgress) -> Bool {
        lhs.states == rhs.states && lhs.active?.number == rhs.active?.number && lhs.active?.status == rhs.active?.status
    }

    var total: Int { states.count }
    var completedCount: Int { states.values.filter(\.isSettled).count }
    var countText: String { "\(completedCount) / \(total) 曲" }

    mutating func apply(_ event: CDRipProgressEvent) {
        guard states[event.trackNumber] != nil else { return }
        let status = CDTrackStatus(event: event)
        states[event.trackNumber] = status
        switch status {
        case .ripping, .encoding: active = (event.trackNumber, status)
        default: if active?.number == event.trackNumber { active = nil }
        }
    }

    var fraction: Double {
        guard total > 0 else { return 0 }
        let sum = states.values.reduce(0.0) { partial, status in
            switch status {
            case .waiting: partial
            case .ripping(let percent): partial + Double(percent) / 100 * 0.9
            case .encoding: partial + 0.95
            case .completed, .failed, .cancelled, .skipped: partial + 1
            }
        }
        return min(1, sum / Double(total))
    }

    /// `#cd-progress-text`.
    var statusLine: String {
        guard let active else { return "準備中…" }
        switch active.status {
        case .ripping(let percent): return "Track \(active.number) を吸出し中… (\(percent)%)"
        case .encoding: return "Track \(active.number) を変換中…"
        default: return "準備中…"
        }
    }
}

// MARK: - Wording

enum CDRipWording {
    static let noDisc = "CD が見つかりません。ディスクを入れてから再読込してください。"
    static let driveBusy = "CD を読み込めません。ほかのアプリ（ミュージックなど）が CD を使っていないか確認してから再読込してください。"
    static let discInserted = "CD が入りました"
    static let emptyDetail = "CD を入れると自動で読み込みます。うまくいかないときは「再読込」を押してください。"
    static let ejected = "ディスクを取り出しました。"
    static let unknownError = "原因不明のエラーです"
    static let scanning = "ドライブをスキャン中…"
    static let searching = "検索中…"
    static let fetchingDetails = "詳細情報を取得中…"
    static let autoSearching = "自動検索中…"
    static let nothingFound = "見つかりませんでした。"
    static let autoNothingFound = "自動検索で見つかりませんでした。キーワードで検索してください。"
    static let vocaHint = "キーワードを入力して検索してください"
    static let lookupFailed = "メタデータ検索中にエラーが発生しました。"
    static let notFoundHint = "メタデータが見つかりませんでした。手動で検索してください。"
    static let chooseCandidate = "複数の候補が見つかりました。選択してください。"
    static let applying = "メタデータが見つかりました。適用中…"
    static let applied = "メタデータを適用しました。"
    static let appliedVocaDB = "VocaDB のメタデータを適用しました。"
    static let appliedManual = "手入力のメタデータを適用しました。"
    static let appliedAI = "AIメタデータを適用しました。"
    static let copied = "コピーしました"
    static let copyFailed = "クリップボードへのコピーに失敗しました。"

    static func detected(_ count: Int) -> String { "\(count) トラック検出。メタデータを検索中…" }
    static func applyFailed(_ reason: String) -> String { "情報の適用に失敗しました: \(reason)" }
    static func startFailed(_ reason: String) -> String { "取り込みを開始できませんでした: \(reason)" }
    static func ejectFailed(_ reason: String) -> String { "取り出せませんでした: \(reason)" }

    static func importButton(selected: Int, total: Int) -> String {
        selected == total ? "CDを取り込む" : "選択した \(selected) 曲を取り込む"
    }

    static func summary(_ result: CDRipResult) -> String {
        if result.cancelled {
            return result.count > 0 ? "取り込みを中止しました（\(result.count) 曲は取り込み済み）" : "取り込みを中止しました"
        }
        if result.count == 0, !result.failed.isEmpty { return "取り込みに失敗しました（失敗 \(result.failed.count) 曲）" }
        if result.count == 0 { return "取り込める曲がありませんでした" }
        if !result.failed.isEmpty { return "\(result.count) 曲を取り込みました（失敗 \(result.failed.count) 曲）" }
        return "\(result.count) 曲を取り込みました"
    }

    static func failureLine(_ failure: CDRipFailure) -> String {
        let reason = failure.error.isEmpty ? unknownError : failure.error
        return failure.title.isEmpty ? "Track \(failure.trackNumber): \(reason)" : "Track \(failure.trackNumber)「\(failure.title)」: \(reason)"
    }
}

// MARK: - Manual fields

enum CDManualMetadataError: Error, Equatable {
    case missingNames, invalidYear

    var message: String {
        switch self {
        case .missingNames: "アルバム名またはアーティスト名を入力してください。"
        case .invalidYear: "年は 1900〜2099 の数字で入力してください。"
        }
    }
}

/// 手入力 → 適用 (`applyManualFields`), now with the year.
enum CDManualMetadata {
    static func apply(album: String, artist: String, yearText: String, to tracks: [CDTrack]) -> Result<CDMetadataApplication, CDManualMetadataError> {
        let album = album.trimmingCharacters(in: .whitespacesAndNewlines)
        let artist = artist.trimmingCharacters(in: .whitespacesAndNewlines)
        let yearText = yearText.trimmingCharacters(in: .whitespacesAndNewlines)
        if album.isEmpty && artist.isEmpty { return .failure(.missingNames) }
        var year: Int?
        if !yearText.isEmpty {
            guard let parsed = CDYear.valid(Int(yearText)) else { return .failure(.invalidYear) }
            year = parsed
        }
        let updated = tracks.map { track -> CDTrack in
            var track = track
            if !album.isEmpty { track.album = album }
            if !artist.isEmpty { track.artist = artist; track.albumArtist = artist }
            if let year { track.year = year }
            return track
        }
        return .success(CDMetadataApplication(tracks: updated, album: CDAlbumInfo(title: album, artist: artist, year: year)))
    }
}

// MARK: - AI

enum CDAiMetadataError: Error, Equatable {
    case empty, invalidJSON, missingTracks

    var message: String {
        switch self {
        case .empty: "JSONをペーストしてください。"
        case .invalidJSON: "JSONの解析に失敗しました。AIの返答をそのままペーストしてください。"
        case .missingTracks: "tracks フィールドが見つかりません。"
        }
    }
}

/// The reply of an AI the user asked with `prompt` (`buildAiPrompt` / `applyAiJson`).
struct CDAiMetadata: Equatable, Sendable {
    struct Track: Equatable, Sendable {
        var number: Int
        var title: String
        var artist: String
    }

    var artist: String
    var album: String
    var year: Int?
    var tracks: [Track]

    /// The prompt text of the web page, character for character; the schema is what `JSON.stringify(…, null, 2)` printed.
    static func prompt(trackCount: Int) -> String {
        let shown = max(trackCount, 1)
        var schema = ["{", "  \"artist\": \"アーティスト名\",", "  \"album\": \"アルバム名\",", "  \"year\": 2024,", "  \"tracks\": ["]
        for number in 1 ... shown {
            schema += ["    {", "      \"number\": \(number),", "      \"title\": \"曲名\",",
                       "      \"artist\": \"アーティスト名（アルバムアーティストと同じ場合も明記）\"", number < shown ? "    }," : "    }"]
        }
        schema += ["  ]", "}"]
        return """
        あなたはCDのメタデータ抽出の専門家です。
        添付した画像（CDジャケット・帯・ブックレット等）から以下のJSONスキーマに従いメタデータを抽出してください。

        ルール:
        - tracksは必ず\(trackCount)件にしてください
        - 不明な値は空文字にしてください（nullや省略は不可）
        - コードブロックなし・JSONのみを返してください
        - 日本語の情報があれば日本語を優先してください

        スキーマ:
        \(schema.joined(separator: "\n"))
        """
    }

    /// The reply as pasted: a code fence around it is dropped, the rest must be a JSON object with a `tracks` array.
    static func parse(_ raw: String) -> Result<CDAiMetadata, CDAiMetadataError> {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { return .failure(.empty) }
        var cleaned = trimmed
        for (pattern, template) in [("^```[a-z]*\\n?", ""), ("\\n?```$", "")] {
            if let expression = try? NSRegularExpression(pattern: pattern, options: .caseInsensitive) {
                cleaned = expression.stringByReplacingMatches(in: cleaned, range: NSRange(cleaned.startIndex..., in: cleaned), withTemplate: template)
            }
        }
        cleaned = cleaned.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let object = (try? JSONSerialization.jsonObject(with: Data(cleaned.utf8))) as? [String: Any] else { return .failure(.invalidJSON) }
        guard let entries = object["tracks"] as? [Any] else { return .failure(.missingTracks) }
        let tracks = entries.compactMap { entry -> Track? in
            guard let fields = entry as? [String: Any], let number = integer(fields["number"]) else { return nil }
            return Track(number: number, title: fields["title"] as? String ?? "", artist: fields["artist"] as? String ?? "")
        }
        return .success(CDAiMetadata(artist: object["artist"] as? String ?? "", album: object["album"] as? String ?? "",
                                     year: CDYear.valid(integer(object["year"])), tracks: tracks))
    }

    private static func integer(_ value: Any?) -> Int? {
        if let text = value as? String { return Int(text.trimmingCharacters(in: .whitespaces)) }
        if let number = value as? NSNumber, CFGetTypeID(number) != CFBooleanGetTypeID() {
            let double = number.doubleValue
            return double == double.rounded() ? number.intValue : nil
        }
        return nil
    }

    /// The reply onto the tracks. Titles and artists fill the tracks the reply names; the album, the year and an artist
    /// override go to every track. A value the user typed into an override wins over the reply.
    func apply(to tracks: [CDTrack], albumOverride: String, artistOverride: String) -> CDMetadataApplication {
        let albumOverride = albumOverride.trimmingCharacters(in: .whitespacesAndNewlines)
        let artistOverride = artistOverride.trimmingCharacters(in: .whitespacesAndNewlines)
        let finalAlbum = albumOverride.isEmpty ? album : albumOverride
        let finalArtist = artistOverride.isEmpty ? artist : artistOverride
        let named = Dictionary(self.tracks.map { ($0.number, $0) }, uniquingKeysWith: { first, _ in first })
        let updated = tracks.map { track -> CDTrack in
            var track = track
            if let reply = named[track.number] {
                if !reply.title.isEmpty { track.title = reply.title }
                if !reply.artist.isEmpty { track.artist = reply.artist }
            }
            if !artistOverride.isEmpty { track.artist = artistOverride; track.albumArtist = artistOverride }
            if !finalAlbum.isEmpty { track.album = finalAlbum }
            if let year { track.year = year }
            return track
        }
        return CDMetadataApplication(tracks: updated, album: CDAlbumInfo(title: finalAlbum, artist: finalArtist, year: year))
    }
}

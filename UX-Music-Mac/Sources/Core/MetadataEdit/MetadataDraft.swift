import Foundation

/// The working copy behind 情報を編集: one text per field, whether it is mixed across the songs, and which fields the
/// user changed. Only changed fields reach Go.
struct MetadataDraft: Equatable, Sendable {
    private struct FieldState: Equatable, Sendable {
        /// The common value; nil when the songs differ.
        var original: String?
        var text: String
        /// A mixed field emptied on purpose (an empty text alone means untouched).
        var cleared = false
    }

    private var states: [MetadataField: FieldState] = [:]
    private let entries: [SongMetadataEntry]
    var artwork: ArtworkChange?

    init(entries: [SongMetadataEntry]) {
        self.entries = entries
        for field in MetadataField.allCases {
            let values = Set(entries.map { Self.normalised($0.value(field), for: field) })
            if values.count <= 1 {
                let value = values.first ?? ""
                states[field] = FieldState(original: value, text: value)
            } else {
                states[field] = FieldState(original: nil, text: "")
            }
        }
    }

    // MARK: Reading

    func text(_ field: MetadataField) -> String { states[field]?.text ?? "" }
    func isMixed(_ field: MetadataField) -> Bool { states[field]?.original == nil }

    /// Whether Go accepts `field` for every song in the sheet. The others are shown disabled.
    func isWritable(_ field: MetadataField) -> Bool { entries.allSatisfy { $0.writableFields.contains(field) } }

    func isEdited(_ field: MetadataField) -> Bool {
        guard let state = states[field] else { return false }
        let value = Self.normalised(state.text, for: field)
        if let original = state.original { return value != original }
        return state.cleared || !value.isEmpty
    }

    var editedFields: [MetadataField] { MetadataField.allCases.filter(isEdited) }
    var hasChanges: Bool { !editedFields.isEmpty || artwork != nil }
    var canSave: Bool { hasChanges && errors.isEmpty }

    // MARK: Editing

    mutating func setText(_ text: String, for field: MetadataField) {
        states[field]?.text = text
        if !text.isEmpty { states[field]?.cleared = false }
    }

    /// Empties a field on purpose (for a mixed field this means "clear it on every song").
    mutating func clear(_ field: MetadataField) {
        states[field]?.text = ""
        states[field]?.cleared = true
    }

    mutating func revert(_ field: MetadataField) {
        guard let original = states[field]?.original else { states[field]?.text = ""; states[field]?.cleared = false; return }
        states[field] = FieldState(original: original, text: original)
    }

    // MARK: Validation

    /// A message per invalid field. Fields the user did not touch are never reported.
    var errors: [MetadataField: String] {
        var found: [MetadataField: String] = [:]
        for field in editedFields where field.isNumeric {
            let value = Self.normalised(text(field), for: field)
            if value.isEmpty { continue }
            guard let number = Int(value), number >= 1, value.allSatisfy(\.isASCII), value.allSatisfy(\.isNumber) else {
                found[field] = field == .year ? "年は 1〜9999 の整数で入力してください" : "1 以上の整数を入力してください"
                continue
            }
            if field == .year, number > 9999 { found[field] = "年は 1〜9999 の整数で入力してください" }
        }
        for (number, total) in [(MetadataField.trackNumber, MetadataField.trackTotal), (.discNumber, .discTotal)]
        where (isEdited(number) || isEdited(total)) && found[total] == nil && found[number] == nil {
            if let n = effectiveNumber(number), let t = effectiveNumber(total), t < n { found[total] = "総数は番号以上にしてください" }
        }
        return found
    }

    /// The number a field will have after saving; nil when empty, mixed and untouched, or not a number.
    private func effectiveNumber(_ field: MetadataField) -> Int? {
        guard let state = states[field] else { return nil }
        if isEdited(field) { return Int(Self.normalised(state.text, for: field)) }
        return state.original.flatMap { Int($0) }
    }

    // MARK: Request

    /// The save for `songIDs`. A year edit becomes one release date per song (see `releaseDate(year:keeping:)`); the year is
    /// not in `fields`.
    func request(songIDs: [String], expectedRevision: String) -> SongMetadataUpdateRequest {
        var fields: [String: String] = [:]
        for field in editedFields where field != .year { fields[field.rawValue] = Self.normalised(text(field), for: field) }
        var releaseDates: [String: ReleaseDateChange] = [:]
        if isEdited(.year) {
            let year = Self.normalised(text(.year), for: .year)
            for entry in entries where songIDs.contains(entry.songID) {
                releaseDates[entry.songID] = Self.releaseDate(year: year, keeping: entry.releaseDate)
            }
        }
        return SongMetadataUpdateRequest(songIDs: songIDs, expectedRevision: expectedRevision, fields: fields,
                                         releaseDates: releaseDates, artwork: artwork)
    }

    /// The release date a year edit gives one song. An empty year clears it. A song without a date gets the year alone; a
    /// song with one keeps its precision, and the month and day that precision has.
    static func releaseDate(year: String, keeping current: MetadataReleaseDate?) -> ReleaseDateChange {
        guard let number = Int(year) else { return .clear }
        guard let current else { return .set(MetadataReleaseDate(precision: "year", year: number)) }
        return .set(MetadataReleaseDate(precision: current.precision, year: number,
                                        month: current.precision == "year" ? nil : current.month,
                                        day: current.precision == "day" ? current.day : nil))
    }

    // MARK: Notices

    var libraryOnlyCount: Int { entries.filter { !$0.tagWritable }.count }
    var allLibraryOnly: Bool { !entries.isEmpty && libraryOnlyCount == entries.count }
    var totalCount: Int { entries.count }

    /// Trimmed; a number without leading zeros ("03" is "3"). Anything that is not a number is kept as typed.
    static func normalised(_ text: String, for field: MetadataField) -> String {
        // Go refuses control characters inside a value; a stray tab or line break becomes a space.
        let flattened = String(String.UnicodeScalarView(text.unicodeScalars.map { $0.value < 0x20 || $0.value == 0x7F ? " " : $0 }))
        let trimmed = flattened.trimmingCharacters(in: .whitespacesAndNewlines)
        guard field.isNumeric, !trimmed.isEmpty, trimmed.allSatisfy(\.isASCII), trimmed.allSatisfy(\.isNumber), let number = Int(trimmed) else { return trimmed }
        return String(number)
    }
}

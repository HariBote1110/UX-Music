import Foundation

/// A collection's default shuffle (`collection-shuffle.ts`): unset follows the global setting.
enum ShufflePreference: Hashable, Sendable {
    case unset, on, off

    enum Icon: Equatable, Sendable { case neutral, shuffle, ordered }

    static let menuOrder: [ShufflePreference] = [.unset, .on, .off]

    /// From the contract's `shuffle`: `inherit` (and anything unknown) is unset.
    init(contractValue: String?) {
        switch contractValue {
        case "on": self = .on
        case "off": self = .off
        default: self = .unset
        }
    }

    /// The contract's `shuffle` value; unset is `inherit`.
    var contractValue: String {
        switch self {
        case .unset: "inherit"
        case .on: "on"
        case .off: "off"
        }
    }

    var label: String {
        switch self {
        case .unset: "未設定（通常の設定に従う）"
        case .on: "シャッフル"
        case .off: "順番通り"
        }
    }

    var icon: Icon {
        switch self {
        case .unset: .neutral
        case .on: .shuffle
        case .off: .ordered
        }
    }

    var tooltip: String { "既定のシャッフル: \(label)" }
    var accessibilityLabel: String { "既定のシャッフル設定（現在: \(label)）" }
}

/// A playlist or album, by its contract id. Titles are not unique, so the id is the key.
struct CollectionRef: Hashable, Sendable {
    enum Kind: String, Sendable { case album, playlist }
    let kind: Kind
    /// The album id or the playlist id.
    let key: String
}

/// The default shuffle of each collection, by collection id, as the contract holds it. Absent means unset.
struct ShufflePreferences: Equatable, Sendable {
    private var values: [String: ShufflePreference]

    init(_ values: [String: ShufflePreference] = [:]) {
        self.values = values.filter { $0.value != .unset }
    }

    func preference(for ref: CollectionRef) -> ShufflePreference { values[ref.key] ?? .unset }

    mutating func set(_ preference: ShufflePreference, for ref: CollectionRef) {
        values[ref.key] = preference == .unset ? nil : preference
    }
}

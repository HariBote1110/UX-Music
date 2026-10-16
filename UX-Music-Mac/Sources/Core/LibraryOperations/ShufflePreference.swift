import Foundation

/// A collection's default shuffle (`collection-shuffle.ts`): unset follows the global setting.
enum ShufflePreference: Equatable, Sendable {
    case unset, on, off

    enum Icon: Equatable, Sendable { case neutral, shuffle, ordered }

    static let menuOrder: [ShufflePreference] = [.unset, .on, .off]

    init(goValue: String?) {
        switch goValue {
        case "on": self = .on
        case "off": self = .off
        default: self = .unset
        }
    }

    /// What `SetCollectionShufflePreference` takes; "" clears the entry.
    var goValue: String {
        switch self {
        case .unset: ""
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

struct CollectionRef: Hashable, Sendable {
    enum Kind: String, Sendable { case album, playlist }
    let kind: Kind
    let key: String

    /// `kind` as `QueuePlaySongIDs` and `SetCollectionShufflePreference` take it.
    var kindName: String { kind.rawValue }
    /// The key Go stores the preference under.
    var storeKey: String { "\(kind.rawValue):\(key)" }
}

/// What `GetCollectionShufflePreferences` returned. Entries Go would not write are ignored.
struct ShufflePreferences: Equatable, Sendable {
    private var values: [String: ShufflePreference] = [:]

    init(raw: [String: String] = [:]) {
        for (key, value) in raw where key.hasPrefix("album:") || key.hasPrefix("playlist:") {
            let preference = ShufflePreference(goValue: value)
            if preference != .unset { values[key] = preference }
        }
    }

    func preference(for ref: CollectionRef) -> ShufflePreference { values[ref.storeKey] ?? .unset }

    mutating func set(_ preference: ShufflePreference, for ref: CollectionRef) {
        values[ref.storeKey] = preference == .unset ? nil : preference
    }
}

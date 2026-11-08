import Foundation

/// The Mac's own display preferences, which Go does not hold: kept in the app's UserDefaults.
struct DisplayPreferences {
    private enum Key {
        static let visualiserMode = "visualiserMode"
        static let gridDensity = "gridDensity"
        static let enableEasterEggs = "enableEasterEggs"
    }

    /// The app's own defaults; a test passes its own suite instead.
    static var standard: DisplayPreferences { DisplayPreferences(defaults: .standard) }

    let defaults: UserDefaults

    /// `active` (default) or `static`.
    var visualiserMode: String {
        get { defaults.string(forKey: Key.visualiserMode) ?? "active" }
        nonmutating set { defaults.set(newValue, forKey: Key.visualiserMode) }
    }

    var gridDensity: GridDensity {
        get { GridDensity(storedValue: defaults.string(forKey: Key.gridDensity) ?? "") }
        nonmutating set { defaults.set(newValue.rawValue, forKey: Key.gridDensity) }
    }

    /// On unless switched off explicitly.
    var enableEasterEggs: Bool {
        get { defaults.object(forKey: Key.enableEasterEggs) as? Bool ?? true }
        nonmutating set { defaults.set(newValue, forKey: Key.enableEasterEggs) }
    }
}

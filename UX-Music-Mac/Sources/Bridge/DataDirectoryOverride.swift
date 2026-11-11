import Foundation

/// Lets a second build of the app keep its own data directory. The build setting `UXM_DATA_DIRECTORY_NAME`
/// reaches the app as Info.plist key `UXMDataDirectoryName`; this maps that name to the core's start config.
enum DataDirectoryOverride {
    static let infoKey = "UXMDataDirectoryName"

    /// Letters, digits, `-`, `_` and `.`; `.` and `..` are rejected so the name cannot leave Application Support.
    static func isValidName(_ name: String) -> Bool {
        guard !name.isEmpty, name != ".", name != ".." else { return false }
        return name.unicodeScalars.allSatisfy { scalar in
            switch scalar {
            case "a"..."z", "A"..."Z", "0"..."9", "-", "_", ".":
                return true
            default:
                return false
            }
        }
    }

    /// `{"userDataPath": "<applicationSupport>/<name>"}`, or nil when there is no valid name (the default location).
    static func startConfigJSON(name: String?, applicationSupport: URL) -> String? {
        guard let name, isValidName(name) else { return nil }
        let path = applicationSupport.appendingPathComponent(name, isDirectory: true).path
        guard let data = try? JSONSerialization.data(withJSONObject: ["userDataPath": path], options: [.sortedKeys]) else {
            return nil
        }
        return String(decoding: data, as: UTF8.self)
    }

    /// The start config for the running app, read from its Info.plist; nil keeps the default location.
    static func currentStartConfigJSON(bundle: Bundle = .main) -> String? {
        guard let applicationSupport = try? FileManager.default.url(
            for: .applicationSupportDirectory, in: .userDomainMask, appropriateFor: nil, create: false
        ) else { return nil }
        return startConfigJSON(name: bundle.object(forInfoDictionaryKey: infoKey) as? String, applicationSupport: applicationSupport)
    }
}

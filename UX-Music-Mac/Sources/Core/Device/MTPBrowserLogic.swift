import Foundation

/// Path handling of the storage browser (`mtp-browser.ts`).
enum MTPBrowserPaths {
    struct Crumb: Equatable, Sendable, Identifiable {
        var title: String
        var path: String
        var isCurrent: Bool
        var id: String { path }
    }

    private static func components(of path: String) -> [String] { path.split(separator: "/").map(String.init) }

    /// `device / Music / Artist`: every crumb opens its own folder, the last one is where the browser is.
    static func crumbs(path: String, deviceName: String) -> [Crumb] {
        let parts = components(of: path)
        var crumbs = [Crumb(title: deviceName.isEmpty ? "デバイス" : deviceName, path: "/", isCurrent: parts.isEmpty)]
        var accumulated = ""
        for (index, part) in parts.enumerated() {
            accumulated += "/" + part
            crumbs.append(Crumb(title: part, path: accumulated, isCurrent: index == parts.count - 1))
        }
        return crumbs
    }

    /// Go's `path`, or the folder's path plus the name when it sent none.
    static func childPath(of entry: MTPFileEntry, in current: String) -> String {
        if !entry.path.isEmpty { return entry.path }
        var base = current
        while base.hasSuffix("/") { base.removeLast() }
        return base.isEmpty ? "/\(entry.name)" : "\(base)/\(entry.name)"
    }

    /// Folders first, then by name (`localeCompare`).
    static func sorted(_ entries: [MTPFileEntry]) -> [MTPFileEntry] {
        entries.sorted { lhs, rhs in
            if lhs.isFolder != rhs.isFolder { return lhs.isFolder }
            return lhs.name.localizedCompare(rhs.name) == .orderedAscending
        }
    }
}

/// `getFileIcon` / `getFileType` and the size column. The icons are SF Symbol
/// names, drawn by the browser rows: the web UI's emoji do not belong in the UI.
enum MTPFileKind {
    private static let symbols: [String: String] = {
        var map: [String: String] = [:]
        for ext in ["mp3", "flac", "m4a", "wav", "ogg", "aac", "wma"] { map[ext] = "music.note" }
        for ext in ["jpg", "jpeg", "png", "gif", "webp", "bmp"] { map[ext] = "photo" }
        for ext in ["mp4", "mkv", "avi", "mov", "wmv"] { map[ext] = "film" }
        for ext in ["pdf", "doc", "docx", "txt", "rtf"] { map[ext] = "doc.text" }
        for ext in ["zip", "rar", "7z", "tar", "gz"] { map[ext] = "archivebox" }
        return map
    }()

    private static func fileExtension(of name: String) -> String? {
        guard let dot = name.lastIndex(of: ".") else { return nil }
        let ext = name[name.index(after: dot)...]
        return ext.isEmpty ? nil : String(ext)
    }

    static func symbolName(for entry: MTPFileEntry) -> String {
        if entry.isFolder { return "folder" }
        return fileExtension(of: entry.name).flatMap { symbols[$0.lowercased()] } ?? "doc"
    }

    static func typeLabel(for entry: MTPFileEntry) -> String {
        if entry.isFolder { return "フォルダ" }
        return fileExtension(of: entry.name)?.uppercased() ?? "ファイル"
    }

    static func sizeLabel(for entry: MTPFileEntry) -> String { entry.isFolder ? "" : MTPByteFormat.string(entry.size) }
}

/// Back / forward over the folders visited. Visiting a new folder drops what was ahead.
struct MTPBrowserHistory: Equatable, Sendable {
    private var paths: [String]
    private var index = 0

    init(initial: String) { paths = [initial] }

    var current: String { paths[index] }
    var canGoBack: Bool { index > 0 }
    var canGoForward: Bool { index < paths.count - 1 }

    mutating func visit(_ path: String) {
        paths = Array(paths[...index]) + [path]
        index = paths.count - 1
    }

    mutating func back() -> String? {
        guard canGoBack else { return nil }
        index -= 1
        return paths[index]
    }

    mutating func forward() -> String? {
        guard canGoForward else { return nil }
        index += 1
        return paths[index]
    }
}

/// The browser's multi-selection, keyed by device path (a `Set` of `data-path`s in the web UI).
struct MTPSelection: Equatable, Sendable {
    /// How a click acts, decided by the modifier keys: ⌘ (or Ctrl) toggles, ⇧ extends, otherwise it replaces.
    enum ClickKind: Equatable, Sendable {
        case replace, toggle, range

        init(command: Bool, shift: Bool) {
            if command { self = .toggle } else if shift { self = .range } else { self = .replace }
        }
    }

    private(set) var paths = Set<String>()

    var isEmpty: Bool { paths.isEmpty }
    var count: Int { paths.count }
    func contains(_ path: String) -> Bool { paths.contains(path) }

    mutating func selectOnly(_ path: String) { paths = [path] }

    mutating func toggle(_ path: String) {
        if paths.contains(path) { paths.remove(path) } else { paths.insert(path) }
    }

    /// From the last selected row in list order to `path`, added to the selection (what the web UI does).
    mutating func selectRange(to path: String, in order: [String]) {
        guard let clicked = order.firstIndex(of: path) else { return }
        guard let last = order.lastIndex(where: paths.contains) else {
            selectOnly(path)
            return
        }
        for item in order[min(last, clicked)...max(last, clicked)] { paths.insert(item) }
    }

    mutating func clear() { paths.removeAll() }

    /// The selected paths in the order of the list.
    func ordered(in order: [String]) -> [String] { order.filter(paths.contains) }
}

/// Words of the browser's menu and delete confirmation.
enum MTPBrowserWording {
    static func selectionLabel(count: Int) -> String { count == 1 ? "選択中のアイテム" : "\(count)件選択中" }
    static func downloadMenuTitle(count: Int) -> String { "ダウンロード (\(selectionLabel(count: count)))" }
    static func deleteMenuTitle(count: Int) -> String { "削除 (\(selectionLabel(count: count)))" }
    static let deleteTitle = "アイテムを削除"
    static let deleteOKText = "削除"

    static func deleteMessage(count: Int) -> String {
        let question = count == 1 ? "このアイテムを削除しますか？" : "\(count)件のアイテムを削除しますか？"
        return "\(question)\n\nこの操作は取り消せません。"
    }
}

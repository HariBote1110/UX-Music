/// In-memory first-visible item IDs, retained when fullscreen replaces the page.
struct ScrollAnchorStore {
    private var anchors: [String: String] = [:]

    static func page(kind: String, key: String) -> String {
        kind.isEmpty ? "songs" : "\(kind):\(key)"
    }

    func recall(_ page: String) -> String? { anchors[page] }

    mutating func remember(_ itemID: String, for page: String) { anchors[page] = itemID }

    mutating func validate(_ page: String, itemIDs: [String]) {
        // An empty list proves nothing (the page may still be loading), so it never drops an anchor.
        guard !itemIDs.isEmpty else { return }
        if let id = anchors[page], !itemIDs.contains(id) { anchors.removeValue(forKey: page) }
    }
}

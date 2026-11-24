import SwiftUI

/// Retains lazy scroll targets without retaining the page under fullscreen.
private struct RememberedScrollPosition: ViewModifier {
    let page: String
    let itemIDs: [String]
    @Environment(AppModel.self) private var model

    func body(content: Content) -> some View {
        content
            .scrollPosition(id: Binding<String?>(
                get: { model.scrollAnchors.recall(page) },
                set: { id in
                    // Destruction can report nil; fullscreen must retain the last visible item.
                    guard let id, !model.fullscreen.isOpen, model.scrollAnchors.recall(page) != id else { return }
                    model.scrollAnchors.remember(id, for: page)
                }), anchor: .top)
            // An empty list proves nothing about the anchor: the page may simply not have loaded
            // yet, and validating against it would delete a still-valid remembered position.
            .onAppear { if !itemIDs.isEmpty { model.scrollAnchors.validate(page, itemIDs: itemIDs) } }
            .onChange(of: itemIDs) { if !itemIDs.isEmpty { model.scrollAnchors.validate(page, itemIDs: itemIDs) } }
    }
}

extension View {
    func rememberedScrollPosition(_ page: String, itemIDs: [String]) -> some View {
        modifier(RememberedScrollPosition(page: page, itemIDs: itemIDs))
    }
}

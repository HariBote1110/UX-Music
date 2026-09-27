import SwiftUI

/// Native source-list sidebar: system material, selection highlight, keyboard navigation and
/// collapsing come from `List(selection:)` + `.listStyle(.sidebar)`.
struct SidebarView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        List(selection: selection) {
            Section("ライブラリ") {
                ForEach(SidebarSection.allCases) { section in
                    Label(section.title, systemImage: section.systemImage)
                        .tag(section)
                }
            }
        }
        .listStyle(.sidebar)
        .safeAreaInset(edge: .bottom, spacing: 0) { SidebarFooter() }
    }

    /// Detail pages keep their section highlighted (an open album shows アルバム). The list reports
    /// only real selection changes, so leaving a detail page is the back button's job.
    private var selection: Binding<SidebarSection?> {
        Binding(get: { model.route.sidebarSection }, set: { section in
            if let section { model.select(section) }
        })
    }
}

/// Finder / Music style strip pinned to the bottom of the sidebar.
private struct SidebarFooter: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        HStack(spacing: 8) {
            Button {
                Task { await model.library.manageLibrary() }
            } label: {
                Image(systemName: "plus")
                    .font(.system(size: 13, weight: .medium))
                    .frame(width: 22, height: 22)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.borderless)
            .disabled(model.library.isScanning)
            .help("ライブラリの場所を選択…")
            .accessibilityLabel("ライブラリの場所を選択")

            if model.library.isScanning { ProgressView().controlSize(.small) }
            if let message = model.library.scanMessage {
                Text(message)
                    .font(.system(size: 11))
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .help(message)
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .overlay(alignment: .top) { Divider() }
    }
}

import SwiftUI

struct SidebarView: View {
    @Environment(AppModel.self) private var model
    @FocusState private var searchFocused: Bool

    var body: some View {
        @Bindable var model = model
        VStack(alignment: .leading, spacing: 0) {
            Text("UX Music")
                .font(.system(size: 17, weight: .medium))
                .padding(.top, 28)
                .padding(.bottom, 18)
                .accessibilityAddTraits(.isHeader)

            searchField(text: $model.searchText)
                .padding(.horizontal, 12)
                .padding(.bottom, 20)

            VStack(spacing: 2) {
                ForEach(SidebarSection.allCases) { section in
                    SidebarNavButton(title: section.title, isSelected: model.route.sidebarSection == section) {
                        model.select(section)
                    }
                    .keyboardShortcut(KeyEquivalent(section.shortcut), modifiers: .command)
                }
            }

            Spacer(minLength: 16)

            if let message = model.library.scanMessage {
                HStack(spacing: 8) {
                    if model.library.isScanning { ProgressView().controlSize(.small) }
                    Text(message).font(.system(size: 12)).foregroundStyle(Theme.textSecondary).lineLimit(2)
                }
                .padding(.bottom, 10)
            }

            VStack(spacing: 8) {
                SidebarActionButton(title: "+ ライブラリを管理", isDisabled: model.library.isScanning) {
                    Task { await model.library.manageLibrary() }
                }
                .accessibilityHint("ライブラリのフォルダを選んでスキャンします")
                SidebarActionButton(title: "設定", isSelected: model.route == .settings) { model.showSettings() }
                    .keyboardShortcut(",", modifiers: .command)
            }
        }
        .padding(.horizontal, 20)
        .padding(.bottom, 12)
        .task {
            // AppKit makes the first text field key on launch; the library, not search, should start focused.
            try? await Task.sleep(for: .milliseconds(50))
            searchFocused = false
        }
        .background {
            // ⌘F focuses search.
            Button("") { searchFocused = true }.keyboardShortcut("f", modifiers: .command).hidden()
        }
    }

    private func searchField(text: Binding<String>) -> some View {
        HStack(spacing: 6) {
            Image(systemName: "magnifyingglass").font(.system(size: 11)).foregroundStyle(Theme.textMuted)
            TextField("検索...", text: text)
                .textFieldStyle(.plain)
                .font(.system(size: 13))
                .focused($searchFocused)
                .onSubmit { if model.route.sidebarSection == nil { model.select(.songs) } }
            if !text.wrappedValue.isEmpty {
                Button { text.wrappedValue = "" } label: {
                    Image(systemName: "xmark.circle.fill").foregroundStyle(Theme.textMuted)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("検索をクリア")
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .background(RoundedRectangle(cornerRadius: 6).fill(Theme.bgDark))
        .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(searchFocused ? Theme.accent : Theme.bgLight, lineWidth: 1))
    }
}

private struct SidebarNavButton: View {
    let title: String
    let isSelected: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Text(title)
                .font(.system(size: 15, weight: .bold))
                .foregroundStyle(isSelected ? Theme.textPrimary : Theme.textSecondary)
                .lineLimit(1)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 12)
                .padding(.vertical, 10)
        }
        .buttonStyle(HoverHighlightStyle(isSelected: isSelected, hovered: Theme.bgLight.opacity(0.6)))
        .accessibilityAddTraits(isSelected ? [.isSelected] : [])
    }
}

private struct SidebarActionButton: View {
    let title: String
    var isSelected = false
    var isDisabled = false
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Text(title)
                .font(.system(size: 14, weight: .medium))
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(10)
        }
        .buttonStyle(HoverHighlightStyle(isSelected: isSelected, normal: Theme.bgLight, hovered: Theme.bgHover, selected: Theme.bgHover))
        .disabled(isDisabled)
        .opacity(isDisabled ? 0.6 : 1)
    }
}

import SwiftUI

/// The web UI's left column (`.sidebar.left-sidebar`, index.html): flat, full height, 220px wide on
/// `#1a1a1c`, text-only navigation and the two full-width action buttons at the bottom.
struct SidebarView: View {
    @Environment(AppModel.self) private var model
    @FocusState private var searchFocused: Bool

    var body: some View {
        @Bindable var model = model
        VStack(alignment: .leading, spacing: 0) {
            Text("UX Music Native")
                .font(.system(size: 16))
                .foregroundStyle(Theme.textPrimary)
                .padding(.vertical, 16)

            // `.search-box-container { padding: 0 20px 15px 20px }`, `#search-input` inline style.
            TextField("", text: $model.searchText, prompt: Text("検索...").foregroundStyle(Theme.textMutedRaised))
                .textFieldStyle(.plain)
                .font(.system(size: 13))
                .foregroundStyle(Theme.textPrimary)
                .focused($searchFocused)
                .padding(.horizontal, 8)
                .frame(height: 32)
                .background(RoundedRectangle(cornerRadius: 4).fill(Color(hex: 0x2A2A2A)))
                .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(Color(hex: 0x444444), lineWidth: 1))
                .padding(.horizontal, 20)
                .padding(.bottom, 15)
                .background {
                    Button("") { searchFocused = true }.keyboardShortcut("f", modifiers: .command).hidden()
                }
                .accessibilityLabel("検索")

            VStack(spacing: 0) {
                ForEach(SidebarSection.allCases) { section in
                    NavLink(section: section)
                }
            }

            if model.mtp.isConnected { DevicesSection() }

            Spacer(minLength: 0)

            VStack(spacing: 8) {
                if let message = model.library.scanMessage {
                    Text(message)
                        .font(.system(size: 11))
                        .foregroundStyle(Theme.textMuted)
                        .lineLimit(2)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                Button {
                    model.isLibraryPopupOpen.toggle()
                } label: {
                    HStack(spacing: 4) {
                        Text("+")
                        Text("ライブラリを管理")
                        Spacer(minLength: 0)
                        if model.library.isScanning { ProgressView().controlSize(.mini) }
                    }
                    .sidebarButtonLabel()
                }
                .buttonStyle(HoverHighlightStyle(normal: Theme.bgLight, hovered: Theme.bgHover, cornerRadius: 4))
                .accessibilityLabel("ライブラリを管理")

                Button { model.openSettings() } label: {
                    Text("設定").sidebarButtonLabel()
                }
                .buttonStyle(HoverHighlightStyle(normal: Theme.bgLight, hovered: Theme.bgHover, cornerRadius: 4))
            }
        }
        .padding(.horizontal, 20)
        .padding(.top, 20)
        .padding(.bottom, Theme.Metrics.footerHeight)
        .frame(width: Theme.Metrics.sidebarWidth)
        .frame(maxHeight: .infinity)
        .background(Theme.sidebarBackground)
    }
}

private extension View {
    /// `.sidebar-action-button`: 14px, left aligned, 10px padding.
    func sidebarButtonLabel() -> some View {
        self.font(.system(size: 14))
            .foregroundStyle(Theme.textPrimary)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(10)
            .frame(height: 40)
    }
}

/// `.nav-link`: bold 16px, secondary grey; white on `--bg-light` when hovered or active.
private struct NavLink: View {
    let section: SidebarSection
    @Environment(AppModel.self) private var model
    @State private var isHovered = false

    var body: some View {
        let isActive = model.route.sidebarSection == section
        Button { model.select(section) } label: {
            Text(section.title)
                .font(.system(size: 16, weight: .bold))
                .foregroundStyle(isActive || isHovered ? Theme.textPrimary : Theme.textSecondary)
                .padding(.horizontal, 12)
                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                .background(RoundedRectangle(cornerRadius: 4).fill(isActive || isHovered ? Theme.bgLight : .clear))
                .contentShape(RoundedRectangle(cornerRadius: 4))
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
        .accessibilityAddTraits(isActive ? .isSelected : [])
    }
}

/// `#devices-section`: the 「デバイス」 title under a rule, and the connected device's link (bold 16px, like `.nav-link`).
private struct DevicesSection: View {
    @Environment(AppModel.self) private var model
    @State private var isHovered = false

    var body: some View {
        let isActive = model.route.isDeviceView
        VStack(alignment: .leading, spacing: 0) {
            Text("デバイス")
                .font(.system(size: 11, weight: .semibold))
                .tracking(0.5)
                .foregroundStyle(Theme.textMuted)
                .padding(.leading, 12).padding(.bottom, 8)
            Button { model.openMTPTransfer() } label: {
                HStack(spacing: 8) {
                    Image(systemName: "iphone").font(.system(size: 16))
                    Text(model.mtp.deviceName.isEmpty ? "MTPデバイス" : model.mtp.deviceName)
                        .lineLimit(1)
                }
                .font(.system(size: 16, weight: .bold))
                .foregroundStyle(isActive || isHovered ? Theme.textPrimary : Theme.textSecondary)
                .padding(.horizontal, 12)
                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                .background(RoundedRectangle(cornerRadius: 4).fill(isActive || isHovered ? Theme.bgLight : .clear))
                .contentShape(RoundedRectangle(cornerRadius: 4))
            }
            .buttonStyle(.plain)
            .onHover { isHovered = $0 }
            .accessibilityAddTraits(isActive ? .isSelected : [])
            // A transfer started from a context menu runs while the library stays on
            // screen: its progress shows here, next to the device it belongs to.
            if let activity = model.mtp.activity {
                HStack(spacing: 6) {
                    ProgressView().controlSize(.mini)
                    Text(activity.label)
                        .font(.system(size: 11))
                        .foregroundStyle(Theme.textMuted)
                        .lineLimit(1).truncationMode(.middle)
                }
                .padding(.leading, 12).padding(.top, 6)
                .accessibilityElement(children: .combine)
                .accessibilityLabel("転送の進行状況")
            }
        }
        .padding(.top, 12)
        .overlay(alignment: .top) { Theme.bgLight.frame(height: 1) }
        .padding(.top, 16)
    }
}

/// `#library-actions-popup`: bottom-anchored list above "+ ライブラリを管理". Only what the native app
/// can do today (network folder, YouTube link, YouTube playlist, library location, 音量をノーマライズ, CDからインポート).
struct LibraryActionsPopup: View {
    @Environment(AppModel.self) private var model

    private var isGlass: Bool { if #available(macOS 26.0, *) { true } else { false } }

    var body: some View {
        VStack(spacing: 0) {
            PopupActionButton(title: "ネットワークフォルダを追加") {
                model.isLibraryPopupOpen = false
                model.promptAddNetworkFolder()
            }
            PopupActionButton(title: "YouTubeリンクを追加") {
                model.isLibraryPopupOpen = false
                model.promptAddYouTubeLink()
            }
            PopupActionButton(title: "YouTubeプレイリストを追加") {
                model.isLibraryPopupOpen = false
                model.promptImportYouTubePlaylist()
            }
            .disabled(model.isImportingPlaylist)
            PopupActionButton(title: "ライブラリ場所設定") {
                model.isLibraryPopupOpen = false
                Task { await model.library.manageLibrary() }
            }
            // `.popup-divider`
            Theme.bgHover.frame(height: 1).padding(.vertical, 4)
            PopupActionButton(title: "音量をノーマライズ") { model.openNormalize() }
            PopupActionButton(title: "CDからインポート (Beta)") { model.openCDRip() }
        }
        .padding(8)
        .frame(width: Theme.Metrics.sidebarWidth - 40)
        .readableGlass(in: RoundedRectangle(cornerRadius: 12), fallback: Theme.bgLight)
        .shadow(color: .black.opacity(isGlass ? 0 : 0.3), radius: 6, y: -4)
        .disabled(model.library.isScanning)
    }
}

private struct PopupActionButton: View {
    let title: String
    let action: () -> Void
    @State private var isHovered = false
    @Environment(\.isEnabled) private var isEnabled

    var body: some View {
        Button(action: action) {
            Text(title)
                .opacity(isEnabled ? 1 : 0.4)
                .font(.system(size: 13))
                .foregroundStyle(isHovered ? Theme.textPrimary : Theme.textSecondaryRaised)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(10)
                .background(RoundedRectangle(cornerRadius: 4).fill(isHovered ? Theme.bgHover : .clear))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
    }
}

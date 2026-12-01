import SwiftUI

/// `#mtp-browser-view` (`mtp-browser.ts`, `mtp-browser.css`): a Finder-like listing of the device storage.
struct MTPBrowserView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let mtp = model.mtp
        VStack(spacing: 0) {
            DeviceHeader()
            Toolbar()
            FileList()
            if let activity = mtp.activity {
                MTPProgressPanel(tracker: activity).padding(.horizontal, 16).padding(.bottom, Theme.Metrics.footerHeight)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .padding(.top, Theme.Metrics.contentPadding)
        .background(Color(hex: 0x1A1A1A))
    }
}

/// `.mtp-device-header`: the device glyph, the name and storage figures, and a 120px usage bar.
private struct DeviceHeader: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let mtp = model.mtp
        HStack(spacing: 16) {
            Image(systemName: "iphone").font(.system(size: 48))
            VStack(alignment: .leading, spacing: 4) {
                Text(mtp.deviceName.isEmpty ? "MTPデバイス" : mtp.deviceName).font(.system(size: 20, weight: .semibold)).lineLimit(1)
                Text(mtp.usage.headerLabel).font(.system(size: 13)).foregroundStyle(Theme.textSecondary).lineLimit(1)
            }
            Spacer(minLength: 0)
            MTPGradientBar(fraction: mtp.usage.usedFraction).frame(width: 120)
        }
        .padding(20)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(LinearGradient(colors: [Color(hex: 0x7289DA, opacity: 0.15), Color(hex: 0x7289DA, opacity: 0.05)], startPoint: .topLeading, endPoint: .bottomTrailing))
        .overlay(alignment: .bottom) { Color(hex: 0x333333).frame(height: 1) }
    }
}

/// `.mtp-browser-toolbar`: back, forward, breadcrumb, refresh, close.
private struct Toolbar: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let mtp = model.mtp
        HStack(spacing: 8) {
            ToolButton(title: "←", help: "戻る", isEnabled: mtp.canGoBack) { Task { await mtp.goBack() } }
            ToolButton(title: "→", help: "進む", isEnabled: mtp.canGoForward) { Task { await mtp.goForward() } }
            Breadcrumb()
            ToolButton(systemImage: "arrow.clockwise", help: "更新", isEnabled: true) { Task { await mtp.refresh() } }
            ToolButton(title: "✕", help: "閉じる", isEnabled: true, quiet: true) { model.closeDeviceViews() }
        }
        .padding(.horizontal, 16).padding(.vertical, 10)
        .background(Color(hex: 0x222222))
        .overlay(alignment: .bottom) { Color(hex: 0x333333).frame(height: 1) }
    }
}

private struct ToolButton: View {
    var title = ""
    var systemImage: String? = nil
    let help: String
    let isEnabled: Bool
    var quiet = false
    let action: () -> Void
    @State private var isHovered = false

    var body: some View {
        Button(action: action) {
            label
                .font(.system(size: 14))
                .foregroundStyle(quiet && !isHovered ? Theme.textSecondary : Theme.textPrimary)
                .padding(.horizontal, 12).padding(.vertical, 6)
                .background(RoundedRectangle(cornerRadius: 6).fill(quiet ? .clear : Color(hex: isHovered && isEnabled ? 0x3A3A3A : 0x2A2A2A)))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!isEnabled)
        .opacity(isEnabled ? 1 : 0.4)
        .onHover { isHovered = $0 }
        .help(help)
        .accessibilityLabel(help)
    }

    @ViewBuilder private var label: some View {
        if let systemImage { Image(systemName: systemImage) } else { Text(title) }
    }
}

/// `#mtp-browser-breadcrumb`: `device / Music / Artist`; every crumb but the last opens its folder.
private struct Breadcrumb: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 4) {
                ForEach(Array(model.mtp.crumbs.enumerated()), id: \.element.id) { index, crumb in
                    if index > 0 { Text("/").foregroundStyle(Theme.textMutedRaised).padding(.horizontal, 2) }
                    CrumbView(crumb: crumb)
                }
            }
            .padding(.horizontal, 8).padding(.vertical, 4)
            .font(.system(size: 13))
        }
        .frame(maxWidth: .infinity)
        .background(RoundedRectangle(cornerRadius: 6).fill(Color(hex: 0x2A2A2A)))
        .accessibilityLabel("現在のフォルダ")
    }
}

private struct CrumbView: View {
    let crumb: MTPBrowserPaths.Crumb
    @Environment(AppModel.self) private var model
    @State private var isHovered = false

    var body: some View {
        Text(crumb.title)
            .fontWeight(crumb.isCurrent ? .medium : .regular)
            .foregroundStyle(crumb.isCurrent ? Theme.textPrimary : (isHovered ? Theme.textPrimary : Theme.textSecondaryRaised))
            .lineLimit(1).fixedSize()
            .contentShape(Rectangle())
            .onHover { isHovered = !crumb.isCurrent && $0 }
            .onTapGesture { if !crumb.isCurrent { Task { await model.mtp.browse(to: crumb.path) } } }
            .accessibilityAddTraits(crumb.isCurrent ? [] : .isButton)
    }
}

/// `#mtp-browser-content`.
private struct FileList: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let mtp = model.mtp
        ZStack {
            switch mtp.browserPhase {
            case .idle, .loading:
                message("読み込み中...")
            case .failed(let text):
                message("エラー: \(text)", colour: Color(hex: 0xE74C3C))
            case .loaded:
                if mtp.browserEntries.isEmpty {
                    message("空のフォルダです")
                } else {
                    ScrollView {
                        LazyVStack(spacing: 0) {
                            ForEach(mtp.browserEntries) { entry in FileRow(entry: entry) }
                            Spacer().frame(height: Theme.Metrics.footerHeight)
                        }
                        .padding(8)
                    }
                    .contentShape(Rectangle())
                    .onTapGesture { mtp.clearSelection() }
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private func message(_ text: String, colour: Color = Theme.textSecondary) -> some View {
        Text(text).font(.system(size: 14)).foregroundStyle(colour).frame(maxWidth: .infinity, minHeight: 200)
            .frame(maxHeight: .infinity, alignment: .top)
    }
}

/// `.mtp-file-item`: icon, name, size and type; a double click opens a folder.
private struct FileRow: View {
    let entry: MTPFileEntry
    @Environment(AppModel.self) private var model
    @State private var isHovered = false

    var body: some View {
        let mtp = model.mtp
        let isSelected = mtp.browserSelection.contains(entry.path)
        HStack(spacing: 8) {
            Image(systemName: MTPFileKind.symbolName(for: entry)).font(.system(size: 20)).frame(width: 32)
            Text(entry.name).font(.system(size: 13)).lineLimit(1).truncationMode(.tail).frame(maxWidth: .infinity, alignment: .leading)
            Text(MTPFileKind.sizeLabel(for: entry)).frame(width: 80, alignment: .trailing)
            Text(MTPFileKind.typeLabel(for: entry)).frame(width: 80, alignment: .trailing)
        }
        .font(.system(size: 12))
        .foregroundStyle(Theme.textSecondary)
        .padding(.horizontal, 12).padding(.vertical, 8)
        .background(RoundedRectangle(cornerRadius: 6).fill(isSelected ? Color(hex: 0x7289DA, opacity: isHovered ? 0.3 : 0.2) : (isHovered ? Color.white.opacity(0.05) : .clear)))
        .contentShape(Rectangle())
        .onHover { isHovered = $0 }
        .onTapGesture { click() }
        .contextMenu {
            let targets = mtp.targets(for: entry)
            Button(MTPBrowserWording.downloadMenuTitle(count: targets.count)) { model.requestMTPDownload(paths: targets) }
            Divider()
            Button(MTPBrowserWording.deleteMenuTitle(count: targets.count), role: .destructive) { model.requestMTPDelete(paths: targets) }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(entry.isFolder ? "フォルダ" : "ファイル") \(entry.name)")
        .accessibilityAddTraits(isSelected ? [.isButton, .isSelected] : .isButton)
        .accessibilityAction(named: "開く") { Task { await mtp.activate(entry) } }
    }

    private func click() {
        let modifiers = ClickModifiers.current
        if ClickModifiers.clickCount >= 2, entry.isFolder, modifiers.isDisjoint(with: [.command, .shift]) {
            Task { await model.mtp.activate(entry) }
            return
        }
        if modifiers.contains(.control) { return }
        model.mtp.click(entry, kind: MTPSelection.ClickKind(command: modifiers.contains(.command), shift: modifiers.contains(.shift)))
    }
}

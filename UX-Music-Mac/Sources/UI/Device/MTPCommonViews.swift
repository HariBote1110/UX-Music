import AppKit
import SwiftUI

/// The pill buttons of the device pages (`.header-button`): Liquid Glass on macOS 26, a flat fill before.
struct MTPPillButton: View {
    let title: String
    var isPrimary = false
    var action: () -> Void
    @State private var isHovered = false
    @Environment(\.isEnabled) private var isEnabled

    var body: some View {
        Button(action: action) {
            Text(title)
                .font(.system(size: 14, weight: .bold))
                .foregroundStyle(Theme.textPrimary)
                .lineLimit(1)
                .fixedSize()
                .padding(.horizontal, 16).padding(.vertical, 8)
                .readableGlass(in: Capsule(), interactive: true,
                             fallback: isPrimary ? Color(hex: 0x7289DA, opacity: isHovered ? 1 : 0.85) : Color(hex: isHovered ? 0x444444 : 0x333333))
                .overlay { if isPrimary { Capsule().fill(Color(hex: 0x7289DA, opacity: 0.35)) } }
                .opacity(isEnabled ? 1 : 0.4)
                .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
    }
}

/// The pink → blue bar of `.mtp-header-storage-bar` and `.transfer-progress-container progress`.
/// A nil `fraction` is an indeterminate transfer (a folder download whose file count is not known).
struct MTPGradientBar: View {
    let fraction: Double?
    var height: CGFloat = 8

    /// The accessibility percent of a progress fraction, clamped exactly as the bar is drawn:
    /// a NaN, infinite or out-of-range fraction must never reach the trapping `Int(_:)`.
    static func percentText(for fraction: Double) -> String {
        let clamped = fraction.isFinite ? min(1, max(0, fraction)) : 0
        return "\(Int((clamped * 100).rounded()))%"
    }

    var body: some View {
        GeometryReader { proxy in
            ZStack(alignment: .leading) {
                Capsule().fill(Theme.bgDark)
                if let fraction {
                    Capsule().fill(Theme.accentGradient)
                        .frame(width: max(fraction > 0 ? height : 0, proxy.size.width * min(1, max(0, fraction))))
                } else {
                    ProgressView().progressViewStyle(.linear).tint(Theme.highlightBlue).frame(maxWidth: .infinity)
                }
            }
        }
        .frame(height: height)
        .clipShape(Capsule())
        .accessibilityElement()
        .accessibilityValue(fraction.map { Self.percentText(for: $0) } ?? "進行中")
    }
}

/// `.transfer-progress-container`: what is being transferred and how far it is.
struct MTPProgressPanel: View {
    let tracker: MTPTransferTracker

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(tracker.label)
                .font(.system(size: 14))
                .lineLimit(1).truncationMode(.middle)
            MTPGradientBar(fraction: tracker.fraction)
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 8).fill(Theme.bgMedium))
        .accessibilityElement(children: .combine)
        .accessibilityLabel("転送の進行状況")
    }
}

/// The app's own folder picker (Go's dialog needs the Wails window, which the native app does not have).
@MainActor
enum MTPFolderPicker {
    static func choose() -> String? {
        let panel = NSOpenPanel()
        panel.canChooseFiles = false
        panel.canChooseDirectories = true
        panel.canCreateDirectories = true
        panel.allowsMultipleSelection = false
        panel.message = "ダウンロード先フォルダを選択"
        panel.prompt = "選択"
        return panel.runModal() == .OK ? panel.url?.path : nil
    }
}

extension AppModel {
    /// The browser's context-menu download: pick a folder, then Go copies the items there.
    func requestMTPDownload(paths: [String]) {
        guard !paths.isEmpty, !mtp.isBusy, let destination = MTPFolderPicker.choose() else { return }
        Task { await mtp.download(paths: paths, to: destination) }
    }

    /// The browser's context-menu delete: asks first, because deleting on the device cannot be undone.
    func requestMTPDelete(paths: [String]) {
        guard !paths.isEmpty, !mtp.isBusy else { return }
        modals.present(InputModalRequest(title: MTPBrowserWording.deleteTitle, message: MTPBrowserWording.deleteMessage(count: paths.count),
                                         requiresInput: false, okText: MTPBrowserWording.deleteOKText) { [self] _ in
            Task { await mtp.delete(paths: paths) }
        })
    }
}

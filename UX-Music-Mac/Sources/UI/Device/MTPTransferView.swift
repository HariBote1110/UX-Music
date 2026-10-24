import SwiftUI

/// `#mtp-transfer-view` (`mtp-transfer-view.ts`, `views.css`): the library's untransferred songs on the left, the files already
/// on the device on the right, `>>` / すべて転送 between them. Unlike the web UI, the progress bar is wired.
struct MTPTransferView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let mtp = model.mtp
        VStack(alignment: .leading, spacing: 0) {
            ViewHeader(title: "デバイスへ転送", subtitle: mtp.transferScope.note) {
                HStack(spacing: 12) {
                    Text(mtp.deviceName).font(.system(size: 14)).foregroundStyle(Theme.textSecondary).lineLimit(1)
                    MTPPillButton(title: "📂 ディレクトリを見る") { model.openMTPBrowser() }
                    MTPPillButton(title: "閉じる") { model.closeDeviceViews() }
                }
            }
            HStack {
                Text("📋 未転送曲を検出").font(.system(size: 16, weight: .semibold))
                Spacer(minLength: 12)
                MTPPillButton(title: "🔍 スキャン開始", isPrimary: true) {
                    mtp.isPopupOpen = false
                    if mtp.transferScope == .queue { model.openMTPQueueTransfer() } else { model.openMTPTransfer() }
                }
                .disabled(mtp.isBusy)
            }
            .padding(.horizontal, 20)
            Text(MTPTransferWording.status(phase: mtp.scanPhase, untransferredCount: mtp.untransferred.count))
                .font(.system(size: 13)).foregroundStyle(Theme.textSecondary)
                .frame(minHeight: 20, alignment: .leading)
                .padding(.horizontal, 20).padding(.top, 6).padding(.bottom, 10)

            HStack(spacing: 20) {
                SourcePane()
                VStack(spacing: 10) {
                    Button { Task { await mtp.transfer(.selected) } } label: {
                        Text(">>")
                            .font(.system(size: 18, weight: .bold)).foregroundStyle(.white)
                            .padding(.horizontal, 16).padding(.vertical, 12)
                            .background(RoundedRectangle(cornerRadius: 8).fill(Color(hex: 0x7289DA)))
                    }
                    .buttonStyle(.plain)
                    .help("選択した項目を転送")
                    .accessibilityLabel("選択した曲を転送")
                    MTPPillButton(title: "📤 すべて転送") { Task { await mtp.transfer(.all) } }
                }
                .disabled(mtp.isBusy)
                DevicePane()
            }
            .padding(.horizontal, 20)
            .frame(maxHeight: .infinity)

            if let activity = mtp.activity {
                MTPProgressPanel(tracker: activity).padding(.horizontal, 20).padding(.top, 16)
            }
            Spacer().frame(height: Theme.Metrics.footerHeight)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }
}

/// `.transfer-pane`: a `--bg-medium` card with a title and a `--bg-dark` list.
private struct TransferPane<Content: View>: View {
    let title: String
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(title).font(.system(size: 14, weight: .semibold))
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 4) { content }
                    .padding(8)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .background(RoundedRectangle(cornerRadius: 4).fill(Theme.bgDark))
        }
        .padding(16)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(RoundedRectangle(cornerRadius: 8).fill(Theme.bgMedium))
    }
}

private struct SourcePane: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let mtp = model.mtp
        TransferPane(title: "ライブラリ") {
            switch mtp.scanPhase {
            case .idle, .scanning:
                note("転送する曲を読み込み中...")
            case .failed(let message):
                note(message)
            case .loaded:
                if mtp.untransferred.isEmpty {
                    note("すべての曲が転送済みです 🎉")
                } else {
                    note("未転送の曲: \(mtp.untransferred.count)曲")
                    ForEach(mtp.untransferred) { song in
                        TransferRow(title: song.displayTitle, detail: song.reason, isSelected: mtp.selectedTransferPaths.contains(song.path)) {
                            mtp.toggleTransferSelection(song.path)
                        }
                    }
                }
            }
        }
    }
}

private struct DevicePane: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let mtp = model.mtp
        TransferPane(title: "デバイス") {
            switch mtp.scanPhase {
            case .idle, .scanning:
                note("デバイスのファイルリストを読み込み中...")
            case .failed:
                note("デバイスのファイルを読み込めませんでした")
            case .loaded:
                note(MTPTransferWording.deviceCount(mtp.deviceFiles.count))
                ForEach(mtp.deviceFiles) { file in
                    TransferRow(title: file.name, detail: MTPTransferWording.deviceFileDetail(file), isSelected: false, action: nil)
                }
            }
        }
    }
}

/// `.transfer-list-container > p`.
@MainActor
private func note(_ text: String) -> some View {
    Text(text).font(.system(size: 14)).foregroundStyle(Theme.textSecondary).padding(8)
}

/// `.transfer-item`: a title with a 10px reason / detail under it.
private struct TransferRow: View {
    let title: String
    let detail: String
    let isSelected: Bool
    let action: (() -> Void)?
    @State private var isHovered = false

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(title).font(.system(size: 13)).lineLimit(1).truncationMode(.tail)
            Text(detail).font(.system(size: 10)).foregroundStyle(Theme.textSecondary).lineLimit(1).truncationMode(.tail)
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 6).fill(isSelected ? Color(hex: 0x7289DA, opacity: isHovered ? 0.3 : 0.2) : (isHovered && action != nil ? Color.white.opacity(0.05) : .clear)))
        .contentShape(Rectangle())
        .onHover { isHovered = $0 }
        .onTapGesture { action?() }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }
}

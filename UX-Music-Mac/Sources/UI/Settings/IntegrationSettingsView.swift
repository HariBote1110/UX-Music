import SwiftUI

/// `.settings-button`: a `--bg-darkest` pill with a `--bg-light` rule; hovering lights it up, disabled dims it.
struct PillButton: View {
    let title: String
    var isDisabled = false
    let action: () -> Void
    @State private var isHovered = false

    var body: some View {
        Button(action: action) {
            Text(title)
                .font(.system(size: 14))
                .foregroundStyle(isHovered && !isDisabled ? Theme.textPrimary : Theme.textSecondary)
                .padding(.horizontal, 16).padding(.vertical, 8)
                .background(Capsule().fill(isHovered && !isDisabled ? Theme.bgLight : Theme.bgDarkest))
                .overlay(Capsule().strokeBorder(Theme.bgLight, lineWidth: 1))
                .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .disabled(isDisabled)
        .opacity(isDisabled ? 0.65 : 1)
        .onHover { isHovered = $0 }
    }
}

/// 連携 > モバイルアプリ連携（QR）: the pairing QR, the pairing URL and the LAN server's status.
struct MobilePairingView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let sync = model.sync
        let lan = sync.lanView
        VStack(alignment: .leading, spacing: 0) {
            if let image = sync.qrImage {
                Image(nsImage: image)
                    .interpolation(.none)
                    .resizable()
                    .frame(width: 220, height: 220)
                    .padding(8)
                    .background(RoundedRectangle(cornerRadius: 8).fill(.white))
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 12)
                    .accessibilityLabel("モバイル連携用 QR コード")
            }
            if !sync.pairingURLText.isEmpty {
                Text(sync.pairingURLText)
                    .font(.system(size: 11, design: .monospaced))
                    .foregroundStyle(Theme.textSecondaryRaised)
                    .textSelection(.enabled)
                    .padding(.top, 8)
            }
            if let error = sync.qrError {
                Text(error).font(.system(size: 12)).foregroundStyle(Color(hex: 0xF87171)).padding(.top, 8)
            }
            switch lan.kind {
            case .info:
                Text(lan.message).font(.system(size: 12)).foregroundStyle(Theme.textSecondaryRaised).padding(.top, 8)
            case .error:
                VStack(alignment: .leading, spacing: 4) {
                    Text(lan.message).font(.system(size: 12)).foregroundStyle(Color(hex: 0xF87171))
                    if !lan.detail.isEmpty {
                        Text(lan.detail).font(.system(size: 11, design: .monospaced)).foregroundStyle(Theme.textMutedRaised)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 12).padding(.vertical, 10)
                .background(RoundedRectangle(cornerRadius: 6).fill(Color(hex: 0xF87171).opacity(0.1)))
                .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Color(hex: 0xF87171), lineWidth: 1))
                .padding(.top, 8)
                .accessibilityElement(children: .combine)
            case .quiet, .none:
                EmptyView()
            }
        }
        .task { await sync.refreshPairing() }
    }
}

/// 連携 > UX Sync: the button that opens the sheet.
struct UXSyncEntryView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            PillButton(title: "UX Sync設定を開く") { model.sync.openSheet() }
            Text("利用可能").font(.system(size: 12)).foregroundStyle(Theme.textSecondaryRaised)
        }
        .padding(.top, 10)
    }
}

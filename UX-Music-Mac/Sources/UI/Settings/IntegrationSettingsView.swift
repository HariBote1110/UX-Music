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
    /// Session ids with an approve/reject request in flight: while one runs, both of the row's
    /// buttons are disabled, so the two actions cannot race to different outcomes.
    @State private var pendingPairingActions: Set<String> = []

    var body: some View {
        let sync = model.sync
        let lan = sync.lanView
        VStack(alignment: .leading, spacing: 0) {
            Picker("連携方法", selection: Binding(
                get: { sync.pairingMode },
                set: { mode in Task { await sync.selectPairingMode(mode) } }
            )) {
                Text("QR").tag(PairingMode.qr)
                Text("コード").tag(PairingMode.code)
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .frame(maxWidth: 240)
            .padding(.bottom, 8)
            if sync.pairingMode == .code, let code = sync.pairingCode {
                VStack(alignment: .leading, spacing: 10) {
                    HStack(alignment: .top, spacing: 32) {
                        VStack(alignment: .leading, spacing: 4) {
                            Text("ペアリングコード").font(.system(size: 12)).foregroundStyle(Theme.textSecondaryRaised)
                            Text(code.code)
                                .font(.system(size: 28, weight: .semibold, design: .monospaced))
                                .textSelection(.enabled)
                        }
                        VStack(alignment: .leading, spacing: 4) {
                            Text("確認コード").font(.system(size: 12)).foregroundStyle(Theme.textSecondaryRaised)
                            Text(code.verificationPhrase)
                                .font(.system(size: 20, design: .monospaced))
                                .textSelection(.enabled)
                        }
                    }
                    Text(PairingCodePresentation.instruction)
                        .font(.system(size: 12))
                        .foregroundStyle(Theme.textSecondaryRaised)
                }
                .padding(.vertical, 12)
                .accessibilityElement(children: .contain)
            }
            if sync.pairingMode == .code, !sync.pairingSessionRows.isEmpty {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(sync.pairingSessionRows) { row in
                        HStack(spacing: 12) {
                            Text(row.message)
                                .font(.system(size: 13))
                                .foregroundStyle(Theme.textPrimary)
                            Spacer(minLength: 8)
                            if row.phase == .awaitingApproval {
                                let isPending = pendingPairingActions.contains(row.id)
                                PillButton(title: "承認", isDisabled: isPending) { actOnPairingSession(row.id, approve: true) }
                                PillButton(title: "拒否", isDisabled: isPending) { actOnPairingSession(row.id, approve: false) }
                            }
                        }
                    }
                }
                .padding(.vertical, 8)
            }
            if sync.pairingMode == .code, !sync.pairingSessionStatus.isEmpty {
                Text(sync.pairingSessionStatus).font(.system(size: 12)).foregroundStyle(Color(hex: 0xF87171)).padding(.top, 4)
            }
            if sync.pairingMode == .qr, let image = sync.qrImage {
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
            if sync.pairingMode == .qr, !sync.verificationPhrase.isEmpty {
                Text("確認コード \(sync.verificationPhrase)")
                    .font(.system(size: 11, design: .monospaced))
                    .foregroundStyle(Theme.textSecondaryRaised)
            }
            if sync.pairingMode == .qr, sync.pairingURI != nil {
                PillButton(title: "URI をコピー") { sync.copyPairingURI() }
                    .padding(.top, 8)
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
        .task { await sync.refreshPairing(mode: sync.pairingMode) }
        // Polls the code sessions while code mode is shown; the task is cancelled when the screen goes away.
        .task(id: sync.pairingMode) {
            guard sync.pairingMode == .code else { return }
            while !Task.isCancelled {
                await sync.refreshPairingSessions()
                try? await Task.sleep(for: .seconds(3))
            }
        }
    }

    /// Runs one approve/reject for a session row, holding the row's pending flag until it lands.
    private func actOnPairingSession(_ id: String, approve: Bool) {
        guard !pendingPairingActions.contains(id) else { return }
        pendingPairingActions.insert(id)
        let sync = model.sync
        Task {
            if approve { await sync.approvePairingSession(id) } else { await sync.rejectPairingSession(id) }
            pendingPairingActions.remove(id)
        }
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

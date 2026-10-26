import SwiftUI

/// `#ux-sync-settings-modal-overlay`: a 70% scrim and a `--bg-light` panel (up to 760 wide) with the header,
/// the 端末 / 同期 / 保存 tabs and the selected tab on a `--bg-dark` card.
struct UXSyncSheet: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        GeometryReader { proxy in
            ZStack {
                Color.black.opacity(0.7)
                    .contentShape(Rectangle())
                    .onTapGesture {}
                VStack(spacing: 0) {
                    header.padding(.bottom, 14)
                    tabs.padding(.bottom, 16)
                    ScrollView {
                        content
                            .padding(14)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(RoundedRectangle(cornerRadius: 8).fill(Theme.bgDark))
                            .padding(.trailing, 8)
                    }
                }
                .padding(25)
                .frame(width: min(760, proxy.size.width - 40), height: min(proxy.size.height * 0.85, 640))
                .background(RoundedRectangle(cornerRadius: 8).fill(Theme.bgLight))
                .shadow(color: .black.opacity(0.5), radius: 15, y: 5)
                .foregroundStyle(Theme.textPrimary)
                .accessibilityElement(children: .contain)
                .accessibilityAddTraits(.isModal)
                .accessibilityLabel("UX Sync")
            }
        }
        .transition(.opacity)
    }

    private var header: some View {
        HStack(alignment: .top, spacing: 16) {
            VStack(alignment: .leading, spacing: 4) {
                Text("UX Sync").font(.system(size: 24, weight: .bold)).accessibilityAddTraits(.isHeader)
                Text("LAN内端末の検出とペアリング").font(.system(size: 13)).foregroundStyle(Theme.textSecondaryRaised)
            }
            Spacer(minLength: 0)
            PillButton(title: "閉じる") { model.sync.closeSheet() }
                .accessibilityLabel("UX Sync設定を閉じる")
        }
    }

    private var tabs: some View {
        HStack(spacing: 6) {
            ForEach(UXSyncTab.allCases) { tab in
                let isActive = model.sync.tab == tab
                Button { model.sync.select(tab: tab) } label: {
                    Text(tab.title)
                        .font(.system(size: 13.33, weight: isActive ? .bold : .regular))
                        .foregroundStyle(isActive ? Theme.textPrimary : Theme.textSecondaryRaised)
                        .padding(.horizontal, 12).padding(.vertical, 10)
                        .overlay(alignment: .bottom) { if isActive { Theme.highlightBlue.frame(height: 2) } }
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(isActive ? .isSelected : [])
            }
            Spacer(minLength: 0)
        }
        .overlay(alignment: .bottom) { Theme.bgDark.frame(height: 1) }
    }

    @ViewBuilder
    private var content: some View {
        switch model.sync.tab {
        case .devices: DevicesPanel()
        case .sync: TransferPanel()
        case .storage: StoragePanel()
        }
    }
}

/// `.ux-sync-settings-toolbar`: a heading with its status line on the left, an optional button on the right.
private struct PanelToolbar<Trailing: View>: View {
    let title: String
    let status: String
    @ViewBuilder let trailing: Trailing

    var body: some View {
        HStack(alignment: .top, spacing: 16) {
            VStack(alignment: .leading, spacing: 4) {
                Text(title).font(.system(size: 16, weight: .bold)).accessibilityAddTraits(.isHeader)
                Text(status).font(.system(size: 12)).foregroundStyle(Theme.textSecondaryRaised)
            }
            Spacer(minLength: 0)
            trailing
        }
    }
}

/// `.ux-sync-transfer-controls label`.
private struct FieldLabel: View {
    let text: String
    init(_ text: String) { self.text = text }
    var body: some View {
        Text(text).font(.system(size: 12, weight: .bold)).foregroundStyle(Theme.textSecondaryRaised)
    }
}

private struct SyncTextField: View {
    let placeholder: String
    @Binding var text: String

    var body: some View {
        TextField("", text: $text, prompt: Text(placeholder).foregroundStyle(Theme.textMuted))
            .textFieldStyle(.plain)
            .font(.system(size: 13.33))
            .padding(.horizontal, 10).padding(.vertical, 6)
            .background(RoundedRectangle(cornerRadius: 6).fill(Theme.bgDarkest))
            .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Theme.bgLight, lineWidth: 1))
            .accessibilityLabel(placeholder)
    }
}

// MARK: - 端末

private struct DevicesPanel: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        @Bindable var sync = model.sync
        VStack(alignment: .leading, spacing: 0) {
            PanelToolbar(title: "同期端末", status: sync.discoveryStatus) {
                PillButton(title: sync.isDiscovering ? "探索中..." : "同期端末を探す", isDisabled: sync.isDiscovering) {
                    Task { await sync.discover() }
                }
            }
            VStack(alignment: .leading, spacing: 10) {
                FieldLabel("IP / ホスト")
                SyncTextField(placeholder: "192.168.0.143", text: $sync.manualHost)
                FieldLabel("ポート")
                HStack(spacing: 10) {
                    SyncTextField(placeholder: "8765", text: $sync.manualPort)
                    PillButton(title: sync.isManualConnecting ? "接続中..." : "接続", isDisabled: sync.isManualConnecting) {
                        Task { await sync.startManualConnection() }
                    }
                }
            }
            .padding(.top, 14)
            if !sync.manualStatus.isEmpty {
                Text(sync.manualStatus).font(.system(size: 12)).foregroundStyle(Theme.textSecondaryRaised).padding(.top, 10)
            }
            if let manual = sync.manualPeer, let flow = sync.flows[SyncStore.manualFlowKey] {
                PairingActions(peer: manual, flow: flow, showsStart: false,
                               start: {}, confirm: { Task { await sync.confirmManualPairing() } }, cancel: { sync.cancelManualPairing() })
                    .padding(.top, 10)
            }
            VStack(spacing: 8) {
                ForEach(sync.peers) { peer in PeerRow(peer: peer) }
            }
            .padding(.top, 10)
        }
    }
}

private struct PeerRow: View {
    let peer: SyncPeer
    @Environment(AppModel.self) private var model

    var body: some View {
        let sync = model.sync
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 12) {
                Text(peer.displayName).font(.system(size: 13.33, weight: .bold))
                Spacer(minLength: 0)
                Text(UXSyncSettings.connectionLabel(peer)).font(.system(size: 12)).foregroundStyle(Theme.highlightBlue)
            }
            meta(UXSyncSettings.endpoint(peer))
            meta(UXSyncSettings.roles(peer))
            meta(peer.hosts.isEmpty ? "候補アドレスなし" : peer.hosts.joined(separator: " / "))
            PairingActions(peer: peer, flow: sync.flow(for: peer), showsStart: true,
                           start: { Task { await sync.startPairing(peer) } },
                           confirm: { Task { await sync.confirmPairing(peer) } },
                           cancel: { sync.cancelPairing(peer) })
                .padding(.top, 5)
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 6).fill(Color.white.opacity(0.03)))
        .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Theme.bgLight, lineWidth: 1))
        .accessibilityElement(children: .contain)
    }

    private func meta(_ text: String) -> some View {
        Text(text).font(.system(size: 12)).foregroundStyle(Theme.textSecondaryRaised).textSelection(.enabled)
    }
}

/// `.ux-sync-pairing-actions`: the 接続 button; then the 6-digit code with 確定 / キャンセル.
private struct PairingActions: View {
    let peer: SyncPeer
    let flow: PairingFlow
    let showsStart: Bool
    let start: () -> Void
    let confirm: () -> Void
    let cancel: () -> Void

    var body: some View {
        WrapLayout(spacing: 8, rowSpacing: 8) {
            switch flow.phase {
            case .awaitingConfirmation(let started), .confirming(let started):
                Text(started.code)
                    .font(.system(size: 18, weight: .bold, design: .monospaced))
                    .padding(.horizontal, 10).padding(.vertical, 6)
                    .frame(minWidth: 96)
                    .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Theme.highlightBlue, lineWidth: 1))
                    .accessibilityLabel("確認コード \(started.code.map(String.init).joined(separator: " "))")
                status
                PillButton(title: flow.phase == .confirming(started) ? "確定中..." : "確定", isDisabled: flow.isBusy, action: confirm)
                    .frame(minWidth: 76)
                PillButton(title: "キャンセル", isDisabled: flow.isBusy, action: cancel)
                    .frame(minWidth: 76)
            case .done:
                status.foregroundStyle(Theme.highlightBlue)
            case .idle, .starting:
                if showsStart {
                    PillButton(title: flow.connectTitle, isDisabled: !flow.canStart, action: start)
                        .frame(minWidth: 76)
                    status
                }
            }
        }
    }

    private var status: some View {
        Text(flow.status)
            .font(.system(size: 12))
            .foregroundStyle(Theme.textSecondaryRaised)
            .fixedSize(horizontal: false, vertical: true)
    }
}

// MARK: - 同期

private struct TransferPanel: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        @Bindable var sync = model.sync
        VStack(alignment: .leading, spacing: 0) {
            PanelToolbar(title: "音源同期", status: sync.transferStatus) { EmptyView() }
            VStack(alignment: .leading, spacing: 10) {
                FieldLabel("相手端末")
                Picker("相手端末", selection: $sync.selectedBaseURL) {
                    Text(sync.transferPlaceholder).tag("")
                    ForEach(sync.transferOptions) { option in Text(option.label).tag(option.value) }
                }
                .labelsHidden()
                .onChange(of: sync.selectedBaseURL) { sync.refreshTransferSelection() }
                FieldLabel("転送時の音質")
                Picker("転送時の音質", selection: $sync.encodingMode) {
                    ForEach(UXSyncSettings.EncodingMode.allCases) { mode in Text(mode.label).tag(mode) }
                }
                .labelsHidden()
                WrapLayout(spacing: 8, rowSpacing: 8) {
                    PillButton(title: "1曲取得", isDisabled: !sync.pullState.canRun || sync.isTransferring) { Task { await sync.pull(limit: 1) } }
                    PillButton(title: "全曲取得", isDisabled: !sync.pullState.canRun || sync.isTransferring) { Task { await sync.pull(limit: 0) } }
                    PillButton(title: "1曲転送", isDisabled: !sync.pushState.canRun || sync.isTransferring) { Task { await sync.push(limit: 1) } }
                    PillButton(title: "全曲転送", isDisabled: !sync.pushState.canRun || sync.isTransferring) { Task { await sync.push(limit: 0) } }
                }
            }
            .padding(.top, 14)
            Text(sync.transferLog)
                .font(.system(size: 12, design: .monospaced))
                .foregroundStyle(Theme.textSecondaryRaised)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, minHeight: 22, alignment: .topLeading)
                .padding(10)
                .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Theme.bgLight, lineWidth: 1))
                .padding(.top, 12)
                .accessibilityLabel("転送ログ")
        }
    }
}

// MARK: - 保存

private struct StoragePanel: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        @Bindable var sync = model.sync
        VStack(alignment: .leading, spacing: 0) {
            PanelToolbar(title: "保存安全設定", status: sync.storageStatus) { EmptyView() }
            VStack(alignment: .leading, spacing: 10) {
                FieldLabel("最低空き容量")
                SyncTextField(placeholder: "5", text: $sync.minFreeSpaceText)
                FieldLabel("キャッシュ方針")
                Picker("キャッシュ方針", selection: $sync.cachePolicy) {
                    ForEach(UXSyncSettings.CachePolicy.allCases) { policy in Text(policy.label).tag(policy) }
                }
                .labelsHidden()
                FieldLabel("優先フォーマット")
                Picker("優先フォーマット", selection: $sync.preferredFormat) {
                    ForEach(UXSyncSettings.PreferredFormat.allCases) { format in Text(format.label).tag(format) }
                }
                .labelsHidden()
                PillButton(title: "保存") { sync.saveStorageSettings() }
            }
            .padding(.top, 14)
        }
    }
}

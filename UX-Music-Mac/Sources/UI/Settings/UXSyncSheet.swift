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
                FieldLabel("ペアリング URI（相手の画面の「URI をコピー」で得た文字列）")
                SyncTextField(placeholder: "uxmusic://pair?v=2&hosts=…", text: $sync.pairingURIText)
                PillButton(title: sync.isPairing ? "ペアリング中..." : "ペアリング",
                           isDisabled: sync.isPairing || sync.pairingURIText.isEmpty) {
                    Task { await sync.pairWithURI() }
                }
            }
            .padding(.top, 14)
            if !sync.peerStatus.isEmpty {
                Text(sync.peerStatus).font(.system(size: 12)).foregroundStyle(Theme.textSecondaryRaised).padding(.top, 10)
            }
            VStack(spacing: 8) {
                ForEach(sync.rows) { row in PeerRow(row: row) }
            }
            .padding(.top, 10)
        }
        .confirmationDialog("このペアリングを解除しますか？", isPresented: Binding(
            get: { sync.pendingRemoval != nil },
            set: { if !$0 { sync.cancelRemoval() } }
        ), titleVisibility: .visible) {
            Button("解除", role: .destructive) {
                // confirmRemoval reads pendingRemoval when its task runs, but dismissing this
                // dialog clears it through the binding above first; capture the row now and hand
                // it back inside the task, so the confirmed removal cannot be lost to the race.
                let row = sync.pendingRemoval
                Task {
                    if let row { sync.requestRemoval(row) }
                    await sync.confirmRemoval()
                }
            }
            Button("キャンセル", role: .cancel) { sync.cancelRemoval() }
        } message: {
            Text("\(sync.pendingRemoval?.displayName ?? "") との同期を止めます。")
        }
    }
}

/// One device row: a paired peer with its online state and 解除, or a found device with the pairing hint.
private struct PeerRow: View {
    let row: SyncPeerRow
    @Environment(AppModel.self) private var model

    var body: some View {
        HStack(alignment: .top, spacing: 12) {
            VStack(alignment: .leading, spacing: 5) {
                Text(row.displayName).font(.system(size: 13.33, weight: .bold))
                Text(row.statusText)
                    .font(.system(size: 12))
                    .foregroundStyle(row.isOnline ? Theme.highlightBlue : Theme.textSecondaryRaised)
                if !row.hintText.isEmpty {
                    Text(row.hintText).font(.system(size: 12)).foregroundStyle(Theme.textSecondaryRaised)
                }
            }
            Spacer(minLength: 0)
            if row.isPaired {
                PillButton(title: "解除") { model.sync.requestRemoval(row) }
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 6).fill(Color.white.opacity(0.03)))
        .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Theme.bgLight, lineWidth: 1))
        .accessibilityElement(children: .contain)
    }
}

// MARK: - 同期

private struct TransferPanel: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        @Bindable var sync = model.sync
        VStack(alignment: .leading, spacing: 0) {
            PanelToolbar(title: "音源同期", status: sync.isTransferring ? "同期中" : (sync.selectedPeerID.isEmpty ? "同期元端末を選択してください" : "待機中")) {
                EmptyView()
            }
            VStack(alignment: .leading, spacing: 10) {
                FieldLabel("相手端末")
                Picker("相手端末", selection: $sync.selectedPeerID) {
                    Text(sync.pairedRows.isEmpty ? "ペアリング済み端末なし" : "同期相手を選択").tag("")
                    ForEach(sync.pairedRows) { row in Text(row.displayName).tag(row.deviceId) }
                }
                .labelsHidden()
                FieldLabel("転送時の音質")
                Picker("転送時の音質", selection: $sync.encodingMode) {
                    ForEach(UXSyncSettings.EncodingMode.allCases) { mode in Text(mode.label).tag(mode) }
                }
                .labelsHidden()
                WrapLayout(spacing: 8, rowSpacing: 8) {
                    ForEach(SyncTransferDirection.allCases) { direction in
                        PillButton(title: direction.label, isDisabled: !sync.canTransfer) { Task { await sync.run(direction) } }
                    }
                }
            }
            .padding(.top, 14)
            Text(sync.transferStatus)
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
                PillButton(title: "保存") { Task { await sync.saveStorageSettings() } }
            }
            .padding(.top, 14)
        }
    }
}

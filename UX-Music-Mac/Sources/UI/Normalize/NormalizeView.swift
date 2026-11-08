import SwiftUI

/// 音量をノーマライズ (`normalize-view.ts`, `normalize-view.css`): the controls on the left (drop zone, target,
/// save location, actions, progress), the file table on the right. The numbers in the table are Go's preview; the
/// name-column slider and the wrap switch of the web page did nothing useful and are left out.
struct NormalizeView: View {
    @Environment(AppModel.self) private var model
    @State private var isDropTargeted = false

    var body: some View {
        let store = model.normalize
        VStack(alignment: .leading, spacing: 0) {
            ViewHeader(title: "音量をノーマライズ") {
                HStack(spacing: 12) {
                    MTPPillButton(title: "リストをクリア") { store.clearList() }
                        .disabled(store.sources.isEmpty || store.isRunning)
                    MTPPillButton(title: "閉じる") { model.goBack() }
                }
            }
            // Side by side when the table gets a readable width (the web page's layout); otherwise the controls sit above it.
            ViewThatFits(in: .horizontal) {
                HStack(alignment: .top, spacing: 20) {
                    NormalizeControls(isDropTargeted: isDropTargeted, scrolls: true)
                        .frame(width: 280)
                    NormalizeTable().frame(minWidth: 470)
                }
                ScrollView {
                    VStack(alignment: .leading, spacing: 20) {
                        NormalizeControls(isDropTargeted: isDropTargeted, scrolls: false)
                        NormalizeTable().frame(height: 420)
                    }
                }
                .scrollIndicatorsAboveFloatingBar()
            }
            .padding(.horizontal, 20)
            .padding(.bottom, 20)
            .frame(maxHeight: .infinity, alignment: .top)
            Spacer().frame(height: Theme.Metrics.footerHeight)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .contentShape(Rectangle())
        .onDrop(of: [.fileURL], isTargeted: $isDropTargeted) { providers in
            DroppedFiles.load(from: providers) { paths in
                Task { await store.addDropped(urls: paths.map { URL(fileURLWithPath: $0) }) }
            }
            return true
        }
    }
}

private struct NormalizeControls: View {
    let isDropTargeted: Bool
    /// Beside the table the column scrolls on its own; above it the page scrolls.
    let scrolls: Bool
    @Environment(AppModel.self) private var model

    var body: some View {
        if scrolls { ScrollView { content }.scrollIndicators(.hidden) } else { content }
    }

    private var content: some View {
        let store = model.normalize
        return VStack(alignment: .leading, spacing: 20) {
                if store.ffmpeg == .missing { Banner(text: NormalizeWording.ffmpegMissing) }
                DropZone(isTargeted: isDropTargeted)
                TargetCard()
                SaveCard()
                if store.isRunning, let progress = store.progress {
                    ProgressCard(progress: progress)
                } else {
                    if store.isPreviewing { Text("計算中…").font(.system(size: 13)).foregroundStyle(Theme.textMuted) }
                    ActionButtons()
                }
        }
        .padding(.bottom, 8)
    }
}

/// An orange notice card (ffmpeg missing).
private struct Banner: View {
    let text: String
    var body: some View {
        Text(text)
            .font(.system(size: 13))
            .foregroundStyle(Theme.textPrimary)
            .fixedSize(horizontal: false, vertical: true)
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: 8).fill(Color(hex: 0xF59E0B, opacity: 0.18)))
            .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Color(hex: 0xF59E0B, opacity: 0.6), lineWidth: 1))
            .accessibilityLabel("ffmpeg が見つかりません")
    }
}

/// `#normalize-drop-zone`: a 2px dashed `--bg-light` border that turns pink while files are dragged over it.
private struct DropZone: View {
    let isTargeted: Bool
    @Environment(AppModel.self) private var model

    var body: some View {
        let store = model.normalize
        VStack(spacing: 10) {
            Text("ここにファイルやフォルダをドラッグ＆ドロップ")
                .font(.system(size: 14))
                .foregroundStyle(Theme.textMuted)
                .multilineTextAlignment(.center)
            WrapLayout(spacing: 8, rowSpacing: 8, alignment: .center) {
                MTPPillButton(title: "ファイルを追加") { Task { await store.addFiles() } }
                MTPPillButton(title: "フォルダを追加") { Task { await store.addFolder() } }
                MTPPillButton(title: "ライブラリから読み込む") {
                    store.addLibrary(trackIDs: NormalizeLibrarySource.trackIDs(in: model.library.index.songs))
                }
            }
        }
        .disabled(store.isRunning)
        .padding(20)
        .frame(maxWidth: .infinity)
        .background(RoundedRectangle(cornerRadius: 8).fill(isTargeted ? Theme.bgLight : .clear))
        .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(isTargeted ? Theme.highlightPink : Theme.bgLight, style: StrokeStyle(lineWidth: 2, dash: [6, 4])))
        .animation(.easeOut(duration: 0.2), value: isTargeted)
    }
}

private struct Card<Content: View>: View {
    @ViewBuilder var content: Content
    var body: some View {
        VStack(alignment: .leading, spacing: 15) { content }
            .padding(15)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: 8).fill(Theme.bgMedium))
    }
}

private struct TargetCard: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let store = model.normalize
        Card {
            HStack(spacing: 10) {
                Text("ターゲット音量:").font(.system(size: 13)).fixedSize()
                Slider(value: Binding(get: { store.target }, set: { store.setTarget($0) }),
                       in: NormalizeGain.targetRange, step: NormalizeGain.targetStep)
                    .tint(Theme.highlightBlue)
                    .disabled(store.isRunning)
                    .accessibilityLabel("ターゲット音量")
                Text(NormalizeGain.targetText(store.target))
                    .font(.system(size: 13, weight: .bold)).monospacedDigit()
                    .frame(minWidth: 78, alignment: .trailing)
            }
        }
    }
}

private struct SaveCard: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let store = model.normalize
        Card {
            HStack(spacing: 14) {
                Text("保存先:").font(.system(size: 13))
                RadioChoice(title: "上書き", isOn: store.mode == .overwrite) { store.setMode(.overwrite) }
                RadioChoice(title: "別のフォルダ", isOn: store.mode == .folder) { store.setMode(.folder) }
            }
            .disabled(store.isRunning)
            if store.mode == .folder {
                VStack(alignment: .leading, spacing: 6) {
                    Button { Task { await store.chooseOutputFolder() } } label: {
                        Text("フォルダを選択...")
                            .font(.system(size: 13))
                            .foregroundStyle(Theme.textSecondary)
                            .padding(.horizontal, 10).padding(.vertical, 5)
                            .background(RoundedRectangle(cornerRadius: 4).fill(Theme.bgDarkest))
                            .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(Theme.bgLight, lineWidth: 1))
                    }
                    .buttonStyle(.plain)
                    .disabled(store.isRunning)
                    Text(store.outputFolderName ?? "選択されていません")
                        .font(.system(size: 12)).foregroundStyle(Theme.textMutedRaised)
                        .lineLimit(3).truncationMode(.middle)
                }
            } else {
                Toggle(isOn: Binding(get: { store.backup }, set: { store.setBackup($0) })) {
                    Text("元ファイルのバックアップを作成する (.bak)").font(.system(size: 13))
                }
                .toggleStyle(.checkbox)
                .disabled(store.isRunning)
            }
        }
    }
}

private struct RadioChoice: View {
    let title: String
    let isOn: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 6) {
                Circle()
                    .strokeBorder(isOn ? Theme.highlightBlue : Theme.textMutedRaised, lineWidth: 1.5)
                    .background(Circle().fill(isOn ? Theme.highlightBlue : .clear).padding(3.5))
                    .frame(width: 14, height: 14)
                Text(title).font(.system(size: 13)).foregroundStyle(Theme.textPrimary)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(isOn ? .isSelected : [])
    }
}

private struct ActionButtons: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let store = model.normalize
        ActionButton(title: "ノーマライズを適用", enabled: store.canApply, gradient: true) { model.requestNormalizeApply() }
    }
}

/// `.normalize-actions button`: bold 16px; `--bg-light`, or the pink → blue gradient for 適用; dark and muted when disabled.
private struct ActionButton: View {
    let title: String
    let enabled: Bool
    let gradient: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Text(title)
                .font(.system(size: 16, weight: .bold))
                .foregroundStyle(enabled ? Theme.textPrimary : Theme.textMuted)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 15)
                .background(RoundedRectangle(cornerRadius: 4).fill(enabled ? (gradient ? AnyShapeStyle(Theme.accentGradient) : AnyShapeStyle(Theme.bgLight)) : AnyShapeStyle(Theme.bgDarkest)))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!enabled)
    }
}

private struct ProgressCard: View {
    let progress: NormalizeProgress
    @Environment(AppModel.self) private var model

    var body: some View {
        let store = model.normalize
        Card {
            Text(store.isCancelling ? "中止しています…" : progress.label).font(.system(size: 14))
            MTPGradientBar(fraction: progress.fraction)
            ActionButton(title: "中止", enabled: !store.isCancelling, gradient: false) { Task { await store.cancel() } }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("処理の進行状況")
    }
}

// MARK: - Table

private enum Columns {
    static let loudness: CGFloat = 104
    static let gain: CGFloat = 92
    static let status: CGFloat = 130
}

private struct NormalizeTable: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let store = model.normalize
        VStack(spacing: 0) {
            HStack(spacing: 0) {
                HeaderCell("ファイル名").frame(maxWidth: .infinity, alignment: .leading)
                HeaderCell("現在の音量").frame(width: Columns.loudness, alignment: .leading)
                HeaderCell("調整値").frame(width: Columns.gain, alignment: .leading)
                HeaderCell("ステータス").frame(width: Columns.status, alignment: .leading)
            }
            .frame(height: 40)
            .background(Theme.bgMedium)
            Theme.bgLight.frame(height: 1)
            if store.entries.isEmpty {
                Text(store.sources.isEmpty ? "ファイルを追加すると、ここに一覧が表示されます" : "一覧を計算しています")
                    .font(.system(size: 14)).foregroundStyle(Theme.textMuted)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(store.entries) { entry in
                            NormalizeRowView(entry: entry)
                            Theme.bgLight.frame(height: 1)
                        }
                    }
                }
                .scrollIndicatorsAboveFloatingBar()
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .clipShape(RoundedRectangle(cornerRadius: 8))
        .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Theme.bgLight, lineWidth: 1))
    }
}

private struct HeaderCell: View {
    let title: String
    init(_ title: String) { self.title = title }
    var body: some View {
        Text(title).font(.system(size: 13, weight: .bold)).foregroundStyle(Theme.textPrimary).padding(.horizontal, 8)
    }
}

private struct NormalizeRowView: View {
    let entry: NormalizeEntry
    @Environment(AppModel.self) private var model

    private var statusText: String {
        if entry.busy { return "適用中…" }
        switch entry.state {
        case .measured: return "解析済み"
        case .applied: return "完了"
        case .failed: return "エラー"
        }
    }
    private var statusColour: Color {
        if entry.busy { return Theme.highlightBlue }
        switch entry.state {
        case .measured: return Color(hex: 0x4CAF50)
        case .applied: return Color(hex: 0x2196F3)
        case .failed: return Color(hex: 0xF44336)
        }
    }

    var body: some View {
        let store = model.normalize
        HStack(spacing: 0) {
            Text(entry.name)
                .font(.system(size: 13)).lineLimit(1).truncationMode(.middle)
                .padding(.horizontal, 8)
                .frame(maxWidth: .infinity, alignment: .leading)
                .help(entry.sourcePath)
            Text(entry.loudness.map(NormalizeGain.lufsText) ?? "-")
                .font(.system(size: 13)).monospacedDigit()
                .padding(.horizontal, 8).frame(width: Columns.loudness, alignment: .leading)
            Text(entry.state == .failed ? "-" : NormalizeGain.gainText(entry.gainDb))
                .font(.system(size: 13)).monospacedDigit().lineLimit(1).minimumScaleFactor(0.8)
                .padding(.horizontal, 8).frame(width: Columns.gain, alignment: .leading)
            VStack(alignment: .leading, spacing: 2) {
                Text(statusText).font(.system(size: 13)).foregroundStyle(statusColour)
                if entry.clips, !entry.busy {
                    Text("音割れのおそれ").font(.system(size: 11)).foregroundStyle(Color(hex: 0xF59E0B))
                }
                if let message = entry.message, !entry.busy {
                    Text(message)
                        .font(.system(size: 11)).foregroundStyle(entry.state == .failed ? Color(hex: 0xF44336) : Theme.textMuted)
                        .lineLimit(2).truncationMode(.tail)
                }
            }
            .padding(.horizontal, 8).frame(width: Columns.status, alignment: .leading)
            .help(entry.message ?? statusText)
        }
        .padding(.vertical, 8)
        .frame(minHeight: 44)
        .contextMenu {
            Button(store.removalTitle(for: entry)) { store.removeEntry(id: entry.id) }
                .disabled(store.isRunning)
        }
        .accessibilityElement(children: .combine)
    }
}

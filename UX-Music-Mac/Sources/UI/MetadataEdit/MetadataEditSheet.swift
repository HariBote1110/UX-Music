import AppKit
import SwiftUI

private enum MetadataTab: String, CaseIterable, Identifiable {
    case details = "詳細"
    case file = "ファイル"
    var id: String { rawValue }
}

/// 情報を編集: a 640 x 580 `--bg-medium` panel over a 60% scrim (the shape of the album-order editor) with the tabs
/// 詳細 / ファイル, the notices, and キャンセル / 保存. The draft lives in the store; this view only shows it.
struct MetadataEditHost: View {
    let store: MetadataEditStore
    @State private var tab = MetadataTab.details

    var body: some View {
        ZStack {
            Color.black.opacity(0.6)
                .contentShape(Rectangle())
                .onTapGesture { store.requestCancel() }
            VStack(spacing: 0) {
                header
                content
                footer
            }
            .frame(width: 640, height: 600)
            .background(RoundedRectangle(cornerRadius: 12).fill(Theme.bgMedium))
            .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(Color.white.opacity(0.08), lineWidth: 1))
            .overlay { if store.isConfirmingDiscard { DiscardConfirmation(store: store) } }
            .clipShape(RoundedRectangle(cornerRadius: 12))
            .shadow(color: .black.opacity(0.6), radius: 30, y: 20)
            .accessibilityElement(children: .contain)
            .accessibilityAddTraits(.isModal)
        }
        .task { await store.load() }
        #if DEBUG
        .onAppear { if ProcessInfo.processInfo.arguments.contains("--debug-metadata-file-tab") { tab = .file } }
        #endif
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 10) {
            VStack(alignment: .leading, spacing: 3) {
                Text(store.title)
                    .font(.system(size: 16, weight: .semibold))
                    .lineLimit(1).truncationMode(.tail)
                    .accessibilityAddTraits(.isHeader)
                Text(subtitle)
                    .font(.system(size: 12))
                    .foregroundStyle(Theme.textSecondaryRaised)
                    .lineLimit(1)
            }
            Picker("", selection: $tab) {
                ForEach(MetadataTab.allCases) { Text($0.rawValue).tag($0) }
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .fixedSize()
            .accessibilityLabel("表示するタブ")
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 24).padding(.top, 20).padding(.bottom, 14)
        .overlay(alignment: .bottom) { Color.white.opacity(0.07).frame(height: 1) }
    }

    private var subtitle: String {
        let count = store.songIDs.count
        if count > 1 { return "\(count)曲を選択中 — 値が異なる項目は「複数の値」と表示され、編集するまで変更されません" }
        return store.entries.first.map { [$0.value(.artist), $0.value(.album)].filter { !$0.isEmpty }.joined(separator: " — ") } ?? ""
    }

    @ViewBuilder
    private var content: some View {
        switch store.phase {
        case .loading:
            VStack { ProgressView().controlSize(.small); Text("読み込み中…").font(.system(size: 12)).foregroundStyle(Theme.textMutedRaised) }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        case .failedToLoad(let reason):
            Text("曲の情報を読み込めませんでした: \(reason)")
                .font(.system(size: 13)).foregroundStyle(Color(hex: 0xFF8A8A))
                .multilineTextAlignment(.center).padding(24)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        case .ready, .saving:
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    MetadataNotices(store: store)
                    switch tab {
                    case .details: MetadataDetailsTab(store: store)
                    case .file: MetadataFileTab(entries: store.entries)
                    }
                }
                .padding(.horizontal, 24).padding(.vertical, 12)
            }
            .disabled(store.phase == .saving)
        }
    }

    private var footer: some View {
        HStack(spacing: 8) {
            if store.phase == .saving { SavingStatus(store: store) } else if let message = store.errorMessage {
                Text(message).font(.system(size: 12)).foregroundStyle(Color(hex: 0xFF8A8A)).lineLimit(2)
            }
            Spacer(minLength: 0)
            MetadataSheetButton(title: "キャンセル", primary: false) { store.requestCancel() }
                .disabled(store.phase == .saving)
            MetadataSheetButton(title: saveTitle, primary: true) { Task { await store.save() } }
                .disabled(!store.canSave)
                .opacity(store.canSave ? 1 : 0.45)
        }
        .padding(.horizontal, 20).padding(.vertical, 14)
        .overlay(alignment: .top) { Color.white.opacity(0.07).frame(height: 1) }
    }

    private var saveTitle: String {
        if store.phase == .saving { return "保存中..." }
        return store.retryCount > 0 ? "失敗した\(store.retryCount)曲を再試行" : "保存"
    }
}

// MARK: - Notices

/// The library-only notice, the file/library mismatch with its action, and the songs that could not be saved.
private struct MetadataNotices: View {
    let store: MetadataEditStore

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if store.draft.libraryOnlyCount > 0 {
                NoticeBox(text: MetadataEditWording.libraryOnlyNotice(count: store.draft.libraryOnlyCount, total: store.draft.totalCount),
                          tint: Color(hex: 0xF59E0B))
            }
            if store.hasMismatch {
                NoticeBox(text: MetadataEditWording.mismatchNotice, tint: Theme.highlightBlue) {
                    Button { Task { await store.reloadFromFile() } } label: {
                        Text("ファイルのタグを読み直す").font(.system(size: 12, weight: .semibold)).foregroundStyle(Theme.highlightBlue)
                    }
                    .buttonStyle(.plain)
                    .disabled(!store.canReloadFromFile)
                    .opacity(store.canReloadFromFile ? 1 : 0.4)
                    .help(store.canReloadFromFile ? "ファイルのタグをライブラリに取り込みます" : "先に変更を保存するか取り消してください")
                }
            }
            if !store.failures.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    Text("更新できなかった曲 (\(store.failures.count))").font(.system(size: 12, weight: .semibold)).foregroundStyle(Color(hex: 0xFF8A8A))
                    ForEach(Array(store.failures.enumerated()), id: \.offset) { _, failure in
                        VStack(alignment: .leading, spacing: 1) {
                            Text(failure.title.isEmpty ? failure.songID : failure.title).font(.system(size: 12)).lineLimit(1)
                            Text(failure.error).font(.system(size: 11)).foregroundStyle(Theme.textMutedRaised).fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    Text("保存を押すと、失敗した曲だけをもう一度更新します。").font(.system(size: 11)).foregroundStyle(Theme.textMutedRaised)
                }
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(RoundedRectangle(cornerRadius: 6).fill(Color(hex: 0xFF5555).opacity(0.12)))
                .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Color(hex: 0xFF5555).opacity(0.35), lineWidth: 1))
            }
        }
    }
}

private struct NoticeBox<Trailing: View>: View {
    let text: String
    let tint: Color
    @ViewBuilder var trailing: Trailing

    init(text: String, tint: Color, @ViewBuilder trailing: () -> Trailing) {
        self.text = text
        self.tint = tint
        self.trailing = trailing()
    }

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Text(text).font(.system(size: 12)).foregroundStyle(Theme.textPrimary).fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
            trailing
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 6).fill(tint.opacity(0.14)))
        .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(tint.opacity(0.4), lineWidth: 1))
        .accessibilityElement(children: .combine)
    }
}

private extension NoticeBox where Trailing == EmptyView {
    init(text: String, tint: Color) { self.init(text: text, tint: tint) { EmptyView() } }
}

private struct SavingStatus: View {
    let store: MetadataEditStore

    var body: some View {
        HStack(spacing: 8) {
            ProgressView().controlSize(.small)
            if let progress = store.progress {
                Text("\(progress.current) / \(progress.total)\(progress.title.isEmpty ? "" : " — \(progress.title)")")
                    .font(.system(size: 12)).foregroundStyle(Theme.textSecondaryRaised).lineLimit(1).truncationMode(.tail)
            } else {
                Text("保存しています…").font(.system(size: 12)).foregroundStyle(Theme.textSecondaryRaised)
            }
        }
        .accessibilityElement(children: .combine)
    }
}

// MARK: - 詳細

private struct MetadataDetailsTab: View {
    let store: MetadataEditStore

    var body: some View {
        HStack(alignment: .top, spacing: 20) {
            MetadataArtworkEditor(store: store)
            VStack(alignment: .leading, spacing: 12) {
                MetadataTextRow(store: store, field: .title)
                MetadataTextRow(store: store, field: .artist)
                MetadataTextRow(store: store, field: .album)
                MetadataTextRow(store: store, field: .albumArtist)
            }
        }
        HStack(alignment: .top, spacing: 12) {
            MetadataTextRow(store: store, field: .year).frame(maxWidth: 110)
            MetadataTextRow(store: store, field: .genre)
            MetadataTextRow(store: store, field: .composer)
        }
        HStack(alignment: .top, spacing: 12) {
            MetadataPairRow(store: store, label: "トラック", number: .trackNumber, total: .trackTotal)
            MetadataPairRow(store: store, label: "ディスク", number: .discNumber, total: .discTotal)
        }
    }
}

/// A label with the changed marker, then the field. Clicking the marker puts the field back.
private struct MetadataFieldLabel: View {
    let text: String
    let isEdited: Bool
    let revert: () -> Void

    var body: some View {
        HStack(spacing: 6) {
            Text(text).font(.system(size: 11, weight: .semibold)).foregroundStyle(Theme.textSecondaryRaised)
            if isEdited {
                Button(action: revert) {
                    Circle().fill(Theme.highlightPink).frame(width: 7, height: 7).padding(4).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help("変更しました。クリックで元に戻します")
                .accessibilityLabel("\(text) は変更済み。元に戻す")
            }
        }
        .frame(height: 14)
    }
}

private struct MetadataInput: ViewModifier {
    let isEdited: Bool
    let hasError: Bool

    func body(content: Content) -> some View {
        content
            .textFieldStyle(.plain)
            .font(.system(size: 13))
            .padding(.horizontal, 8).padding(.vertical, 7)
            .background(RoundedRectangle(cornerRadius: 4).fill(Theme.bgDark))
            .overlay(RoundedRectangle(cornerRadius: 4)
                .strokeBorder(hasError ? Color(hex: 0xFF5555) : (isEdited ? Theme.highlightBlue : Color(hex: 0x535353)), lineWidth: 1))
    }
}

private struct MetadataTextRow: View {
    let store: MetadataEditStore
    let field: MetadataField

    var body: some View {
        let draft = store.draft
        VStack(alignment: .leading, spacing: 4) {
            MetadataFieldLabel(text: field.label, isEdited: draft.isEdited(field)) { store.draft.revert(field) }
            HStack(spacing: 4) {
                TextField(draft.isMixed(field) ? "複数の値" : "", text: Binding(get: { store.draft.text(field) }, set: { store.draft.setText($0, for: field) }))
                    .modifier(MetadataInput(isEdited: draft.isEdited(field), hasError: draft.errors[field] != nil))
                    .onSubmit { Task { await store.save() } }
                    .accessibilityLabel(field.label)
                if draft.isMixed(field) && !draft.isEdited(field) {
                    Button { store.draft.clear(field) } label: {
                        Image(systemName: "xmark.circle.fill").foregroundStyle(Theme.textMutedRaised).padding(2).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .help("すべての曲でこの項目を空にします")
                    .accessibilityLabel("\(field.label) をすべて空にする")
                }
            }
            if let error = draft.errors[field] { Text(error).font(.system(size: 11)).foregroundStyle(Color(hex: 0xFF8A8A)) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// "3 / 12": the number and the total side by side.
private struct MetadataPairRow: View {
    let store: MetadataEditStore
    let label: String
    let number: MetadataField
    let total: MetadataField

    var body: some View {
        let draft = store.draft
        VStack(alignment: .leading, spacing: 4) {
            MetadataFieldLabel(text: label, isEdited: draft.isEdited(number) || draft.isEdited(total)) {
                store.draft.revert(number)
                store.draft.revert(total)
            }
            HStack(spacing: 6) {
                numberField(number)
                Text("/").foregroundStyle(Theme.textMutedRaised)
                numberField(total)
            }
            if let error = draft.errors[number] ?? draft.errors[total] { Text(error).font(.system(size: 11)).foregroundStyle(Color(hex: 0xFF8A8A)) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func numberField(_ field: MetadataField) -> some View {
        let draft = store.draft
        return TextField(draft.isMixed(field) ? "複数" : "", text: Binding(get: { store.draft.text(field) }, set: { store.draft.setText($0, for: field) }))
            .modifier(MetadataInput(isEdited: draft.isEdited(field), hasError: draft.errors[field] != nil))
            .multilineTextAlignment(.center)
            .onSubmit { Task { await store.save() } }
            .accessibilityLabel(field.label)
    }
}

// MARK: - Artwork

private struct MetadataArtworkEditor: View {
    let store: MetadataEditStore
    @State private var isDropTargeted = false

    var body: some View {
        let draft = store.draft
        VStack(spacing: 8) {
            artwork
                .frame(width: 160, height: 160)
                .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: 8, style: .continuous)
                    .strokeBorder(isDropTargeted ? Theme.highlightPink : (draft.artwork != nil ? Theme.highlightBlue : Color.white.opacity(0.1)),
                                  style: StrokeStyle(lineWidth: isDropTargeted ? 2 : 1, dash: isDropTargeted ? [6, 4] : [])))
                .onDrop(of: [.fileURL], isTargeted: $isDropTargeted) { providers in
                    DroppedFiles.load(from: providers) { store.dropArtwork(paths: $0) }
                    return true
                }
                .help("画像をドロップして差し替えます")
                .accessibilityLabel("ジャケット")
            HStack(spacing: 6) {
                MetadataSheetButton(title: "選択...", primary: false, small: true) { store.chooseArtwork() }
                if draft.artwork != nil {
                    MetadataSheetButton(title: "元に戻す", primary: false, small: true) { store.draft.artwork = nil }
                } else if draft.artworkRemovalSupported {
                    MetadataSheetButton(title: "削除", primary: false, small: true) { store.draft.artwork = .remove }
                }
            }
            if draft.artwork != nil {
                HStack(spacing: 4) {
                    Circle().fill(Theme.highlightPink).frame(width: 7, height: 7)
                    Text("変更あり").font(.system(size: 11)).foregroundStyle(Theme.textSecondaryRaised)
                }
            }
        }
        .frame(width: 160)
    }

    @ViewBuilder
    private var artwork: some View {
        switch store.draft.artwork {
        case .replace(let path):
            if let image = NSImage(contentsOfFile: path) {
                Image(nsImage: image).resizable().interpolation(.high).aspectRatio(contentMode: .fill)
            } else {
                ArtworkPlaceholder()
            }
        case .remove:
            ZStack {
                Theme.bgDark
                Text("ジャケットを削除します").font(.system(size: 12)).foregroundStyle(Theme.textSecondary).multilineTextAlignment(.center).padding(12)
            }
        case nil:
            if store.hasMixedArtwork {
                ZStack {
                    Theme.bgDark
                    Text("複数のジャケット").font(.system(size: 12)).foregroundStyle(Theme.textMuted)
                }
            } else {
                ArtworkView(artworkId: store.commonArtworkID, pointSize: 160, shape: .rounded(0))
            }
        }
    }
}

// MARK: - ファイル

private struct MetadataFileTab: View {
    let entries: [SongMetadataEntry]

    var body: some View {
        let infos = entries.map(\.info)
        let rows = MetadataFileSummary.rows(for: infos)
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(rows.enumerated()), id: \.offset) { _, row in
                HStack(alignment: .firstTextBaseline, spacing: 16) {
                    Text(row.label).font(.system(size: 12)).foregroundStyle(Theme.textSecondaryRaised).frame(width: 130, alignment: .trailing)
                    Text(row.value).font(.system(size: 13)).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
                }
                .padding(.vertical, 7)
                .overlay(alignment: .bottom) { Color.white.opacity(0.04).frame(height: 1) }
                .accessibilityElement(children: .combine)
            }
            let paths = MetadataFileSummary.revealPaths(for: infos)
            if !paths.isEmpty {
                HStack {
                    Spacer().frame(width: 146)
                    MetadataSheetButton(title: "Finder で表示", primary: false, small: true) {
                        NSWorkspace.shared.activateFileViewerSelecting(paths.map { URL(fileURLWithPath: $0) })
                    }
                    Spacer(minLength: 0)
                }
                .padding(.top, 12)
            }
        }
    }
}

// MARK: - Shared pieces

/// `.album-order-modal__btn`: 13px, 6px radius; secondary `--bg-light`, primary `--accent`.
private struct MetadataSheetButton: View {
    let title: String
    let primary: Bool
    var small = false
    let action: () -> Void
    @Environment(\.isEnabled) private var isEnabled

    var body: some View {
        Button(action: action) {
            Text(title)
                .font(.system(size: small ? 12 : 13))
                .foregroundStyle(primary ? Color.white : Theme.textSecondaryRaised)
                .padding(.horizontal, small ? 12 : 16).padding(.vertical, small ? 4 : 6)
                .background(RoundedRectangle(cornerRadius: 6).fill(primary ? Theme.accent : Theme.bgLight))
                .contentShape(RoundedRectangle(cornerRadius: 6))
        }
        .buttonStyle(.plain)
    }
}

/// Asked when cancelling with unsaved changes.
private struct DiscardConfirmation: View {
    let store: MetadataEditStore

    var body: some View {
        ZStack {
            Color.black.opacity(0.5).contentShape(Rectangle()).onTapGesture { store.keepEditing() }
            VStack(alignment: .leading, spacing: 10) {
                Text("変更を破棄しますか？").font(.system(size: 15, weight: .semibold)).accessibilityAddTraits(.isHeader)
                Text("保存していない変更は失われます。").font(.system(size: 12)).foregroundStyle(Theme.textSecondaryRaised)
                HStack(spacing: 8) {
                    Spacer(minLength: 0)
                    MetadataSheetButton(title: "編集を続ける", primary: false) { store.keepEditing() }
                    MetadataSheetButton(title: "破棄", primary: true) { store.discard() }
                }
                .padding(.top, 6)
            }
            .padding(20)
            .frame(width: 340)
            .background(RoundedRectangle(cornerRadius: 10).fill(Theme.bgLight))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Color.white.opacity(0.1), lineWidth: 1))
            .shadow(color: .black.opacity(0.5), radius: 20, y: 10)
            .accessibilityElement(children: .contain)
            .accessibilityAddTraits(.isModal)
        }
    }
}

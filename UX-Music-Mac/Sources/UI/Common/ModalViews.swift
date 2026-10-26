import SwiftUI

/// `#modal-overlay` / `#modal`: a 70% black scrim and a `--bg-light` panel (25px padding, 8px radius,
/// up to 500px wide) with a title, an optional grey message, an optional input and the buttons.
/// macOS 26 draws the panel as Liquid Glass; macOS 14/15 keep the web's flat fill.
struct InputModalHost: View {
    let request: InputModalRequest
    @Environment(AppModel.self) private var model
    @State private var text = ""
    @FocusState private var isFocused: Bool

    var body: some View {
        ZStack {
            Color.black.opacity(0.7)
                .contentShape(Rectangle())
                .onTapGesture { model.modals.cancelInput() }
            VStack(alignment: .leading, spacing: 0) {
                Text(request.title)
                    .font(.system(size: 18.72, weight: .bold))
                    .padding(.bottom, 8)
                    .accessibilityAddTraits(.isHeader)
                if let message = request.message {
                    Text(message)
                        .font(.system(size: 14))
                        .foregroundStyle(Theme.textMutedRaised)
                        .fixedSize(horizontal: false, vertical: true)
                        .padding(.bottom, 14)
                }
                if request.requiresInput {
                    HStack(spacing: 8) {
                    TextField(request.placeholder, text: $text)
                        .textFieldStyle(.plain)
                        .font(.system(size: 13.33))
                        .padding(10)
                        .background(RoundedRectangle(cornerRadius: 4).fill(Theme.bgDark))
                        .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(Color(hex: 0x535353), lineWidth: 1))
                        .focused($isFocused)
                        .onSubmit { model.modals.submit(text) }
                        .accessibilityLabel(request.placeholder)
                    if let browse = request.browse {
                        ModalCancelButton(title: request.browseTitle ?? "選択…") { if let picked = browse() { text = picked } }
                    }
                    }
                    .padding(.top, 10).padding(.bottom, 20)
                } else {
                    Spacer().frame(height: 20)
                }
                HStack(spacing: 10) {
                    Spacer(minLength: 0)
                    ModalCancelButton(title: request.cancelText) { model.modals.cancelInput() }
                    ModalOKButton(title: request.okText) { model.modals.submit(text) }
                }
            }
            .padding(25)
            .frame(maxWidth: 500)
            .readableGlass(in: RoundedRectangle(cornerRadius: 8), fallback: Theme.bgLight)
            .shadow(color: .black.opacity(0.5), radius: 15, y: 5)
            .padding(24)
            .accessibilityElement(children: .contain)
            .accessibilityAddTraits(.isModal)
        }
        .onAppear { if request.requiresInput { isFocused = true } }
    }
}

/// `.modal-buttons button` + `#modal-cancel-btn`: transparent, white bold text, `--bg-hover` on hover.
struct ModalCancelButton: View {
    let title: String
    let action: () -> Void
    @State private var isHovered = false

    var body: some View {
        Button(action: action) {
            Text(title)
                .font(.system(size: 13.33, weight: .bold))
                .foregroundStyle(Theme.textPrimary)
                .padding(.horizontal, 20).padding(.vertical, 10)
                .background(RoundedRectangle(cornerRadius: 4).fill(isHovered ? Theme.bgHover : .clear))
                .contentShape(RoundedRectangle(cornerRadius: 4))
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
    }
}

/// `#modal-ok-btn`: the pink → blue gradient.
struct ModalOKButton: View {
    let title: String
    let action: () -> Void
    @State private var isHovered = false

    var body: some View {
        Button(action: action) {
            Text(title)
                .font(.system(size: 13.33, weight: .bold))
                .foregroundStyle(Theme.textPrimary)
                .padding(.horizontal, 20).padding(.vertical, 10)
                .background(RoundedRectangle(cornerRadius: 4).fill(Theme.accentGradient))
                .opacity(isHovered ? 0.9 : 1)
                .contentShape(RoundedRectangle(cornerRadius: 4))
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
    }
}

/// `.album-order-overlay` / `.album-order-modal`: a 60% scrim and a 560 x 600 `--bg-medium` panel
/// (12px radius) with a header, one numbered row per song (52px), and リセット / キャンセル / 確定.
struct AlbumOrderEditorHost: View {
    let request: AlbumOrderRequest
    @Environment(AppModel.self) private var model
    @State private var editor: AlbumOrderEditor
    @State private var isSaving = false

    init(request: AlbumOrderRequest) {
        self.request = request
        _editor = State(initialValue: AlbumOrderEditor(songs: request.songs))
    }

    var body: some View {
        ZStack {
            Color.black.opacity(0.6)
                .contentShape(Rectangle())
                .onTapGesture { model.modals.closeAlbumOrder() }
            VStack(spacing: 0) {
                VStack(alignment: .leading, spacing: 4) {
                    Text("曲順を編集")
                        .font(.system(size: 16, weight: .semibold))
                        .accessibilityAddTraits(.isHeader)
                    Text("\(request.albumTitle) — 番号を入力して確定してください")
                        .font(.system(size: 12))
                        .foregroundStyle(Theme.textSecondaryRaised)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 24).padding(.top, 20).padding(.bottom, 14)
                .overlay(alignment: .bottom) { Color.white.opacity(0.07).frame(height: 1) }

                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(editor.rows) { row in
                            AlbumOrderRow(row: row) { editor.setOrder($0, for: row.id) }
                        }
                    }
                }

                HStack(spacing: 8) {
                    Spacer(minLength: 0)
                    footerButton("リセット", primary: false) { editor.reset() }
                    footerButton("キャンセル", primary: false) { model.modals.closeAlbumOrder() }
                    footerButton(isSaving ? "保存中..." : "確定", primary: true) { save() }
                }
                .disabled(isSaving)
                .padding(.horizontal, 20).padding(.vertical, 14)
                .overlay(alignment: .top) { Color.white.opacity(0.07).frame(height: 1) }
            }
            .frame(width: 560, height: 600)
            .background(RoundedRectangle(cornerRadius: 12).fill(Theme.bgMedium))
            .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(Color.white.opacity(0.08), lineWidth: 1))
            .clipShape(RoundedRectangle(cornerRadius: 12))
            .shadow(color: .black.opacity(0.6), radius: 30, y: 20)
            .accessibilityElement(children: .contain)
            .accessibilityAddTraits(.isModal)
        }
    }

    private func save() {
        isSaving = true
        let ids = editor.orderedIDs
        Task {
            let saved = await model.saveAlbumOrder(albumKey: request.albumKey, orderedIDs: ids)
            if !saved { isSaving = false }
        }
    }

    /// `.album-order-modal__btn`: 13px, 6px radius; secondary `--bg-light`, primary `--accent`.
    private func footerButton(_ title: String, primary: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(title)
                .font(.system(size: 13))
                .foregroundStyle(primary ? Color.white : Theme.textSecondaryRaised)
                .padding(.horizontal, 16).padding(.vertical, 6)
                .background(RoundedRectangle(cornerRadius: 6).fill(primary ? Theme.accent : Theme.bgLight))
                .contentShape(RoundedRectangle(cornerRadius: 6))
        }
        .buttonStyle(.plain)
    }
}

/// `.album-order-row`: the number field (52px) beside the title and "artist · time".
private struct AlbumOrderRow: View {
    let row: AlbumOrderEditor.Row
    let commit: (String) -> Void
    @State private var draft: String
    @State private var isHovered = false
    @FocusState private var isFocused: Bool

    init(row: AlbumOrderEditor.Row, commit: @escaping (String) -> Void) {
        self.row = row
        self.commit = commit
        _draft = State(initialValue: String(row.order))
    }

    var body: some View {
        HStack(spacing: 12) {
            TextField("", text: $draft)
                .textFieldStyle(.plain)
                .font(.system(size: 13))
                .multilineTextAlignment(.center)
                .frame(width: 40)
                .padding(.horizontal, 6).padding(.vertical, 4)
                .background(RoundedRectangle(cornerRadius: 5).fill(Theme.bgDark))
                .overlay(RoundedRectangle(cornerRadius: 5)
                    .strokeBorder(isFocused ? Theme.accent : Color.white.opacity(0.15), lineWidth: 1))
                .focused($isFocused)
                .onChange(of: draft) { _, value in commit(value) }
                .onChange(of: row.order) { _, order in if !isFocused { draft = String(order) } }
                .onChange(of: isFocused) { _, focused in if !focused { draft = String(row.order) } }
                .accessibilityLabel("\(row.title) の曲順")
            VStack(alignment: .leading, spacing: 2) {
                Text(row.title).font(.system(size: 13)).lineLimit(1).truncationMode(.tail)
                Text(row.subtitle).font(.system(size: 11)).foregroundStyle(Theme.textMutedRaised).lineLimit(1).truncationMode(.tail)
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 20)
        .frame(height: 52)
        .background(isHovered ? Theme.bgLight : .clear)
        .overlay(alignment: .bottom) { Color.white.opacity(0.04).frame(height: 1) }
        .onHover { isHovered = $0 }
    }
}

/// `#lyrics-translation-modal`: the pasted translation, a hint line (orange) and 保存して再読み込み.
struct TranslationPasteHost: View {
    let request: TranslationPasteRequest
    @Environment(AppModel.self) private var model
    @State private var text = ""
    @State private var hint = ""
    @State private var isSaving = false

    var body: some View {
        ZStack {
            Color.black.opacity(0.7)
                .contentShape(Rectangle())
                .onTapGesture { model.modals.closeTranslationPaste() }
            VStack(alignment: .leading, spacing: 0) {
                Text("和訳の貼り付け")
                    .font(.system(size: 18.72, weight: .bold))
                    .padding(.bottom, 8)
                    .accessibilityAddTraits(.isHeader)
                Text(Self.description)
                    .font(.system(size: 14))
                    .foregroundStyle(Theme.textMutedRaised)
                    .fixedSize(horizontal: false, vertical: true)
                TextEditor(text: $text)
                    .font(.system(size: 13, design: .monospaced))
                    .lineSpacing(13 * 0.45 - 3)
                    .scrollContentBackground(.hidden)
                    .padding(6)
                    .frame(height: 220)
                    .background(RoundedRectangle(cornerRadius: 4).fill(Theme.bgDark))
                    .overlay(alignment: .topLeading) {
                        if text.isEmpty {
                            Text("1. こんにちは\n2. 世界")
                                .font(.system(size: 13, design: .monospaced))
                                .foregroundStyle(Theme.textMuted)
                                .padding(.horizontal, 11).padding(.vertical, 6)
                                .allowsHitTesting(false)
                        }
                    }
                    .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(Color(hex: 0x535353), lineWidth: 1))
                    .padding(.vertical, 8)
                    .accessibilityLabel("和訳テキスト")
                Text(hint)
                    .font(.system(size: 12))
                    .foregroundStyle(Color(hex: 0xF59E0B))
                    .frame(minHeight: 14.4, alignment: .leading)
                    .padding(.bottom, 8)
                HStack(spacing: 10) {
                    Spacer(minLength: 0)
                    ModalCancelButton(title: "キャンセル") { model.modals.closeTranslationPaste() }
                    ModalOKButton(title: "保存して再読み込み") { save() }
                }
                .padding(.top, 12)
            }
            .padding(25)
            .frame(maxWidth: 560)
            .readableGlass(in: RoundedRectangle(cornerRadius: 8), fallback: Theme.bgLight)
            .shadow(color: .black.opacity(0.5), radius: 15, y: 5)
            .padding(24)
            .accessibilityElement(children: .contain)
            .accessibilityAddTraits(.isModal)
        }
        .onAppear { hint = request.openingHint }
    }

    private func save() {
        guard !isSaving else { return }
        isSaving = true
        Task {
            if let reason = await model.saveTranslation(pasted: text) { hint = reason }
            isSaving = false
        }
    }

    private static let description = "LLM の返答（番号付き 1. 2. … 推奨）を貼り付け、保存で歌詞ディレクトリに反映します。英語の空行（間奏）は番号をずらさないよう 1 行そろえてください。アプリ側では和訳は表示・保存とも出しません（タイムスタンプのみ、または空行）。"
}

/// `.caption-selection-overlay` / `.caption-selection-dialog`: a 72% scrim and a 480px `--bg-light` panel
/// (14px radius) with the title, the video title, one button per choice and キャンセル.
struct CaptionChooserHost: View {
    let request: CaptionChooserRequest
    @Environment(AppModel.self) private var model

    var body: some View {
        ZStack {
            Color.black.opacity(0.72)
                .contentShape(Rectangle())
                .onTapGesture { model.modals.closeCaptionChooser() }
            VStack(alignment: .leading, spacing: 10) {
                Text("字幕トラックを選択")
                    .font(.system(size: 16, weight: .semibold))
                    .accessibilityAddTraits(.isHeader)
                if let title = request.videoTitle, !title.isEmpty {
                    Text(title).font(.system(size: 13)).foregroundStyle(Theme.textMutedRaised).lineLimit(1).truncationMode(.tail)
                }
                ScrollView {
                    VStack(spacing: 6) {
                        ForEach(Array(request.choices.enumerated()), id: \.offset) { _, choice in
                            CaptionChoiceButton(choice: choice) { model.modals.chooseCaption(choice) }
                        }
                    }
                }
                Button { model.modals.closeCaptionChooser() } label: {
                    Text("キャンセル").font(.system(size: 13)).foregroundStyle(Theme.textMutedRaised)
                        .frame(maxWidth: .infinity).padding(.vertical, 10).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .padding(.top, 6)
            }
            .padding(24)
            .frame(maxWidth: 480)
            .frame(maxHeight: 520)
            .fixedSize(horizontal: false, vertical: true)
            .background(RoundedRectangle(cornerRadius: 14).fill(Theme.bgLight))
            .overlay(RoundedRectangle(cornerRadius: 14).strokeBorder(Color.white.opacity(0.1), lineWidth: 1))
            .shadow(color: .black.opacity(0.6), radius: 24, y: 16)
            .padding(24)
            .accessibilityElement(children: .contain)
            .accessibilityAddTraits(.isModal)
        }
    }
}

private struct CaptionChoiceButton: View {
    let choice: YouTubeCaptionChoice
    let action: () -> Void
    @State private var isHovered = false

    private var tint: Color {
        switch choice {
        case .auto: Theme.highlightBlue
        case .none: Theme.textSecondaryRaised
        case .track: Theme.textPrimary
        }
    }

    var body: some View {
        Button(action: action) {
            Text(choice.label)
                .font(.system(size: 13))
                .foregroundStyle(tint)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 14).padding(.vertical, 10)
                .background(RoundedRectangle(cornerRadius: 8).fill(Color.white.opacity(isHovered ? 0.12 : 0.05)))
                .overlay(RoundedRectangle(cornerRadius: 8)
                    .strokeBorder(choice == .auto ? Theme.highlightBlue : Color.white.opacity(0.1), lineWidth: 1))
                .contentShape(RoundedRectangle(cornerRadius: 8))
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
    }
}

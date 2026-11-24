import AppKit
import SwiftUI

/// A 560pt `--bg-medium` panel over a 60% scrim (the shape of the album-order editor), for the two CD sheets.
private struct CDSheetFrame<Content: View>: View {
    let title: String
    let close: () -> Void
    @ViewBuilder var content: Content
    @State private var contentHeight: CGFloat = 0

    var body: some View {
        ZStack {
            Color.black.opacity(0.6).contentShape(Rectangle()).onTapGesture(perform: close)
            VStack(alignment: .leading, spacing: 0) {
                Text(title).font(.system(size: 17, weight: .semibold)).padding(.horizontal, 24).padding(.top, 20).padding(.bottom, 12)
                    .accessibilityAddTraits(.isHeader)
                // The scroll area is as tall as its content, up to what fits the window.
                ScrollView {
                    VStack(alignment: .leading, spacing: 16) { content }
                        .padding(.horizontal, 24).padding(.bottom, 20)
                        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { contentHeight = $0 }
                }
                .frame(height: min(max(contentHeight, 1), 600))
            }
            .frame(width: 560)
            .background(RoundedRectangle(cornerRadius: 12).fill(Theme.bgMedium))
            .shadow(color: .black.opacity(0.5), radius: 15, y: 5)
            .padding(24)
            .accessibilityElement(children: .contain)
            .accessibilityAddTraits(.isModal)
        }
    }
}

private struct CDSectionLabel: View {
    let text: String
    var note: String?
    var body: some View {
        HStack(spacing: 6) {
            Text(text).font(.system(size: 11, weight: .semibold)).foregroundStyle(Theme.textSecondaryRaised).textCase(.uppercase)
            if let note { Text(note).font(.system(size: 11)).foregroundStyle(Theme.textMutedRaised) }
        }
    }
}

private extension View {
    func cdInput() -> some View {
        textFieldStyle(.plain).font(.system(size: 13)).padding(8)
            .background(RoundedRectangle(cornerRadius: 4).fill(Theme.bgDark))
            .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(Color(hex: 0x535353), lineWidth: 1))
    }
}

private struct CDInlineError: View {
    let text: String?
    var body: some View {
        if let text { Text(text).font(.system(size: 12)).foregroundStyle(Color(hex: 0xFF5555)).fixedSize(horizontal: false, vertical: true) }
    }
}

// MARK: - アルバム情報を設定

struct CDMetadataSheet: View {
    @Environment(AppModel.self) private var model
    @State private var album: String
    @State private var artist: String
    @State private var year: String
    @State private var query = ""
    @State private var vocaQuery = ""

    init(store: CDRipStore) {
        _album = State(initialValue: store.rows.first?.track.album ?? "")
        _artist = State(initialValue: store.rows.first?.track.artist ?? "")
        // The year is seeded like album/artist: an unseeded empty field hides the stored year and
        // makes 適用 look as if it would clear it.
        _year = State(initialValue: store.rows.first?.track.year.map(String.init) ?? "")
    }

    var body: some View {
        let store = model.cdRip
        CDSheetFrame(title: "アルバム情報を設定", close: { store.closeSheet() }) {
            CDInlineError(text: store.metadataError)
            VStack(alignment: .leading, spacing: 8) {
                CDSectionLabel(text: "手入力")
                HStack(spacing: 8) {
                    TextField("アルバム名", text: $album).cdInput()
                    TextField("アーティスト名", text: $artist).cdInput()
                }
                TextField("年 (例: 2024)", text: $year).cdInput()
                    .onSubmit(applyManual)
                HStack { Spacer(); ModalOKButton(title: "適用", action: applyManual) }
            }
            Theme.bgLight.frame(height: 1)
            VStack(alignment: .leading, spacing: 8) {
                CDSectionLabel(text: "MusicBrainz 検索")
                HStack(spacing: 8) {
                    TextField("アーティスト名 / アルバム名", text: $query).cdInput().onSubmit { Task { await store.searchText(query) } }
                    ModalCancelButton(title: "検索") { Task { await store.searchText(query) } }
                }
                CDCandidateList(state: store.textSearch != .idle ? store.textSearch : store.tocSearch, source: .musicBrainz, idleHint: CDRipWording.autoSearching)
            }
            Theme.bgLight.frame(height: 1)
            VStack(alignment: .leading, spacing: 8) {
                CDSectionLabel(text: "VocaDB 検索", note: "(ボカロ・UTAU・CeVIO 専用)")
                HStack(spacing: 8) {
                    TextField("アーティスト名 / アルバム名", text: $vocaQuery).cdInput().onSubmit { Task { await store.searchVocaDB(vocaQuery) } }
                    ModalCancelButton(title: "検索") { Task { await store.searchVocaDB(vocaQuery) } }
                }
                CDCandidateList(state: store.vocaSearch, source: .vocaDB, idleHint: CDRipWording.vocaHint)
            }
            HStack {
                ModalCancelButton(title: "AIで生成") { store.openAISheet() }
                Spacer()
                ModalCancelButton(title: "閉じる") { store.closeSheet() }
            }
        }
    }

    private func applyManual() { model.cdRip.applyManual(album: album, artist: artist, yearText: year) }
}

private struct CDCandidateList: View {
    let state: CDSearchState
    let source: CDCandidateSource
    let idleHint: String
    @Environment(AppModel.self) private var model

    var body: some View {
        VStack(spacing: 0) {
            switch state {
            case .idle: note(idleHint, Theme.textMuted)
            case .searching: note(CDRipWording.searching, Theme.textSecondary)
            case .empty: note(CDRipWording.nothingFound, Theme.textSecondary)
            case .failed(let message): note("エラー: \(message)", Color(hex: 0xFF5555))
            case .results(let found):
                if model.cdRip.isApplyingMetadata {
                    note(CDRipWording.fetchingDetails, Theme.textSecondary)
                } else {
                    ForEach(found) { candidate in
                        CDCandidateRow(candidate: candidate, source: source)
                        Theme.bgLight.frame(height: 1)
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, minHeight: 56, alignment: .topLeading)
        .background(RoundedRectangle(cornerRadius: 4).fill(Theme.bgDark))
        .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(Theme.bgLight, lineWidth: 1))
    }

    private func note(_ text: String, _ colour: Color) -> some View {
        Text(text).font(.system(size: 13)).foregroundStyle(colour).padding(10).frame(maxWidth: .infinity, alignment: .leading)
    }
}

private struct CDCandidateRow: View {
    let candidate: CDCandidate
    let source: CDCandidateSource
    @Environment(AppModel.self) private var model
    @State private var isHovered = false

    var body: some View {
        let shown = CDCandidateDisplay(candidate)
        Button { Task { await model.cdRip.apply(candidate, from: source) } } label: {
            HStack(spacing: 10) {
                thumbnail
                VStack(alignment: .leading, spacing: 2) {
                    Text(shown.title).font(.system(size: 13, weight: .bold)).lineLimit(1)
                    Text(shown.artist).font(.system(size: 12)).foregroundStyle(Theme.textSecondary).lineLimit(1)
                }
                Spacer(minLength: 8)
                if source == .vocaDB { Text("VocaDB").font(.system(size: 11)).foregroundStyle(Theme.accent) }
                Text(shown.when).font(.system(size: 12)).monospacedDigit().foregroundStyle(Theme.textSecondary)
            }
            .padding(10)
            .background(isHovered ? Theme.bgHover : .clear)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder
    private var thumbnail: some View {
        Group {
            if let artwork = candidate.artwork, let url = URL(string: artwork) {
                AsyncImage(url: url) { $0.image?.resizable().scaledToFill() }
            } else {
                Theme.bgLight
            }
        }
        .frame(width: 40, height: 40).clipShape(RoundedRectangle(cornerRadius: 3))
    }
}

// MARK: - AI

struct CDAISheet: View {
    @Environment(AppModel.self) private var model
    @State private var reply = ""
    @State private var albumOverride = ""
    @State private var artistOverride = ""
    @State private var copyStatus = ""

    var body: some View {
        let store = model.cdRip
        CDSheetFrame(title: "AIでメタデータを生成", close: { store.closeSheet() }) {
            Text("ジャケット画像とともに以下のプロンプトを任意のAI（ChatGPT・Claude等）に送り、返答のJSONをペーストしてください。")
                .font(.system(size: 13)).foregroundStyle(Theme.textSecondaryRaised).fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 10) {
                ModalCancelButton(title: "プロンプトをコピー", action: copyPrompt)
                Text(copyStatus).font(.system(size: 12)).foregroundStyle(Color(hex: 0x4CAF50))
            }
            TextEditor(text: $reply)
                .font(.system(size: 12, design: .monospaced))
                .scrollContentBackground(.hidden)
                .frame(height: 150)
                .padding(6)
                .background(RoundedRectangle(cornerRadius: 4).fill(Theme.bgDark))
                .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(Color(hex: 0x535353), lineWidth: 1))
                .accessibilityLabel("AIの返答JSON")
            HStack(spacing: 8) {
                TextField("アルバム名（空欄=AI任せ）", text: $albumOverride).cdInput()
                TextField("アーティスト名（空欄=AI任せ）", text: $artistOverride).cdInput()
            }
            CDInlineError(text: store.aiError)
            HStack(spacing: 10) {
                Spacer()
                ModalCancelButton(title: "キャンセル") { store.closeSheet() }
                ModalOKButton(title: "適用") { store.applyAI(raw: reply, albumOverride: albumOverride, artistOverride: artistOverride) }
            }
        }
    }

    private func copyPrompt() {
        let board = NSPasteboard.general
        board.clearContents()
        let ok = board.setString(model.cdRip.aiPrompt, forType: .string)
        copyStatus = ok ? CDRipWording.copied : CDRipWording.copyFailed
        Task {
            try? await Task.sleep(for: .seconds(2.5))
            copyStatus = ""
        }
    }
}

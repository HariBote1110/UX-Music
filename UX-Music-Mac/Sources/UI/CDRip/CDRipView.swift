import AppKit
import SwiftUI

/// CDからインポート (`cd-ripper.ts`, `cd-ripper.css`): the album header with the options, the track table (with a checkbox per
/// track), the progress of a running rip and its result. The state lives in `CDRipStore`, so a rip goes on while another page is open.
struct CDRipView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let store = model.cdRip
        VStack(alignment: .leading, spacing: 0) {
            ViewHeader(title: "CDからインポート", subtitle: "Beta") {
                MTPPillButton(title: "閉じる") { model.goBack() }
            }
            switch store.scan {
            case .scanning where store.rows.isEmpty:
                CDEmptyState(title: CDRipWording.scanning, detail: nil, showsRescan: false)
            case .unavailable(let message):
                CDEmptyState(title: message, detail: CDRipWording.emptyDetail, showsRescan: true)
            case .notScanned:
                CDEmptyState(title: "CDドライブを確認中…", detail: nil, showsRescan: false)
            default:
                ScrollView {
                    VStack(alignment: .leading, spacing: 20) {
                        CDAlbumHeader()
                        CDProgressCard()
                        CDResultCard()
                        CDTrackTable()
                    }
                    .padding(.horizontal, 20)
                    .padding(.bottom, 20)
                }
                .scrollIndicatorsAboveFloatingBar()
            }
            Spacer(minLength: 0).frame(height: Theme.Metrics.footerHeight)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }
}

private struct CDEmptyState: View {
    let title: String
    let detail: String?
    let showsRescan: Bool
    @Environment(AppModel.self) private var model

    var body: some View {
        VStack(spacing: 12) {
            Text(title).font(.system(size: 16, weight: .semibold)).multilineTextAlignment(.center)
            if let detail { Text(detail).font(.system(size: 13)).foregroundStyle(Theme.textMuted) }
            if showsRescan {
                MTPPillButton(title: "再読込") { Task { await model.cdRip.scanDisc() } }
                    .disabled(!model.cdRip.canScan)
                    .padding(.top, 4)
            }
        }
        .padding(30)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .accessibilityElement(children: .combine)
    }
}

// MARK: - Header

private struct CDAlbumHeader: View {
    var body: some View {
        ViewThatFits(in: .horizontal) {
            HStack(alignment: .bottom, spacing: 24) {
                CDArtworkButton()
                CDAlbumTitle().frame(maxWidth: .infinity, alignment: .leading)
                CDControls().frame(width: 250)
            }
            VStack(alignment: .leading, spacing: 16) {
                HStack(alignment: .bottom, spacing: 20) {
                    CDArtworkButton()
                    CDAlbumTitle().frame(maxWidth: .infinity, alignment: .leading)
                }
                CDControls()
            }
        }
    }
}

private struct CDAlbumTitle: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let store = model.cdRip
        VStack(alignment: .leading, spacing: 4) {
            Text(store.album.title.isEmpty ? "Unknown Album" : store.album.title)
                .font(.system(size: 28, weight: .semibold)).lineLimit(2)
            HStack(spacing: 8) {
                Text(store.album.artist.isEmpty ? "Unknown Artist" : store.album.artist)
                    .font(.system(size: 17)).foregroundStyle(Theme.textSecondary).lineLimit(1)
                if let year = store.album.year {
                    Text(String(year)).font(.system(size: 14)).foregroundStyle(Theme.textMuted)
                }
            }
            if !store.statusMessage.isEmpty {
                Text(store.statusMessage)
                    .font(.system(size: 13)).foregroundStyle(Color(hex: 0x1DB954)).padding(.top, 8)
            }
        }
    }
}

private struct CDArtworkButton: View {
    @Environment(AppModel.self) private var model
    @State private var isHovered = false

    var body: some View {
        let store = model.cdRip
        Button { store.chooseArtwork() } label: {
            ZStack {
                Theme.bgMedium
                picture(store.artwork)
                if isHovered && !store.isRipping {
                    Color.black.opacity(0.6)
                    Text("画像を変更").font(.system(size: 13)).foregroundStyle(.white)
                }
            }
            .frame(width: 140, height: 140)
            .clipShape(RoundedRectangle(cornerRadius: 4))
            .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(Theme.bgLight, lineWidth: 1))
            .shadow(color: .black.opacity(0.5), radius: 6, y: 3)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(store.isRipping)
        .onHover { isHovered = $0 }
        .contextMenu {
            if store.artwork != .none { Button("画像を外す") { store.clearArtwork() } }
        }
        .help("クリックしてジャケット画像を変更")
        .accessibilityLabel("ジャケット画像")
        .accessibilityHint("クリックして画像ファイルを選びます")
    }

    @ViewBuilder
    private func picture(_ artwork: CDArtwork) -> some View {
        switch artwork {
        case .none:
            Text("画像なし").font(.system(size: 12)).foregroundStyle(Theme.textMutedRaised)
        case .file(let path):
            if let image = NSImage(contentsOfFile: path) {
                Image(nsImage: image).resizable().scaledToFill()
            } else {
                Text("読み込めません").font(.system(size: 12)).foregroundStyle(Theme.textMutedRaised)
            }
        case .remote(let url):
            AsyncImage(url: URL(string: url)) { phase in
                if let image = phase.image { image.resizable().scaledToFill() }
                else { Text(phase.error == nil ? "読み込み中…" : "読み込めません").font(.system(size: 12)).foregroundStyle(Theme.textMutedRaised) }
            }
        case .embedded(let data):
            if let comma = data.firstIndex(of: ","), let bytes = Data(base64Encoded: String(data[data.index(after: comma)...])), let image = NSImage(data: bytes) {
                Image(nsImage: image).resizable().scaledToFill()
            }
        }
    }
}

private struct CDControls: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let store = model.cdRip
        VStack(spacing: 12) {
            VStack(spacing: 8) {
                HStack {
                    Text("形式").font(.system(size: 13)).foregroundStyle(Theme.textSecondaryRaised)
                    Spacer()
                    Picker("形式", selection: Binding(get: { store.format }, set: { store.setFormat($0) })) {
                        ForEach(CDRipFormat.allCases) { Text($0.label).tag($0) }
                    }
                    .labelsHidden().pickerStyle(.menu).frame(width: 130)
                }
                if store.showsBitrate {
                    HStack {
                        Text("品質").font(.system(size: 13)).foregroundStyle(Theme.textSecondaryRaised)
                        Spacer()
                        Picker("品質", selection: Binding(get: { store.bitrate }, set: { store.setBitrate($0) })) {
                            ForEach(CDBitrate.allCases) { Text($0.label).tag($0) }
                        }
                        .labelsHidden().pickerStyle(.menu).frame(width: 130)
                    }
                }
            }
            .disabled(store.isRipping)
            .padding(.horizontal, 16).padding(.vertical, 12)
            .background(RoundedRectangle(cornerRadius: 6).fill(Theme.bgMedium))

            HStack(spacing: 8) {
                MTPPillButton(title: "検索") { store.openMetadataSheet() }.disabled(!store.canSearchMetadata)
                MTPPillButton(title: "再読込") { Task { await store.scanDisc() } }.disabled(!store.canScan)
                MTPPillButton(title: "取り出す") { Task { await store.eject() } }.disabled(!store.canEject)
            }
            if store.isRipping {
                CDWideButton(title: store.isCancelling ? "中止しています…" : "中止", enabled: !store.isCancelling, gradient: false) {
                    Task { await store.cancelRip() }
                }
            } else {
                CDWideButton(title: store.importTitle, enabled: store.canRip, gradient: true) { Task { await store.startRip() } }
            }
        }
    }
}

private struct CDWideButton: View {
    let title: String
    let enabled: Bool
    let gradient: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Text(title)
                .font(.system(size: 15, weight: .bold))
                .foregroundStyle(enabled ? Theme.textPrimary : Theme.textMuted)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 12)
                .background(RoundedRectangle(cornerRadius: 4).fill(enabled ? (gradient ? AnyShapeStyle(Theme.accentGradient) : AnyShapeStyle(Theme.bgLight)) : AnyShapeStyle(Theme.bgDarkest)))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!enabled)
    }
}

// MARK: - Progress and result

private struct CDProgressCard: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        if let progress = model.cdRip.progress {
            VStack(alignment: .leading, spacing: 8) {
                HStack {
                    Text(model.cdRip.isCancelling ? "中止しています…" : progress.statusLine).font(.system(size: 14))
                    Spacer()
                    Text(progress.countText).font(.system(size: 13)).monospacedDigit().foregroundStyle(Theme.textSecondaryRaised)
                }
                MTPGradientBar(fraction: progress.fraction)
            }
            .padding(16)
            .background(RoundedRectangle(cornerRadius: 8).fill(Theme.bgMedium))
            .accessibilityElement(children: .combine)
            .accessibilityLabel("取り込みの進行状況")
        }
    }
}

private struct CDResultCard: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let store = model.cdRip
        if let result = store.lastResult, !store.isRipping {
            VStack(alignment: .leading, spacing: 8) {
                HStack {
                    Text(CDRipWording.summary(result)).font(.system(size: 15, weight: .semibold))
                    Spacer()
                    Button("閉じる") { store.dismissResult() }.buttonStyle(.plain).font(.system(size: 13)).foregroundStyle(Theme.textSecondaryRaised)
                }
                if let dir = result.outputDir, result.count > 0 {
                    HStack(spacing: 10) {
                        Text(dir).font(.system(size: 12)).foregroundStyle(Theme.textMutedRaised).lineLimit(2).truncationMode(.middle)
                        MTPPillButton(title: "Finder で表示") { NSWorkspace.shared.open(URL(fileURLWithPath: dir)) }
                    }
                }
                if let warning = result.artworkWarning {
                    Text(warning).font(.system(size: 12)).foregroundStyle(Color(hex: 0xF59E0B))
                }
                if !result.failed.isEmpty {
                    VStack(alignment: .leading, spacing: 3) {
                        ForEach(result.failed, id: \.trackNumber) { failure in
                            Text(CDRipWording.failureLine(failure)).font(.system(size: 12)).foregroundStyle(Color(hex: 0xFF5555))
                        }
                    }
                }
            }
            .padding(16)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: 8).fill(Theme.bgMedium))
        }
    }
}

// MARK: - Tracks

private struct CDTrackTable: View {
    @Environment(AppModel.self) private var model
    @State private var isWide = true

    var body: some View {
        let store = model.cdRip
        VStack(spacing: 0) {
            HStack(spacing: 0) {
                Toggle("", isOn: Binding(get: { store.selectionState == .all }, set: { store.setAllSelected($0) }))
                    .toggleStyle(.checkbox).labelsHidden().frame(width: 40)
                    .disabled(store.isRipping)
                    .accessibilityLabel("すべて選択")
                head("#").frame(width: 36, alignment: .leading)
                head(isWide ? "タイトル" : "タイトル / アーティスト").frame(maxWidth: .infinity, alignment: .leading)
                if isWide { head("アーティスト").frame(maxWidth: .infinity, alignment: .leading) }
                head("時間").frame(width: 56, alignment: .trailing)
                head("状態").frame(width: 112, alignment: .leading)
            }
            .frame(height: 38)
            .background(Theme.bgMedium)
            Theme.bgLight.frame(height: 1)
            ForEach(store.rows) { row in
                CDTrackRowView(row: row, isWide: isWide)
                Theme.bgLight.frame(height: 1)
            }
        }
        .clipShape(RoundedRectangle(cornerRadius: 8))
        .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Theme.bgLight, lineWidth: 1))
        .onGeometryChange(for: Bool.self) { $0.size.width >= 600 } action: { isWide = $0 }
    }

    private func head(_ text: String) -> some View {
        Text(text).font(.system(size: 13, weight: .bold)).padding(.horizontal, 8)
    }
}

private struct CDTrackRowView: View {
    let row: CDRipRow
    let isWide: Bool
    @Environment(AppModel.self) private var model

    private var statusColour: Color {
        switch row.status {
        case .completed: Color(hex: 0x1DB954)
        case .failed: Color(hex: 0xFF5555)
        case .ripping, .encoding: Theme.highlightBlue
        case .waiting, .cancelled, .skipped: Theme.textSecondary
        }
    }

    var body: some View {
        let store = model.cdRip
        let number = row.track.number
        let title = Binding(get: { row.track.title }, set: { store.setTitle(number, $0) })
        let artist = Binding(get: { row.track.artist }, set: { store.setArtist(number, $0) })
        HStack(spacing: 0) {
            Toggle("", isOn: Binding(get: { row.isSelected }, set: { store.setSelected(number, $0) }))
                .toggleStyle(.checkbox).labelsHidden().frame(width: 40)
                .disabled(store.isRipping)
                .accessibilityLabel("Track \(number) を取り込む")
            Text(String(number)).font(.system(size: 13)).monospacedDigit().padding(.horizontal, 8).frame(width: 36, alignment: .leading)
            if isWide {
                field(title, "タイトル").frame(maxWidth: .infinity)
                field(artist, "アーティスト").frame(maxWidth: .infinity)
            } else {
                VStack(spacing: 2) { field(title, "タイトル"); field(artist, "アーティスト") }.frame(maxWidth: .infinity)
            }
            Text(row.track.durationText).font(.system(size: 13)).monospacedDigit()
                .padding(.horizontal, 8).frame(width: 56, alignment: .trailing)
            Text(row.status.label)
                .font(.system(size: 13)).foregroundStyle(statusColour).lineLimit(1)
                .padding(.horizontal, 8).frame(width: 112, alignment: .leading)
                .help(failureText ?? row.status.label)
        }
        .padding(.vertical, 6)
        .opacity(row.isSelected || store.isRipping ? 1 : 0.5)
    }

    private var failureText: String? {
        if case .failed(let reason) = row.status { return reason ?? CDRipWording.unknownError }
        return nil
    }

    private func field(_ text: Binding<String>, _ label: String) -> some View {
        TextField(label, text: text)
            .textFieldStyle(.plain)
            .font(.system(size: 13))
            .padding(.horizontal, 8).padding(.vertical, 4)
            .disabled(model.cdRip.isRipping)
            .accessibilityLabel("\(label) Track \(row.track.number)")
    }
}

import SwiftUI

/// The large page title row (`曲`, `アルバム`, …) with optional trailing controls.
struct ViewHeader<Trailing: View>: View {
    let title: String
    var subtitle: String?
    @ViewBuilder var trailing: Trailing

    var body: some View {
        HStack(alignment: .center, spacing: 16) {
            HStack(alignment: .firstTextBaseline, spacing: 12) {
                Text(title)
                    .font(.system(size: 30, weight: .bold))
                    .lineLimit(1)
                    .accessibilityAddTraits(.isHeader)
                if let subtitle {
                    Text(subtitle).font(.system(size: 13)).foregroundStyle(Theme.textMuted).lineLimit(1)
                }
            }
            Spacer(minLength: 0)
            trailing
        }
        .padding(.horizontal, Theme.Metrics.contentPadding)
        .padding(.top, 28)
        .padding(.bottom, 20)
    }
}

extension ViewHeader where Trailing == EmptyView {
    init(title: String, subtitle: String? = nil) {
        self.init(title: title, subtitle: subtitle) { EmptyView() }
    }
}

/// 小 / 標準 / 大, persisted across launches and shared by every grid (as in the web UI).
struct GridDensityPicker: View {
    @AppStorage("gridDensity") private var storedDensity = GridDensity.standard.rawValue

    var body: some View {
        Picker("表示サイズ", selection: $storedDensity) {
            ForEach(GridDensity.allCases) { density in
                Text(density.label).tag(density.rawValue)
            }
        }
        .pickerStyle(.segmented)
        .labelsHidden()
        .fixedSize()
        .accessibilityLabel("表示サイズ")
    }
}

struct EmptyStateView: View {
    let systemImage: String
    let title: String
    var message: String?

    var body: some View {
        VStack(spacing: 10) {
            Image(systemName: systemImage)
                .font(.system(size: 36, weight: .light))
                .foregroundStyle(Theme.textMuted)
            Text(title).font(.system(size: 16, weight: .semibold))
            if let message {
                Text(message)
                    .font(.system(size: 13))
                    .foregroundStyle(Theme.textSecondary)
                    .multilineTextAlignment(.center)
                    .frame(maxWidth: 320)
            }
        }
        .padding(32)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .accessibilityElement(children: .combine)
    }
}

/// Tier 2 screens (For You, 設定, EQ) — shown but not built yet.
struct ComingSoonView: View {
    var title: String?

    var body: some View {
        VStack(spacing: 0) {
            if let title { ViewHeader(title: title) }
            EmptyStateView(systemImage: "hammer", title: "準備中", message: "この画面はネイティブ版ではまだ準備中です。")
        }
    }
}

struct LibraryStatusView: View {
    let phase: LibraryStore.Phase

    var body: some View {
        switch phase {
        case .loading:
            ProgressView("読み込み中…").controlSize(.small).frame(maxWidth: .infinity, maxHeight: .infinity)
        case .failed(let message):
            EmptyStateView(systemImage: "exclamationmark.triangle", title: "ライブラリを読み込めませんでした", message: message)
        case .loaded:
            EmptyView()
        }
    }
}

/// Circular back button used at the top of detail pages (`.detail-back-btn`). Escape and ⌘[ also go back.
struct DetailBackButton: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        Button { model.goBack() } label: {
            Image(systemName: "chevron.left")
                .font(.system(size: 14, weight: .bold))
                .frame(width: 36, height: 36)
                .background(Circle().fill(Theme.bgMedium))
        }
        .buttonStyle(IconButtonStyle(tint: Theme.textPrimary))
        .keyboardShortcut("[", modifiers: .command)
        .background {
            Button("") { model.goBack() }.keyboardShortcut(.cancelAction).hidden()
        }
        .accessibilityLabel("戻る")
        .disabled(!model.canGoBack)
    }
}

/// Header for album / artist / playlist pages: artwork, kind label, title, subtitle and play buttons.
struct CollectionDetailHeader: View {
    let kindLabel: String
    let title: String
    var subtitle: String?
    var meta: String?
    let artworkId: String?
    var circular = false
    let onPlay: () -> Void
    let onShuffle: () -> Void

    var body: some View {
        HStack(alignment: .bottom, spacing: 24) {
            ArtworkView(artworkId: artworkId, pointSize: 180, shape: circular ? .circle : .rounded(6))
                .frame(width: 180, height: 180)
                .shadow(color: .black.opacity(0.4), radius: 15, y: 4)
            VStack(alignment: .leading, spacing: 6) {
                Text(kindLabel).font(.system(size: 12, weight: .semibold)).foregroundStyle(Theme.textSecondary)
                Text(title)
                    .font(.system(size: 28, weight: .bold))
                    .lineLimit(2)
                    .truncationMode(.tail)
                    .accessibilityAddTraits(.isHeader)
                if let subtitle, !subtitle.isEmpty {
                    Text(subtitle).font(.system(size: 15, weight: .semibold)).foregroundStyle(Theme.textSecondary).lineLimit(1)
                }
                if let meta {
                    Text(meta).font(.system(size: 12)).foregroundStyle(Theme.textMuted).lineLimit(1)
                }
                HStack(spacing: 10) {
                    Button(action: onPlay) {
                        Label("再生", systemImage: "play.fill")
                            .font(.system(size: 13, weight: .semibold))
                            .padding(.horizontal, 18).padding(.vertical, 8)
                            .background(Capsule().fill(Theme.highlightPink))
                            .foregroundStyle(.white)
                    }
                    .buttonStyle(.plain)
                    Button(action: onShuffle) {
                        Label("シャッフル", systemImage: "shuffle")
                            .font(.system(size: 13, weight: .semibold))
                            .padding(.horizontal, 18).padding(.vertical, 8)
                            .background(Capsule().fill(Theme.bgLight))
                            .foregroundStyle(Theme.textPrimary)
                    }
                    .buttonStyle(.plain)
                }
                .padding(.top, 8)
            }
            Spacer(minLength: 0)
        }
    }
}

enum CollectionMeta {
    static func summary(for songs: [Song]) -> String {
        let total = songs.reduce(0) { $0 + ($1.duration ?? 0) }
        return "\(songs.count)曲 · \(TimeFormat.string(total))"
    }
}

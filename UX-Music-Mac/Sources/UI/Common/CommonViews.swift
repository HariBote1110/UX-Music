import SwiftUI

/// The large page title row (`曲`, `アルバム`, …) with optional trailing controls.
struct ViewHeader<Trailing: View>: View {
    let title: String
    var subtitle: String?
    @ViewBuilder var trailing: Trailing

    private var titleRow: some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(title)
                .font(.system(size: 32, weight: .black))
                .lineLimit(1)
                .accessibilityAddTraits(.isHeader)
            if let subtitle {
                Text(subtitle).font(.system(size: 13)).foregroundStyle(Theme.textMuted).lineLimit(1)
            }
        }
    }

    var body: some View {
        // `.view-header` (justify space-between, margin-bottom 20px) with an `h1` (2em, weight 900).
        // The trailing controls drop under the title when the page is too narrow for both.
        ViewThatFits(in: .horizontal) {
            HStack(alignment: .center, spacing: 16) {
                titleRow
                Spacer(minLength: 0)
                trailing
            }
            VStack(alignment: .leading, spacing: 12) {
                titleRow
                trailing
            }
        }
        .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, Theme.Metrics.contentPadding)
        .padding(.top, Theme.Metrics.contentPadding)
        .padding(.bottom, 20)
    }
}

extension ViewHeader where Trailing == EmptyView {
    init(title: String, subtitle: String? = nil) {
        self.init(title: title, subtitle: subtitle) { EmptyView() }
    }
}

extension View {
    /// macOS 26: Liquid Glass in `shape`. macOS 14/15: the web's flat `fallback` fill (the caller's
    /// hand-made look), so a surface switches material with one modifier. The faint white tint keeps
    /// the shape readable over flat dark content and in an inactive window, where bare glass vanishes.
    @ViewBuilder
    func liquidGlass<S: Shape, F: ShapeStyle>(in shape: S, interactive: Bool = false, fallback: F) -> some View {
        if #available(macOS 26.0, *) {
            glassEffect(interactive ? Glass.regular.tint(.white.opacity(0.1)).interactive() : Glass.regular.tint(.white.opacity(0.1)), in: shape)
        } else {
            background(shape.fill(fallback))
        }
    }
}

/// 小 / 標準 / 大, persisted across launches and shared by every grid (`.grid-density-control`).
struct GridDensityPicker: View {
    @Environment(AppModel.self) private var model
    @Namespace private var coordinateSpace
    @State private var measuredFrames: [Int: CGRect] = [:]
    @GestureState private var dragX: CGFloat?

    private let densities = GridDensity.allCases
    private let spring = Animation.spring(response: 0.3, dampingFraction: 0.8)

    private var selectedIndex: Int { densities.firstIndex(of: model.settings.values.gridDensity) ?? 1 }
    private var frames: [CGRect] {
        densities.indices.compactMap { measuredFrames[$0] }
    }

    var body: some View {
        HStack(spacing: 2) {
            ForEach(Array(densities.enumerated()), id: \.element.id) { index, density in
                Button { select(index) } label: {
                    Text(density.label)
                        .font(.system(size: 12, weight: .bold))
                        .foregroundStyle(selectedIndex == index ? Theme.textPrimary : Theme.textSecondary)
                        .padding(.horizontal, 12).padding(.vertical, 6)
                        .background {
                            GeometryReader { proxy in
                                Color.clear.preference(key: DensitySegmentFrames.self,
                                                       value: [index: proxy.frame(in: .named(coordinateSpace))])
                            }
                        }
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(selectedIndex == index ? .isSelected : [])
            }
        }
        .padding(2)
        .background(alignment: .topLeading) {
            if frames.count == densities.count {
                let frame = dragX.map { SegmentThumbMotion.frame(at: $0, frames: frames) } ?? frames[selectedIndex]
                DensityThumb()
                    .frame(width: frame.width, height: frame.height)
                    .scaleEffect(dragX == nil ? 1 : 1.08)
                    .offset(x: frame.minX, y: frame.minY)
                    .animation(spring, value: selectedIndex)
                    .animation(spring, value: dragX == nil)
                    .allowsHitTesting(false)
            }
        }
        .liquidGlass(in: Capsule(), fallback: Color(hex: 0x2A2A2C))
        .fixedSize()
        .coordinateSpace(name: coordinateSpace)
        .onPreferenceChange(DensitySegmentFrames.self) { measuredFrames = $0 }
        .contentShape(Capsule())
        .highPriorityGesture(
            DragGesture(minimumDistance: 0, coordinateSpace: .named(coordinateSpace))
                .updating($dragX) { value, state, _ in
                    guard frames.count == densities.count else { return }
                    state = dragCentre(value)
                }
                .onEnded { value in
                    guard frames.count == densities.count else { return }
                    let isTap = hypot(value.translation.width, value.translation.height) < 3
                    if let index = SegmentThumbMotion.nearest(to: isTap ? value.location.x : dragCentre(value), frames: frames) {
                        select(index)
                    }
                }
        )
        .accessibilityElement(children: .contain)
        .accessibilityLabel("表示サイズ")
        .accessibilityValue(model.settings.values.gridDensity.label)
        .accessibilityAdjustableAction { direction in
            select(min(densities.count - 1, max(0, selectedIndex + (direction == .increment ? 1 : -1))))
        }
    }

    private func dragCentre(_ value: DragGesture.Value) -> CGFloat {
        let selected = frames[selectedIndex]
        let offset = selected.contains(value.startLocation) ? selected.midX - value.startLocation.x : 0
        return value.location.x + offset
    }

    private func select(_ index: Int) {
        guard index != selectedIndex else { return }
        withAnimation(spring) { model.settings.save("gridDensity", .string(densities[index].rawValue)) }
    }
}

private struct DensitySegmentFrames: PreferenceKey {
    static var defaultValue: [Int: CGRect] { [:] }
    static func reduce(value: inout [Int: CGRect], nextValue: () -> [Int: CGRect]) {
        value.merge(nextValue(), uniquingKeysWith: { _, new in new })
    }
}

private struct DensityThumb: View {
    var body: some View {
        if #available(macOS 26.0, *) {
            Capsule().fill(.clear)
                .glassEffect(.regular.tint(.white.opacity(0.18)).interactive(), in: Capsule())
        } else {
            Capsule().fill(Color.white.opacity(0.18))
        }
    }
}

/// `.placeholder` / `.no-lyrics`: centred muted text, no icon.
struct EmptyStateView: View {
    let title: String
    var message: String?

    var body: some View {
        VStack(spacing: 10) {
            Text(title)
                .font(.system(size: 19.2))
                .foregroundStyle(Theme.textMuted)
                .multilineTextAlignment(.center)
            if let message {
                Text(message)
                    .font(.system(size: 13))
                    .foregroundStyle(Theme.textMuted)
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
            EmptyStateView(title: "準備中", message: "この画面はネイティブ版ではまだ準備中です。")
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
            EmptyStateView(title: "ライブラリを読み込めませんでした", message: message)
        case .loaded:
            EmptyView()
        }
    }
}

/// Circular back button at the top of detail pages (`.detail-back-btn`: 36px, `#333`, "‹").
/// Escape and ⌘[ also go back.
struct DetailBackButton: View {
    @Environment(AppModel.self) private var model
    @State private var isHovered = false

    var body: some View {
        Button { model.goBack() } label: {
            Text("‹")
                .font(.system(size: 20, weight: .bold))
                .foregroundStyle(Theme.textPrimary)
                .frame(width: 36, height: 36)
                .liquidGlass(in: Circle(), interactive: true, fallback: Color(hex: isHovered ? 0x444444 : 0x333333))
                .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
        .keyboardShortcut("[", modifiers: .command)
        .background {
            Button("") { model.goBack() }.keyboardShortcut(.cancelAction).hidden()
        }
        .accessibilityLabel("戻る")
        .disabled(!model.canGoBack)
    }
}

/// `.detail-header`: artwork 200px beside the title (32px / 900), grey info lines and, for albums and
/// playlists, the gradient "▶ すべて再生" button with the round "≡" button.
struct CollectionDetailHeader<Artwork: View>: View {
    let title: String
    var lines: [String] = []
    var onPlay: (() -> Void)?
    /// The album / playlist the round "≡" button sets the default shuffle of.
    var shuffleRef: CollectionRef?
    @ViewBuilder let artwork: Artwork

    /// The text column's ideal width for `ViewThatFits`: the side-by-side layout is chosen only when the
    /// artwork (200), the gap and this much text fit.
    private var textIdealWidth: CGFloat { 240 }

    var body: some View {
        ViewThatFits(in: .horizontal) {
            HStack(alignment: .bottom, spacing: 24) {
                artworkView(side: 200)
                textColumn(isStacked: false).frame(idealWidth: textIdealWidth)
                Spacer(minLength: 0)
            }
            // A wide right pane can leave the page well under 400pt: the artwork moves above the text.
            VStack(alignment: .leading, spacing: 16) {
                artworkView(side: 120)
                textColumn(isStacked: true).frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, Theme.Metrics.contentPadding)
        .padding(.bottom, 20)
    }

    private func artworkView(side: CGFloat) -> some View {
        artwork
            .frame(width: side, height: side)
            .shadow(color: .black.opacity(0.5), radius: 30, y: 4)
    }

    private func textColumn(isStacked: Bool) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(DetailTitleWrapping.keepingBracketedRunsTogether(title))
                .font(.system(size: isStacked ? 20 : 32, weight: .black))
                .fixedSize(horizontal: false, vertical: true)
                .padding(.bottom, isStacked ? 10 : 16)
                .accessibilityAddTraits(.isHeader)
            ForEach(lines.filter { !$0.isEmpty }, id: \.self) { line in
                Text(line)
                    .font(.system(size: 16))
                    .foregroundStyle(Theme.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.bottom, 16)
            }
            if let onPlay {
                let play = Button(action: onPlay) {
                    Text("▶ すべて再生")
                        .font(.system(size: 16, weight: .bold))
                        .foregroundStyle(Theme.textPrimary)
                        .lineLimit(1)
                        .padding(.horizontal, 24).padding(.vertical, 12)
                        .background(Capsule().fill(Theme.accentGradient))
                        .contentShape(Capsule())
                }
                .buttonStyle(.plain)
                // The "≡" button drops under the play button when the page is too narrow for both.
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 8) {
                        play
                        if let shuffleRef { CollectionShuffleButton(ref: shuffleRef) }
                    }
                    VStack(alignment: .leading, spacing: 8) {
                        play
                        if let shuffleRef { CollectionShuffleButton(ref: shuffleRef) }
                    }
                }
            }
        }
    }
}

/// The three choices of a collection's default shuffle, as menu items with a check on the current one.
struct ShufflePreferencePicker: View {
    let ref: CollectionRef
    @Environment(AppModel.self) private var model

    var body: some View {
        Picker("既定のシャッフル", selection: Binding(
            get: { model.shuffle.preference(for: ref) },
            set: { model.setShufflePreference($0, for: ref) })) {
            ForEach(ShufflePreference.menuOrder, id: \.self) { Text($0.label).tag($0) }
        }
        .pickerStyle(.inline)
        .labelsHidden()
    }
}

/// `.collection-shuffle-btn`: a 40px round button showing the collection's default shuffle (neutral
/// bars, shuffle arrows in pink, ordered bars in white). Clicking opens the three choices.
private struct CollectionShuffleButton: View {
    let ref: CollectionRef
    @Environment(AppModel.self) private var model
    @State private var isHovered = false

    var body: some View {
        let preference = model.shuffle.preference(for: ref)
        Menu {
            ShufflePreferencePicker(ref: ref)
        } label: {
            icon(for: preference)
                .foregroundStyle(tint(for: preference))
                .frame(width: 40, height: 40)
                .liquidGlass(in: Circle(), interactive: true, fallback: Color.white.opacity(0.08))
                .contentShape(Circle())
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .fixedSize()
        .onHover { isHovered = $0 }
        .help(preference.tooltip)
        .accessibilityLabel(preference.accessibilityLabel)
    }

    /// `.is-on` pink, `.is-off` white, otherwise grey that turns white on hover.
    private func tint(for preference: ShufflePreference) -> Color {
        switch preference {
        case .on: Theme.highlightPink
        case .off: Theme.textPrimary
        case .unset: isHovered ? Theme.textPrimary : Theme.textSecondary
        }
    }

    @ViewBuilder
    private func icon(for preference: ShufflePreference) -> some View {
        switch preference.icon {
        case .neutral: StrokeIconView(shape: NeutralBarsShape(), size: 18)
        case .shuffle: StrokeIconView(shape: ShuffleShape(), size: 18)
        case .ordered: StrokeIconView(shape: OrderedBarsShape(), size: 18)
        }
    }
}

/// Playlist artwork (`createPlaylistArtwork`): a 2x2 collage of four artworks, the first one alone
/// when there are fewer, the default artwork when there are none.
struct PlaylistArtworkView: View {
    let layout: PlaylistCollage.Layout
    var pointSize: CGFloat = 200
    var cornerRadius: CGFloat = 4

    var body: some View {
        Group {
            switch layout {
            case .none:
                ArtworkView(artworkId: nil, pointSize: pointSize, shape: .rounded(0))
            case .single(let id):
                ArtworkView(artworkId: id, pointSize: pointSize, shape: .rounded(0))
            case .grid(let ids):
                VStack(spacing: 0) {
                    HStack(spacing: 0) { tile(ids[0]); tile(ids[1]) }
                    HStack(spacing: 0) { tile(ids[2]); tile(ids[3]) }
                }
            }
        }
        .aspectRatio(1, contentMode: .fit)
        .background(Theme.bgLight)
        .clipShape(RoundedRectangle(cornerRadius: cornerRadius, style: .continuous))
    }

    private func tile(_ id: String) -> some View {
        ArtworkView(artworkId: id, pointSize: pointSize / 2, shape: .rounded(0))
    }
}

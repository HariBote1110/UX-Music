import SwiftUI

/// The lyrics of the playing song (`LyricsStore`, loaded through `getLyrics`): synced or plain, or the
/// web's guidance when there is none (`displayNoLyrics`).
struct LyricsPane: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let store = model.lyrics
        Group {
            if model.player.currentItem == nil {
                NoLyricsText(lines: [LyricsGuidance.noSong])
            } else if store.phase != .loaded {
                ProgressView().controlSize(.small).frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                switch store.document {
                case .none:
                    NoLyricsText(lines: LyricsGuidance.noLyricsLines)
                case .synced(let lines):
                    SyncedLyricsView(lines: lines).id(store.revision)
                case .plain(let lines):
                    PlainLyricsView(lines: lines)
                }
            }
        }
        .contentShape(Rectangle())
        .contextMenu { LyricsContextMenu() }
    }
}

/// `handleLyricsContextMenu`: edit / create, copy the translation prompt, paste a translation. Items the
/// state does not allow are omitted, as in the web UI.
struct LyricsContextMenu: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let items = LyricsMenu.items(context: model.lyrics.context, hasSong: model.player.currentItem != nil)
        ForEach(items, id: \.action) { item in
            if item.separatorBefore { Divider() }
            Button(item.label) {
                switch item.action {
                case .openEditor: model.openLrcEditor()
                case .copyPrompt: model.copyTranslationPrompt()
                case .pasteTranslation: model.presentTranslationPaste()
                }
            }
        }
    }
}

/// `.no-lyrics`: centred, `--text-muted`, line-height 1.6; the lines are the `<br>`-separated parts.
struct NoLyricsText: View {
    let lines: [String]
    var fontSize: CGFloat = 19.2

    var body: some View {
        Text(lines.joined(separator: "\n"))
            .font(.system(size: fontSize))
            .lineSpacing(fontSize * 0.6 - fontSize * 0.2)
            .foregroundStyle(Theme.textMuted)
            .multilineTextAlignment(.center)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// Timed lyrics laid out like the web UI's sidebar (`#lyrics-view.lyrics-mode-lrc`): each line is
/// positioned independently around a 35% anchor; adjacent steps cascade with an 800ms overshoot,
/// jumps and the first display snap (Mobile's `LyricsStageKit` rules). Clicking a line seeks there.
/// How `SyncedLyricsView` is drawn: the sidebar's centred type or the fullscreen view's large left-aligned one.
struct LyricsStyle: Sendable {
    var fontSize: CGFloat
    var translationFontSize: CGFloat
    var weight: Font.Weight
    var translationWeight: Font.Weight
    var alignment: HorizontalAlignment
    var inactiveScale: CGFloat
    var activeScale: CGFloat
    var scaleAnchor: UnitPoint
    var inactiveOpacity: Double
    var inactiveTextColour: Color
    var activeShadowColour: Color
    var activeShadowRadius: CGFloat
    var activeShadowY: CGFloat
    var hoverTextColour: Color
    var activeTranslationColour: Color
    var inactiveTranslationColour: Color
    var horizontalInset: CGFloat
    var linePadding: EdgeInsets
    var lineSpacing: CGFloat
    var gap: CGFloat
    var edgeFadeStops: [Gradient.Stop]
    var curve: @Sendable (Double) -> Animation
    /// The fraction of the available width a line may use (`calc(100% / 1.091)` in the fullscreen view).
    var widthFraction: CGFloat = 1

    /// `#lyrics-view.lyrics-mode-lrc` in the right sidebar.
    static let sidebar = LyricsStyle(
        fontSize: 18, translationFontSize: 15, weight: .semibold, translationWeight: .regular, alignment: .center,
        inactiveScale: 0.9, activeScale: 1, scaleAnchor: .top,
        inactiveOpacity: 0.42, inactiveTextColour: .white.opacity(0.62),
        activeShadowColour: .black.opacity(0.42), activeShadowRadius: 4, activeShadowY: 2, hoverTextColour: .white,
        activeTranslationColour: .white.opacity(0.78), inactiveTranslationColour: .white.opacity(0.58),
        horizontalInset: 4, linePadding: EdgeInsets(top: 8, leading: 14, bottom: 8, trailing: 14), lineSpacing: 3,
        gap: LyricsLayout.interBlockGap,
        edgeFadeStops: [.init(color: .clear, location: 0), .init(color: .black, location: 0.08),
                        .init(color: .black, location: 0.88), .init(color: .clear, location: 1)],
        curve: { .timingCurve(0.34, 1.56, 0.64, 1, duration: $0) })

    /// `.fs-lyrics-inner.fs-lrc p`: 2.2rem bold, left-aligned, the active line scaled 1.091 about its left edge.
    /// The active/inactive contrast follows the iPhone Sidecar screen (`SidecarSyncedLyricsList`): inactive
    /// lines are white at 0.45 and the active line is full white with a soft white glow — the near-white
    /// `textSecondaryRaised` this used before sat too close to the active white to tell apart.
    static let fullscreen = LyricsStyle(
        fontSize: 35.2, translationFontSize: 24.64, weight: .bold, translationWeight: .bold, alignment: .leading,
        inactiveScale: 1, activeScale: 1.091, scaleAnchor: .leading,
        inactiveOpacity: 1, inactiveTextColour: .white.opacity(0.45),
        activeShadowColour: .white.opacity(0.15), activeShadowRadius: 24, activeShadowY: 0, hoverTextColour: Theme.textPrimary,
        activeTranslationColour: .white.opacity(0.5), inactiveTranslationColour: .white.opacity(0.5),
        horizontalInset: 0, linePadding: EdgeInsets(), lineSpacing: 9,
        gap: LyricsLayout.interBlockGap,
        // `.fs-lyrics-container` mask: transparent 0, black 8%, black 70%, transparent 100%.
        edgeFadeStops: [.init(color: .clear, location: 0), .init(color: .black, location: 0.08),
                        .init(color: .black, location: 0.70), .init(color: .clear, location: 1)],
        // CSS `ease`.
        curve: { .timingCurve(0.25, 0.1, 0.25, 1, duration: $0) },
        widthFraction: 1 / 1.091)
}

struct SyncedLyricsView: View {
    let lines: [TranslatedTimedLine]
    var style: LyricsStyle = .sidebar

    @Environment(AppModel.self) private var model
    @State private var state = LyricsActiveLineState()
    @State private var heights: [Int: CGFloat] = [:]
    @State private var hoveredIndex: Int?

    private static let estimatedHeight: CGFloat = 44

    var body: some View {
        GeometryReader { proxy in
            let lineWidth = max(40, (proxy.size.width - style.horizontalInset * 2) * style.widthFraction)
            let measured = lines.indices.map { heights[$0] ?? Self.estimatedHeight }
            let tops = LyricsLayout.tops(heights: measured, baseIndex: max(0, state.activeIndex), paneHeight: proxy.size.height, interBlockGap: style.gap)
            let reference = max(0, state.activeIndex)
            ZStack(alignment: .top) {
                ForEach(LyricsLayout.visibleIndices(tops: tops, heights: measured, paneHeight: proxy.size.height), id: \.self) { index in
                    lineView(lines[index], index: index, width: lineWidth)
                        .offset(y: tops[index])
                        .animation(motion(distance: abs(index - reference)), value: state.activeIndex)
                }
            }
            .frame(width: proxy.size.width, height: proxy.size.height, alignment: style.alignment == .leading ? .topLeading : .top)
        }
        .clipped()
        .mask(edgeFade)
        .task(id: lines.first?.id) { await followPlayback() }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("歌詞")
    }

    private func lineView(_ line: TranslatedTimedLine, index: Int, width: CGFloat) -> some View {
        let isActive = index == state.activeIndex
        let isHovered = hoveredIndex == index
        let textColour: Color = isActive ? .white : (isHovered ? style.hoverTextColour : style.inactiveTextColour)
        let textAlignment: TextAlignment = style.alignment == .leading ? .leading : .center
        return VStack(alignment: style.alignment, spacing: 4) {
            Text(LyricsDisplay.text(for: line.text))
                .font(.system(size: style.fontSize, weight: style.weight))
            if let translation = line.translation {
                Text(translation)
                    .font(.system(size: style.translationFontSize, weight: style.translationWeight))
                    .foregroundStyle(isActive ? style.activeTranslationColour : style.inactiveTranslationColour)
            }
        }
        .foregroundStyle(textColour)
        .multilineTextAlignment(textAlignment)
        .lineSpacing(style.lineSpacing)
        .padding(style.linePadding)
        .frame(width: width, alignment: style.alignment == .leading ? .leading : .center)
        .fixedSize(horizontal: false, vertical: true)
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height in
            if heights[index] != height { heights[index] = height }
        }
        .shadow(color: isActive ? style.activeShadowColour : .clear, radius: style.activeShadowRadius, y: style.activeShadowY)
        .scaleEffect(isActive ? style.activeScale : style.inactiveScale, anchor: style.scaleAnchor)
        .opacity(isActive ? 1 : style.inactiveOpacity)
        .contentShape(Rectangle())
        .onTapGesture { seek(to: line, index: index) }
        .onHover { hovering in
            if hovering { hoveredIndex = index } else if hoveredIndex == index { hoveredIndex = nil }
        }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(isActive ? [.isButton, .isSelected] : .isButton)
        .accessibilityHint("この行の位置へ移動します")
        .accessibilityAction { seek(to: line, index: index) }
    }

    /// `transform 800ms cubic-bezier(0.34, 1.56, 0.64, 1)` staggered by distance, or none (snap).
    private func motion(distance: Int) -> Animation? {
        guard state.animatesMotion else { return nil }
        return style.curve(LyricsMotionPolicy.duration)
            .delay(LyricsMotionPolicy.staggerDelay(forDistance: distance))
    }

    private func seek(to line: TranslatedTimedLine, index: Int) {
        model.player.seek(to: line.startTime)
        state.advance(to: index)
    }

    /// Snaps to the current line on display, then follows the clock, writing state only on change.
    private func followPlayback() async {
        state = LyricsActiveLineState()
        state.advance(to: LyricsMotionPolicy.activeIndex(in: lines, at: model.player.timing().position), immediate: true)
        while !Task.isCancelled {
            try? await Task.sleep(for: .milliseconds(100))
            let index = LyricsMotionPolicy.activeIndex(in: lines, at: model.player.timing().position)
            if index != state.activeIndex { state.advance(to: index) }
        }
    }

    /// Web: `mask-image: linear-gradient(transparent 0%, #000 6%, #000 90%, transparent 100%)`.
    private var edgeFade: some View {
        LinearGradient(stops: style.edgeFadeStops, startPoint: .top, endPoint: .bottom)
    }
}

/// Plain `.txt` lyrics: static, selectable text.
struct PlainLyricsView: View {
    let lines: [TranslatedPlainLine]

    var body: some View {
        ScrollView {
            VStack(spacing: 10) {
                ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                    VStack(spacing: 3) {
                        Text(line.text).font(.system(size: 16, weight: .semibold)).foregroundStyle(Theme.textSecondary)
                        if let translation = line.translation {
                            Text(translation).font(.system(size: 13)).foregroundStyle(.white.opacity(0.52))
                        }
                    }
                    .multilineTextAlignment(.center)
                    .frame(maxWidth: .infinity)
                }
            }
            .textSelection(.enabled)
            .padding(.vertical, 24)
        }
    }
}

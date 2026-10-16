import SwiftUI

/// The lyrics of the playing song (`LyricsStore`, loaded from `GetSongLyrics`): synced or plain, or the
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
struct SyncedLyricsView: View {
    let lines: [TranslatedTimedLine]

    @Environment(AppModel.self) private var model
    @State private var state = LyricsActiveLineState()
    @State private var heights: [Int: CGFloat] = [:]
    @State private var hoveredIndex: Int?

    private static let horizontalInset: CGFloat = 4
    private static let estimatedHeight: CGFloat = 44

    var body: some View {
        GeometryReader { proxy in
            let lineWidth = max(40, proxy.size.width - Self.horizontalInset * 2)
            let measured = lines.indices.map { heights[$0] ?? Self.estimatedHeight }
            let tops = LyricsLayout.tops(heights: measured, baseIndex: max(0, state.activeIndex), paneHeight: proxy.size.height)
            let reference = max(0, state.activeIndex)
            ZStack(alignment: .top) {
                ForEach(LyricsLayout.visibleIndices(tops: tops, heights: measured, paneHeight: proxy.size.height), id: \.self) { index in
                    lineView(lines[index], index: index, width: lineWidth)
                        .offset(y: tops[index])
                        .animation(motion(distance: abs(index - reference)), value: state.activeIndex)
                }
            }
            .frame(width: proxy.size.width, height: proxy.size.height, alignment: .top)
        }
        .clipped()
        .mask(edgeFade)
        .task(id: lines.first?.id) { await followPlayback() }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("歌詞")
    }

    private func lineView(_ line: TranslatedTimedLine, index: Int, width: CGFloat) -> some View {
        let isActive = index == state.activeIndex
        return VStack(spacing: 4) {
            Text(LyricsDisplay.text(for: line.text))
                .font(.system(size: 18, weight: .semibold))
            if let translation = line.translation {
                Text(translation)
                    .font(.system(size: 15, weight: .regular))
                    .foregroundStyle(.white.opacity(isActive ? 0.78 : 0.58))
            }
        }
        .foregroundStyle(isActive || hoveredIndex == index ? Color.white : Color.white.opacity(0.62))
        .multilineTextAlignment(.center)
        .lineSpacing(3)
        .padding(.horizontal, 14)
        .padding(.vertical, 8)
        .frame(width: width)
        .fixedSize(horizontal: false, vertical: true)
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height in
            if heights[index] != height { heights[index] = height }
        }
        .shadow(color: isActive ? .black.opacity(0.42) : .clear, radius: 4, y: 2)
        .scaleEffect(isActive ? 1 : 0.9, anchor: .top)
        .opacity(isActive ? 1 : 0.42)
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
        return .timingCurve(0.34, 1.56, 0.64, 1, duration: LyricsMotionPolicy.duration)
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
        LinearGradient(stops: [
            .init(color: .clear, location: 0),
            .init(color: .black, location: 0.08),
            .init(color: .black, location: 0.88),
            .init(color: .clear, location: 1)
        ], startPoint: .top, endPoint: .bottom)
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

import SwiftUI

/// Loads `GetSongLyrics` for the current queue item and shows synced or plain lyrics.
struct LyricsPane: View {
    let songID: String?

    @State private var document: LyricsDocument = .none
    @State private var loadedID: String?

    var body: some View {
        Group {
            if songID == nil {
                EmptyStateView(systemImage: "quote.bubble", title: "再生中の曲はありません")
            } else if loadedID != songID {
                ProgressView().controlSize(.small).frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                switch document {
                case .none:
                    EmptyStateView(systemImage: "quote.bubble", title: "歌詞がありません")
                case .synced(let lines):
                    SyncedLyricsView(lines: lines).id(songID)
                case .plain(let lines):
                    PlainLyricsView(lines: lines)
                }
            }
        }
        .task(id: songID) {
            guard let songID else { document = .none; loadedID = nil; return }
            let lyrics = try? await CoreClient().getSongLyrics(songID)
            guard !Task.isCancelled else { return }
            document = LyricsDocument(lyrics)
            loadedID = songID
        }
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
                ForEach(Self.visibleIndices(tops: tops, heights: measured, paneHeight: proxy.size.height), id: \.self) { index in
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

    /// Only lines within about half a pane above or below the visible area are built. Off-screen lines
    /// cannot be seen through the edge fade, but animating all of them (with a per-distance stagger of
    /// up to several seconds) kept the window re-rendering almost continuously during playback.
    private static func visibleIndices(tops: [CGFloat], heights: [CGFloat], paneHeight: CGFloat) -> [Int] {
        let margin = paneHeight * 0.5
        return tops.indices.filter { tops[$0] + heights[$0] >= -margin && tops[$0] <= paneHeight + margin }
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

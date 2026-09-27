import SwiftUI

/// Music.app-style window toolbar: transport on the leading side, the now-playing "LCD" in the
/// centre, volume on the trailing side. All state is mirrored from Go (`PlayerStore`).
struct PlayerToolbar: ToolbarContent {
    var body: some ToolbarContent {
        ToolbarItemGroup(placement: .navigation) {
            TransportControls()
        }
        ToolbarItem(placement: .principal) {
            NowPlayingDisplay()
        }
        ToolbarItem(placement: .primaryAction) {
            VolumeControl()
        }
    }
}

private struct TransportControls: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let player = model.player
        HStack(spacing: 2) {
            modeButton(systemImage: "shuffle", isOn: player.isShuffled,
                       label: player.isShuffled ? "シャッフル: オン" : "シャッフル: オフ") { player.toggleShuffle() }
            Button { player.previous() } label: { Image(systemName: "backward.fill") }
                .help("前の曲")
                .accessibilityLabel("前の曲")
            Button { player.togglePlayPause() } label: {
                Image(systemName: player.isPlaying ? "pause.fill" : "play.fill")
                    .font(.system(size: 17))
                    .contentTransition(.symbolEffect(.replace))
                    .frame(width: 24)
            }
            .help(player.isPlaying ? "一時停止" : "再生")
            .accessibilityLabel(player.isPlaying ? "一時停止" : "再生")
            Button { player.next() } label: { Image(systemName: "forward.fill") }
                .help("次の曲")
                .accessibilityLabel("次の曲")
            modeButton(systemImage: player.loopMode == .one ? "repeat.1" : "repeat",
                       isOn: player.loopMode != .off,
                       label: loopLabel(player.loopMode)) { player.cycleLoopMode() }
        }
    }

    /// On-state is the tinted symbol (pink, as in the web UI); `repeat.1` marks single-track loop.
    private func modeButton(systemImage: String, isOn: Bool, label: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: systemImage)
                .foregroundStyle(isOn ? Theme.highlightPink : Color.secondary)
        }
        .help(label)
        .accessibilityLabel(label)
        .accessibilityAddTraits(isOn ? .isSelected : [])
    }

    private func loopLabel(_ mode: QueueLoopMode) -> String {
        switch mode {
        case .off: "リピート: オフ"
        case .all: "リピート: すべて"
        case .one: "リピート: 1曲"
        }
    }
}

/// The centre "LCD": artwork, title / artist and a thin seek bar with elapsed / remaining time.
/// Its width follows the window (`ToolbarLayout`), so in a narrow window it shrinks and the titles
/// truncate before the toolbar would move anything into its overflow menu.
private struct NowPlayingDisplay: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let item = model.player.currentItem
        HStack(spacing: 8) {
            ArtworkView(artworkId: item?.artworkId, pointSize: 34, shape: .rounded(4))
                .frame(width: 34, height: 34)
            if let item {
                VStack(spacing: 1) {
                    Text(item.title.nonEmpty ?? "不明なタイトル")
                        .font(.system(size: 12, weight: .semibold))
                        .lineLimit(1).truncationMode(.tail)
                    Text(item.artist.nonEmpty ?? " ")
                        .font(.system(size: 11))
                        .foregroundStyle(.secondary)
                        .lineLimit(1).truncationMode(.tail)
                    PlaybackProgress()
                }
                .frame(maxWidth: .infinity)
                .help([item.title, item.artist].filter { !$0.isEmpty }.joined(separator: " — "))
            } else {
                Text("再生していません")
                    .font(.system(size: 12))
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .frame(maxWidth: .infinity)
            }
        }
        .padding(.leading, 4)
        .padding(.trailing, 10)
        .frame(width: ToolbarLayout.nowPlayingWidth(windowWidth: model.windowWidth))
        .frame(height: 42)
        .background(RoundedRectangle(cornerRadius: 7, style: .continuous).fill(Color.primary.opacity(0.06)))
        .overlay(RoundedRectangle(cornerRadius: 7, style: .continuous).strokeBorder(Color.primary.opacity(0.1), lineWidth: 0.5))
        .accessibilityElement(children: .contain)
        .accessibilityLabel("再生中の曲")
    }
}

/// Elapsed time, a thin seek bar and remaining time, redrawn from `PlaybackClock` at 4 Hz while playing.
private struct PlaybackProgress: View {
    @Environment(AppModel.self) private var model
    /// Fixed once so re-created timelines keep one cadence instead of restarting on every redraw.
    @State private var scheduleAnchor = Date()
    @State private var dragFraction: Double?

    var body: some View {
        let player = model.player
        // Observed so a paused display still redraws after a seek or a track change.
        let _ = (player.generation, player.seekRevision, player.currentItem?.id)
        TimelineView(PlaybackTickSchedule(anchor: scheduleAnchor, isActive: player.isPlaying && dragFraction == nil)) { _ in
            let timing = player.timing()
            let shown = dragFraction.map { SeekBarMath.seconds(forFraction: $0, duration: timing.duration) } ?? timing.position
            HStack(spacing: 6) {
                Text(TimeFormat.string(shown))
                    .frame(minWidth: 30, alignment: .trailing)
                SeekBar(fraction: SeekBarMath.fraction(position: shown, duration: timing.duration),
                        isEnabled: timing.duration > 0,
                        onDrag: { dragFraction = $0 },
                        onCommit: { fraction in
                            dragFraction = nil
                            player.seek(to: SeekBarMath.seconds(forFraction: fraction, duration: timing.duration))
                        })
                    .accessibilityLabel("再生位置")
                    .accessibilityValue("\(TimeFormat.string(shown)) / \(TimeFormat.string(timing.duration))")
                    .accessibilityAdjustableAction { direction in
                        let steps = direction == .increment ? 1 : -1
                        player.seek(to: SeekBarMath.stepped(from: timing.position, by: steps, duration: timing.duration))
                    }
                Text(TimeFormat.remaining(position: shown, duration: timing.duration))
                    .frame(minWidth: 34, alignment: .leading)
            }
            .font(.system(size: 9).monospacedDigit())
            .foregroundStyle(.secondary)
        }
    }
}

/// Music.app's hairline progress bar: thickens and shows a knob on hover; click or drag to seek.
private struct SeekBar: View {
    let fraction: Double
    let isEnabled: Bool
    let onDrag: (Double) -> Void
    let onCommit: (Double) -> Void
    @State private var isHovered = false

    var body: some View {
        GeometryReader { proxy in
            let width = max(proxy.size.width, 1)
            let thickness: CGFloat = isHovered ? 4 : 3
            ZStack(alignment: .leading) {
                Capsule().fill(Color.primary.opacity(0.15))
                Capsule().fill(Color.primary.opacity(0.65)).frame(width: width * fraction)
                if isHovered && isEnabled {
                    Circle().fill(Color.primary).frame(width: 8, height: 8)
                        .offset(x: width * fraction - 4)
                }
            }
            .frame(height: thickness)
            .frame(maxHeight: .infinity)
            .contentShape(Rectangle())
            .gesture(
                DragGesture(minimumDistance: 0)
                    .onChanged { value in onDrag(value.location.x / width) }
                    .onEnded { value in onCommit(value.location.x / width) },
                including: isEnabled ? .all : .none
            )
        }
        .frame(height: 10)
        .onHover { isHovered = $0 }
        .animation(.easeOut(duration: 0.12), value: isHovered)
    }
}

/// Ticks every 0.25 s (1 s in low-frequency mode) while active; a single entry otherwise, so a
/// paused display costs nothing. One view identity either way, so a drag in progress survives.
///
/// Not `.animation`: an animation schedule drives a display-link render of the whole window every
/// frame even with `minimumInterval`, which `sample` showed keeping the main thread 15-30% busy.
struct PlaybackTickSchedule: TimelineSchedule {
    let anchor: Date
    let isActive: Bool

    func entries(from startDate: Date, mode: TimelineScheduleMode) -> AnyIterator<Date> {
        guard isActive else { return AnyIterator([startDate].makeIterator()) }
        let interval: TimeInterval = mode == .lowFrequency ? 1 : 0.25
        return AnyIterator(PeriodicTimelineSchedule(from: anchor, by: interval).entries(from: startDate, mode: mode))
    }
}

private struct VolumeControl: View {
    @Environment(AppModel.self) private var model
    @State private var restoreVolume: Double = 0.5

    var body: some View {
        let player = model.player
        HStack(spacing: 6) {
            Button {
                if player.volume > 0 {
                    restoreVolume = player.volume
                    player.setVolume(0, commit: true)
                } else {
                    player.setVolume(restoreVolume, commit: true)
                }
            } label: {
                Image(systemName: VolumeLevel.symbolName(for: player.volume))
                    .frame(width: 20, alignment: .leading)
            }
            .help(player.volume > 0 ? "消音" : "消音を解除")
            .accessibilityLabel(player.volume > 0 ? "消音" : "消音を解除")

            Slider(value: Binding(get: { player.volume }, set: { player.setVolume($0, commit: false) }), in: 0...1) { editing in
                if !editing { player.setVolume(player.volume, commit: true) }
            }
            .controlSize(.mini)
            .frame(width: 90)
            .accessibilityLabel("音量")
            .accessibilityValue("\(Int((player.volume * 100).rounded()))%")
        }
    }
}

import SwiftUI

/// Full-width floating player bar (`.playback-bar` in layout.css). All state is mirrored from Go.
struct PlayerBar: View {
    var body: some View {
        HStack(spacing: 0) {
            TransportControls()
                .frame(width: 280)
            ProgressSection()
                .frame(maxWidth: .infinity)
                .padding(.horizontal, 20)
            VolumeControl()
                .frame(width: 190)
        }
        .padding(.horizontal, 20)
        .frame(height: Theme.Metrics.footerHeight)
        .background {
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .fill(.ultraThinMaterial)
                .overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).fill(Theme.bgDarkest.opacity(0.72)))
                .overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).strokeBorder(Theme.bgLight, lineWidth: 1))
                .shadow(color: .black.opacity(0.35), radius: 16, y: 6)
        }
        .environment(\.colorScheme, .dark)
    }
}

private struct TransportControls: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let player = model.player
        HStack(spacing: 18) {
            ModeButton(systemImage: "shuffle", isActive: player.isShuffled, badge: nil,
                       label: player.isShuffled ? "シャッフル: オン" : "シャッフル: オフ") { player.toggleShuffle() }
            iconButton("backward.end.fill", label: "前の曲") { player.previous() }
            Button { player.togglePlayPause() } label: {
                Image(systemName: player.isPlaying ? "pause.fill" : "play.fill")
                    .font(.system(size: 17, weight: .bold))
                    .foregroundStyle(Theme.bgDark)
                    .contentTransition(.symbolEffect(.replace))
                    .frame(width: 40, height: 40)
                    .background(Circle().fill(Theme.textPrimary))
            }
            .buttonStyle(IconButtonStyle(tint: Theme.bgDark))
            .accessibilityLabel(player.isPlaying ? "一時停止" : "再生")
            iconButton("forward.end.fill", label: "次の曲") { player.next() }
            ModeButton(systemImage: player.loopMode == .one ? "repeat.1" : "repeat",
                       isActive: player.loopMode != .off,
                       badge: player.loopMode == .one ? "1" : nil,
                       label: loopLabel(player.loopMode)) { player.cycleLoopMode() }
        }
    }

    private func iconButton(_ systemImage: String, label: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: systemImage).font(.system(size: 18)).frame(width: 28, height: 28)
        }
        .buttonStyle(IconButtonStyle())
        .accessibilityLabel(label)
    }

    private func loopLabel(_ mode: QueueLoopMode) -> String {
        switch mode {
        case .off: "リピート: オフ"
        case .all: "リピート: すべて"
        case .one: "リピート: 1曲"
        }
    }
}

/// Shuffle / loop: pink when active with the web UI's dot (or "1" badge) underneath.
private struct ModeButton: View {
    let systemImage: String
    let isActive: Bool
    let badge: String?
    let label: String
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Image(systemName: systemImage)
                .font(.system(size: 17, weight: .semibold))
                .frame(width: 28, height: 28)
                .overlay(alignment: .bottom) {
                    if let badge {
                        Text(badge)
                            .font(.system(size: 8, weight: .bold))
                            .foregroundStyle(Theme.bgDark)
                            .frame(width: 11, height: 11)
                            .background(Circle().fill(Theme.highlightPink))
                            .offset(y: 10)
                    } else if isActive {
                        Circle().fill(Theme.highlightPink).frame(width: 5, height: 5).offset(y: 8)
                    }
                }
        }
        .buttonStyle(IconButtonStyle(tint: isActive ? Theme.highlightPink : Theme.textSecondary))
        .accessibilityLabel(label)
    }
}

/// Elapsed time, seek slider and total time, redrawn from `PlaybackClock` while playing.
///
/// Uses a 4 Hz periodic timeline rather than `.animation`: an animation schedule drives a display-link
/// render of the whole window every frame even with `minimumInterval`, which `sample` showed keeping
/// the main thread 15-30% busy during playback. The labels change once a second and the thumb moves
/// about a point per second on a typical track, so 4 Hz still reads as continuous.
private struct ProgressSection: View {
    @Environment(AppModel.self) private var model
    @State private var dragValue: Double?
    /// Fixed once so re-created timelines keep one cadence instead of restarting on every redraw.
    @State private var scheduleAnchor = Date()

    var body: some View {
        let player = model.player
        // Observed so a paused bar still redraws after a seek or a track change.
        let _ = (player.generation, player.seekRevision, player.currentItem?.id)
        TimelineView(PlaybackTickSchedule(anchor: scheduleAnchor, isActive: player.isPlaying && dragValue == nil)) { _ in
            row(player)
        }
    }

    private func row(_ player: PlayerStore) -> some View {
        let timing = player.timing()
        let duration = max(timing.duration, 0)
        let shown = dragValue ?? timing.position
        return HStack(spacing: 14) {
            Text(TimeFormat.string(shown))
                .frame(minWidth: 38, alignment: .trailing)
            Slider(value: Binding(get: { min(shown, max(duration, 0.001)) }, set: { dragValue = $0 }),
                   in: 0...max(duration, 0.001)) { editing in
                if !editing, let target = dragValue {
                    player.seek(to: target)
                    dragValue = nil
                }
            }
            .controlSize(.small)
            .tint(Theme.textPrimary)
            .disabled(duration <= 0)
            .accessibilityLabel("再生位置")
            .accessibilityValue("\(TimeFormat.string(shown)) / \(TimeFormat.string(duration))")
            Text(TimeFormat.string(duration))
                .frame(minWidth: 38, alignment: .leading)
        }
        .font(.system(size: 12).monospacedDigit())
        .foregroundStyle(Theme.textMuted)
    }
}

/// Ticks every 0.25 s (1 s in low-frequency mode) while active; a single entry otherwise, so a
/// paused bar costs nothing. One view identity either way, so a drag in progress is never torn down.
private struct PlaybackTickSchedule: TimelineSchedule {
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
        HStack(spacing: 10) {
            Button {
                if player.volume > 0 {
                    restoreVolume = player.volume
                    player.setVolume(0, commit: true)
                } else {
                    player.setVolume(restoreVolume, commit: true)
                }
            } label: {
                Image(systemName: VolumeLevel.symbolName(for: player.volume))
                    .font(.system(size: 15))
                    .frame(width: 24, height: 24, alignment: .leading)
            }
            .buttonStyle(IconButtonStyle())
            .accessibilityLabel(player.volume > 0 ? "消音" : "消音を解除")

            Slider(value: Binding(get: { player.volume }, set: { player.setVolume($0, commit: false) }), in: 0...1) { editing in
                if !editing { player.setVolume(player.volume, commit: true) }
            }
            .controlSize(.small)
            .tint(Theme.textPrimary)
            .accessibilityLabel("音量")
            .accessibilityValue("\(Int((player.volume * 100).rounded()))%")
        }
    }
}

import SwiftUI

/// The web UI's floating playback bar (`.playback-bar`, layout.css / components.css): a rounded,
/// translucent strip 20px above the window's bottom edge. All state is mirrored from Go (`PlayerStore`).
struct PlaybackBar: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        HStack(spacing: 0) {
            FooterNowPlaying()
            Spacer(minLength: 0)
            TransportControls().frame(width: 300)
            PlaybackProgress()
            AudioInfoBadge()
            VolumeControl()
        }
        .padding(.horizontal, 24)
        .padding(.vertical, 8)
        .frame(minHeight: 40)
        .modifier(BarSurface())
        .accessibilityElement(children: .contain)
        .accessibilityLabel("再生バー")
    }
}

/// The bar's material. macOS 26: real Liquid Glass (`glassEffect`) in a `GlassEffectContainer`, so the
/// content scrolling underneath is refracted. macOS 14/15: the web's hand-made translucent fill,
/// 1px border and shadow (rgba(20, 20, 22, 0.15), rgba(255, 255, 255, 0.2)).
private struct BarSurface: ViewModifier {
    private static let corner: CGFloat = 16

    func body(content: Content) -> some View {
        if #available(macOS 26.0, *) {
            GlassEffectContainer { content.glassEffect(.regular, in: .rect(cornerRadius: Self.corner)) }
        } else {
            content
                .background(RoundedRectangle(cornerRadius: Self.corner).fill(Color(red: 20 / 255, green: 20 / 255, blue: 22 / 255, opacity: 0.15)))
                .overlay(RoundedRectangle(cornerRadius: Self.corner).strokeBorder(Color.white.opacity(0.2), lineWidth: 1))
                .shadow(color: .black.opacity(0.5), radius: 20, y: 12)
        }
    }
}

/// The round white play button: an interactive white-tinted glass circle on macOS 26, a plain white
/// circle before.
private struct PlayButtonSurface: ViewModifier {
    func body(content: Content) -> some View {
        if #available(macOS 26.0, *) {
            content.glassEffect(.regular.tint(Theme.textPrimary).interactive(), in: .circle)
        } else {
            content.background(Circle().fill(Theme.textPrimary))
        }
    }
}

/// `.footer-artwork-container` and the title beside it, shown while something is loaded.
private struct FooterNowPlaying: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        if let item = model.player.currentItem {
            HStack(spacing: 8) {
                ArtworkView(artworkId: item.artworkId, pointSize: 40, shape: .rounded(6))
                    .frame(width: 40, height: 40)
                VStack(alignment: .leading, spacing: 1) {
                    Text(item.title.nonEmpty ?? "不明なタイトル")
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundStyle(Theme.textPrimary)
                        .lineLimit(1).truncationMode(.tail)
                    Text(item.artist)
                        .font(.system(size: 12))
                        .foregroundStyle(Theme.textSecondary)
                        .lineLimit(1).truncationMode(.tail)
                }
                .frame(maxWidth: 150, alignment: .leading)
            }
            .padding(.trailing, 16)
            .layoutPriority(-1)
            .help([item.title, item.artist].filter { !$0.isEmpty }.joined(separator: " — "))
            .accessibilityElement(children: .combine)
        }
    }
}

/// shuffle / previous / play-pause / next / loop (`.playback-controls`, gap 16).
private struct TransportControls: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let player = model.player
        HStack(spacing: 16) {
            modeButton(isOn: player.isShuffled, badge: nil, label: player.isShuffled ? "シャッフル: オン" : "シャッフル: オフ") {
                StrokeIconView(shape: ShuffleShape())
            } action: { player.toggleShuffle() }

            Button { player.previous() } label: { WebIconView(icon: .skipBack) }
                .buttonStyle(IconButtonStyle())
                .help("前の曲")
                .accessibilityLabel("前の曲")

            Button { player.togglePlayPause() } label: {
                PlayPauseShape(progress: player.isPlaying ? 1 : 0)
                    .fill(Theme.bgDark)
                    .frame(width: 24, height: 24)
                    .frame(width: 40, height: 40)
                    .modifier(PlayButtonSurface())
                    .animation(.timingCurve(0.4, 0, 0.2, 1, duration: 0.25), value: player.isPlaying)
            }
            .buttonStyle(IconButtonStyle(tint: Theme.textPrimary, hoverScale: 1.05))
            .help(player.isPlaying ? "一時停止" : "再生")
            .accessibilityLabel(player.isPlaying ? "一時停止" : "再生")

            Button { player.next() } label: { WebIconView(icon: .skipNext) }
                .buttonStyle(IconButtonStyle())
                .help("次の曲")
                .accessibilityLabel("次の曲")

            modeButton(isOn: player.loopMode != .off, badge: player.loopMode == .one ? "1" : nil, label: loopLabel(player.loopMode)) {
                StrokeIconView(shape: LoopShape())
            } action: { player.cycleLoopMode() }
        }
        .frame(maxWidth: .infinity)
    }

    /// `.playback-mode-btn`: secondary grey, pink with a dot below when on (a "1" badge for single loop).
    private func modeButton<Icon: View>(isOn: Bool, badge: String?, label: String,
                                        @ViewBuilder icon: () -> Icon, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            icon()
                .overlay(alignment: .bottom) {
                    if isOn {
                        if let badge {
                            Text(badge)
                                .font(.system(size: 10, weight: .bold))
                                .foregroundStyle(Theme.bgDark)
                                .frame(width: 14, height: 14)
                                .background(Circle().fill(Theme.highlightPink))
                                .offset(y: 17)
                        } else {
                            Circle().fill(Theme.highlightPink).frame(width: 5, height: 5).offset(y: 13)
                        }
                    }
                }
        }
        .buttonStyle(IconButtonStyle(tint: isOn ? Theme.highlightPink : Theme.textSecondary))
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

/// `.progress-container`: elapsed time, the long seek bar, total time. Redrawn from `PlaybackClock`
/// at 4 Hz while playing.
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
            HStack(spacing: 15) {
                Text(TimeFormat.string(shown))
                WebSlider(fraction: SeekBarMath.fraction(position: shown, duration: timing.duration),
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
                Text(TimeFormat.string(timing.duration))
            }
            .font(.system(size: 12.8).monospacedDigit())
            .foregroundStyle(Theme.textMuted)
        }
        .padding(.horizontal, 20)
        .frame(maxWidth: .infinity)
    }
}

/// `#progress-bar` / `#volume-slider`: a 4px `#4d4d4d` track with a 14px white thumb.
struct WebSlider: View {
    let fraction: Double
    var isEnabled = true
    let onDrag: (Double) -> Void
    let onCommit: (Double) -> Void

    private static let thumb: CGFloat = 14

    var body: some View {
        GeometryReader { proxy in
            let travel = max(1, proxy.size.width - Self.thumb)
            let clamped = min(1, max(0, fraction))
            ZStack(alignment: .leading) {
                Capsule().fill(Theme.sliderTrack).frame(height: 4)
                Circle().fill(Color.white).frame(width: Self.thumb, height: Self.thumb)
                    .offset(x: travel * clamped)
            }
            .frame(maxHeight: .infinity)
            .contentShape(Rectangle())
            .gesture(
                DragGesture(minimumDistance: 0)
                    .onChanged { value in onDrag((value.location.x - Self.thumb / 2) / travel) }
                    .onEnded { value in onCommit((value.location.x - Self.thumb / 2) / travel) },
                including: isEnabled ? .all : .none
            )
        }
        .frame(height: 20)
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

/// `#audio-info-btn`: the outlined waveform badge; gold for hi-res, details in its tooltip.
private struct AudioInfoBadge: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let song = model.player.currentItem.flatMap { model.library.index.song(forID: $0.id) }
        let isHiRes = song.map(HiResRule.isHiRes) ?? false
        let tint = isHiRes ? Color(hex: 0xD4AF37) : Theme.textSecondary
        WaveformShape()
            .stroke(tint, lineWidth: 0.8)
            .frame(width: 40, height: 20)
            .padding(.horizontal, 4).padding(.vertical, 2)
            .frame(width: 48, height: 24)
            .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(isHiRes ? Color(hex: 0xC8A228) : Theme.textMuted, lineWidth: 1))
            .frame(width: 36)
            .padding(.trailing, 8)
            .help(Self.details(for: song))
            .accessibilityLabel("音声情報")
    }

    private static func details(for song: Song?) -> String {
        guard let song else { return "サンプリングレート: -\nビット数: -\nファイル形式: -" }
        let rate = song.sampleRate.map { String(format: "%g kHz", Double($0) / 1000) } ?? "-"
        let depth = song.bitDepth.map { "\($0) bit" } ?? "-"
        let format = (song.fileType ?? "").trimmingCharacters(in: CharacterSet(charactersIn: ".")).uppercased().nonEmpty ?? "-"
        return "サンプリングレート: \(rate)\nビット数: \(depth)\nファイル形式: \(format)"
    }
}

/// The three waves of `.waveform-icon` (index.html, viewBox 100x50).
private struct WaveformShape: Shape {
    private static let waves = [
        "M 10 15 C 20 5, 40 5, 50 25 S 80 45, 90 35",
        "M 10 25 C 23 10, 40 15, 50 25 S 80 38, 90 25",
        "M 10 35 C 20 20, 40 20, 50 25 S 80 30, 90 15"
    ]

    func path(in rect: CGRect) -> Path {
        var combined = Path()
        for wave in Self.waves { combined.addPath(SVGPathParser.path(from: wave)) }
        return SVGPathParser.fit(combined, viewBox: CGSize(width: 100, height: 50), into: rect)
    }
}

/// `.volume-container` (width 180): speaker icon (mute toggle) and the volume slider.
private struct VolumeControl: View {
    @Environment(AppModel.self) private var model
    @State private var restoreVolume: Double = 0.5

    var body: some View {
        let player = model.player
        HStack(spacing: 0) {
            Button {
                if player.volume > 0 {
                    restoreVolume = player.volume
                    player.setVolume(0, commit: true)
                } else {
                    player.setVolume(restoreVolume, commit: true)
                }
            } label: {
                WebIconView(icon: VolumeLevel.glyph(for: player.volume).icon).padding(5)
            }
            .buttonStyle(IconButtonStyle())
            .padding(.trailing, 10)
            .help(player.volume > 0 ? "消音" : "消音を解除")
            .accessibilityLabel(player.volume > 0 ? "消音" : "消音を解除")

            WebSlider(fraction: player.volume,
                      onDrag: { player.setVolume($0, commit: false) },
                      onCommit: { player.setVolume($0, commit: true) })
                .accessibilityLabel("音量")
                .accessibilityValue("\(Int((player.volume * 100).rounded()))%")
        }
        .frame(width: 180)
    }
}

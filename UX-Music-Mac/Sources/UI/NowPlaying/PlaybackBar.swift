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
            DeviceControl()
            if model.mtp.isConnected { MTPDeviceControl() }
        }
        .padding(.horizontal, 24)
        .padding(.vertical, 8)
        .frame(minHeight: 40)
        .modifier(BarSurface())
        .background {
            RoundedRectangle(cornerRadius: PlaybackBarHitRegion.cornerRadius)
                .fill(Color.white.opacity(0.0001))
                .contentShape(RoundedRectangle(cornerRadius: PlaybackBarHitRegion.cornerRadius))
                .onTapGesture {}
        }
        .background(PlaybackBarInputSurface())
        .contentShape(RoundedRectangle(cornerRadius: PlaybackBarHitRegion.cornerRadius))
        .onHover { _ in }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("再生バー")
    }
}

/// The bar's material. macOS 26: real Liquid Glass (`glassEffect`) in a `GlassEffectContainer`, so the
/// content scrolling underneath is refracted behind a dark text backing. macOS 14/15: a dark fill,
/// 1px border and shadow keep text readable even when bright artwork scrolls underneath.
private struct BarSurface: ViewModifier {
    private static let corner = PlaybackBarHitRegion.cornerRadius

    func body(content: Content) -> some View {
        if #available(macOS 26.0, *) {
            GlassEffectContainer {
                content
                    .background(RoundedRectangle(cornerRadius: Self.corner).fill(Theme.glassTextBacking))
                    .glassEffect(.regular, in: .rect(cornerRadius: Self.corner))
            }
        } else {
            content
                .background(RoundedRectangle(cornerRadius: Self.corner).fill(Theme.bgDark))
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

/// `#footer-artwork-container` (`.hidden` unless the right pane is folded, `collapseSidebar`): just the 40px
/// rounded artwork with an 8px margin. The web UI's default theme shows no title or artist here (that is the
/// MusicCenter theme's `#mc-footer-info`), at any window width: the right pane carries the title while open.
private struct FooterNowPlaying: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        if model.isRightPaneCollapsed, let item = model.player.currentItem {
            ArtworkView(artworkId: item.artworkId, pointSize: 40, shape: .rounded(6))
                .frame(width: 40, height: 40)
                .padding(.trailing, 8)
                .layoutPriority(-1)
                .help([item.title, item.artist].filter { !$0.isEmpty }.joined(separator: " — "))
                .accessibilityLabel("再生中のアートワーク")
        }
    }
}

/// shuffle / previous / play-pause / next / loop (`.playback-controls`, gap 16).
private struct TransportControls: View {
    @Environment(AppModel.self) private var model
    @State private var shuffleTrigger = 0
    @State private var loopTrigger = 0

    var body: some View {
        let player = model.player
        HStack(spacing: 16) {
            modeButton(isOn: player.isShuffled, badge: nil, label: player.isShuffled ? "シャッフル: オン" : "シャッフル: オフ") {
                AnimatedModeIcon(kind: .shuffle, trigger: shuffleTrigger)
            } action: { shuffleTrigger += 1; player.setShuffle(!player.isShuffled) }

            Button { player.previous() } label: { WebIconView(icon: .skipBack) }
                .buttonStyle(IconButtonStyle(tint: Theme.textSecondaryRaised))
                .help("前の曲")
                .accessibilityLabel("前の曲")

            Button { player.requestPlayPause() } label: {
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
                .buttonStyle(IconButtonStyle(tint: Theme.textSecondaryRaised))
                .help("次の曲")
                .accessibilityLabel("次の曲")

            loopMenu(player)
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
        .buttonStyle(IconButtonStyle(tint: isOn ? Theme.highlightPink : Theme.textSecondaryRaised))
        .help(label)
        .accessibilityLabel(label)
        .accessibilityAddTraits(isOn ? .isSelected : [])
    }

    /// The user picks the repeat mode; Go applies it.
    private func loopMenu(_ player: PlayerStore) -> some View {
        let isOn = player.loopMode != .off
        return Menu {
            ForEach(QueueLoopMode.allCases, id: \.self) { mode in
                Button(loopLabel(mode)) { loopTrigger += 1; player.setRepeat(mode) }
            }
        } label: {
            AnimatedModeIcon(kind: .loop, trigger: loopTrigger)
                .overlay(alignment: .bottom) {
                    if isOn {
                        if player.loopMode == .one {
                            Text("1").font(.system(size: 10, weight: .bold)).foregroundStyle(Theme.bgDark)
                                .frame(width: 14, height: 14).background(Circle().fill(Theme.highlightPink)).offset(y: 17)
                        } else {
                            Circle().fill(Theme.highlightPink).frame(width: 5, height: 5).offset(y: 13)
                        }
                    }
                }
        }
        .menuStyle(.button)
        .buttonStyle(IconButtonStyle(tint: isOn ? Theme.highlightPink : Theme.textSecondaryRaised))
        .menuIndicator(.hidden)
        .fixedSize()
        .help(loopLabel(player.loopMode))
        .accessibilityLabel(loopLabel(player.loopMode))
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
        let _ = (player.generation, player.timelineRevision, player.seekRevision, player.currentItem?.id)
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
            .foregroundStyle(Theme.textMutedRaised)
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

/// `.audio-info-container`: the outlined waveform badge (gold for hi-res) and, on hover, the tooltip with
/// sample rate, bit depth and file format of the playing song.
struct AudioInfoBadge: View {
    @Environment(AppModel.self) private var model
    @State private var isHovered = false
    #if DEBUG
    /// `--debug-audio-info`: shows the tooltip without a pointer (screenshots only).
    static var debugForceHover = false
    #endif

    var body: some View {
        #if DEBUG
        let isHovered = isHovered || Self.debugForceHover
        #endif
        let song = model.player.currentItem.flatMap { model.library.index.song(forID: $0.id) }
        let info = AudioInfo(song: model.player.currentItem == nil ? nil : song)
        let tint: Color = info.isHiRes ? (isHovered ? Color(hex: 0xF0C93A) : Color(hex: 0xD4AF37)) : (isHovered ? Theme.textPrimary : Theme.textSecondaryRaised)
        let border: Color = info.isHiRes ? (isHovered ? Color(hex: 0xF0C93A) : Color(hex: 0xC8A228)) : (isHovered ? Theme.textPrimary : Theme.textMutedRaised)
        let hoverFill: Color = info.isHiRes ? Color(red: 212 / 255, green: 175 / 255, blue: 55 / 255, opacity: 0.12) : Color.white.opacity(0.08)
        WaveformShape()
            .stroke(tint, lineWidth: 0.8)
            .frame(width: 40, height: 20)
            .padding(.horizontal, 4).padding(.vertical, 2)
            .frame(width: 48, height: 24)
            .background(RoundedRectangle(cornerRadius: 4).fill(isHovered ? hoverFill : .clear))
            .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(border, lineWidth: 1))
            .frame(width: 36)
            .padding(.trailing, 8)
            .onHover { self.isHovered = $0 }
            .animation(.easeOut(duration: 0.2), value: isHovered)
            .overlay(alignment: .top) {
                AudioInfoTooltip(info: info)
                    .opacity(isHovered ? 1 : 0)
                    .offset(y: isHovered ? 0 : 6)
                    .animation(.easeOut(duration: 0.16), value: isHovered)
                    .alignmentGuide(.top) { $0[.bottom] + 10 }
                    .allowsHitTesting(false)
                    .fixedSize()
            }
            .zIndex(2)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("音声情報")
            .accessibilityValue(info.rows.map { "\($0.label) \($0.value)" }.joined(separator: "、"))
    }
}

/// `.audio-info-tooltip`: 240px minimum, `rgba(18, 18, 20, 0.95)`, a faint white border and rows of
/// muted label / white bold value.
private struct AudioInfoTooltip: View {
    let info: AudioInfo

    var body: some View {
        VStack(spacing: 4) {
            ForEach(info.rows, id: \.label) { row in
                HStack(spacing: 10) {
                    Text(row.label).foregroundStyle(Theme.textMuted)
                    Spacer(minLength: 0)
                    Text(row.value).fontWeight(.semibold).foregroundStyle(Theme.textPrimary)
                }
                .font(.system(size: 12))
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
        .frame(minWidth: 240)
        .background(RoundedRectangle(cornerRadius: 8).fill(Color(red: 18 / 255, green: 18 / 255, blue: 20 / 255, opacity: 0.95)))
        .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Color.white.opacity(0.16), lineWidth: 1))
        .shadow(color: .black.opacity(0.35), radius: 12, y: 8)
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
            .buttonStyle(IconButtonStyle(tint: Theme.textSecondaryRaised))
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

/// `.device-container`: the output-device button (`#device-select-button`, 24px icon, 5px padding) and its
/// popup above it (`.device-popup`: 250px wide, 200px high at most, the current device pink and bold).
private struct DeviceControl: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        Button { model.toggleDevicePopup() } label: {
            WebIconView(icon: .device).padding(5)
        }
        .buttonStyle(IconButtonStyle(tint: Theme.textSecondaryRaised))
        .padding(.leading, 20)
        .help("出力デバイス")
        .accessibilityLabel("出力デバイス")
        .overlay(alignment: .topTrailing) {
            if model.isDevicePopupOpen {
                DevicePopup()
                    .fixedSize()
                    .offset(y: -(min(184, CGFloat(model.deviceEntries.count) * 40 + 4) + 16 + 15))
                    .transition(.opacity.combined(with: .offset(y: 10)))
            }
        }
        .animation(.easeOut(duration: 0.2), value: model.isDevicePopupOpen)
        .zIndex(3)
    }
}

private struct DevicePopup: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        ScrollView {
            VStack(spacing: 0) {
                ForEach(model.deviceEntries) { entry in
                    DevicePopupItem(entry: entry)
                }
            }
        }
        .frame(width: 234, height: min(184, CGFloat(model.deviceEntries.count) * 40 + 4))
        .padding(8)
        .readableGlass(in: RoundedRectangle(cornerRadius: 12), fallback: Theme.bgLight)
        .shadow(color: .black.opacity(0.5), radius: 6, y: 4)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("出力デバイス")
    }
}

private struct DevicePopupItem: View {
    let entry: OutputDeviceList.Entry
    @Environment(AppModel.self) private var model
    @State private var isHovered = false

    var body: some View {
        Button { model.selectOutputDevice(entry.id) } label: {
            Text(entry.title)
                .font(.system(size: 16, weight: entry.isActive ? .bold : .regular))
                .foregroundStyle(entry.isActive ? Theme.highlightPink : Theme.textPrimary)
                .lineLimit(1).truncationMode(.tail)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 12).padding(.vertical, 10)
                .background(RoundedRectangle(cornerRadius: 4).fill(entry.isActive ? Color.white.opacity(0.05) : (isHovered ? Theme.bgHover : .clear)))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
        .overlay(alignment: .bottom) { if entry.id == OutputDeviceList.systemDefaultID { Color(hex: 0x333344).frame(height: 1) } }
        .contextMenu {
            if entry.canHide { Button("このデバイスを非表示にする") { model.hideOutputDevice(entry.id) } }
        }
        .accessibilityAddTraits(entry.isActive ? [.isSelected] : [])
        .accessibilityLabel(entry.title)
    }
}

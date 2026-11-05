import SwiftUI

/// The fullscreen now-playing view (`.fs-overlay`): artwork, title, progress and transport on the left,
/// the 歌詞 / キュー tabs on the right, over a gradient taken from the artwork. The sizes come from
/// `FullscreenMetrics`; the lyric lines reuse `SyncedLyricsView` so only the visible range is drawn.
struct FullscreenView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let store = model.fullscreen
        GeometryReader { proxy in
            let metrics = FullscreenMetrics(windowSize: proxy.size)
            ZStack(alignment: .topTrailing) {
                HStack(spacing: 0) {
                    FullscreenLeft(metrics: metrics).frame(width: metrics.leftWidth)
                    FullscreenRight(metrics: metrics).frame(width: proxy.size.width - metrics.leftWidth)
                }
                // `.fs-drag-region`: a 32px band along the top that moves the window.
                WindowDragArea().frame(height: Theme.Metrics.titleBarHeight).frame(maxHeight: .infinity, alignment: .top)
                FullscreenCloseButton { store.close() }.padding(.top, 18).padding(.trailing, 22)
            }
        }
        .background(LinearGradient(colors: [store.backgroundStart, store.backgroundEnd], startPoint: .topLeading, endPoint: .bottomTrailing))
        .foregroundStyle(.white)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("フルスクリーン表示")
    }
}

/// `.fs-close-btn`: a 38px translucent circle with an x, floating glass on macOS 26.
private struct FullscreenCloseButton: View {
    let action: () -> Void
    @State private var isHovered = false

    var body: some View {
        Button(action: action) {
            CloseGlyph()
                .fill(isHovered ? Color.white : Color.white.opacity(0.7))
                .frame(width: 20, height: 20)
                .frame(width: 38, height: 38)
                .liquidGlass(in: Circle(), interactive: true, fallback: Color.white.opacity(isHovered ? 0.2 : 0.1))
                .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
        .help("閉じる (Esc)")
        .accessibilityLabel("閉じる")
    }
}

private struct CloseGlyph: Shape {
    func path(in rect: CGRect) -> Path {
        SVGPathParser.fit(SVGPathParser.path(from: "M19 6.41L17.59 5 12 10.59 6.41 5 5 6.41 10.59 12 5 17.59 6.41 19 12 13.41 17.59 19 19 17.59 13.41 12z"),
                          viewBox: CGSize(width: 24, height: 24), into: rect)
    }
}

// MARK: - Left column

private struct FullscreenLeft: View {
    let metrics: FullscreenMetrics
    @Environment(AppModel.self) private var model

    var body: some View {
        let item = model.player.currentItem
        let media = metrics.mediaSize
        VStack(spacing: 0) {
            Group {
                if model.embed.showsVideo(for: item) {
                    // `.fs-video-slot`: 16:9, as wide as the media box.
                    EmbedVideoSlot(session: model.embed, cornerRadius: 14)
                        .frame(width: media, height: media * 9 / 16)
                        .shadow(color: .black.opacity(0.55), radius: 28, y: 28)
                } else {
                    ArtworkView(artworkId: item?.artworkId, pointSize: media, shape: .rounded(14))
                        .frame(width: media, height: media)
                        .background(RoundedRectangle(cornerRadius: 14).fill(Color(hex: 0x222222)))
                        .shadow(color: .black.opacity(0.55), radius: 28, y: 28)
                        .contextMenu { ArtworkMenu() }
                }
            }
            .padding(.bottom, metrics.mediaBottomMargin)
            .accessibilityHidden(true)
            VStack(spacing: 8) {
                Text(item.map { $0.title.nonEmpty ?? "不明なタイトル" } ?? "曲を選択してください")
                    .font(.system(size: 29.6, weight: .bold))
                    .tracking(29.6 * 0.02)
                    .lineLimit(1).truncationMode(.tail)
                Text(item?.artist ?? "")
                    .font(.system(size: 17.6, weight: .medium))
                    .foregroundStyle(Theme.textSecondaryRaised)
                    .lineLimit(1).truncationMode(.tail)
            }
            .frame(width: media)
            .padding(.bottom, 28)
            .accessibilityElement(children: .combine)
            FullscreenProgress().frame(width: media).padding(.bottom, 28)
            FullscreenControls()
        }
        .padding(metrics.leftPadding)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// `.fs-progress-area`: a 6px bar with a hover thumb, and the two times. Redrawn at 4 Hz while playing.
private struct FullscreenProgress: View {
    @Environment(AppModel.self) private var model
    @State private var scheduleAnchor = Date()
    @State private var dragFraction: Double?
    @State private var isHovered = false

    var body: some View {
        let player = model.player
        let _ = (player.generation, player.timelineRevision, player.seekRevision, player.currentItem?.id)
        TimelineView(PlaybackTickSchedule(anchor: scheduleAnchor, isActive: player.isPlaying && dragFraction == nil)) { _ in
            let timing = player.timing()
            let shown = dragFraction.map { SeekBarMath.seconds(forFraction: $0, duration: timing.duration) } ?? timing.position
            let fraction = min(1, max(0, SeekBarMath.fraction(position: shown, duration: timing.duration)))
            VStack(spacing: 8) {
                GeometryReader { proxy in
                    let width = proxy.size.width
                    ZStack(alignment: .leading) {
                        Capsule().fill(.white.opacity(0.18))
                        Capsule().fill(.white).frame(width: width * fraction)
                        Circle().fill(.white).frame(width: 13, height: 13)
                            .scaleEffect(isHovered || dragFraction != nil ? 1 : 0)
                            .offset(x: width * fraction - 6.5)
                            .animation(.easeOut(duration: 0.15), value: isHovered)
                    }
                    .frame(height: 6)
                    .frame(maxHeight: .infinity)
                    .contentShape(Rectangle())
                    .gesture(DragGesture(minimumDistance: 0)
                        .onChanged { dragFraction = min(1, max(0, $0.location.x / max(1, width))) }
                        .onEnded { value in
                            dragFraction = nil
                            player.seek(to: SeekBarMath.seconds(forFraction: min(1, max(0, value.location.x / max(1, width))), duration: timing.duration))
                        })
                }
                .frame(height: 16)
                .onHover { isHovered = $0 }
                .accessibilityElement()
                .accessibilityLabel("再生位置")
                .accessibilityValue("\(TimeFormat.string(shown)) / \(TimeFormat.string(timing.duration))")
                .accessibilityAdjustableAction { direction in
                    player.seek(to: SeekBarMath.stepped(from: timing.position, by: direction == .increment ? 1 : -1, duration: timing.duration))
                }
                HStack {
                    Text(TimeFormat.string(shown))
                    Spacer()
                    Text(TimeFormat.string(timing.duration))
                }
                .font(.system(size: 13.12).monospacedDigit())
                .foregroundStyle(Theme.textSecondaryRaised)
            }
        }
    }
}

/// `.fs-controls`: shuffle, previous, the 64px play button, next, loop; gap 24.
private struct FullscreenControls: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let player = model.player
        HStack(spacing: 24) {
            modeButton(isOn: player.isShuffled, badge: nil, label: player.isShuffled ? "シャッフル: オン" : "シャッフル: オフ") {
                StrokeIconView(shape: ShuffleShape(), size: 26)
            } action: { player.setShuffle(!player.isShuffled) }
            FullscreenIconButton(label: "前の曲") { player.previous() } content: { WebIconView(icon: .skipBack, size: 26) }
            Button { player.requestPlayPause() } label: {
                PlayPauseShape(progress: player.isPlaying ? 1 : 0)
                    .fill(Color(hex: 0x111111))
                    .frame(width: 30, height: 30)
                    .frame(width: 64, height: 64)
                    .background(Circle().fill(.white.opacity(0.95)))
                    .animation(.timingCurve(0.4, 0, 0.2, 1, duration: 0.25), value: player.isPlaying)
                    .contentShape(Circle())
            }
            .buttonStyle(.plain)
            .help(player.isPlaying ? "一時停止" : "再生")
            .accessibilityLabel(player.isPlaying ? "一時停止" : "再生")
            FullscreenIconButton(label: "次の曲") { player.next() } content: { WebIconView(icon: .skipNext, size: 26) }
            Menu {
                ForEach(QueueLoopMode.allCases, id: \.self) { mode in
                    Button(loopLabel(mode)) { player.setRepeat(mode) }
                }
            } label: {
                StrokeIconView(shape: LoopShape(), size: 26)
                    .overlay(alignment: .bottom) {
                        if player.loopMode == .one {
                            Text("1").font(.system(size: 10, weight: .bold)).foregroundStyle(Theme.highlightPink).offset(y: 18)
                        } else if player.loopMode != .off {
                            Circle().fill(Theme.highlightPink).frame(width: 5, height: 5).offset(y: 14)
                        }
                    }
            }
            .menuStyle(.button)
            .buttonStyle(.plain)
            .menuIndicator(.hidden)
            .foregroundStyle(player.loopMode != .off ? Theme.highlightPink : .white)
            .fixedSize()
            .help(loopLabel(player.loopMode))
            .accessibilityLabel(loopLabel(player.loopMode))
        }
    }

    private func modeButton<Icon: View>(isOn: Bool, badge: String?, label: String, @ViewBuilder icon: @escaping () -> Icon, action: @escaping () -> Void) -> some View {
        FullscreenIconButton(label: label, tint: isOn ? Theme.highlightPink : .white, isOn: isOn, action: action) {
            icon().overlay(alignment: .bottom) {
                if isOn {
                    if let badge {
                        Text(badge).font(.system(size: 10, weight: .bold)).foregroundStyle(Theme.highlightPink).offset(y: 18)
                    } else {
                        Circle().fill(Theme.highlightPink).frame(width: 5, height: 5).offset(y: 14)
                    }
                }
            }
        }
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

/// `.fs-btn`: white at 65% opacity, 100% and 1.1x on hover.
private struct FullscreenIconButton<Content: View>: View {
    let label: String
    var tint: Color = .white
    var isOn = false
    let action: () -> Void
    @ViewBuilder let content: () -> Content
    @State private var isHovered = false

    var body: some View {
        Button(action: action) {
            content()
                .foregroundStyle(tint)
                .opacity(isHovered || isOn ? 1 : 0.65)
                .scaleEffect(isHovered ? 1.1 : 1)
                .animation(.easeOut(duration: 0.18), value: isHovered)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
        .help(label)
        .accessibilityLabel(label)
    }
}

// MARK: - Right column

private struct FullscreenRight: View {
    let metrics: FullscreenMetrics
    @Environment(AppModel.self) private var model

    var body: some View {
        let store = model.fullscreen
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 28) {
                tab("歌詞", .lyrics)
                tab("キュー", .queue)
            }
            .padding(.bottom, 28)
            Group {
                switch store.tab {
                case .lyrics: FullscreenLyrics().mask(fade(0.70))
                case .queue: FullscreenQueue().mask(fade(0.92))
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .padding(.horizontal, metrics.rightHorizontalPadding)
        .padding(.vertical, metrics.rightVerticalPadding)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    /// `.fs-tab-label`: 1.6rem bold, 40% white; the active one is white with a 3px underline.
    private func tab(_ title: String, _ value: FullscreenStore.Tab) -> some View {
        let selected = model.fullscreen.tab == value
        return Button { model.fullscreen.tab = value } label: {
            Text(title)
                .font(.system(size: 25.6, weight: .bold))
                .foregroundStyle(selected ? Theme.textPrimary : Theme.textSecondaryRaised)
                .padding(.bottom, 10)
                .overlay(alignment: .bottom) { Rectangle().fill(selected ? Color.white : .clear).frame(height: 3) }
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private func fade(_ end: Double) -> some View {
        LinearGradient(stops: [.init(color: .clear, location: 0), .init(color: .black, location: 0.08),
                               .init(color: .black, location: end), .init(color: .clear, location: 1)],
                       startPoint: .top, endPoint: .bottom)
    }
}

private struct FullscreenLyrics: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let store = model.lyrics
        Group {
            if store.phase != .loaded {
                Color.clear
            } else {
                switch store.document {
                case .none:
                    Text(LyricsGuidance.noSong)
                        .font(.system(size: 16)).foregroundStyle(Theme.textMutedRaised)
                        .padding(.top, 20)
                        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                case .synced(let lines):
                    SyncedLyricsView(lines: lines, style: .fullscreen).id(store.revision)
                case .plain(let lines):
                    FullscreenPlainLyrics(lines: lines)
                }
            }
        }
        .contentShape(Rectangle())
        .contextMenu { LyricsContextMenu() }
    }
}

/// `.fs-lyrics-inner.fs-txt`: 1.85rem bold, 55% white, line-height 1.65, the translation at 0.7em.
private struct FullscreenPlainLyrics: View {
    let lines: [TranslatedPlainLine]

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                    VStack(alignment: .leading, spacing: 4) {
                        Text(line.text).font(.system(size: 29.6, weight: .bold)).foregroundStyle(Theme.textSecondaryRaised)
                        if let translation = line.translation {
                            Text(translation).font(.system(size: 29.6 * 0.7, weight: .bold)).foregroundStyle(Theme.textSecondaryRaised)
                        }
                    }
                    .lineSpacing(29.6 * 0.45)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
        }
        .scrollIndicators(.hidden)
    }
}

/// `.fs-queue-item`: title 16px and artist 13px, 50% opacity (100% for the playing row, 85% and a faint
/// background on hover).
private struct FullscreenQueue: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let rows = model.player.rows
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(rows) { row in
                        FullscreenQueueRow(row: row) { model.player.jump(to: row.index) }.id(row.id)
                    }
                }
                .padding(.vertical, 8)
            }
            .scrollIndicators(.hidden)
            .onAppear { scroll(proxy) }
            .onChange(of: model.player.queue?.index) { scroll(proxy) }
        }
    }

    private func scroll(_ proxy: ScrollViewProxy) {
        guard let index = model.player.queue?.index, index >= 0 else { return }
        proxy.scrollTo(index, anchor: .center)
    }
}

private struct FullscreenQueueRow: View {
    let row: QueueRow
    let action: () -> Void
    @State private var isHovered = false

    var body: some View {
        Button(action: action) {
            VStack(alignment: .leading, spacing: 2) {
                Text(row.item.title.nonEmpty ?? "不明なタイトル")
                    .font(.system(size: 16, weight: row.isCurrent ? .bold : .medium))
                    .foregroundStyle(row.isCurrent ? Theme.textPrimary : Theme.textSecondaryRaised)
                    .lineLimit(1).truncationMode(.tail)
                Text(row.item.artist)
                    .font(.system(size: 13.12))
                    .foregroundStyle(Theme.textSecondaryRaised)
                    .lineLimit(1).truncationMode(.tail)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 4).padding(.vertical, 10)
            .background(RoundedRectangle(cornerRadius: 8).fill(isHovered ? Color.white.opacity(0.07) : .clear))
            .opacity(row.isCurrent ? 1 : (isHovered ? 0.85 : 0.5))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
        .accessibilityLabel("\(row.item.title)、\(row.item.artist)")
        .accessibilityValue(row.isCurrent ? "再生中" : "")
    }
}

/// The artwork context menu of the web UI's now-playing artwork. `showsSidecar` (the right pane) adds the
/// 「サイドカーに表示」 submenu of the paired devices; the fullscreen view offers only the local toggle.
struct ArtworkMenu: View {
    var showsSidecar = false
    @Environment(AppModel.self) private var model

    var body: some View {
        if model.player.currentItem != nil {
            if showsSidecar {
                let items = model.sidecar.items
                ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                    if let submenu = item.submenu {
                        Menu(item.label) {
                            ForEach(Array(submenu.enumerated()), id: \.offset) { _, entry in
                                Toggle(entry.label, isOn: Binding(get: { entry.checked }, set: { _ in perform(entry.action) }))
                                    .disabled(!entry.enabled)
                            }
                        }
                    } else {
                        Button(item.label) { perform(item.action) }
                    }
                }
            } else {
                Button(model.fullscreen.isOpen ? "フルスクリーンを閉じる" : "このMacでフルスクリーン") {
                    if model.fullscreen.isOpen { model.fullscreen.close() } else { model.fullscreen.open() }
                }
            }
        }
    }

    private func perform(_ action: SidecarAction?) {
        switch action {
        case .openFullscreen?: model.fullscreen.open()
        case .setTarget(let deviceID)?: Task { await model.sidecar.setTarget(deviceID) }
        case nil: break
        }
    }
}

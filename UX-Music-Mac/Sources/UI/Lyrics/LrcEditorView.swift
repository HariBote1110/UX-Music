import SwiftUI

/// The synced-lyrics editor (`#lrc-editor-view`, lrc-editor.css): a header with the actions, the player
/// controls, the timeline panel, the line list and, when no lyrics exist, a paste area. It replaces the page
/// while it is open. Every rule lives in `LrcEditorModel` / `LrcTimeline`; this view only draws them.
struct LrcEditorView: View {
    let editor: LrcEditorStore

    var body: some View {
        ZStack {
            VStack(alignment: .leading, spacing: 0) {
                EditorHeader(editor: editor)
                EditorControls(editor: editor)
                TimelinePanel(editor: editor)
                EditorLineList(editor: editor)
                if editor.showsTextInput { EditorTextInput(editor: editor) }
            }
            // `#lrc-editor-view { padding: 20px 20px calc(20px + var(--footer-height)) }`
            .padding(EdgeInsets(top: 20, leading: 20, bottom: 20 + Theme.Metrics.footerHeight, trailing: 20))
            if editor.isHelpVisible { EditorHelpPopup(editor: editor) }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Theme.bgDark)
        .foregroundStyle(Theme.textPrimary)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("同期歌詞エディタ")
        .task { await editor.load() }
    }
}

// MARK: - Buttons

/// `.header-button` (views.css): `#333` pill, bold 14px white; the blue and gradient variants of the editor.
private struct EditorButtonStyle: ButtonStyle {
    enum Kind { case plain, primary, blue }
    let kind: Kind

    func makeBody(configuration: Configuration) -> some View {
        EditorButtonBody(configuration: configuration, kind: kind)
    }

    private struct EditorButtonBody: View {
        let configuration: ButtonStyleConfiguration
        let kind: Kind
        @State private var isHovered = false
        @Environment(\.isEnabled) private var isEnabled

        var body: some View {
            configuration.label
                .font(.system(size: 14, weight: .bold))
                .foregroundStyle(Theme.textPrimary)
                .padding(.horizontal, 16).padding(.vertical, 8)
                .background { background }
                .contentShape(Capsule())
                .opacity(isEnabled ? (configuration.isPressed ? 0.8 : 1) : 0.5)
                .onHover { isHovered = $0 }
        }

        @ViewBuilder private var background: some View {
            switch kind {
            case .plain: Capsule().fill(Color.clear).readableGlass(in: Capsule(), fallback: Color(hex: isHovered ? 0x444444 : 0x333333))
            case .primary: Capsule().fill(Theme.accentGradient).opacity(isHovered ? 0.92 : 1)
            case .blue: Capsule().fill(Theme.highlightBlue).opacity(isHovered ? 0.9 : 1)
            }
        }
    }
}

// MARK: - Header

private struct EditorHeader: View {
    let editor: LrcEditorStore

    var body: some View {
        // The web's flex-wrap: the buttons sit beside the title when they fit, else on a row below.
        ViewThatFits(in: .horizontal) {
            HStack(alignment: .center, spacing: 12) {
                titleBlock
                Spacer(minLength: 0)
                buttons
            }
            VStack(alignment: .leading, spacing: 10) {
                titleBlock
                WrapLayout(spacing: 8, rowSpacing: 8, alignment: .trailing) { buttonItems }.frame(maxWidth: .infinity, alignment: .trailing)
            }
        }
        .padding(.bottom, 15)
    }

    private var titleBlock: some View {
        HStack(spacing: 15) {
            ArtworkView(artworkId: editor.song.artworkId, pointSize: 60, shape: .rounded(4))
                .frame(width: 60, height: 60)
            VStack(alignment: .leading, spacing: 5) {
                Text(editor.song.title.nonEmpty ?? "曲タイトル")
                    .font(.system(size: 24, weight: .bold))
                    .lineLimit(1).truncationMode(.tail)
                    .accessibilityAddTraits(.isHeader)
                Text(editor.song.artist)
                    .font(.system(size: 16))
                    .foregroundStyle(Theme.textSecondary)
                    .lineLimit(1).truncationMode(.tail)
            }
        }
    }

    private var buttons: some View {
        HStack(spacing: 8) { buttonItems }.fixedSize()
    }

    @ViewBuilder private var buttonItems: some View {
        Group {
            Button("元に戻す") { editor.undo() }
                .buttonStyle(EditorButtonStyle(kind: .plain))
                .disabled(!editor.model.canUndo)
            Button("間奏挿入 ( I )") { editor.insertInterlude() }
                .buttonStyle(EditorButtonStyle(kind: .plain))
            Button("？ ヘルプ") { editor.isHelpVisible = true }
                .buttonStyle(EditorButtonStyle(kind: .plain))
            Button("編集を終了") { editor.exit() }
                .buttonStyle(EditorButtonStyle(kind: .plain))
            Button(editor.isSaving ? "保存中..." : "LRCを保存") { editor.requestSave() }
                .buttonStyle(EditorButtonStyle(kind: .primary))
                .disabled(editor.isSaving)
        }
    }
}

// MARK: - Controls

/// `.lrc-editor-controls`: play / pause, the time, the seek bar and 「選択行を現在位置へ ( T )」, redrawn
/// at 4 Hz while playing.
private struct EditorControls: View {
    let editor: LrcEditorStore
    @Environment(AppModel.self) private var model
    @State private var scheduleAnchor = Date()
    @State private var dragFraction: Double?

    var body: some View {
        let player = model.player
        let _ = (player.generation, player.timelineRevision, player.seekRevision)
        HStack(spacing: 15) {
            Button { editor.togglePlayPause() } label: {
                PlayPauseShape(progress: player.isPlaying ? 1 : 0)
                    .fill(Theme.bgDark)
                    .frame(width: 20, height: 20)
                    .frame(width: 36, height: 36)
                    .background(Circle().fill(Theme.textPrimary))
                    .animation(.timingCurve(0.4, 0, 0.2, 1, duration: 0.25), value: player.isPlaying)
                    .contentShape(Circle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(player.isPlaying ? "一時停止" : "再生")

            TimelineView(PlaybackTickSchedule(anchor: scheduleAnchor, isActive: player.isPlaying && dragFraction == nil)) { _ in
                let timing = player.timing()
                let shown = dragFraction.map { SeekBarMath.seconds(forFraction: $0, duration: timing.duration) } ?? timing.position
                HStack(spacing: 15) {
                    Text(LrcTimeline.timeLabel(shown)).frame(minWidth: 40)
                    WebSlider(fraction: SeekBarMath.fraction(position: shown, duration: timing.duration),
                              isEnabled: timing.duration > 0,
                              onDrag: { dragFraction = $0 },
                              onCommit: { fraction in
                                  dragFraction = nil
                                  editor.seek(to: SeekBarMath.seconds(forFraction: fraction, duration: timing.duration))
                              })
                        .frame(minWidth: 60)
                        .accessibilityLabel("再生位置")
                        .accessibilityValue("\(LrcTimeline.timeLabel(shown)) / \(LrcTimeline.timeLabel(timing.duration))")
                    Text(LrcTimeline.timeLabel(timing.duration)).frame(minWidth: 40)
                }
                .font(.system(size: 14.4).monospacedDigit())
                .foregroundStyle(Theme.textMutedRaised)
            }

            Button("選択行を現在位置へ ( T )") { editor.addTimestamp() }
                .buttonStyle(EditorButtonStyle(kind: .blue))
                .fixedSize()
        }
        .padding(10)
        .background(RoundedRectangle(cornerRadius: 6).fill(Theme.bgMedium))
        .padding(.bottom, 15)
    }
}

// MARK: - Timeline

private let trackSpace = "lrc-timeline-track"

/// `.lrc-editor-timeline-panel`: the title, the zoom, the scrolling ruler and track, the unassigned lines.
private struct TimelinePanel: View {
    let editor: LrcEditorStore

    var body: some View {
        @Bindable var editor = editor
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("タイムライン編集").font(.system(size: 15, weight: .bold))
                    Text("中央ドラッグで移動、左右端ドラッグで長さを調整できます。")
                        .font(.system(size: 12)).foregroundStyle(Theme.textSecondaryRaised)
                        .lineLimit(2)
                }
                Spacer(minLength: 0)
                HStack(spacing: 8) {
                    Text("倍率").font(.system(size: 12)).foregroundStyle(Theme.textSecondary).fixedSize()
                    Slider(value: $editor.zoom, in: LrcTimeline.zoomRange, step: 0.5)
                        .controlSize(.small)
                        .frame(width: 120)
                        .accessibilityLabel("倍率")
                    Text(LrcTimeline.zoomLabel(editor.zoom))
                        .font(.system(size: 12).monospacedDigit())
                        .frame(minWidth: 38, alignment: .trailing)
                }
                .padding(.horizontal, 8).padding(.vertical, 4)
                .fixedSize()
                .background(Capsule().fill(Color(red: 14 / 255, green: 17 / 255, blue: 28 / 255, opacity: 0.55)))
                .overlay(Capsule().strokeBorder(Color(red: 126 / 255, green: 135 / 255, blue: 156 / 255, opacity: 0.5), lineWidth: 1))
            }
            TimelineScroll(editor: editor).frame(height: 24 + 86 + 14)
            UnassignedLines(editor: editor)
        }
        .padding(12)
        .background(RoundedRectangle(cornerRadius: 8).fill(LinearGradient(
            colors: [Color(red: 38 / 255, green: 42 / 255, blue: 56 / 255, opacity: 0.95), Color(red: 24 / 255, green: 27 / 255, blue: 38 / 255, opacity: 0.95)],
            startPoint: .top, endPoint: .bottom)))
        .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Theme.bgLight, lineWidth: 1))
        .padding(.bottom, 12)
    }
}

private struct TimelineScroll: View {
    let editor: LrcEditorStore

    var body: some View {
        GeometryReader { proxy in
            let duration = editor.timelineDuration
            let width = LrcTimeline.renderWidth(duration: duration, zoom: editor.zoom, viewportWidth: proxy.size.width)
            ScrollViewReader { reader in
                ScrollView(.horizontal) {
                    VStack(spacing: 0) {
                        TimelineRuler(duration: duration, zoom: editor.zoom, width: width)
                        TimelineTrack(editor: editor, duration: duration, width: width)
                    }
                    .frame(width: width)
                }
                .onChange(of: editor.scrollRequest) { _, request in
                    guard let request, request.scrollsTimeline,
                          LrcTimeline.clips(lines: editor.model.lines, duration: duration).contains(where: { $0.index == request.index }) else { return }
                    withAnimation(.easeInOut(duration: 0.25)) { reader.scrollTo("clip-\(request.index)", anchor: .center) }
                }
            }
        }
    }
}

/// `.timeline-ruler`: a tick and a `m:ss` label every step.
private struct TimelineRuler: View {
    let duration: Double
    let zoom: Double
    let width: CGFloat

    var body: some View {
        ZStack(alignment: .topLeading) {
            ForEach(LrcTimeline.ticks(duration: duration, zoom: zoom), id: \.seconds) { tick in
                Rectangle()
                    .fill(Color(red: 141 / 255, green: 152 / 255, blue: 180 / 255, opacity: 0.45))
                    .frame(width: 1)
                    .overlay(alignment: .topLeading) {
                        Text(LrcTimeline.timeLabel(tick.seconds))
                            .font(.system(size: 11)).foregroundStyle(Theme.textMutedRaised)
                            .fixedSize().offset(x: 4, y: -2)
                    }
                    .offset(x: tick.fraction * width)
            }
        }
        .frame(width: width, height: 24, alignment: .topLeading)
        .overlay(alignment: .bottom) { Color(red: 141 / 255, green: 152 / 255, blue: 180 / 255, opacity: 0.35).frame(height: 1) }
    }
}

/// `.timeline-track`: 86px high, the grid, the clips and the red playhead. A click on an empty place seeks.
private struct TimelineTrack: View {
    let editor: LrcEditorStore
    let duration: Double
    let width: CGFloat

    var body: some View {
        let lines = editor.model.lines
        ZStack(alignment: .topLeading) {
            Canvas { context, size in
                var x: CGFloat = 0
                while x < size.width {
                    context.fill(Path(CGRect(x: x, y: 0, width: 1, height: size.height)), with: .color(Color(red: 98 / 255, green: 112 / 255, blue: 145 / 255, opacity: 0.15)))
                    x += 40
                }
            }
            .allowsHitTesting(false)
            ForEach(LrcTimeline.clips(lines: lines, duration: duration), id: \.index) { clip in
                HStack(spacing: 0) {
                    Color.clear.frame(width: clip.leftPercent / 100 * width, height: 1)
                    TimelineClipView(editor: editor, clip: clip, line: lines[clip.index], trackWidth: width)
                        .id("clip-\(clip.index)")
                    Spacer(minLength: 0)
                }
                .frame(width: width, alignment: .leading)
                .padding(.top, 16)
            }
            TimelinePlayhead(editor: editor, duration: duration, width: width).allowsHitTesting(false)
        }
        .frame(width: width, height: 86, alignment: .topLeading)
        .background(Color(red: 10 / 255, green: 12 / 255, blue: 18 / 255, opacity: 0.75))
        .clipShape(RoundedRectangle(cornerRadius: 8))
        .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Theme.bgLight, lineWidth: 1))
        .coordinateSpace(name: trackSpace)
        .contentShape(Rectangle())
        .onTapGesture(count: 1, coordinateSpace: .local) { location in
            editor.seek(to: LrcTimeline.clamp(location.x / max(1, width), 0, 1) * duration)
        }
    }
}

/// One clip: a blue (gold when selected) block from its timestamp to the next one, with a handle at each end.
private struct TimelineClipView: View {
    let editor: LrcEditorStore
    let clip: LrcTimeline.Clip
    let line: LrcEditorLine
    let trackWidth: CGFloat

    var body: some View {
        let isActive = editor.model.activeIndex == clip.index
        let isDragging = editor.activeDrag?.drag.index == clip.index
        let text = line.text.isEmpty ? "(空白)" : line.text
        ZStack {
            VStack(alignment: .leading, spacing: 4) {
                Text(LrcEditorModel.formatLrcTime(clip.start)).font(.system(size: 11)).opacity(0.88).lineLimit(1)
                Text("\(clip.index + 1). \(text)").font(.system(size: 12)).lineLimit(1).truncationMode(.tail)
            }
            .padding(.horizontal, 14).padding(.vertical, 6)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
            .allowsHitTesting(false)
            HStack(spacing: 0) {
                handle(.resizeStart, enabled: true).overlay(alignment: .trailing) { Color.white.opacity(0.35).frame(width: 1) }
                Color.clear.contentShape(Rectangle()).gesture(dragGesture(.move))
                handle(.resizeEnd, enabled: clip.hasNext).overlay(alignment: .leading) { Color.white.opacity(0.35).frame(width: 1) }
            }
        }
        .foregroundStyle(Color(red: 243 / 255, green: 247 / 255, blue: 1))
        .frame(width: max(1, clip.widthPercent / 100 * trackWidth), height: 52)
        .background(LinearGradient(colors: isActive
            ? [Color(red: 176 / 255, green: 127 / 255, blue: 41 / 255, opacity: 0.88), Color(red: 128 / 255, green: 87 / 255, blue: 24 / 255, opacity: 0.88)]
            : [Color(red: 63 / 255, green: 107 / 255, blue: 205 / 255, opacity: 0.75), Color(red: 33 / 255, green: 80 / 255, blue: 170 / 255, opacity: 0.78)],
            startPoint: .leading, endPoint: .trailing))
        .clipShape(RoundedRectangle(cornerRadius: 6))
        .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(isActive ? Color(red: 1, green: 213 / 255, blue: 98 / 255, opacity: 0.95) : Color(red: 103 / 255, green: 148 / 255, blue: 1, opacity: 0.45), lineWidth: 1))
        .brightness(isDragging ? 0.08 : 0)
        .help("\(LrcEditorModel.formatLrcTime(clip.start)) \(text)")
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(clip.index + 1). \(text)、\(LrcEditorModel.formatLrcTime(clip.start))")
        .accessibilityAddTraits(isActive ? [.isButton, .isSelected] : .isButton)
        .accessibilityAction { editor.select(clip.index) }
    }

    private func handle(_ mode: LrcTimeline.DragMode, enabled: Bool) -> some View {
        Rectangle()
            .fill(LinearGradient(colors: [Color.white.opacity(0.35), Color.white.opacity(0.02)], startPoint: .top, endPoint: .bottom))
            .opacity(enabled ? 0.75 : 0.2)
            .frame(width: 10)
            .contentShape(Rectangle())
            .gesture(enabled ? dragGesture(mode) : nil)
            .help(mode == .resizeStart ? "開始位置を調整" : (enabled ? "終了位置を調整" : "末尾クリップは右端調整できません"))
    }

    private func dragGesture(_ mode: LrcTimeline.DragMode) -> some Gesture {
        DragGesture(minimumDistance: 0, coordinateSpace: .named(trackSpace))
            .onChanged { value in
                if editor.activeDrag == nil { editor.beginDrag(index: clip.index, mode: mode) }
                guard let drag = editor.activeDrag else { return }
                editor.updateDrag(deltaSeconds: Double(value.translation.width / max(1, trackWidth)) * drag.drag.duration)
            }
            .onEnded { _ in editor.endDrag() }
    }
}

/// `.timeline-playhead`: 2px red line at the playback position, redrawn at 4 Hz while playing.
private struct TimelinePlayhead: View {
    let editor: LrcEditorStore
    let duration: Double
    let width: CGFloat
    @Environment(AppModel.self) private var model
    @State private var scheduleAnchor = Date()

    var body: some View {
        let player = model.player
        let _ = (player.generation, player.timelineRevision, player.seekRevision)
        TimelineView(PlaybackTickSchedule(anchor: scheduleAnchor, isActive: player.isPlaying)) { _ in
            let fraction = LrcTimeline.playheadFraction(time: player.timing().position, duration: duration)
            Rectangle()
                .fill(Color(hex: 0xFF4F6D))
                .frame(width: 2, height: 86)
                .shadow(color: Color(hex: 0xFF4F6D, opacity: 0.45), radius: 5)
                .offset(x: fraction * width - 1)
                .frame(width: width, height: 86, alignment: .topLeading)
        }
    }
}

/// `.timeline-unassigned`: chips for the lines that have no timestamp yet.
private struct UnassignedLines: View {
    let editor: LrcEditorStore

    var body: some View {
        let items = LrcTimeline.unassigned(lines: editor.model.lines)
        WrapLayout(spacing: 6, rowSpacing: 6) {
            if items.isEmpty {
                Text("未配置の歌詞行はありません。").font(.system(size: 12)).foregroundStyle(Theme.textMutedRaised)
            }
            ForEach(items, id: \.index) { item in
                UnassignedChip(label: item.label, isActive: editor.model.activeIndex == item.index) { editor.select(item.index) }
            }
        }
        .frame(maxWidth: .infinity, minHeight: 14, alignment: .leading)
        .padding(8)
        .frame(minHeight: 30)
        .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Color(red: 126 / 255, green: 135 / 255, blue: 156 / 255, opacity: 0.55), style: StrokeStyle(lineWidth: 1, dash: [4, 3])))
    }
}

private struct UnassignedChip: View {
    let label: String
    let isActive: Bool
    let action: () -> Void
    @State private var isHovered = false

    var body: some View {
        Button(action: action) {
            Text(label)
                .font(.system(size: 12))
                .foregroundStyle(isActive ? Color(hex: 0xFFE7B6) : (isHovered ? Theme.textPrimary : Theme.textSecondaryRaised))
                .lineLimit(1).truncationMode(.tail)
                .padding(.horizontal, 10).padding(.vertical, 4)
                .background(Capsule().fill(isHovered ? Color(red: 79 / 255, green: 86 / 255, blue: 109 / 255, opacity: 0.55) : Color(red: 58 / 255, green: 63 / 255, blue: 80 / 255, opacity: 0.45)))
                .overlay(Capsule().strokeBorder(isActive ? Color(red: 1, green: 213 / 255, blue: 98 / 255, opacity: 0.95) : Color(red: 126 / 255, green: 135 / 255, blue: 156 / 255, opacity: 0.45), lineWidth: 1))
                .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
        .help(label)
    }
}

// MARK: - Line list

/// `#lrc-editor-lyrics-area`: one row per line with its timestamp; the selected row is highlighted.
private struct EditorLineList: View {
    let editor: LrcEditorStore

    var body: some View {
        let lines = editor.model.lines
        Group {
            if lines.isEmpty {
                Text(placeholder)
                    .foregroundStyle(Theme.textMuted)
                    .padding(.horizontal, 8).padding(.vertical, 4)
                    .frame(maxWidth: .infinity, alignment: .top)
                    .padding(15)
                    .frame(maxHeight: .infinity, alignment: .top)
            } else {
                ScrollViewReader { reader in
                    ScrollView {
                        LazyVStack(spacing: 0) {
                            ForEach(lines.indices, id: \.self) { index in
                                EditorLineRow(index: index, line: lines[index], isActive: editor.model.activeIndex == index) { editor.select(index) }
                                    .id(index)
                            }
                        }
                        .padding(15)
                    }
                    .onChange(of: editor.scrollRequest) { _, request in
                        guard let request else { return }
                        withAnimation(.easeOut(duration: 0.2)) { reader.scrollTo(request.index) }
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(RoundedRectangle(cornerRadius: 6).fill(Theme.bgDark))
        .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Theme.bgLight, lineWidth: 1))
    }

    private var placeholder: String {
        switch editor.placeholder {
        case .notFound: "歌詞テキストが見つかりません。下に貼り付けて読み込んでください。"
        case .loadError: "歌詞の読み込みエラー"
        case .empty: "歌詞が空です。"
        case .none: editor.isLoaded ? "歌詞がありません。" : "ここに歌詞テキストを読み込むか、ペーストしてください..."
        }
    }
}

private struct EditorLineRow: View {
    let index: Int
    let line: LrcEditorLine
    let isActive: Bool
    let action: () -> Void
    @State private var isHovered = false

    var body: some View {
        let isInterlude = LyricsTranslationMerger.isInterludeText(line.text)
        HStack(spacing: 15) {
            Text(line.text.trimmingCharacters(in: .whitespaces).isEmpty ? "\u{00A0}" : line.text)
                .font(.system(size: 16, weight: isActive ? .bold : .regular))
                .italic(isInterlude && !line.text.isEmpty)
                .foregroundStyle(isInterlude && !line.text.isEmpty ? Color(hex: 0xF0C45A) : Theme.textPrimary)
                .frame(maxWidth: .infinity, alignment: .leading)
            Text(line.timestamp.map(LrcEditorModel.formatLrcTime) ?? "--:--.--")
                .font(.system(size: 12.8).monospacedDigit())
                .foregroundStyle(isActive ? Theme.textPrimary : Theme.textMuted)
        }
        .padding(.horizontal, 8).padding(.vertical, 4)
        .frame(minHeight: 36.8)
        .background(RoundedRectangle(cornerRadius: 4).fill(isActive ? Color(red: 90 / 255, green: 130 / 255, blue: 1, opacity: 0.4) : (isHovered ? Theme.bgMedium : .clear)))
        .overlay { if isActive { RoundedRectangle(cornerRadius: 4).strokeBorder(Color(red: 135 / 255, green: 165 / 255, blue: 1, opacity: 0.6), lineWidth: 1) } }
        .contentShape(Rectangle())
        .onTapGesture(perform: action)
        .onHover { isHovered = $0 }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(isActive ? [.isButton, .isSelected] : .isButton)
    }
}

// MARK: - Paste area

/// `#lrc-editor-textarea` and 「テキストを読み込む」, shown when Go has no lyrics for the song.
private struct EditorTextInput: View {
    let editor: LrcEditorStore

    var body: some View {
        @Bindable var editor = editor
        VStack(alignment: .trailing, spacing: 10) {
            TextEditor(text: $editor.pastedText)
                .font(.system(size: 14))
                .scrollContentBackground(.hidden)
                .padding(10)
                .frame(height: 200)
                .background(RoundedRectangle(cornerRadius: 6).fill(Theme.bgDark))
                .overlay(alignment: .topLeading) {
                    if editor.pastedText.isEmpty {
                        Text("ここに歌詞を貼り付けてください...")
                            .font(.system(size: 14)).foregroundStyle(Theme.textMuted)
                            .padding(.horizontal, 15).padding(.vertical, 10)
                            .allowsHitTesting(false)
                    }
                }
                .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Theme.bgLight, lineWidth: 1))
                .accessibilityLabel("歌詞テキスト")
            Button("テキストを読み込む") { editor.loadPastedText() }
                .buttonStyle(EditorButtonStyle(kind: .plain))
        }
        .padding(.top, 15)
    }
}

// MARK: - Help

/// `#lrc-editor-help-popup`: the ten steps, centred over the editor; closed with 閉じる.
private struct EditorHelpPopup: View {
    let editor: LrcEditorStore
    @State private var closeHovered = false

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text("同期歌詞エディタの使い方")
                .font(.system(size: 16, weight: .bold))
                .foregroundStyle(Theme.textPrimary)
                .padding(.bottom, 12)
                .accessibilityAddTraits(.isHeader)
            VStack(alignment: .leading, spacing: 4) {
                ForEach(Array(Self.steps.enumerated()), id: \.offset) { index, step in
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text("\(index + 1).").frame(width: 20, alignment: .trailing)
                        Text(Self.attributed(step)).fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            .font(.system(size: 14))
            .lineSpacing(3)
            HStack {
                Spacer()
                Button { editor.isHelpVisible = false } label: {
                    Text("閉じる")
                        .font(.system(size: 13.33))
                        .foregroundStyle(closeHovered ? Theme.textPrimary : Theme.textSecondaryRaised)
                        .padding(.horizontal, 10).padding(.vertical, 5)
                        .background(RoundedRectangle(cornerRadius: 4).fill(closeHovered ? Theme.bgLight : .clear))
                        .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(Theme.bgLight, lineWidth: 1))
                        .contentShape(RoundedRectangle(cornerRadius: 4))
                }
                .buttonStyle(.plain)
                .onHover { closeHovered = $0 }
            }
            .padding(.top, 15)
        }
        .foregroundStyle(Theme.textSecondaryRaised)
        .padding(20)
        .frame(maxWidth: 500)
        .readableGlass(in: RoundedRectangle(cornerRadius: 8), fallback: Theme.bgMedium)
        .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Theme.bgLight, lineWidth: 1))
        .shadow(color: .black.opacity(0.5), radius: 15, y: 5)
        .padding(24)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("同期歌詞エディタの使い方")
    }

    /// `⟦…⟧` marks a `<kbd>`, `⟪…⟫` a `<code>`.
    static let steps = [
        "曲を再生し、歌詞行を選択した状態で「選択行を現在位置へ ( T )」または ⟦T⟧ キーを押します。",
        "タイムライン上に歌詞クリップが表示されます。中央ドラッグで移動、左右端ドラッグで伸縮できます。",
        "倍率スライダーでルーラーの表示倍率を切り替え、細かい位置合わせができます。",
        "タイムラインの空いている場所をクリックすると、その位置へシークできます。",
        "青表示の行で再度 ⟦T⟧ を押すと、次行へ自動で進めながら打鍵できます。",
        "必要に応じて ⟦↑⟧ / ⟦↓⟧ で選択行を移動できます。",
        "間奏を追加したい場合は「間奏挿入 ( I )」で ⟪[間奏]⟫ 行を追加します。",
        "未配置行がある場合は、下部の「未配置行」から選択して ⟦T⟧ で配置できます。",
        "既存のLRCを開いた場合も同じUIで再編集できます。",
        "完了後に「LRCを保存」で書き出します。"
    ]

    static func attributed(_ markup: String) -> AttributedString {
        var result = AttributedString()
        var rest = Substring(markup)
        while !rest.isEmpty {
            guard let open = rest.firstIndex(where: { $0 == "⟦" || $0 == "⟪" }) else {
                result += AttributedString(String(rest))
                break
            }
            result += AttributedString(String(rest[..<open]))
            let closing: Character = rest[open] == "⟦" ? "⟧" : "⟫"
            guard let close = rest[open...].firstIndex(of: closing) else { break }
            var run = AttributedString(String(rest[rest.index(after: open)..<close]))
            run.font = .system(size: 13, design: .monospaced)
            run.foregroundColor = Theme.textPrimary
            run.backgroundColor = Theme.bgDark
            result += AttributedString(" ") + run + AttributedString(" ")
            rest = rest[rest.index(after: close)...]
        }
        return result
    }
}

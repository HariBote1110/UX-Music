import Foundation
import Observation

/// The synced-lyrics editor of one song (`lrc-editor.ts`'s module state). The editing rules live in
/// `LrcEditorModel` / `LrcTimeline`; this class loads and saves through Go and gives the view its inputs.
@MainActor
@Observable
final class LrcEditorStore {
    /// What the line list shows instead of lines.
    enum Placeholder: Equatable { case none, notFound, loadError, empty }

    struct ActiveDrag: Equatable {
        var drag: LrcTimeline.Drag
        var moved = false
    }

    /// Asks the list and the timeline to bring a line into view (`scrollIntoView`).
    struct ScrollRequest: Equatable {
        let index: Int
        let id: Int
        var scrollsTimeline = true
    }

    let song: QueueItem
    private(set) var model = LrcEditorModel()
    private(set) var isLoaded = false
    private(set) var placeholder = Placeholder.none
    private(set) var isSaving = false
    private(set) var activeDrag: ActiveDrag?
    private(set) var scrollRequest: ScrollRequest?
    /// The paste area and its 「テキストを読み込む」 button, shown while no lyrics were found.
    var showsTextInput = false
    var pastedText = ""
    var isHelpVisible = false
    var zoom = LrcTimeline.zoomDefault

    /// Raised when a save finds the lyrics changed since the editor opened them: the user is offered a reload.
    private(set) var reloadOffered = false

    @ObservationIgnored private weak var app: AppModel?
    @ObservationIgnored private let backend: any LyricsBackend
    @ObservationIgnored private var scrollCounter = 0
    /// Bumped by every load; a load that finishes after a newer one started leaves the state alone.
    @ObservationIgnored private var loadGeneration = 0
    /// The revision the lyrics were read at. A save quotes it; without one there is nothing to save against.
    @ObservationIgnored private var revision: String?

    init(song: QueueItem, app: AppModel?, backend: any LyricsBackend = ContractLyricsBackend(transport: UXCore.shared.transport)) {
        self.song = song
        self.app = app
        self.backend = backend
    }

    // MARK: - Player

    var isPlaying: Bool { app?.player.isPlaying ?? false }
    func timing() -> (position: Double, duration: Double) { app?.player.timing() ?? (0, 0) }
    func togglePlayPause() { app?.player.requestPlayPause() }
    func seek(to seconds: Double) { app?.player.seek(to: seconds) }

    /// `getTimelineDuration` with the live track length.
    var timelineDuration: Double { model.timelineDuration(playerDuration: timing().duration) }

    // MARK: - Loading

    /// `renderLrcEditor`: the lyrics Go has for the song, or an empty editor with the paste area.
    func load() async {
        loadGeneration += 1
        let mine = loadGeneration
        reloadOffered = false
        do {
            let lyrics = try await backend.lyrics(trackID: song.id)
            guard mine == loadGeneration else { return }
            revision = lyrics.revision
            if lyrics.found, lyrics.type == "lrc" || lyrics.type == "txt", let content = lyrics.content {
                model.load(content: content, source: lyrics.type == "lrc" ? .lrc : .txt)
                placeholder = model.lines.isEmpty ? .empty : .none
                showsTextInput = false
            } else {
                // Nothing was found: the previous document's lines must not stay editable (or saveable)
                // under this outcome, so the model starts over.
                model = LrcEditorModel()
                placeholder = .notFound
                pastedText = ""
                showsTextInput = true
                model.recordInitialHistory()
            }
        } catch {
            guard mine == loadGeneration else { return }
            app?.toasts.show("歌詞の読み込み中にエラーが発生しました。")
            model = LrcEditorModel()
            placeholder = .loadError
            model.recordInitialHistory()
        }
        isLoaded = true
        requestScroll(model.activeIndex, timeline: true)
    }

    /// 「テキストを読み込む」.
    func loadPastedText() {
        guard !isSaving else { return }
        switch model.loadFromText(pastedText) {
        case .empty:
            app?.toasts.show("テキストエリアに歌詞を入力または貼り付けてください。")
        case .loaded:
            showsTextInput = false
            placeholder = .none
            requestScroll(model.activeIndex, timeline: true)
        }
    }

    // MARK: - Editing

    func perform(_ shortcut: LrcEditorShortcut) {
        switch shortcut {
        case .timestamp: addTimestamp()
        case .interlude: insertInterlude()
        case .undo: undo()
        case .previousLine: moveActive(by: -1)
        case .nextLine: moveActive(by: 1)
        case .togglePlayback: togglePlayPause()
        }
    }

    /// 「選択行を現在位置へ ( T )」.
    func addTimestamp() {
        guard !isSaving else { return }
        let time = timing()
        let result = model.addTimestamp(at: time.position, playerDuration: time.duration)
        if result.noNextLine { app?.toasts.show("次にタイムスタンプを付ける行がありません。", duration: 2) }
        if let index = result.stampedIndex { requestScroll(index, timeline: true) }
    }

    func insertInterlude() {
        guard !isSaving else { return }
        model.insertInterlude()
        requestScroll(model.activeIndex, timeline: true)
    }

    func undo() {
        guard !isSaving else { return }
        model.undo()
        requestScroll(model.activeIndex, timeline: true)
    }

    func moveActive(by step: Int) {
        guard !isSaving else { return }
        model.moveActive(by: step)
        requestScroll(model.activeIndex, timeline: true)
    }

    /// A click on a line, a clip or an unassigned chip.
    func select(_ index: Int, scrollsTimeline: Bool = true) {
        model.setActive(index, manual: true)
        requestScroll(index, timeline: scrollsTimeline)
    }

    private func requestScroll(_ index: Int, timeline: Bool) {
        guard index >= 0 else { return }
        scrollCounter += 1
        scrollRequest = ScrollRequest(index: index, id: scrollCounter, scrollsTimeline: timeline)
    }

    // MARK: - Timeline drag

    /// The mouse went down on a clip or one of its handles (the line is selected without scrolling).
    func beginDrag(index: Int, mode: LrcTimeline.DragMode) {
        guard activeDrag == nil, !isSaving else { return }
        model.setActive(index, manual: true)
        if let drag = LrcTimeline.beginDrag(model: model, index: index, mode: mode, duration: timelineDuration) {
            activeDrag = ActiveDrag(drag: drag)
        }
    }

    /// The pointer moved by `deltaSeconds` since the mouse went down.
    func updateDrag(deltaSeconds: Double) {
        guard var current = activeDrag, !isSaving else { return }
        let updates = LrcTimeline.updates(for: current.drag, deltaSeconds: deltaSeconds, model: model)
        guard !updates.isEmpty else { return }
        model.applyTimelineUpdates(updates, recordsHistory: !current.moved)
        current.moved = true
        activeDrag = current
    }

    /// Returns whether the clip was moved (a plain click selects it and brings it into view).
    @discardableResult
    func endDrag() -> Bool {
        let moved = activeDrag?.moved ?? false
        let index = activeDrag?.drag.index
        activeDrag = nil
        if !moved, let index { select(index) }
        return moved
    }

    // MARK: - Saving

    /// 「LRCを保存」: asks first when a line still has no timestamp.
    func requestSave() {
        guard !model.lines.isEmpty, !isSaving else { return }
        if model.hasIncompleteLines {
            app?.modals.present(InputModalRequest(
                title: "確認",
                message: "まだタイムスタンプが設定されていない行があります。このまま保存しますか？\n（タイムスタンプがない行はLRCファイルに含まれません）",
                requiresInput: false
            ) { [weak self] _ in self?.save() })
        } else {
            save()
        }
    }

    func save() {
        Task { await performSave() }
    }

    /// Sends the editor's text against the revision the editor opened. A revision conflict is not retried: the
    /// text could overwrite another edit, so the user is asked whether to reload instead. While the save is in
    /// flight the editing entry points refuse, so nothing edited after the text was taken is lost when the
    /// editor closes on success.
    func performSave() async {
        guard !isSaving else { return }
        guard let revision else {
            app?.toasts.show("歌詞が読み込まれていないため、保存できません。", duration: 4)
            return
        }
        isSaving = true
        defer { isSaving = false }
        do {
            _ = try await backend.save(LyricsSave(trackID: song.id, expectedRevision: revision, format: "lrc",
                                                  text: model.lrcContent(), translation: nil, translationFormat: nil))
            app?.toasts.show("同期歌詞を保存しました。", duration: 3)
            app?.lyrics.reload()
            app?.closeLrcEditor()
        } catch {
            if ContractError.failure(in: error)?.isRevisionConflict == true {
                reloadOffered = true
                app?.modals.present(InputModalRequest(
                    title: "確認",
                    message: "歌詞が別の場所で更新されました。編集中の内容は保存されていません。再読み込みしますか？",
                    requiresInput: false
                ) { [weak self] _ in self?.reloadAfterConflict() })
            } else {
                let detail = error.localizedDescription
                app?.toasts.show("エラー: \(detail.isEmpty ? "同期歌詞の保存に失敗しました。" : detail)", duration: 5)
            }
        }
    }

    /// The user accepted the reload offered after a conflict: the saved lyrics replace the editor's text.
    func reloadAfterConflict() {
        Task { await load() }
    }

    func exit() { app?.closeLrcEditor() }
}

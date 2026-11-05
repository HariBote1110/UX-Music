import AppKit
import Foundation
import Observation
import SwiftUI

enum SidebarSection: String, CaseIterable, Identifiable {
    case songs, albums, forYou, playlists, artists

    var id: String { rawValue }
    var title: String {
        switch self {
        case .songs: "曲"
        case .albums: "アルバム"
        case .forYou: "For You"
        case .playlists: "プレイリスト"
        case .artists: "アーティスト"
        }
    }
    var shortcut: Character {
        switch self {
        case .songs: "1"
        case .albums: "2"
        case .forYou: "3"
        case .playlists: "4"
        case .artists: "5"
        }
    }
}

enum Route: Hashable {
    case section(SidebarSection)
    case album(key: String)
    case artist(name: String)
    case playlist(name: String)
    /// A For You card's page.
    case situation(key: String)
    /// The MTP device's transfer page and storage browser (sidebar 「デバイス」).
    case mtpTransfer
    case mtpBrowser
    /// 音量をノーマライズ (opened from the library popup).
    case normalize
    /// CDからインポート (opened from the library popup).
    case cdRip

    /// The sidebar item highlighted while this route is shown; nil for the device pages (their link is in another section).
    var sidebarSection: SidebarSection? {
        switch self {
        case .section(let section): section
        case .album: .albums
        case .artist: .artists
        case .playlist: .playlists
        case .situation: .forYou
        case .mtpTransfer, .mtpBrowser, .normalize, .cdRip: nil
        }
    }

    var isDeviceView: Bool { self == .mtpTransfer || self == .mtpBrowser }
}

enum RightPaneTab: String, CaseIterable, Identifiable {
    case lyrics, queue, equaliser
    var id: String { rawValue }
    var title: String {
        switch self {
        case .lyrics: "歌詞"
        case .queue: "再生キュー"
        case .equaliser: "EQ"
        }
    }
}

@MainActor
@Observable
final class AppModel {
    let library = LibraryStore()
    let player = PlayerStore()
    let toasts = ToastCentre()
    let modals = ModalCentre()
    let shuffle = ShuffleStore()
    let settings = SettingsStore()
    let equaliser = EqualiserStore()
    let devices = DeviceStore()
    let situation = SituationStore()
    let lyrics = LyricsStore()
    let fullscreen = FullscreenStore()
    var scrollAnchors = ScrollAnchorStore()
    /// 連携: mobile pairing, UX Sync and the downloads of remote songs.
    let sync = SyncStore()
    /// The sidecar choices of the now-playing artwork's context menu.
    let sidecar = SidecarStore()
    /// The MTP device (Walkman, Android over USB): footer popup, transfer page and storage browser.
    let mtp = MTPStore()
    /// 音量をノーマライズ (the library popup's page).
    let normalize = NormalizeStore()
    /// CDからインポート. The store outlives the page: a rip goes on in the background.
    let cdRip = CDRipStore()
    private let discWatcher = OpticalDiscWatcher()
    /// The WKWebView that plays official YouTube embeds (Go owns the session rules).
    let embed = YouTubeEmbedSession()
    /// The synced-lyrics editor, shown in place of the page while it is open (`#lrc-editor-view`).
    var lrcEditor: LrcEditorStore?

    private(set) var route: Route = .section(.songs)
    private var backStack: [Route] = []
    var searchText = ""
    var rightPaneTab: RightPaneTab = .lyrics
    /// The "+ ライブラリを管理" popup of the sidebar (`#library-actions-popup`).
    var isLibraryPopupOpen = false
    /// Songs selected with ⌘-click in the visible list; Esc clears them.
    var selectedSongIDs = Set<String>()
    /// Songs copied with ⌘C, pasted into an open playlist with ⌘V.
    var copiedSongIDs: [String] = []
    /// The in-window settings page (`#settings-modal-overlay`): open flag, category and search text.
    private(set) var isSettingsOpen = false
    var settingsSection: SettingsSection = .general
    var settingsQuery = ""
    /// The output-device popup next to the volume slider.
    var isDevicePopupOpen = false
    /// The right pane folded away (`collapseSidebar` in `init-listeners.ts`): dragging its edge under 150pt folds it,
    /// clicking the edge opens it again. Not persisted, like the web UI; the width is kept for the reopening.
    var isRightPaneCollapsed = false
    /// A YouTube link is being looked up or added / a playlist import is running (Go refuses a second import).
    private(set) var isAddingYouTubeLink = false
    private(set) var isImportingPlaylist = false
    private(set) var startupError: String?
    /// The toast showing "ダウンロード中" for a remote song, so a failure can withdraw exactly that one.
    @ObservationIgnored private var downloadToastID: UInt64?
    #if DEBUG
    /// Shows the drop feedback without a drag (`--debug-drop-overlay`).
    var debugShowDropOverlay = false
    /// Stands in for Go in the 情報を編集 sheet (`--debug-metadata`); never set outside the debug harness.
    @ObservationIgnored var debugMetadataBackend: (@MainActor ([Song]) -> MetadataEditBackend)?
    #endif

    @ObservationIgnored private var started = false
    @ObservationIgnored private var notificationsHeldUntil = Date.distantPast

    func holdNotifications(for seconds: TimeInterval) { notificationsHeldUntil = Date().addingTimeInterval(seconds) }
    func setAddingYouTubeLink(_ value: Bool) { isAddingYouTubeLink = value }
    func setImportingPlaylist(_ value: Bool) { isImportingPlaylist = value }

    func openSettings(section: SettingsSection? = nil) {
        if let section { settingsSection = section }
        isSettingsOpen = true
        settings.reload()
    }
    func closeSettings() {
        sync.closeSheet()
        isSettingsOpen = false
    }

    /// 表示 ▸ 右ペインを隠す／表示 (⌘⌥S): the same state the edge drag and click flip; the width is kept.
    func toggleRightPane() { isRightPaneCollapsed.toggle() }
    var canToggleRightPane: Bool {
        RightPaneToggle.isEnabled(isSettingsOpen: isSettingsOpen, isFullscreenOpen: fullscreen.isOpen)
    }

    var canGoBack: Bool { !backStack.isEmpty }

    /// The page underneath the detail pages (the section the user came from). It stays mounted while
    /// a detail page is open, so it keeps its scroll position on return.
    var baseSection: SidebarSection { (backStack.first ?? route).sidebarSection ?? .songs }

    func select(_ section: SidebarSection) {
        backStack.removeAll()
        selectedSongIDs.removeAll()
        lrcEditor = nil
        route = .section(section)
    }

    func open(_ destination: Route) {
        backStack.append(route)
        selectedSongIDs.removeAll()
        lrcEditor = nil
        route = destination
    }

    /// Swaps the current page for another of the same kind (a renamed playlist keeps the page open).
    func replaceRoute(_ destination: Route) { route = destination }

    func goBack() {
        guard let previous = backStack.popLast() else { return }
        selectedSongIDs.removeAll()
        lrcEditor = nil
        route = previous
    }

    /// Leaves the device pages for the page they were opened from (the web's `activeListView`).
    func closeDeviceViews() {
        while route.isDeviceView, let previous = backStack.popLast() { route = previous }
        if route.isDeviceView { route = .section(.songs) }
        selectedSongIDs.removeAll()
        lrcEditor = nil
    }

    /// Starts the Go core and mirrors its events until the calling task is cancelled.
    func start() async {
        guard !started else { return }
        started = true
        fullscreen.attach(self)
        player.itemResolver = { [library] id in
            guard let song = library.index.song(forID: id) else { return PlayerStore.unresolvedItem(id) }
            return QueueItem(id: song.id, type: (song.sourceType ?? .local).rawValue, path: song.path ?? "", title: song.title ?? "",
                             artist: song.artist ?? "", album: song.album ?? "", artworkId: song.artworkId ?? "", duration: song.duration)
        }
        player.onCurrentItemChanged = { [weak self] in
            guard let self else { return }
            lyrics.sync(to: player.currentItem)
            fullscreen.songDidChange(to: player.currentItem)
            embed.currentItemChanged(player.currentItem, play: player.currentPlay)
        }
        player.onTransitioned = { [weak self] in
            guard let self else { return }
            embed.playbackTransitioned(player.currentItem, play: player.currentPlay, playing: player.isPlaying)
        }
        player.errorReporter = { [toasts] message in toasts.show("プレイヤーの操作に失敗しました: \(message)", duration: 4) }
        let report: @MainActor (String) -> Void = { [toasts] message in toasts.show(message, duration: 4) }
        settings.errorReporter = report
        equaliser.errorReporter = report
        embed.errorReporter = report
        devices.errorReporter = report
        sidecar.errorReporter = report
        normalize.notify = { [toasts] message, duration in toasts.show(message, duration: duration) }
        cdRip.notify = { [toasts] notice in
            let reveal = notice.revealPath.map { path in
                ToastAction(title: "Finder で表示") { NSWorkspace.shared.open(URL(fileURLWithPath: path)) }
            }
            let open = notice.offersOpen ? ToastAction(title: "開く") { [weak self] in self?.openCDRip() } : nil
            toasts.show(notice.message, duration: notice.duration, action: reveal ?? open)
        }
        cdRip.isPageVisible = { [weak self] in self?.route == .cdRip }
        discWatcher.onEvent = { [cdRip] event, isInitial in
            switch event {
            case .appeared: cdRip.discDidAppear(announce: !isInitial)
            case .disappeared: cdRip.discDidDisappear()
            }
        }
        discWatcher.start()
        cdRip.onLibraryChanged = { [library] in await library.reload() }
        mtp.notify = { [toasts] message, duration in toasts.show(message, duration: duration) }
        sync.attach(settings: settings)
        sync.notify = report
        sync.onLibraryChanged = { [library] in await library.reload() }
        situation.errorReporter = report
        equaliser.persister = { [player] in try await player.saveEqualiser($0) }
        do {
            try UXCore.shared.start()
        } catch {
            startupError = error.localizedDescription
            toasts.show("Go コアを起動できませんでした: \(error.localizedDescription)", duration: nil)
            library.markFailed(error.localizedDescription)
            return
        }
        let events = UXCore.shared.events.stream()
        if let api = UXCore.shared.playbackAPI { player.connect(api: api, events: UXCore.shared.playbackEvents()) }
        if let library = UXCore.shared.libraryAPI {
            self.library.order = library
            player.collectionResolver = library
        }
        if let embedAPI = UXCore.shared.embedAPI, let playback = UXCore.shared.playbackAPI {
            embed.connect(api: embedAPI, deviceID: { try await playback.hostDeviceID() })
        }
        devices.listOutputs = { [player] in try await player.listOutputs() }
        devices.setOutput = { [player] in try await player.setOutput($0) }
        equaliser.applier = { [player] in try await player.setEqualiser($0) }
        player.loadInitialState()
        await player.restoreSession()
        Task { await mtp.restore() }
        lyrics.sync(to: player.currentItem)
        await shuffle.reload()
        settings.reload()
        await equaliser.load { try await player.loadEqualiser() }
        await library.reload()
        player.rebuildQueueItems()
        #if DEBUG
        DebugLaunch.apply(to: self)
        #endif
        for await event in events {
            await handle(event)
        }
    }

    private func handle(_ event: CoreEvent) async {
        if event.name == "queue-state-changed" { return } // the contract session owns the queue now
        if embed.handle(event) { return }
        if handleMTP(event) { return }
        if await handleNormalize(event) { return }
        if let progress = event.metadataProgress() { modals.metadataEdit?.store.handle(progress: progress); return }
        if let progress = event.cdRipProgress() { cdRip.handle(progress: progress); return }
        if event.isCDRipFinished { cdRip.libraryDidChange(); return }
        if handleSync(event) { return }
        if let progress = event.playlistImportProgress() {
            if isImportingPlaylist { toasts.show(progress.text, duration: nil) }
            return
        }
        if let message = event.notificationMessage() {
            // While an import runs the progress toast stays, and its final notice must not replace the summary.
            if !isImportingPlaylist && Date() >= notificationsHeldUntil { toasts.show(message, duration: 4) }
            return
        }
        if let count = event.lyricsAddedCount() {
            toasts.show(LyricsDropFeedback.message(count: count), duration: 3)
            lyrics.reload()
            return
        }
        if event.name == "audio-devices-changed" || event.name == "audio-default-device-changed" { await devices.refresh(); return }
        if event.name == "playlists-updated" { await shuffle.reload() } // Go moves or drops a playlist's preference too
        await library.handle(event)
    }
}

extension AppModel {
    /// The MTP device's events: plug and unplug, and the progress of a transfer. A device that goes away while one of its
    /// pages is open closes the page (the web UI does this for the transfer page only).
    func handleMTP(_ event: CoreEvent) -> Bool {
        if let connection = event.mtpConnected() {
            mtp.handle(connected: connection)
        } else if event.isMTPDisconnected {
            let hadDevicePage = route.isDeviceView
            mtp.handleDisconnected()
            if hadDevicePage {
                closeDeviceViews()
                toasts.show("MTPデバイスが切断されました。", duration: 3)
            }
        } else if let progress = event.mtpProgress() {
            mtp.handle(progress: progress)
        } else if let preprocess = event.mtpPreprocess() {
            mtp.handle(preprocess: preprocess)
        }
        return event.name.hasPrefix("mtp-")
    }

    /// 「ディレクトリを見る」 / 「ストレージを参照」.
    func openMTPBrowser() {
        guard mtp.isConnected else { return }
        mtp.isPopupOpen = false
        isDevicePopupOpen = false
        if route != .mtpBrowser { open(.mtpBrowser) }
        Task { await mtp.openBrowser() }
    }

    /// The sidebar's デバイス entry: the transfer page for the whole library.
    func openMTPTransfer() {
        guard mtp.isConnected, !mtp.isBusy else { return }
        beginMTPTransfer(scope: .library, songs: MTPTransferPlan.librarySongs(from: library.index.songs))
    }

    /// The footer popup's 「キューを転送」: the transfer page for the play queue's local songs.
    func openMTPQueueTransfer() {
        guard mtp.isConnected, !mtp.isBusy else { return }
        let songs = MTPTransferPlan.queueSongs(items: player.queue?.items ?? [], in: library.index)
        guard !songs.isEmpty else {
            mtp.isPopupOpen = false
            toasts.show("転送できる曲が再生キューにありません。", duration: 3)
            return
        }
        beginMTPTransfer(scope: .queue, songs: MTPTransferPlan.librarySongs(from: songs))
    }

    private func beginMTPTransfer(scope: MTPTransferScope, songs: [MTPLibrarySong]) {
        mtp.isPopupOpen = false
        if route != .mtpTransfer { open(.mtpTransfer) }
        Task { await mtp.scan(songs: songs, scope: scope) }
    }
}

extension AppModel {
    /// 音量をノーマライズ: one result per file and the end of the job.
    func handleNormalize(_ event: CoreEvent) async -> Bool {
        if let result = event.normalizeResult() {
            await normalize.handle(result: result)
            return true
        }
        if let finished = event.normalizeFinished() {
            normalize.handle(finished: finished)
            return true
        }
        return false
    }

    /// 「音量をノーマライズ」 in the library popup.
    func openNormalize() {
        isLibraryPopupOpen = false
        if route != .normalize { open(.normalize) }
        Task { await normalize.refreshFFmpeg() }
    }

    /// 「CDからインポート (Beta)」 in the library popup.
    func openCDRip() {
        isLibraryPopupOpen = false
        if route != .cdRip { open(.cdRip) }
        Task { await cdRip.enter() }
    }

    /// 適用: the clipping warning first (OK adjusts the gain, キャンセル stops), then the MP3 warning when overwriting.
    func requestNormalizeApply() {
        guard normalize.canApply else { return }
        let assessment = normalize.assessment()
        let proceed: @MainActor (Bool) -> Void = { [self] prevent in
            guard assessment.needsMP3Warning else {
                Task { await normalize.apply(assessment, preventClipping: prevent) }
                return
            }
            modals.present(InputModalRequest(title: NormalizeWording.mp3Title, message: NormalizeWording.mp3Message, requiresInput: false,
                                             okText: "続行") { _ in
                Task { await self.normalize.apply(assessment, preventClipping: prevent) }
            })
        }
        if assessment.clippingCount > 0 {
            modals.present(InputModalRequest(title: NormalizeWording.clippingTitle, message: NormalizeWording.clippingMessage(count: assessment.clippingCount),
                                             requiresInput: false, okText: "OK") { _ in proceed(true) })
        } else {
            proceed(false)
        }
    }
}

extension AppModel {
    /// The 連携 events: LAN server status, transfer progress, the auto-sync toast and remote-song downloads.
    fileprivate func handleSync(_ event: CoreEvent) -> Bool {
        if let status = event.lanStatus() {
            sync.handle(lanStatus: status)
            return true
        }
        if let progress = event.syncTransferProgress() {
            sync.handle(progress: progress)
            return true
        }
        if let result = event.syncAutoResult() {
            let message = UXSyncSettings.autoResultNotification(result)
            if !message.isEmpty { toasts.show(message, duration: 5) }
            return true
        }
        if let download = event.syncTrackDownload() {
            switch sync.handle(download: download) {
            case .showProgress(let message):
                toasts.show(message, duration: nil)
                downloadToastID = toasts.current?.id
            case .showDone(let message):
                toasts.show(message, duration: 3)
            case .withdrawProgress:
                // Go raises its own notification for the failure; only the progress notice has to go.
                if toasts.current?.id == downloadToastID { toasts.dismiss() }
            case .none:
                break
            }
            return true
        }
        return false
    }
}

/// The 表示 menu's right-pane command: its title follows the state, and it is off while the pane is covered
/// (the settings page and the fullscreen view both replace the whole window, so the pane is not on screen).
enum RightPaneToggle {
    static func title(isCollapsed: Bool) -> String { isCollapsed ? "右ペインを表示" : "右ペインを隠す" }
    static func isEnabled(isSettingsOpen: Bool, isFullscreenOpen: Bool) -> Bool { !isSettingsOpen && !isFullscreenOpen }
}

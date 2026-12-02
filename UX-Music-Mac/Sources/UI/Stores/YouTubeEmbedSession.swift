import AppKit
import Observation
import WebKit

/// Hosts the one WKWebView that plays an official YouTube embed. Go owns the session rules (what is current,
/// the clock, the queue); this controller begins the session when a YouTube track becomes current
/// (`beginEmbedSession`), loads the descriptor's loopback page, and reports what the page did
/// (`reportEmbedEngine`). The page-side decisions are `EmbedSessionMachine`'s.
///
/// The page is created on the first embed song, reused for consecutive ones and released 30 seconds after a
/// teardown with no new embed (a WKWebView carries about 80 MB of WebKit processes).
@MainActor
@Observable
final class YouTubeEmbedSession {
    static let releaseDelay: Duration = .seconds(30)

    /// The song whose page is loaded (set once Go accepted the session).
    private(set) var activeSongID: String?
    private(set) var hasVideo = false
    /// Called with the text of every failure, so the window can show it as a toast.
    @ObservationIgnored var errorReporter: (@MainActor (String) -> Void)?

    /// True while a session with video is active (the artwork gives way to the video area).
    var showsVideo: Bool { activeSongID != nil && hasVideo }

    /// Whether the right pane / fullscreen view shows the video area instead of the artwork for `item`.
    func showsVideo(for item: QueueItem?) -> Bool {
        guard let item, hasVideo else { return false }
        return activeSongID == item.id
    }

    @ObservationIgnored private var machine = EmbedSessionMachine()
    /// LEGACY(P4-D013): the audio tap has no contract operation yet; it stays on the legacy call.
    @ObservationIgnored private let client = CoreClient()
    @ObservationIgnored private var api: (any EmbedAPI)?
    @ObservationIgnored private var deviceID: @Sendable () async throws -> String = { throw EmbedStartError.notConnected }
    /// Reports the active session's page events; replaced at every begin.
    @ObservationIgnored private var reporter: EmbedReporter?
    /// The reporter of the session just ended, so the next begin waits for its end call.
    @ObservationIgnored private var retiring: EmbedReporter?
    /// Runs the active session's play / pause / stop / seek directives on the page.
    @ObservationIgnored private var follower: EmbedDirectiveFollower?
    /// The playback session and queue entry the pending begin was requested for.
    @ObservationIgnored private var pendingPlay: (sessionID: String, entryID: String)?
    @ObservationIgnored private let placement = EmbedWebViewPlacement()
    @ObservationIgnored private var relay: EmbedMessageRelay?
    @ObservationIgnored private var releaseTask: Task<Void, Never>?

    enum EmbedStartError: LocalizedError {
        case notConnected, notYouTube
        var errorDescription: String? {
            switch self {
            case .notConnected: "Go コアに接続されていません"
            case .notYouTube: "この曲は YouTube の公式再生ではありません"
            }
        }
    }

    var webView: WKWebView? { placement.webView }

    /// Connects the contract operations; `deviceID` is the host device an observation comes from.
    func connect(api: any EmbedAPI, deviceID: @escaping @Sendable () async throws -> String) {
        self.api = api
        self.deviceID = deviceID
    }

    // MARK: - Events from Go

    /// `embed-command`; true when the event was one.
    /// LEGACY(P4-D013): play / pause / seek / stop now reach the page as playback directives (`EmbedDirectiveFollower`); only the
    /// legacy tap watchdog's `mute` and the legacy commands still arrive here.
    @discardableResult
    func handle(_ event: CoreEvent) -> Bool {
        if let command = event.embedCommand() {
            EmbedLog.log("embed-command action=\(command.action) value=\(command.value ?? 0) song=\(command.songId) active=\(machine.session?.songID ?? "-")")
            run(machine.goCommand(command))
            publish()
            return true
        }
        return false
    }

    /// Go made another item current. A YouTube song begins a session on `play` (the playback session and entry it is
    /// current in); a local song or an emptied queue ends the page's session.
    func currentItemChanged(_ item: QueueItem?, play: (sessionID: String, entryID: String)?) {
        let isEmbed = item?.type == "youtube"
        run(machine.currentItemChanged(id: item?.id, isEmbed: isEmbed))
        if isEmbed, let item, let play, machine.session?.songID != item.id, machine.pendingSongID != item.id {
            pendingPlay = play
            run(machine.embedQueued(songID: item.id))
        }
        publish()
    }

    /// Go re-read the playback session after a transition while `item` is current. A YouTube song whose session ended
    /// (the video finished and Go made the same entry current again, or Go stopped it) begins a new one if playback goes on.
    func playbackTransitioned(_ item: QueueItem?, play: (sessionID: String, entryID: String)?, playing: Bool) {
        guard let item, let play else { return }
        let actions = machine.transitioned(id: item.id, isEmbed: item.type == "youtube", playing: playing)
        guard !actions.isEmpty else { return }
        pendingPlay = play
        run(actions)
        publish()
    }

    // MARK: - Page messages

    fileprivate func receive(_ message: EmbedPageMessage, pageVideoID: String?) {
        run(machine.pageMessage(message, pageVideoID: pageVideoID))
    }

    fileprivate func contentProcessDidTerminate() {
        EmbedLog.log("WebContent process terminated")
        run(machine.contentProcessTerminated())
        publish()
    }

    // MARK: - Actions

    private func run(_ actions: [EmbedSessionMachine.Action]) {
        let client = client
        for action in actions {
            switch action {
            case .begin(let songID):
                let play = pendingPlay
                let previous = retiring
                Task { @MainActor in
                    await previous?.settle()
                    do {
                        guard let api else { throw EmbedStartError.notConnected }
                        guard let play, let source = try await api.youTubeSource(trackID: songID) else { throw EmbedStartError.notYouTube }
                        let descriptor = try await api.begin(videoID: source.videoID, playbackSessionID: play.sessionID)
                        EmbedLog.log("begin ok song=\(songID) video=\(descriptor.videoID) hasVideo=\(source.hasVideo)")
                        let target: EmbedTarget
                        do {
                            target = EmbedTarget(playbackSessionID: play.sessionID, entryID: play.entryID, trackID: songID, deviceID: try await deviceID())
                        } catch {
                            // Go has already opened this session and nothing here can serve it:
                            // end it again instead of leaking it on the Go side.
                            try? await api.end(sessionID: descriptor.sessionID)
                            throw error
                        }
                        let info = EmbedSessionInfo(songId: songID, videoId: descriptor.videoID, url: descriptor.documentURL, hasVideo: source.hasVideo)
                        let actions = machine.beginSucceeded(info)
                        guard !actions.isEmpty else {
                            // The song is no longer current: the session Go just opened has no page to serve.
                            try? await api.end(sessionID: descriptor.sessionID)
                            return
                        }
                        let reporter = EmbedReporter(api: api, descriptor: descriptor, target: target)
                        reporter.errorReporter = errorReporter
                        self.reporter = reporter
                        startFollowing(descriptor: descriptor, playbackSessionID: play.sessionID, api: api, reporter: reporter)
                        run(actions)
                    } catch {
                        EmbedLog.log("begin failed song=\(songID): \(error.localizedDescription)")
                        run(machine.beginFailed(songID: songID, message: error.localizedDescription))
                    }
                    publish()
                }
            case .load(let url):
                load(url)
            case .script(let command):
                send(command)
            case .startTap(let songID):
                Task { @MainActor in
                    do {
                        let result = try await client.embedStartAudioTap(songID: songID)
                        EmbedLog.log("tap result song=\(songID) established=\(result.established) reason=\(result.reason ?? "-")")
                        run(machine.tapResult(songID: songID, established: result.established))
                    } catch {
                        // The page stays muted: only an established tap unmutes it.
                        EmbedLog.log("tap failed song=\(songID): \(error.localizedDescription)")
                        errorReporter?(error.localizedDescription)
                    }
                }
            case .report(let kind):
                if case .ended = kind { EmbedLog.log("ended") }
                reporter?.report(kind)
            case .endSession(let songID):
                EmbedLog.log("end session song=\(songID)")
                follower?.stop()
                follower = nil
                reporter?.end()
                retiring = reporter
                reporter = nil
            case .teardown:
                teardown()
            case .toast(let message):
                errorReporter?(message)
            }
        }
    }

    // MARK: - Directives

    private func startFollowing(descriptor: EmbedDescriptor, playbackSessionID: String, api: any EmbedAPI, reporter: EmbedReporter) {
        follower?.stop()
        let engine = descriptor.engineInstanceID
        let follower = EmbedDirectiveFollower(
            engineInstanceID: engine,
            open: { try await api.directiveFrames(engineInstanceID: engine) },
            pending: { try await api.pendingDirectives(playbackSessionID: playbackSessionID, engineInstanceID: engine) },
            execute: { [weak self] action in try await self?.execute(action) },
            acknowledge: { directive, applied in
                reporter.report(.directiveAck(directiveID: directive.directiveID, directiveSequence: directive.directiveSequence, applied: applied))
            })
        self.follower = follower
        follower.start()
    }

    /// Carries a transport directive out on the page. A directive that arrives while the page is still loading waits for it.
    private func execute(_ action: EmbedDirective.Action) async throws {
        let command: EmbedPageCommand
        switch action {
        case .play: command = .play
        case .pause, .stop: command = .pause
        case .seek(let seconds): command = .seek(seconds)
        }
        for _ in 0..<100 where machine.session?.pageReady != true { try await Task.sleep(for: .milliseconds(50)) }
        guard machine.session?.pageReady == true, let webView else { throw EmbedStartError.notConnected }
        EmbedLog.log("directive \(action)")
        try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Void, any Error>) in
            webView.evaluateJavaScript(EmbedScript.source(for: command)) { _, error in
                if let error { continuation.resume(throwing: error) } else { continuation.resume() }
            }
        }
    }

    private func publish() {
        let song = machine.session?.songID
        let video = machine.session?.hasVideo ?? false
        if activeSongID != song { activeSongID = song }
        if hasVideo != video { hasVideo = video }
    }

    private func load(_ urlString: String) {
        guard let url = URL(string: urlString) else {
            errorReporter?("YouTube の再生ページの URL が不正です")
            return
        }
        releaseTask?.cancel()
        let webView = ensureWebView()
        // The document URL is a bearer: it is loaded as it is and never logged.
        EmbedLog.log("load session page")
        webView.load(URLRequest(url: url))
        publish()
    }

    private func send(_ command: EmbedPageCommand) {
        guard let webView else { return }
        if command == .unmute, machine.session?.unmuted != true {
            // The audio-leak guard: nothing but an established tap for the active session may unmute the page.
            EmbedLog.log("REFUSED unmute: no established tap for the active session")
            assertionFailure("unmute attempted without an established audio tap")
            return
        }
        EmbedLog.log("script \(command)")
        webView.evaluateJavaScript(EmbedScript.source(for: command)) { _, error in
            if let error { EmbedLog.log("script \(command) failed: \(error.localizedDescription)") }
        }
    }

    /// Stops the page (about:blank ends its audio and timers) and releases the WebKit processes after a while.
    private func teardown() {
        EmbedLog.log("teardown")
        webView?.load(URLRequest(url: URL(string: "about:blank")!))
        releaseTask?.cancel()
        releaseTask = Task { [weak self] in
            try? await Task.sleep(for: Self.releaseDelay)
            guard !Task.isCancelled, let self else { return }
            self.releaseIfIdle()
        }
    }

    private func releaseIfIdle() {
        guard machine.session == nil, machine.pendingSongID == nil, placement.webView != nil else { return }
        EmbedLog.log("release web view")
        relay?.detach()
        relay = nil
        placement.release()
    }

    private func ensureWebView() -> WKWebView {
        if let existing = placement.webView { return existing }
        let relay = EmbedMessageRelay(owner: self)
        self.relay = relay
        return placement.makeWebView(relay: relay)
    }

    // MARK: - Placement (see EmbedWebViewPlacement)

    func attach(slot: NSView) { placement.attach(slot: slot) }
    func detach(slot: NSView) { placement.detach(slot: slot) }

    #if DEBUG
    func debugDescribe() -> String { placement.describe() }
    #endif
}

/// Receives the page's `postMessage`s (forwarded by the user script) on the main actor.
@MainActor
final class EmbedMessageRelay: NSObject, WKScriptMessageHandler, WKNavigationDelegate {
    static let handlerName = "uxEmbed"
    /// `window.postMessage` from the page lands in its own window; this hands the `ux-embed` ones to the app.
    static let forwardingScript = "window.addEventListener('message', function(event) { var data = event.data; if (data && data.source === 'ux-embed') window.webkit.messageHandlers.uxEmbed.postMessage(data); });"

    private weak var owner: YouTubeEmbedSession?
    init(owner: YouTubeEmbedSession) { self.owner = owner }
    func detach() { owner = nil }

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        guard let parsed = EmbedMessageParser.parse(message.body) else { return }
        let pageVideoID = URLComponents(url: message.frameInfo.request.url ?? URL(fileURLWithPath: "/"), resolvingAgainstBaseURL: false)?
            .queryItems?.first { $0.name == "v" }?.value
        EmbedLog.message(parsed)
        owner?.receive(parsed, pageVideoID: pageVideoID)
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) { owner?.contentProcessDidTerminate() }

    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
        EmbedLog.log("navigation failed: \(error.localizedDescription)")
    }
    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        EmbedLog.log("provisional navigation failed: \(error.localizedDescription)")
    }
}

/// `[embed]` lines on stderr in DEBUG builds; nothing in release.
enum EmbedLog {
    #if DEBUG
    nonisolated(unsafe) private static var lastTimeLog = Date.distantPast
    nonisolated(unsafe) private static var lastTimeMessage = Date.distantPast
    nonisolated(unsafe) private static var maxGap: TimeInterval = 0
    nonisolated(unsafe) private static var timeMessages = 0
    #endif

    #if DEBUG
    private static func stamp() -> String {
        let parts = Calendar.current.dateComponents([.hour, .minute, .second, .nanosecond], from: Date())
        return String(format: "%02d:%02d:%02d.%03d", parts.hour ?? 0, parts.minute ?? 0, parts.second ?? 0, (parts.nanosecond ?? 0) / 1_000_000)
    }
    #endif

    static func log(_ text: String) {
        #if DEBUG
        FileHandle.standardError.write(Data("[embed] \(stamp()) \(text)\n".utf8))
        #endif
    }

    /// The page's messages; `time` ones are summarised once a second with the largest gap between them.
    static func message(_ message: EmbedPageMessage) {
        #if DEBUG
        switch message {
        case .ready: log("page ready")
        case .state(let state): log("page state=\(state)")
        case .error(let code): log("page error=\(code)")
        case .time(let position, let duration, let state):
            let now = Date()
            if lastTimeMessage != .distantPast { maxGap = max(maxGap, now.timeIntervalSince(lastTimeMessage)) }
            lastTimeMessage = now
            timeMessages += 1
            guard now.timeIntervalSince(lastTimeLog) >= 1 else { return }
            lastTimeLog = now
            log(String(format: "time pos=%.2f dur=%.2f state=%d msgs=%d maxGap=%.2fs", position, duration, state ?? -99, timeMessages, maxGap))
            timeMessages = 0
            maxGap = 0
        }
        #endif
    }
}

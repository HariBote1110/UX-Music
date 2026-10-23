import AppKit
import Observation
import WebKit

/// Hosts the one WKWebView that plays an official YouTube embed. Go owns the session rules (what is current,
/// the tap, the clock, the queue); this controller loads Go's loopback page, relays the page's messages to Go
/// and Go's `embed-command`s to the page. The decisions are `EmbedSessionMachine`'s.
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
    /// DEBUG: shows the video area for a page loaded by hand (the placement spikes).
    private(set) var debugForceVideo = false
    /// Called with the text of every failure, so the window can show it as a toast.
    @ObservationIgnored var errorReporter: (@MainActor (String) -> Void)?

    /// True while a session with video is active (the artwork gives way to the video area).
    var showsVideo: Bool { (activeSongID != nil && hasVideo) || debugForceVideo }

    /// Whether the right pane / fullscreen view shows the video area instead of the artwork for `item`.
    func showsVideo(for item: QueueItem?) -> Bool {
        if debugForceVideo { return true }
        guard let item, hasVideo else { return false }
        return activeSongID == item.id
    }

    @ObservationIgnored private var machine = EmbedSessionMachine()
    @ObservationIgnored private let client = CoreClient()
    @ObservationIgnored private let placement = EmbedWebViewPlacement()
    @ObservationIgnored private var relay: EmbedMessageRelay?
    @ObservationIgnored private var releaseTask: Task<Void, Never>?
    @ObservationIgnored private var loadedVideoID: String?

    var webView: WKWebView? { placement.webView }

    // MARK: - Events from Go

    /// `queue-play-embed` and `embed-command`; true when the event was one of them.
    @discardableResult
    func handle(_ event: CoreEvent) -> Bool {
        if let item = event.queuePlayEmbed() {
            run(machine.embedQueued(songID: item.id))
            publish()
            return true
        }
        if let command = event.embedCommand() {
            EmbedLog.log("embed-command action=\(command.action) value=\(command.value ?? 0) song=\(command.songId) active=\(machine.session?.songID ?? "-")")
            run(machine.goCommand(command))
            publish()
            return true
        }
        return false
    }

    /// Go made another item current: a local song or an emptied queue ends the page's session.
    func currentItemChanged(_ item: QueueItem?) {
        run(machine.currentItemChanged(id: item?.id, isEmbed: item?.type == "youtube"))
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
                Task { @MainActor in
                    do {
                        let info = try await client.embedSessionBegin(songID: songID)
                        EmbedLog.log("begin ok song=\(info.songId) video=\(info.videoId) hasVideo=\(info.hasVideo) generation=\(info.generation)")
                        run(machine.beginSucceeded(info))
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
            case .reportPlayback(let position, let duration, let playing):
                try? client.reportEmbedPlaybackState(position: position, duration: duration, playing: playing)
            case .reportEnded(let songID):
                EmbedLog.log("ended song=\(songID)")
                Task { @MainActor in await report("EmbedReportEnded") { try await client.embedReportEnded(songID: songID) } }
            case .reportError(let songID, let code):
                EmbedLog.log("page error code=\(code) song=\(songID)")
                Task { @MainActor in await report("EmbedReportError") { try await client.embedReportError(songID: songID, code: code) } }
            case .endSession(let songID):
                EmbedLog.log("end session song=\(songID)")
                Task { @MainActor in await report("EmbedSessionEnd") { try await client.embedSessionEnd(songID: songID) } }
            case .teardown:
                teardown()
            case .toast(let message):
                errorReporter?(message)
            }
        }
    }

    private func report(_ name: String, _ call: () async throws -> Void) async {
        do { try await call() } catch {
            EmbedLog.log("\(name) failed: \(error.localizedDescription)")
            errorReporter?(error.localizedDescription)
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
        loadedVideoID = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?.first { $0.name == "v" }?.value
        EmbedLog.log("load \(urlString)")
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
        loadedVideoID = nil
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
    /// Placement spikes: loads Go's loopback page for `videoID` without a session (the page stays muted).
    func debugLoad(videoID: String) async {
        do {
            let url = try await client.getYouTubeEmbedURL(videoID: videoID)
            debugForceVideo = true
            load(url)
        } catch { EmbedLog.log("debugLoad failed: \(error.localizedDescription)") }
    }
    func debugUnload() {
        debugForceVideo = false
        teardown()
    }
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

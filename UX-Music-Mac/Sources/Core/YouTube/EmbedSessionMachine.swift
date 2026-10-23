import Foundation

/// The rules of one official-embed session, free of WebKit and of Go so they can be tested. Every input
/// (a page message, an `embed-command`, a result from Go) returns the actions the host must carry out.
///
/// The audio-leak guard lives here: the page starts muted and `.script(.unmute)` is only ever produced by
/// `tapResult(established: true)` for the active session after the tap was requested.
struct EmbedSessionMachine {
    enum Action: Equatable {
        /// Call `EmbedSessionBegin`.
        case begin(songID: String)
        case load(url: String)
        case script(EmbedPageCommand)
        /// Call `EmbedStartAudioTap` (once per session, on the first playing state).
        case startTap(songID: String)
        case reportPlayback(position: Double, duration: Double, playing: Bool)
        case reportEnded(songID: String)
        case reportError(songID: String, code: Int)
        case endSession(songID: String)
        /// Stop the page and start the release timer.
        case teardown
        case toast(String)
    }

    struct Session: Equatable {
        let songID: String
        let videoID: String
        let hasVideo: Bool
        /// The freshly loaded page has posted `ready`; Go's report carries no song id, so nothing before it (a late message of the previous page) counts.
        var pageReady = false
        var tapRequested = false
        var unmuted = false
        /// Go ordered the page muted (the tap delivers silence); nothing in this session may unmute it.
        var muteForced = false
        var endedReported = false
        var errorReported = false
        var lastState: Int?
    }

    private static let playing = 1
    private static let ended = 0

    private(set) var session: Session?
    private(set) var pendingSongID: String?

    /// `queue-play-embed`: a new embed song replaces whatever session there was (Go has already replaced it too).
    mutating func embedQueued(songID: String) -> [Action] {
        session = nil
        pendingSongID = songID
        return [.begin(songID: songID)]
    }

    mutating func beginSucceeded(_ info: EmbedSessionInfo) -> [Action] {
        guard pendingSongID == info.songId else { return [] }
        pendingSongID = nil
        session = Session(songID: info.songId, videoID: info.videoId, hasVideo: info.hasVideo)
        return [.load(url: info.url)]
    }

    mutating func beginFailed(songID: String, message: String) -> [Action] {
        guard pendingSongID == songID else { return [] }
        pendingSongID = nil
        return [.toast(message)]
    }

    /// `pageVideoID` is the video the posting page was loaded for; a message from a page that is not the
    /// active session's (a late message of the previous song) is dropped.
    mutating func pageMessage(_ message: EmbedPageMessage, pageVideoID: String?) -> [Action] {
        guard var current = session else { return [] }
        if let pageVideoID, pageVideoID != current.videoID { return [] }
        var actions: [Action] = []
        if message != .ready && !current.pageReady { return [] }
        switch message {
        case .ready:
            current.pageReady = true
            session = current
            return []
        case .state(let state):
            observe(state: state, in: &current, into: &actions)
        case .error(let code):
            guard !current.errorReported else { return [] }
            current.errorReported = true
            actions.append(.reportError(songID: current.songID, code: code))
        case .time(let position, let duration, let state):
            if let state { observe(state: state, in: &current, into: &actions) }
            if !current.endedReported && !current.errorReported {
                actions.append(.reportPlayback(position: position, duration: duration, playing: current.lastState == Self.playing))
            }
        }
        session = current
        return actions
    }

    private func observe(state: Int, in current: inout Session, into actions: inout [Action]) {
        current.lastState = state
        if state == Self.playing && !current.tapRequested {
            current.tapRequested = true
            actions.append(.startTap(songID: current.songID))
        } else if state == Self.ended && !current.endedReported {
            current.endedReported = true
            actions.append(.reportEnded(songID: current.songID))
        }
    }

    mutating func tapResult(songID: String, established: Bool) -> [Action] {
        guard var current = session, current.songID == songID, current.tapRequested, !current.unmuted, !current.muteForced, established else { return [] }
        current.unmuted = true
        session = current
        return [.script(.unmute)]
    }

    mutating func goCommand(_ command: EmbedCommandEvent) -> [Action] {
        guard let current = session, current.songID == command.songId else { return [] }
        switch command.action {
        case "pause": return [.script(.pause)]
        case "play": return [.script(.play)]
        case "seek": return [.script(.seek(command.value ?? 0))]
        case "mute":
            // Go saw the tap deliver silence: the page is muted and stays so (only a later session's
            // established tap may unmute).
            guard var muted = session else { return [] }
            muted.unmuted = false
            muted.muteForced = true
            session = muted
            return [.script(.mute)]
        case "stop":
            session = nil
            return [.script(.pause), .teardown]
        default: return []
        }
    }

    /// The queue's current item changed: a local song (or a stopped queue) ends the session. Go stops the
    /// tap itself; this is the page's own safety net.
    mutating func currentItemChanged(id: String?, isEmbed: Bool) -> [Action] {
        guard session != nil, !isEmbed else { return [] }
        session = nil
        return [.script(.pause), .teardown]
    }

    mutating func contentProcessTerminated() -> [Action] {
        guard let current = session else { return [] }
        session = nil
        return [.endSession(songID: current.songID), .toast("YouTube の再生プロセスが終了しました"), .teardown]
    }

    mutating func abandon() -> [Action] {
        guard let current = session else { return [] }
        session = nil
        return [.endSession(songID: current.songID), .script(.pause), .teardown]
    }
}

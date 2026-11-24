import Foundation

/// The rules of one official-embed session, free of WebKit and of Go so they can be tested. Every input
/// (a page message, an `embed-command`, a result from Go) returns the actions the host must carry out.
///
/// What the page did is reported to Go as it happened (`reportEmbedEngine`); what Go does about it is Go's.
/// The audio-leak guard lives here: the page starts muted and `.script(.unmute)` is only ever produced by
/// `tapResult(established: true)` for the active session after the tap was requested.
struct EmbedSessionMachine {
    enum Action: Equatable {
        /// Start the session at Go (`beginEmbedSession`) for this track.
        case begin(songID: String)
        case load(url: String)
        case script(EmbedPageCommand)
        /// Ask for the audio tap (once per session, on the first playing state).
        /// LEGACY(P4-D013): the contract has no tap operation, so "when to start the tap" is still decided here.
        case startTap(songID: String)
        case report(EmbedReportKind)
        /// End the session at Go (`endEmbedSession`).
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
        /// The page's last position, for the state reports that carry none of their own.
        var lastPosition = 0.0
        /// The position last reported with a `position` report, which paces the next one.
        var lastReportedPosition: Double?
    }

    /// A `position` report is worth sending once this much of the track has passed (or after a step back).
    private static let positionStep = 1.0

    private static let playing = 1
    private static let paused = 2
    private static let ended = 0

    private(set) var session: Session?
    private(set) var pendingSongID: String?

    /// The current item is an embed song: a new one replaces (and first ends) whatever session there was.
    mutating func embedQueued(songID: String) -> [Action] {
        let previous = session
        session = nil
        pendingSongID = songID
        var actions: [Action] = []
        if let previous {
            actions.append(.endSession(songID: previous.songID))
            // The old page stays loaded (and may be unmuted) until the new one replaces it, and
            // forever when the new begin fails: pause it now so it cannot keep playing audibly.
            actions.append(.script(.pause))
        }
        actions.append(.begin(songID: songID))
        return actions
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
            actions.append(.report(.failed(code: code)))
        case .time(let position, _, let state):
            current.lastPosition = position
            if let state { observe(state: state, in: &current, into: &actions) }
            if !current.endedReported && !current.errorReported && Self.isDue(position, after: current.lastReportedPosition) {
                current.lastReportedPosition = position
                actions.append(.report(.position(position)))
            }
        }
        session = current
        return actions
    }

    private static func isDue(_ position: Double, after last: Double?) -> Bool {
        guard let last else { return true }
        return position < last || position - last >= positionStep
    }

    /// LEGACY(P4-D014): the first playing state still decides when the audio tap is requested (no contract operation
    /// for the tap); what the states mean for the queue (an end, an error) is reported to Go and decided there.
    private func observe(state: Int, in current: inout Session, into actions: inout [Action]) {
        let previous = current.lastState
        current.lastState = state
        if state == Self.playing {
            if previous != Self.playing { actions.append(.report(.started(position: current.lastPosition))) }
            // A session the page already ended or failed is not revived by a late playing state:
            // its audio tap is never requested.
            if !current.tapRequested && !current.endedReported && !current.errorReported {
                current.tapRequested = true
                actions.append(.startTap(songID: current.songID))
            }
        } else if state == Self.paused {
            if previous != Self.paused { actions.append(.report(.paused(position: current.lastPosition))) }
        } else if state == Self.ended && !current.endedReported {
            current.endedReported = true
            actions.append(.report(.ended(position: current.lastPosition)))
        }
    }

    mutating func tapResult(songID: String, established: Bool) -> [Action] {
        // A tap that lands after the page ended or failed must not unmute it: nothing is playing
        // any more, and unmuting a finished page can leak the next thing it loads.
        guard var current = session, current.songID == songID, current.tapRequested, !current.unmuted, !current.muteForced,
              !current.endedReported, !current.errorReported, established else { return [] }
        current.unmuted = true
        session = current
        return [.script(.unmute)]
    }

    mutating func goCommand(_ command: EmbedCommandEvent) -> [Action] {
        guard let current = session else {
            // A stop for a song whose begin Go has not answered yet cancels that begin: the answer,
            // when it comes, finds nothing pending, and the host ends the session it just opened.
            if command.action == "stop", pendingSongID == command.songId { pendingSongID = nil }
            return []
        }
        guard current.songID == command.songId else { return [] }
        switch command.action {
        case "pause": return [.script(.pause)]
        case "play": return [.script(.play)]
        case "seek":
            // A seek without a position has no target; defaulting to 0 would restart the track.
            guard let value = command.value else { return [] }
            return [.script(.seek(value))]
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
            return [.endSession(songID: current.songID), .script(.pause), .teardown]
        default: return []
        }
    }

    /// The queue's current item changed: a local song (or a stopped queue) ends the session at Go and stops the page.
    mutating func currentItemChanged(id: String?, isEmbed: Bool) -> [Action] {
        // A session still being begun for a song that is no longer current must not load its page when Go answers.
        if !isEmbed { pendingSongID = nil }
        guard let current = session, !isEmbed else { return [] }
        session = nil
        return [.endSession(songID: current.songID), .script(.pause), .teardown]
    }

    /// A `playback.transitioned` re-read the session while `id` is current: when it is an embed song whose session ended
    /// (the video finished and Go made it current again, as repeat-one does, or Go stopped the page) and playback is going on,
    /// a new session begins. A session still running, or one being begun, is left alone.
    mutating func transitioned(id: String?, isEmbed: Bool, playing: Bool) -> [Action] {
        guard isEmbed, playing, let id, pendingSongID == nil else { return [] }
        if let current = session {
            guard current.songID == id, current.endedReported else { return [] }
        }
        return embedQueued(songID: id)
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

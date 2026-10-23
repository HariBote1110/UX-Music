import Foundation

/// The rules of one official-embed session, free of WebKit and of Go so they can be tested. Every input
/// (a page message, an `embed-command`, a result from Go) returns the actions the host must carry out.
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
        var tapRequested = false
        var unmuted = false
        var endedReported = false
        var errorReported = false
        var lastState: Int?
    }

    private(set) var session: Session?
    private(set) var pendingSongID: String?

    mutating func embedQueued(songID: String) -> [Action] { [] }
    mutating func beginSucceeded(_ info: EmbedSessionInfo) -> [Action] { [] }
    mutating func beginFailed(songID: String, message: String) -> [Action] { [] }
    mutating func pageMessage(_ message: EmbedPageMessage, pageVideoID: String?) -> [Action] { [] }
    mutating func tapResult(songID: String, established: Bool) -> [Action] { [] }
    mutating func goCommand(_ command: EmbedCommandEvent) -> [Action] { [] }
    mutating func currentItemChanged(id: String?, isEmbed: Bool) -> [Action] { [] }
    mutating func contentProcessTerminated() -> [Action] { [] }
    mutating func abandon() -> [Action] { [] }
}

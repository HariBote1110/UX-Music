import Foundation

/// What the embed machine needs once Go accepted the session: the track, the video, and the page to load.
/// `url` is the descriptor's loopback bearer URL: loaded as it is, never logged or kept.
struct EmbedSessionInfo: Equatable, Sendable {
    let songId: String
    let videoId: String
    let url: String
    let hasVideo: Bool
}

/// The YouTube video a library track plays as, from the contract's `Track.source`.
struct EmbedTrackSource: Equatable, Sendable {
    let videoID: String
    /// `presentationHint == video`: the right pane shows the video area instead of the artwork.
    let hasVideo: Bool
}

/// `beginEmbedSession`'s answer. The engine, epoch and first sequence are what every report is made under.
struct EmbedDescriptor: Equatable, Sendable {
    let sessionID: String
    let videoID: String
    let engineInstanceID: String
    let authorityEpoch: String
    /// The first sequence to report; each later report increases it.
    let deviceSequence: String
    /// Loopback page of the official player, valid only for this session. Never logged or stored.
    let documentURL: String
}

/// The playback session and queue entry an embed plays for; an observation names them.
struct EmbedTarget: Equatable, Sendable {
    let playbackSessionID: String
    let entryID: String
    let trackID: String
    /// The host device (`getIdentity.deviceId`), the observation's origin.
    let deviceID: String
}

/// What the page did, as the machine sees it. The reporter turns it into an `EngineReport`.
enum EmbedReportKind: Equatable, Sendable {
    case started(position: Double)
    case paused(position: Double)
    case position(Double)
    case ended(position: Double)
    /// A YouTube player error code.
    case failed(code: Int)
}

struct EmbedObservation: Equatable, Sendable {
    let observationID: String
    let originDeviceID: String
    let deviceSequence: String
    let playbackSessionID: String
    let entryID: String
    let trackID: String
    let occurredAt: Date
    let elapsedMilliseconds: Int
    /// `ended` for a natural end.
    let finishReason: String
}

/// One `reportEmbedEngine` request, free of the generated types.
struct EmbedEngineReport: Equatable, Sendable {
    enum State: String, Sendable { case active, failed }
    enum Kind: String, Sendable { case position, started, paused, ended, failed }

    let sessionID: String
    let state: State
    let kind: Kind
    let engineInstanceID: String
    let authorityEpoch: String
    let deviceSequence: String
    let positionSeconds: Double
    /// Carried by the `ended` report, so Go counts the play.
    let observation: EmbedObservation?
    /// The failure a `failed` report describes.
    let failureMessage: String?
}

/// `EmbedStartAudioTap`: the page may be unmuted only when `established` is true.
struct EmbedTapResult: Decodable, Equatable, Sendable {
    let established: Bool
    let reason: String?
}

/// The `embed-command` event: Go routes the playback bar and the LAN remote here while a native session is active.
struct EmbedCommandEvent: Decodable, Equatable, Sendable {
    let action: String
    let value: Double?
    let songId: String
}

/// What the loopback page posts to its parent (`server/embed_host.go`).
enum EmbedPageMessage: Equatable, Sendable {
    case ready
    case state(Int)
    case error(Int)
    /// Every 250 ms; `state` is the YouTube player state at that moment.
    case time(position: Double, duration: Double, state: Int?)
}

/// What the app asks the page to do (`{source:'ux-embed-cmd', cmd, seconds}`).
enum EmbedPageCommand: Equatable, Sendable {
    case play, pause, unmute, mute
    case seek(Double)
}

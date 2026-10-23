import Foundation

/// `EmbedSessionBegin`: what Go decided for the queue item that is playing as an official embed.
struct EmbedSessionInfo: Decodable, Equatable, Sendable {
    let songId: String
    let videoId: String
    let url: String
    let hasVideo: Bool
    let title: String
    let artist: String
    let generation: Int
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

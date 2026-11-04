import Foundation
import UXMAPITypes

/// The single adapter between the generated contract DTOs and the app's own model types, so
/// screens keep working with `Song`, `RemoteQueue`, `RemoteLyricsPayload`, … and know nothing
/// about `Components.Schemas`. Everything here is pure.
typealias ContractSchemas = Components.Schemas

enum ContractMapping {
    // MARK: Library

    /// Album facts a `Song` needs but a contract `Track` only references by id.
    struct AlbumInfo: Equatable, Sendable {
        var title: String
        var artworkId: String?
    }

    static func albumInfo(_ album: ContractSchemas.Album) -> AlbumInfo {
        AlbumInfo(title: album.title, artworkId: album.artworkId)
    }

    static func song(_ track: ContractSchemas.Track, album: AlbumInfo?) -> Song {
        let technical = track.metadata.originalTechnicalMetadata
        var sourceType = SongSourceType.local
        var sourceURL: String?
        if case .youtube(let youtube) = track.source {
            sourceType = .youtube
            sourceURL = youtube.canonicalUrl
        }
        let artist = track.metadata.artistText.isEmpty
            ? track.artists.map(\.name).joined(separator: ", ")
            : track.metadata.artistText
        return Song(
            id: track.id,
            // The desktop's file path is not part of the contract; downloads set their own path.
            path: "",
            title: track.title,
            artist: artist,
            album: album?.title ?? "",
            albumArtist: track.metadata.albumArtistText,
            year: track.metadata.releaseDate?.year ?? 0,
            genre: track.metadata.genreText,
            duration: track.durationSeconds ?? 0,
            trackNumber: track.metadata.trackNumber ?? 0,
            discNumber: track.metadata.discNumber ?? 0,
            fileSize: technical.byteSize.flatMap { Int($0) } ?? 0,
            fileType: technical.format == .unknown ? "" : technical.format.rawValue,
            sampleRate: technical.sampleRateHz,
            bitDepth: technical.bitDepth,
            artworkId: track.artworkId ?? album?.artworkId ?? "",
            sourceType: sourceType,
            sourceURL: sourceURL,
            hasLocalAudio: track.availability.localAudio
        )
    }

    /// Integrated loudness (LUFS) per track; other metrics are not used for normalisation gain.
    static func loudness(_ measurements: [ContractSchemas.LoudnessMeasurement]) -> [String: Double] {
        var out: [String: Double] = [:]
        for measurement in measurements where measurement.metric == .integratedLufs && measurement.value.isFinite {
            out[measurement.trackId] = measurement.value
        }
        return out
    }

    static func lyrics(_ document: ContractSchemas.LyricsDocument) -> RemoteLyricsPayload {
        guard document.available, let text = document.text else {
            return RemoteLyricsPayload(found: false)
        }
        // The app stores lyrics as `lrc` (timed) or `txt`; SRT/VTT and plain text are untimed here.
        let type = document.format == .lrc ? "lrc" : "txt"
        var payload = RemoteLyricsPayload(found: true, type: type, content: text)
        if let translation = document.translation, !translation.isEmpty {
            payload.translationContent = translation
            payload.translationFormat = looksTimed(translation) ? "lrc" : "txt"
        }
        return payload
    }

    private static func looksTimed(_ text: String) -> Bool {
        text.range(of: #"^\s*\[\d{1,3}:\d{2}"#, options: .regularExpression) != nil
    }

    static func identity(_ identity: ContractSchemas.Identity) -> RemoteServerIdentity {
        RemoteServerIdentity(
            deviceId: identity.deviceId,
            hostname: identity.displayName,
            roles: identity.roles.map(\.rawValue)
        )
    }

    // MARK: Playlists

    static func playlist(
        _ playlist: ContractSchemas.Playlist,
        entries: [ContractSchemas.PlaylistEntry]
    ) -> RemoteDesktopPlaylist {
        RemoteDesktopPlaylist(
            name: playlist.title,
            songIds: entries.sorted { $0.position < $1.position }.map(\.trackId),
            pathsNotInLibrary: nil
        )
    }

    // MARK: Remote queue

    static func loopMode(_ repeatMode: ContractSchemas.QueuePolicy._repeatPayload) -> RemoteLoopMode {
        switch repeatMode {
        case .off: return .off
        case .all: return .all
        case .one: return .one
        }
    }

    static func queueItem(entry: ContractSchemas.QueueEntry, track: ContractSchemas.Track?) -> RemoteQueueItem {
        RemoteQueueItem(
            id: entry.trackId,
            type: track.map { $0.source.isYouTube ? "youtube" : "" } ?? "",
            title: track?.title ?? "",
            artist: track?.metadata.artistText ?? "",
            album: "",
            artworkId: track?.artworkId ?? "",
            entryId: entry.entryId
        )
    }

    // MARK: YouTube

    static func youTubeInfo(_ result: ContractSchemas.YouTubeResolutionResult) -> RemoteYouTubeVideoInfo {
        RemoteYouTubeVideoInfo(
            videoId: result.videoId,
            title: result.title,
            author: result.author ?? "",
            duration: Int((result.durationSeconds ?? 0).rounded()),
            thumbnail: result.thumbnails?.first?.url ?? ""
        )
    }

    // MARK: Dates

    static func date(fromRFC3339 string: String) -> Date? {
        let plain = ISO8601DateFormatter()
        plain.formatOptions = [.withInternetDateTime]
        if let date = plain.date(from: string) { return date }
        let fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return fractional.date(from: string)
    }

    // MARK: Failures

    /// Converts a non-2xx answer into the app's error enum. A contract `FailureResponse` keeps its
    /// code and message; anything else (a proxy page, an unexpected body) keeps only its status.
    static func failure(status: Int, data: Data) -> RemoteAPIError {
        struct Body: Decodable {
            struct Detail: Decodable {
                var code: String
                var message: String
            }
            var error: Detail
        }
        if let body = try? JSONDecoder().decode(Body.self, from: data) {
            return .server(code: body.error.code, message: body.error.message)
        }
        return .httpStatus(status)
    }

    /// Maps queue-operation failures onto the typed `RemoteQueueError` screens already handle:
    /// no session or a host without playback means the queue is unavailable, a stale revision
    /// means it changed under the caller.
    static func queueError(_ error: Error) -> Error {
        guard case RemoteAPIError.server(let code, _) = error else { return error }
        switch code {
        case "not_found", "capability_unavailable", "queue_unavailable":
            return RemoteQueueError.unavailable
        case "revision_conflict", "precondition_failed", "queue_changed":
            return RemoteQueueError.changed
        default:
            return error
        }
    }
}

extension ContractSchemas.TrackSource {
    var isYouTube: Bool {
        if case .youtube = self { return true }
        return false
    }
}

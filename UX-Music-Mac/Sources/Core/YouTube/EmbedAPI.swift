import Foundation
import OpenAPIRuntime
import UXMAPIClient
import UXMAPITypes

/// The embed operations of the contract the Mac uses. The real implementation is generated-client backed.
protocol EmbedAPI: Sendable {
    /// `getTrack`: the video of a YouTube track, or `nil` when the track is not one.
    func youTubeSource(trackID: String) async throws -> EmbedTrackSource?
    /// `beginEmbedSession`: attaches the embed as the playback session's engine and returns the page to load.
    func begin(videoID: String, playbackSessionID: String) async throws -> EmbedDescriptor
    /// `reportEmbedEngine`.
    func report(_ report: EmbedEngineReport) async throws
    /// `endEmbedSession`.
    func end(sessionID: String) async throws
    /// `listPlaybackDirectives`: the directives Go has sent this engine, in order (a kind the embed cannot carry out has no action).
    func pendingDirectives(playbackSessionID: String, engineInstanceID: String) async throws -> [EmbedDirective]
    /// `subscribeEvents` on the engine topic's directive lane, for this engine only; the stream ends when Go closes it.
    func directiveFrames(engineInstanceID: String) async throws -> AsyncStream<ContractEventFrame>
}

struct GeneratedEmbedAPI: EmbedAPI {
    let client: Client
    private let transport: ContractTransport

    init(transport: ContractTransport) {
        self.transport = transport
        client = ContractClient.make(transport: transport)
    }

    func pendingDirectives(playbackSessionID: String, engineInstanceID: String) async throws -> [EmbedDirective] {
        try await call {
            var directives: [EmbedDirective] = []
            var cursor: String?
            var requestedCursors: Set<String> = []
            repeat {
                let page = try await client.listPlaybackDirectives(.init(path: .init(id: playbackSessionID), query: .init(cursor: cursor, limit: 200))).ok.body.json.result
                for item in page.items where item.engineInstanceId == engineInstanceID {
                    directives.append(EmbedDirective(directiveID: item.directiveId, directiveSequence: item.directiveSequence,
                                                     engineInstanceID: item.engineInstanceId, action: Self.action(of: item.action)))
                }
                cursor = page.nextCursor
                // A faulty backend can hand back an empty or already-seen cursor forever; only a
                // cursor that actually advances the scan may continue it.
                guard let next = cursor, !next.isEmpty, requestedCursors.insert(next).inserted else { break }
            } while cursor != nil
            return directives
        }
    }

    func directiveFrames(engineInstanceID: String) async throws -> AsyncStream<ContractEventFrame> {
        try await transport.subscribe(topics: ["engine"], lanes: ["directive"], engineInstanceID: engineInstanceID).frames
    }

    private static func action(of action: Components.Schemas.DirectiveAction) -> EmbedDirective.Action? {
        switch action {
        case .play: .play
        case .pause: .pause
        case .stop: .stop
        case .seek(let seek): .seek(seek.positionSeconds)
        default: nil
        }
    }

    func youTubeSource(trackID: String) async throws -> EmbedTrackSource? {
        try await call {
            let track = try await client.getTrack(.init(path: .init(id: trackID))).ok.body.json.result
            guard case .youtube(let source) = track.source else { return nil }
            return EmbedTrackSource(videoID: source.videoId, hasVideo: source.presentationHint == .video)
        }
    }

    func begin(videoID: String, playbackSessionID: String) async throws -> EmbedDescriptor {
        try await call {
            let body = Components.Schemas.EmbedSessionCreate(videoId: videoID, playbackSessionId: playbackSessionID)
            let descriptor = try await client.beginEmbedSession(.init(body: .json(body))).ok.body.json.result
            return EmbedDescriptor(sessionID: descriptor.sessionId, videoID: descriptor.officialVideoId,
                                   engineInstanceID: descriptor.engineInstanceId, authorityEpoch: descriptor.authorityEpoch,
                                   deviceSequence: descriptor.deviceSequence, documentURL: descriptor.documentUrl)
        }
    }

    func report(_ report: EmbedEngineReport) async throws {
        try await call {
            let observation = report.observation.map { observation in
                Components.Schemas.PlayObservation(
                    observationId: observation.observationID, originDeviceId: observation.originDeviceID,
                    deviceSequence: observation.deviceSequence, playbackSessionId: observation.playbackSessionID,
                    entryId: observation.entryID, trackId: observation.trackID, occurredAt: observation.occurredAt,
                    elapsedMilliseconds: observation.elapsedMilliseconds,
                    finishReason: .init(rawValue: observation.finishReason) ?? .unknown)
            }
            let failure = report.failureMessage.map {
                Components.Schemas.ApiError(code: .dependency_unavailable, message: $0, retryable: false)
            }
            let acknowledgement = report.directiveAck.map { ack in
                Components.Schemas.DirectiveAck(
                    directiveId: ack.directiveID, directiveSequence: ack.directiveSequence,
                    outcome: .init(rawValue: ack.outcome.rawValue) ?? .failed,
                    error: ack.failureMessage.map { Components.Schemas.ApiError(code: .dependency_unavailable, message: $0, retryable: false) })
            }
            let engineReport = Components.Schemas.EngineReport(
                kind: .init(rawValue: report.kind.rawValue) ?? .position, engineInstanceId: report.engineInstanceID,
                authorityEpoch: report.authorityEpoch, deviceSequence: report.deviceSequence,
                positionSeconds: report.positionSeconds, directiveAck: acknowledgement, observation: observation, error: failure)
            let body = Components.Schemas.EmbedEngineReport(
                sessionId: report.sessionID, state: .init(rawValue: report.state.rawValue) ?? .active, report: engineReport)
            _ = try await client.reportEmbedEngine(.init(path: .init(id: report.sessionID), body: .json(body))).ok
        }
    }

    func end(sessionID: String) async throws {
        try await call {
            _ = try await client.endEmbedSession(.init(path: .init(id: sessionID), body: .json(.init(id: sessionID)))).ok
        }
    }

    /// Unwraps the generated client's `ClientError` so callers see `ContractError` / `ContractFailure`.
    private func call<Value>(_ work: () async throws -> Value) async throws -> Value {
        do {
            return try await work()
        } catch {
            if let failure = ContractError.failure(in: error) { throw ContractError.failure(failure) }
            if ContractError.isCancellation(error) { throw CancellationError() }
            if let client = error as? ClientError { throw client.underlyingError }
            throw error
        }
    }
}

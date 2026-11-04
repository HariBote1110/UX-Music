import Foundation
import OpenAPIRuntime
import UXMAPIClient
import UXMAPITypes

/// `PlaybackAPI` over the generated client and the in-process transport.
struct GeneratedPlaybackAPI: PlaybackAPI {
    let client: Client

    init(transport: ContractTransport) { client = ContractClient.make(transport: transport) }

    func hostDeviceID() async throws -> String {
        try await call { try await client.getIdentity(.init()).ok.body.json.result.deviceId }
    }

    func createSession(targetDeviceID: String) async throws -> PlaybackSessionState {
        try await call {
            let body = Components.Schemas.PlaybackSessionCreate(targetDeviceId: targetDeviceID)
            return Self.state(try await client.createPlaybackSession(.init(body: .json(body))).ok.body.json.result)
        }
    }

    func session(id: String) async throws -> PlaybackSessionState {
        try await call { Self.state(try await client.getPlaybackSession(.init(path: .init(id: id))).ok.body.json.result) }
    }

    func replaceQueue(sessionID: String, expectedRevision: String, trackIDs: [String], startIndex: Int) async throws {
        try await call {
            let source = Components.Schemas.QueueSource.inlineTrackIds(.init(kind: .inlineTrackIds, trackIds: trackIDs))
            let body = Components.Schemas.QueueReplace(source: source, expectedRevision: expectedRevision, startTrackIndex: startIndex)
            _ = try await client.replaceQueue(.init(path: .init(id: sessionID), body: .json(body))).ok
        }
    }

    func send(_ control: PlaybackControl, sessionID: String, expectedRevision: String, idempotencyKey: String) async throws {
        try await call {
            let revision = expectedRevision, key = idempotencyKey
            let command: Components.Schemas.PlaybackCommand
            switch control {
            case .play: command = .play(.init(kind: .play, expectedRevision: revision, idempotencyKey: key))
            case .pause: command = .pause(.init(kind: .pause, expectedRevision: revision, idempotencyKey: key))
            case .stop: command = .stop(.init(kind: .stop, expectedRevision: revision, idempotencyKey: key))
            case .toggle: command = .toggle(.init(kind: .toggle, expectedRevision: revision, idempotencyKey: key))
            case .next: command = .next(.init(kind: .next, expectedRevision: revision, idempotencyKey: key))
            case .previous: command = .previous(.init(kind: .previous, expectedRevision: revision, idempotencyKey: key))
            case .jump(let entryID): command = .jump(.init(kind: .jump, expectedRevision: revision, idempotencyKey: key, entryId: entryID))
            case .seek(let seconds): command = .seek(.init(kind: .seek, expectedRevision: revision, idempotencyKey: key, positionSeconds: seconds))
            case .setVolume(let volume): command = .setVolume(.init(kind: .setVolume, expectedRevision: revision, idempotencyKey: key, volume: volume))
            }
            _ = try await client.commandPlayback(.init(path: .init(id: sessionID), body: .json(command))).ok
        }
    }

    func setPolicy(sessionID: String, expectedRevision: String, shuffle: Bool?, repeatMode: QueueLoopMode?) async throws {
        try await call {
            var body = Components.Schemas.QueuePolicyPatch(expectedRevision: expectedRevision)
            if let shuffle { body.shuffle = .set(.init(kind: .set, value: shuffle)) }
            if let repeatMode, let value = Components.Schemas.SetPlaybackSettingsDefaultRepeat.valuePayload(rawValue: repeatMode.rawValue) {
                body._repeat = .set(.init(kind: .set, value: value))
            }
            _ = try await client.setQueuePolicy(.init(path: .init(id: sessionID), body: .json(body))).ok
        }
    }

    func queueEntries(sessionID: String) async throws -> [QueueEntryRef] {
        try await call {
            var entries: [QueueEntryRef] = []
            var cursor: String?
            repeat {
                let page = try await client.getQueue(.init(path: .init(id: sessionID), query: .init(cursor: cursor, limit: 200))).ok.body.json.result
                entries += page.items.map { QueueEntryRef(entryID: $0.entryId, trackID: $0.trackId) }
                cursor = page.nextCursor
            } while cursor != nil
            return entries
        }
    }

    // MARK: -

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

    private static func state(_ session: Components.Schemas.PlaybackSession) -> PlaybackSessionState {
        PlaybackSessionState(sessionID: session.sessionId, revision: session.revision,
                             phase: PlaybackPhase(rawValue: session.phase.rawValue) ?? .idle,
                             queueRevision: session.queueRevision,
                             shuffle: session.resolvedPolicy.shuffle,
                             repeatMode: QueueLoopMode(rawValue: session.resolvedPolicy._repeat.rawValue) ?? .off,
                             engineAttached: session.engineInstanceId != nil)
    }
}

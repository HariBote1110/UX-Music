import Foundation
import OpenAPIRuntime
import UXMAPIClient
import UXMAPITypes

/// `PlaybackAPI` over the generated client and the in-process transport.
struct GeneratedPlaybackAPI: PlaybackAPI, PlaybackProcessingAPI {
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

    func hostSession() async throws -> PlaybackSessionState? {
        try await call {
            let page = try await client.listPlaybackSessions(.init(query: .init(target: .host))).ok.body.json.result
            return page.items.first.map(Self.state)
        }
    }

    func replaceQueue(sessionID: String, expectedRevision: String, source: PlaybackSource, startIndex: Int) async throws {
        try await call {
            let wire: Components.Schemas.QueueSource
            switch source {
            case .tracks(let ids):
                wire = .inlineTrackIds(.init(kind: .inlineTrackIds, trackIds: ids))
            case .collection(let collection):
                switch collection.kind {
                case .album: wire = .album(.init(kind: .album, id: collection.id, revision: collection.revision))
                case .playlist: wire = .playlist(.init(kind: .playlist, id: collection.id, revision: collection.revision))
                case .recommendation: wire = .recommendation(.init(kind: .recommendation, id: collection.id, revision: collection.revision))
                }
            }
            let body = Components.Schemas.QueueReplace(source: wire, expectedRevision: expectedRevision, startTrackIndex: startIndex)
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
                let page = try await client.getQueue(.init(path: .init(id: sessionID), query: .init(cursor: cursor, limit: 200, order: .play))).ok.body.json.result
                entries += page.items.map { QueueEntryRef(entryID: $0.entryId, trackID: $0.trackId) }
                cursor = page.nextCursor
            } while cursor != nil
            return entries
        }
    }

    // MARK: - Settings, outputs, processing

    func setDefaultVolume(_ volume: Double) async throws {
        try await call {
            let current = try await client.getSettings(.init()).ok.body.json.result
            let playback = Components.Schemas.PlaybackSettingsPatch(defaultVolume: .set(.init(kind: .set, value: volume)))
            _ = try await client.updateSettings(.init(body: .json(.init(expectedRevision: current.revision, playback: playback)))).ok
        }
    }

    func listOutputs() async throws -> [OutputDevice] {
        try await call {
            var outputs: [OutputDevice] = []
            var cursor: String?
            repeat {
                let page = try await client.listOutputs(.init(query: .init(cursor: cursor, limit: 200))).ok.body.json.result
                // An output of a kind this build does not know is left out: nothing in the UI can show or select it.
                outputs += page.items.compactMap { item in
                    guard let kind = OutputKind(rawValue: item.kind.rawValue) else { return nil }
                    return OutputDevice(id: item.outputId, name: item.displayName, isDefault: item.isDefault, maxChannels: 0, kind: kind)
                }
                cursor = page.nextCursor
            } while cursor != nil
            return outputs
        }
    }

    func setOutput(sessionID: String, expectedRevision: String, outputID: String) async throws {
        try await call {
            let body = Components.Schemas.PlaybackOutputSet(expectedRevision: expectedRevision, outputId: outputID)
            _ = try await client.setPlaybackOutput(.init(path: .init(id: sessionID), body: .json(body))).ok
        }
    }

    func setEqualiser(sessionID: String, expectedRevision: String, payload: EqualiserBackendPayload) async throws {
        try await call {
            let playback = try await client.getSettings(.init()).ok.body.json.result.playback
            var equaliser = playback.equaliser
            equaliser.enabled = payload.active
            equaliser.preampDb = payload.preamp
            // As in `saveEqualiser`: when Go holds no bands, the graphic equaliser's ten are created,
            // otherwise the payload's gains would have nothing to land on and be silently dropped.
            if equaliser.bands.isEmpty {
                equaliser.bands = EqualiserMaths.bandFrequencies.map { .init(frequencyHz: $0, gainDb: 0, q: 1) }
            }
            for index in equaliser.bands.indices where payload.bands.indices.contains(index) { equaliser.bands[index].gainDb = payload.bands[index] }
            let processing = Components.Schemas.PlaybackProcessing(equaliser: equaliser, normalisation: playback.normalisation,
                                                                   liveCorrection: playback.liveCorrection, targetLufs: playback.targetLufs)
            let body = Components.Schemas.PlaybackProcessingSet(expectedRevision: expectedRevision, processing: processing)
            _ = try await client.setPlaybackProcessing(.init(path: .init(id: sessionID), body: .json(body))).ok
        }
    }

    func loadEqualiser() async throws -> EqualiserBackendPayload {
        try await call {
            let equaliser = try await client.getSettings(.init()).ok.body.json.result.playback.equaliser
            return EqualiserBackendPayload(active: equaliser.enabled, preamp: equaliser.preampDb, bands: equaliser.bands.map(\.gainDb))
        }
    }

    func saveEqualiser(_ payload: EqualiserBackendPayload) async throws {
        try await call {
            let current = try await client.getSettings(.init()).ok.body.json.result
            var equaliser = current.playback.equaliser
            equaliser.enabled = payload.active
            equaliser.preampDb = payload.preamp
            // Go's bands keep their frequency and Q; when it holds none, the graphic equaliser's ten are created.
            if equaliser.bands.isEmpty {
                equaliser.bands = EqualiserMaths.bandFrequencies.map { .init(frequencyHz: $0, gainDb: 0, q: 1) }
            }
            for index in equaliser.bands.indices where payload.bands.indices.contains(index) { equaliser.bands[index].gainDb = payload.bands[index] }
            let playback = Components.Schemas.PlaybackSettingsPatch(equaliser: .set(.init(kind: .set, value: equaliser)))
            _ = try await client.updateSettings(.init(body: .json(.init(expectedRevision: current.revision, playback: playback)))).ok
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
                             engineAttached: session.engineInstanceId != nil,
                             currentEntryID: session.currentEntryId, volume: session.volume,
                             outputID: session.outputId, durationSeconds: session.positionAnchor.durationMs.map { $0 / 1000 })
    }
}

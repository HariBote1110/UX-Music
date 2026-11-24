import Foundation

/// Go's phase of a playback session. Only Go moves it; the app reads it.
enum PlaybackPhase: String, Equatable, Sendable {
    case idle, preparing, playing, paused, stopped, interrupted
}

/// The parts of a `PlaybackSession` the Mac UI shows.
struct PlaybackSessionState: Equatable, Sendable {
    var sessionID: String
    var revision: String
    var phase: PlaybackPhase
    var queueRevision: String
    var shuffle: Bool
    var repeatMode: QueueLoopMode
    /// The host audio executor has claimed the session (`engineInstanceId` is set).
    var engineAttached: Bool
    /// The entry Go is playing (`currentEntryId`); nil when nothing is current.
    var currentEntryID: String? = nil
    /// The master volume Go holds; nil when the session does not report one.
    var volume: Double? = nil
    /// The logical output the session is claimed on (`outputId`, an id of `listOutputs`); nil when it has none.
    var outputID: String? = nil
    /// The length of the current track the position anchor reports (`durationMs`); nil when Go does not know it.
    var durationSeconds: Double? = nil
}

/// An album or playlist as a contract collection: Go pins `revision` before it builds the queue, so the
/// collection's own shuffle preference applies.
struct PlaybackCollection: Equatable, Sendable {
    enum Kind: String, Equatable, Sendable { case album, playlist, recommendation }
    let kind: Kind
    let id: String
    let revision: String
}

/// What `replaceQueue` is given: a collection Go resolves itself, or the tracks as listed.
enum PlaybackSource: Equatable, Sendable {
    case tracks([String])
    case collection(PlaybackCollection)
}

/// Finds the contract collection behind an album or playlist of the Mac's library (which keys them by name).
/// `nil` when Go does not know the collection.
protocol CollectionResolving: Sendable {
    func collection(for ref: CollectionRef, firstTrackID: String?) async throws -> PlaybackCollection?
}

/// One entry of Go's queue, in the order Go returned it.
struct QueueEntryRef: Equatable, Sendable {
    let entryID: String
    let trackID: String
}

/// A `commandPlayback` request. What each one does (including what `toggle` means in each phase) is Go's decision.
enum PlaybackControl: Equatable, Sendable {
    case play, pause, stop, toggle, next, previous
    case jump(entryID: String)
    case seek(seconds: Double)
    case setVolume(Double)
}

/// The playback operations of the contract the Mac app uses. The real implementation is generated-client backed;
/// tests use an in-memory fake.
protocol PlaybackAPI: Sendable {
    /// `getIdentity.deviceId`: the host device the session targets.
    func hostDeviceID() async throws -> String
    func createSession(targetDeviceID: String) async throws -> PlaybackSessionState
    func session(id: String) async throws -> PlaybackSessionState
    /// The open session that targets this host, if one exists (so a reconnect shows what is playing).
    func hostSession() async throws -> PlaybackSessionState?
    /// `replaceQueue`. Go decides the resulting order, shuffle and which entry starts; `startIndex` is an index into the source.
    func replaceQueue(sessionID: String, expectedRevision: String, source: PlaybackSource, startIndex: Int) async throws
    func send(_ control: PlaybackControl, sessionID: String, expectedRevision: String, idempotencyKey: String) async throws
    /// `setQueuePolicy`: a `nil` field is left as it is.
    func setPolicy(sessionID: String, expectedRevision: String, shuffle: Bool?, repeatMode: QueueLoopMode?) async throws
    /// Every page of `getQueue` in Go's play order.
    func queueEntries(sessionID: String) async throws -> [QueueEntryRef]
}

/// The settings, output and processing operations that sit next to playback. `GeneratedPlaybackAPI` provides them.
protocol PlaybackProcessingAPI: Sendable {
    /// `updateSettings` with `playback.defaultVolume`, on the settings revision Go reports.
    func setDefaultVolume(_ volume: Double) async throws
    /// `listOutputs`, in Go's order.
    func listOutputs() async throws -> [OutputDevice]
    func setOutput(sessionID: String, expectedRevision: String, outputID: String) async throws
    /// `setPlaybackProcessing`: Go's own bands (frequency and Q) keep their place, the Mac sets the switch and the gains.
    func setEqualiser(sessionID: String, expectedRevision: String, payload: EqualiserBackendPayload) async throws
    /// `getSettings`: the equaliser of `playback.equaliser` (the gains by band position).
    func loadEqualiser() async throws -> EqualiserBackendPayload
    /// `updateSettings` with `playback.equaliser`, so the equaliser survives a restart.
    func saveEqualiser(_ payload: EqualiserBackendPayload) async throws
}

/// Playback-related events, decoded from `EventEnvelope`s on the `playback`, `queue` and `outputs` topics.
enum PlaybackEvent: Equatable, Sendable {
    case queueChanged(sessionID: String, queueRevision: String, totalEntries: Int)
    /// `entryID == nil`: nothing is current any more.
    case transitioned(sessionID: String, entryID: String?, reason: String)
    /// The host's audio device list or system default output changed: the device list is listed again.
    case outputsChanged
    /// The stream closed, overflowed or carried something unknown: refetch the snapshot.
    case resync
}

enum PlaybackEventDecoder {
    private struct Header: Decodable {
        let kind: String
        let topic: String?
    }
    private struct Transition: Decodable {
        let sessionId: String
        let entryId: String?
        let reason: String
    }
    private struct QueueChange: Decodable {
        let sessionId: String
        let queueRevision: String
        let totalEntries: Int
    }
    private struct Wrapped<Payload: Decodable>: Decodable { let payload: Payload }

    /// `nil` for events that are not about playback. Anything on a playback topic that cannot be decoded asks for a resync.
    static func decode(_ data: Data) -> PlaybackEvent? {
        let decoder = JSONDecoder()
        guard let header = try? decoder.decode(Header.self, from: data) else { return .resync }
        let isPlayback = header.topic == "playback" || header.topic == "queue" || header.topic == "outputs"
            || header.kind.hasPrefix("playback.") || header.kind.hasPrefix("queue.") || header.kind.hasPrefix("outputs.")
        guard isPlayback else { return nil }
        switch header.kind {
        case "outputs.changed":
            return .outputsChanged
        case "playback.transitioned":
            guard let payload = try? decoder.decode(Wrapped<Transition>.self, from: data).payload else { return .resync }
            return .transitioned(sessionID: payload.sessionId, entryID: payload.entryId, reason: payload.reason)
        case "queue.changed":
            guard let payload = try? decoder.decode(Wrapped<QueueChange>.self, from: data).payload else { return .resync }
            return .queueChanged(sessionID: payload.sessionId, queueRevision: payload.queueRevision, totalEntries: payload.totalEntries)
        default:
            return .resync
        }
    }

    static func stream(from frames: AsyncStream<ContractEventFrame>) -> AsyncStream<PlaybackEvent> {
        AsyncStream { continuation in
            let task = Task {
                for await frame in frames {
                    switch frame {
                    case .data(let data):
                        if let event = decode(data) { continuation.yield(event) }
                    case .closed:
                        continuation.yield(.resync)
                    }
                }
                continuation.finish()
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }
}

enum PlaybackEventSource {
    /// The topics the playback subscription asks Go for: the session and queue, and the host's outputs.
    static let topics = ["playback", "queue", "outputs"]

    /// Events for as long as the consumer listens. When Go closes a subscription (overflow, scope change) the
    /// stream asks for a resync and subscribes again after `retryDelay`.
    static func stream(retryDelay: Duration = .seconds(1), subscribe: @escaping @Sendable () async throws -> ContractSubscription) -> AsyncStream<PlaybackEvent> {
        AsyncStream { continuation in
            let task = Task {
                while !Task.isCancelled {
                    do {
                        let subscription = try await subscribe()
                        // Anything that changed between the consumer's snapshot and this subscription
                        // taking effect was never delivered, so every (re)subscription asks for a resync.
                        continuation.yield(.resync)
                        for await event in PlaybackEventDecoder.stream(from: subscription.frames) { continuation.yield(event) }
                    } catch is CancellationError {
                        break
                    } catch {
                        // Not started yet or shutting down; try again.
                    }
                    try? await Task.sleep(for: retryDelay)
                }
                continuation.finish()
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }
}

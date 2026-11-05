import Foundation

/// Reads an `engine.directive` event frame (an envelope whose `payload` is the directive) or one directive of the pending list.
enum EmbedDirectiveDecoder {
    private struct Envelope: Decodable { let payload: Wire? }
    private struct Wire: Decodable {
        struct Action: Decodable {
            let kind: String
            let positionSeconds: Double?
        }
        let kind: String
        let directiveId: String
        let directiveSequence: Sequence
        let engineInstanceId: String
        let action: Action
    }
    /// Sequences are decimal strings in the contract; a bare number is accepted too.
    private struct Sequence: Decodable {
        let text: String
        init(from decoder: any Decoder) throws {
            let container = try decoder.singleValueContainer()
            if let text = try? container.decode(String.self) { self.text = text } else { text = String(try container.decode(UInt64.self)) }
        }
    }

    /// `nil` unless the frame is an `engine.directive`.
    static func decode(_ data: Data) -> EmbedDirective? {
        guard let wire = try? JSONDecoder().decode(Envelope.self, from: data).payload, wire.kind == "engine.directive" else { return nil }
        return EmbedDirective(directiveID: wire.directiveId, directiveSequence: wire.directiveSequence.text,
                              engineInstanceID: wire.engineInstanceId, action: action(kind: wire.action.kind, position: wire.action.positionSeconds))
    }

    static func action(kind: String, position: Double?) -> EmbedDirective.Action? {
        switch kind {
        case "play": .play
        case "pause": .pause
        case "stop": .stop
        case "seek": position.map { .seek($0) }
        default: nil
        }
    }
}

/// Carries out the play / pause / stop / seek directives Go sends the embedded player, mirroring the Wails renderer's
/// `embed-session.ts`: directives arrive on the engine's directive stream, run one at a time in the order they came, and each
/// is acknowledged (failed when running it throws). Other engines' directives, repeats, and kinds the player cannot carry out are
/// ignored. When the stream is lost and reopened, the pending directives are read once and run too.
@MainActor
final class EmbedDirectiveFollower {
    private let engineInstanceID: String
    private let retryDelay: Duration
    private let open: @MainActor () async throws -> AsyncStream<ContractEventFrame>
    private let pending: @MainActor () async throws -> [EmbedDirective]
    private let execute: @MainActor (EmbedDirective.Action) async throws -> Void
    private let acknowledge: @MainActor (EmbedDirective, Bool) -> Void

    private var loop: Task<Void, Never>?
    private var executing: Task<Void, Never>?
    private var seen: Set<String> = []
    private var stopped = false

    init(engineInstanceID: String, retryDelay: Duration = .seconds(1),
         open: @escaping @MainActor () async throws -> AsyncStream<ContractEventFrame>,
         pending: @escaping @MainActor () async throws -> [EmbedDirective],
         execute: @escaping @MainActor (EmbedDirective.Action) async throws -> Void,
         acknowledge: @escaping @MainActor (EmbedDirective, Bool) -> Void) {
        self.engineInstanceID = engineInstanceID
        self.retryDelay = retryDelay
        self.open = open
        self.pending = pending
        self.execute = execute
        self.acknowledge = acknowledge
    }

    func start() {
        guard loop == nil else { return }
        loop = Task { @MainActor [weak self] in
            var recovering = false
            while let self, !Task.isCancelled, !stopped {
                do {
                    let frames = try await open()
                    if recovering { await catchUp() }
                    recovering = true
                    for await frame in frames {
                        guard !stopped, !Task.isCancelled else { return }
                        guard case .data(let data) = frame else { break }
                        if let directive = EmbedDirectiveDecoder.decode(data) { enqueue(directive) }
                    }
                } catch is CancellationError {
                    return
                } catch {
                    recovering = true
                }
                try? await Task.sleep(for: retryDelay)
            }
        }
    }

    /// Ends the follow: nothing more is read or run.
    func stop() {
        stopped = true
        loop?.cancel()
        loop = nil
    }

    /// Waits until every directive queued so far has run and been acknowledged.
    func settle() async { await executing?.value }

    private func catchUp() async {
        guard let directives = try? await pending() else { return }
        directives.forEach(enqueue)
    }

    private func enqueue(_ directive: EmbedDirective) {
        guard !stopped, directive.engineInstanceID == engineInstanceID, let action = directive.action, seen.insert(directive.directiveID).inserted else { return }
        let previous = executing
        executing = Task { @MainActor [weak self] in
            await previous?.value
            guard let self, !stopped else { return }
            var applied = true
            do { try await execute(action) } catch { applied = false }
            acknowledge(directive, applied)
        }
    }
}

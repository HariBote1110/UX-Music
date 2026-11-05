import Foundation

/// Reports what the embedded player does to Go (`reportEmbedEngine`), under the engine and epoch of the session's
/// descriptor. Reports go out one at a time in the order they were made; the first carries the descriptor's sequence
/// and each next one the following number.
@MainActor
final class EmbedReporter {
    private let api: any EmbedAPI
    private let descriptor: EmbedDescriptor
    private let target: EmbedTarget
    private let now: () -> Date
    private let makeID: () -> String
    private let startedAt: Date
    private var nextSequence: UInt64
    private var tail: Task<Void, Never>?
    private var ended = false

    /// Called with the text of every refused call, so the window can show it as a toast.
    var errorReporter: (@MainActor (String) -> Void)?

    init(api: any EmbedAPI, descriptor: EmbedDescriptor, target: EmbedTarget,
         now: @escaping () -> Date = Date.init, makeID: @escaping () -> String = { UUID().uuidString }) {
        self.api = api
        self.descriptor = descriptor
        self.target = target
        self.now = now
        self.makeID = makeID
        self.startedAt = now()
        self.nextSequence = UInt64(descriptor.deviceSequence) ?? 1
    }

    func report(_ kind: EmbedReportKind) {
        guard !ended else { return }
        let sequence = String(nextSequence)
        nextSequence &+= 1
        let report = makeReport(kind, sequence: sequence)
        chain { [api] in try await api.report(report) }
    }

    /// Ends the session at Go once the reports made so far have gone out; later reports are dropped.
    func end() {
        guard !ended else { return }
        ended = true
        chain { [api, sessionID = descriptor.sessionID] in try await api.end(sessionID: sessionID) }
    }

    /// Waits until every report and the end call made so far have finished.
    func settle() async { await tail?.value }

    private func chain(_ work: @escaping @Sendable () async throws -> Void) {
        let previous = tail
        tail = Task { @MainActor [weak self] in
            await previous?.value
            do { try await work() } catch { self?.errorReporter?(error.localizedDescription) }
        }
    }

    private func makeReport(_ kind: EmbedReportKind, sequence: String) -> EmbedEngineReport {
        func build(_ kind: EmbedEngineReport.Kind, position: Double, observation: EmbedObservation? = nil, failure: String? = nil,
                   ack: EmbedDirectiveAck? = nil) -> EmbedEngineReport {
            EmbedEngineReport(sessionID: descriptor.sessionID, state: kind == .failed ? .failed : .active, kind: kind,
                              engineInstanceID: descriptor.engineInstanceID, authorityEpoch: descriptor.authorityEpoch,
                              deviceSequence: sequence, positionSeconds: max(0, position), observation: observation, failureMessage: failure,
                              directiveAck: ack)
        }
        switch kind {
        case .started(let position): return build(.started, position: position)
        case .paused(let position): return build(.paused, position: position)
        case .position(let position): return build(.position, position: position)
        case .failed(let code): return build(.failed, position: 0, failure: "YouTube player error \(code)")
        case .directiveAck(let directiveID, let directiveSequence, let applied):
            let ack = EmbedDirectiveAck(directiveID: directiveID, directiveSequence: directiveSequence, outcome: applied ? .applied : .failed,
                                        failureMessage: applied ? nil : "The embedded player could not carry out the directive")
            return build(.directiveAck, position: 0, ack: ack)
        case .ended(let position):
            let moment = now()
            let observation = EmbedObservation(
                observationID: "obs_" + makeID(), originDeviceID: target.deviceID, deviceSequence: sequence,
                playbackSessionID: target.playbackSessionID, entryID: target.entryID, trackID: target.trackID, occurredAt: moment,
                elapsedMilliseconds: max(0, Int((moment.timeIntervalSince(startedAt) * 1000).rounded())), finishReason: "ended")
            return build(.ended, position: position, observation: observation)
        }
    }
}

import Foundation
import UXMAPIClient
import UXMAPITypes

// The calls behind `OfflinePlanHosting`: a session targeting this phone, a plan Go builds from its
// queue, and the transfer / activation / report steps for that plan. Everything the device does
// with a plan is one of these contract operations.
extension RemoteAPIClient {
    /// The open playback session that targets this device, created when none exists. It is kept
    /// apart from the session the Remote tab controls (that one targets the desktop).
    private func ownSession() async throws -> ContractSchemas.PlaybackSession {
        let page = try await call { api in
            try await api.listPlaybackSessions(.init(query: .init(limit: 50))).ok.body.json.result
        }
        if let open = page.items.first(where: { $0.state == .open && $0.targetDeviceId == deviceId }) {
            return open
        }
        return try await call { api in
            try await api.createPlaybackSession(.init(body: .json(.init(targetDeviceId: deviceId)))).ok.body.json.result
        }
    }

    private func refreshed(_ session: ContractSchemas.PlaybackSession) async throws -> ContractSchemas.PlaybackSession {
        try await call { api in
            try await api.getPlaybackSession(.init(path: .init(id: session.sessionId))).ok.body.json.result
        }
    }

    /// Asks Go for a plan: the queue is replaced with the request's tracks (Go resolves order and
    /// the tapped position), the repeat / shuffle choices are set, then Go builds the plan.
    func createOfflinePlan(_ request: OfflinePlanRequest) async throws -> OfflinePlanBundle {
        var session = try await ownSession()
        let source: ContractSchemas.QueueSource
        switch request.source {
        case .trackIds(let ids):
            source = .inlineTrackIds(.init(kind: .inlineTrackIds, trackIds: ids))
        }
        _ = try await call { api in
            try await api.replaceQueue(.init(
                path: .init(id: session.sessionId),
                body: .json(.init(source: source, expectedRevision: session.revision, startTrackIndex: request.startTrackIndex))
            )).ok.body.json.result
        }
        session = try await refreshed(session)
        let repeatMode = ContractSchemas.SetPlaybackSettingsDefaultRepeat.valuePayload(rawValue: request.repeatMode.rawValue) ?? .off
        let shuffle = request.shuffle.map { ContractSchemas.BooleanPatch.set(.init(kind: .set, value: $0)) }
        _ = try await call { api in
            try await api.setQueuePolicy(.init(
                path: .init(id: session.sessionId),
                body: .json(.init(
                    expectedRevision: session.revision,
                    shuffle: shuffle,
                    _repeat: .set(.init(kind: .set, value: repeatMode))
                ))
            )).ok.body.json.result
        }
        session = try await refreshed(session)
        let accepted = try await call { api in
            try await api.createOfflinePlaybackPlan(.init(body: .json(.init(
                sessionId: session.sessionId,
                targetDeviceId: deviceId,
                targetKind: .iPhone,
                source: source,
                engineProfile: .init(
                    kind: .iPhone,
                    acceptedProfiles: [request.profile],
                    supportedActions: ContractSchemas.OfflineAction.allCases.map(\.rawValue)
                )
            )))).accepted.body.json.result
        }
        let job = try await finish(accepted)
        guard case .offlinePlanBuildResult(let built)? = job.result else {
            throw RemoteAPIError.server(code: "internal_error", message: "The desktop returned no offline plan.")
        }
        return try await fetchOfflinePlan(id: built.planRef.cursor)
    }

    /// Has the host apply a revision to `base` (`reviseOfflinePlaybackPlan`) and reads the new plan
    /// it made. A stale, expired, retired or already revised base and a refused edit come back as
    /// `OfflineRevisionError`.
    func reviseOfflinePlan(
        _ base: OfflinePlanBundle,
        with revision: ContractSchemas.OfflinePlaybackPlanRevision
    ) async throws -> OfflinePlanBundle {
        let revised: ContractSchemas.OfflinePlaybackPlan
        do {
            revised = try await call { api in
                try await api.reviseOfflinePlaybackPlan(.init(
                    path: .init(id: base.plan.planId),
                    body: .json(revision)
                )).ok.body.json.result
            }
        } catch RemoteAPIError.server(let code, _) where code == "precondition_failed" {
            throw OfflineRevisionError.preconditionFailed
        } catch RemoteAPIError.server(let code, let message) where code == "invalid_request" {
            throw OfflineRevisionError.invalidRequest(message)
        }
        return try await fetchOfflinePlan(id: revised.planId)
    }

    private func fetchOfflinePlan(id: String) async throws -> OfflinePlanBundle {
        let plan = try await call { api in
            try await api.getOfflinePlaybackPlan(.init(path: .init(id: id))).ok.body.json.result
        }
        let entries = try await allPages { cursor, revision in
            let page = try await self.call { api in
                try await api.listOfflinePlanEntries(.init(
                    path: .init(id: id),
                    query: .init(cursor: cursor, limit: Self.pageSize, planRevision: plan.planRevision)
                )).ok.body.json.result
            }
            return (page.items, page.nextCursor, page.revision)
        }
        let transitions = try await allPages { cursor, revision in
            let page = try await self.call { api in
                try await api.listOfflinePlanTransitions(.init(
                    path: .init(id: id),
                    query: .init(cursor: cursor, limit: Self.pageSize, planRevision: plan.planRevision)
                )).ok.body.json.result
            }
            return (page.items, page.nextCursor, page.revision)
        }
        return OfflinePlanBundle(plan: plan, entries: entries, transitions: transitions)
    }

    func acknowledgeOfflinePlan(_ bundle: OfflinePlanBundle, receipts: [ContractSchemas.AssetReceipt]) async throws {
        _ = try await call { api in
            try await api.ackOfflinePlaybackPlan(.init(
                path: .init(id: bundle.plan.planId),
                body: .json(.init(
                    executionEpoch: bundle.plan.executionEpoch,
                    manifestHash: bundle.plan.manifestHash,
                    assetReceipts: receipts
                ))
            )).ok.body.json.result
        }
    }

    /// Activates the plan and returns the device sequence number the host expects it to start from.
    func activateOfflinePlan(_ bundle: OfflinePlanBundle) async throws -> UInt64 {
        _ = try await call { api in
            try await api.activateOfflinePlaybackPlan(.init(
                path: .init(id: bundle.plan.planId),
                body: .json(.init(expectedRevision: bundle.plan.planRevision, targetDeviceId: deviceId))
            )).ok.body.json.result
        }
        let session = try await call { api in
            try await api.getPlaybackSession(.init(path: .init(id: bundle.plan.sessionId))).ok.body.json.result
        }
        return session.offlineExecution.flatMap { UInt64($0.startingDeviceSequence) } ?? 1
    }

    func reportOfflineBatch(_ batch: ContractSchemas.OfflineReconcileBatch, sessionId: String) async throws {
        _ = try await call { api in
            try await api.reportPlaybackEngine(.init(
                path: .init(id: sessionId),
                body: .json(.offline(batch))
            )).ok.body.json.result
        }
    }

    func retireOfflinePlan(_ bundle: OfflinePlanBundle) async throws {
        _ = try await call { api in
            try await api.retireOfflinePlaybackPlan(.init(
                path: .init(id: bundle.plan.planId),
                body: .json(.init(expectedRevision: bundle.plan.planRevision))
            )).ok.body.json.result
        }
    }

    /// Has the host prepare the `profile` rendition of `trackIds` (`downloadTracks`) so
    /// `resolveMedia` can lease it. Fails only when the whole job fails; per-track availability is
    /// `resolveMedia`'s answer.
    func prepareDownload(trackIds: [String], profile: ContractSchemas.MediaProfile = .original) async throws {
        let host = try await fetchIdentity()
        let accepted = try await call { api in
            try await api.downloadTracks(.init(body: .json(.init(
                trackIds: trackIds, targetDeviceId: host.deviceId, profile: profile, pin: false
            )))).accepted.body.json.result
        }
        _ = try await finish(accepted)
    }
}

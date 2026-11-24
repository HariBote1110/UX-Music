import Foundation
import OpenAPIRuntime
import UXMAPIClient
import UXMAPITypes

/// The 同期 screen's contract calls: discovery, pairing, sync runs, the cache policy and device removal. Go does the
/// work; this maps the generated types to the plain values the store and the pure logic use.
struct ContractSyncAPI: Sendable {
    let client: Client
    let waiter: ContractJobWaiter

    init(transport: ContractTransport) {
        client = ContractClient.make(transport: transport)
        waiter = ContractJobWaiter(client: client, transport: transport)
    }

    /// `discoverDevices`: the devices found on the LAN within `timeoutMilliseconds`.
    func discover(timeoutMilliseconds: Int) async throws -> [SyncCandidateRecord] {
        try await call {
            let body = Components.Schemas.DiscoveryRequest(timeoutMilliseconds: timeoutMilliseconds)
            let job = try await client.discoverDevices(.init(body: .json(body))).accepted.body.json.result
            let items = try await waiter.finish(job)
            return items.compactMap { item -> SyncCandidateRecord? in
                guard item.status.rawValue == "succeeded", case .discoveryItemResult(let result)? = item.result else { return nil }
                let candidate = result.candidate
                return SyncCandidateRecord(deviceId: candidate.deviceId, displayName: candidate.displayName, roles: candidate.roles.map(\.rawValue))
            }
        }
    }

    /// `listDevices`: every device the contract remembers, read through all pages.
    func devices() async throws -> [SyncDeviceRecord] {
        try await call {
            var records: [SyncDeviceRecord] = []
            var cursor: String?
            repeat {
                let page = try await client.listDevices(.init(query: .init(cursor: cursor, limit: 200))).ok.body.json.result
                records += page.items.map { device in
                    SyncDeviceRecord(deviceId: device.deviceId, displayName: device.displayName, roles: device.roles.map(\.rawValue),
                                     revoked: device.revokedAt != nil)
                }
                cursor = page.nextCursor
            } while cursor != nil
            return records
        }
    }

    /// `getNetworkStatus`: the ids of the peers Go can reach now.
    func reachableDeviceIDs() async throws -> Set<String> {
        try await call {
            let status = try await client.getNetworkStatus(.init()).ok.body.json.result
            return Set((status.peers ?? []).filter(\.reachable).map(\.deviceId))
        }
    }

    /// `pairPeer` for one address. Returns the id of the device paired; throws the job's failure otherwise.
    func pair(address: String, spkiFingerprint: String, invitationID: String, secret: String) async throws -> String {
        try await call {
            let body = Components.Schemas.PeerPairingRequest(address: address, spkiFingerprint: spkiFingerprint, invitationId: invitationID, secret: secret)
            let job = try await client.pairPeer(.init(body: .json(body))).accepted.body.json.result
            let ended = try await waiter.wait(job.jobId)
            guard ended.status.rawValue == "succeeded", case .peerPairingResult(let result)? = ended.result else {
                throw ContractJobWaiter.failure(of: ended)
            }
            return result.deviceId
        }
    }

    /// `runSync` with one peer. `progress` gets each update the job reports. The summary is over every transfer item, and
    /// includes the run's pause when it paused.
    func runSync(peerID: String, direction: SyncTransferDirection, encoding: UXSyncSettings.EncodingMode,
                 progress: @escaping @Sendable (SyncProgressSnapshot) async -> Void) async throws -> SyncRunSummary {
        try await call {
            guard let format = Components.Schemas.DiscEncoding.formatPayload(rawValue: encoding.format),
                  let directionPayload = Components.Schemas.SyncRunCreate.directionPayload(rawValue: direction.rawValue) else {
                throw ContractError.unsupported("runSync \(direction.rawValue) \(encoding.format)")
            }
            let body = Components.Schemas.SyncRunCreate(peerIds: [peerID], direction: directionPayload, catalogueOnly: false,
                                                        encoding: .init(format: format, bitrateKbps: encoding.bitrateKbps))
            let job = try await client.runSync(.init(body: .json(body))).accepted.body.json.result
            let ended = try await waiter.wait(job.jobId, onProgress: progress)
            let items = try await waiter.items(of: job.jobId)
            // A run that failed, was cancelled or was interrupted is not a success however many items it
            // recorded before stopping; the summary is only for runs that ended (or partially ended).
            if ["failed", "cancelled", "interrupted"].contains(ended.status.rawValue) {
                throw ContractJobWaiter.failure(of: ended)
            }
            var tallies = items.compactMap { item -> SyncItemTally? in
                guard case .syncTransferItemResult(let result)? = item.result else { return nil }
                return SyncItemTally(imported: result.imported, deferred: result.deferred, rejected: result.rejected,
                                     pauseReason: result.pauseReason?.rawValue)
            }
            if case .syncRunResult(let run)? = ended.result, let reason = run.pauseReason {
                tallies.append(SyncItemTally(imported: 0, deferred: 0, rejected: 0, pauseReason: reason.rawValue))
            }
            return SyncRunSummary(items: tallies)
        }
    }

    /// `revokeDevice`: removes a paired device.
    func revoke(deviceID: String) async throws {
        try await call {
            _ = try await client.revokeDevice(.init(path: .init(id: deviceID), body: .json(.init(id: deviceID)))).ok.body.json.result
        }
    }

    /// `getCache`: the storage settings and the revision a change must quote.
    func cache() async throws -> StorageRecord {
        try await call {
            let state = try await client.getCache(.init()).ok.body.json.result
            return StorageRecord(state: state)
        }
    }

    /// `setCachePolicy` on `record.revision`. Go answers with the settings after the change, or refuses a stale revision.
    func saveCache(_ record: StorageRecord) async throws -> StorageRecord {
        try await call {
            guard let eviction = Components.Schemas.SetCachePolicyEvictionPolicy.valuePayload(rawValue: record.evictionPolicy),
                  let profile = Components.Schemas.MediaProfile(rawValue: record.preferredProfile) else {
                throw ContractError.unsupported("cachePolicy \(record.evictionPolicy) \(record.preferredProfile)")
            }
            let patch = Components.Schemas.CachePolicyPatch(
                expectedRevision: record.revision,
                minimumFreeBytes: .set(.init(kind: .set, value: record.minimumFreeBytes)),
                evictionPolicy: .set(.init(kind: .set, value: eviction)),
                preferredProfile: .set(.init(kind: .set, value: profile)))
            let state = try await client.setCachePolicy(.init(body: .json(patch))).ok.body.json.result
            return StorageRecord(state: state)
        }
    }

    /// Maps a contract failure through the generated client's wrapper, as the other contract backends do.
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

/// The storage settings the 保存 tab shows: the revision and the cache policy as the contract holds them.
struct StorageRecord: Equatable, Sendable {
    let revision: String
    let evictionPolicy: String
    let minimumFreeBytes: String
    let preferredProfile: String

    init(revision: String, evictionPolicy: String, minimumFreeBytes: String, preferredProfile: String) {
        self.revision = revision
        self.evictionPolicy = evictionPolicy
        self.minimumFreeBytes = minimumFreeBytes
        self.preferredProfile = preferredProfile
    }

    init(state: Components.Schemas.CacheState) {
        self.init(revision: state.revision, evictionPolicy: state.policy.evictionPolicy.rawValue,
                  minimumFreeBytes: state.policy.minimumFreeBytes, preferredProfile: state.policy.preferredProfile.rawValue)
    }
}

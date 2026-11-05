import CryptoKit
import Foundation
import UXMAPITypes

/// `OfflinePlanHosting` over the app's connection: each call runs against the current desktop with
/// the same failover as every other request.
@MainActor
final class ContractOfflineHost: OfflinePlanHosting {
    private unowned let model: AppModel

    init(model: AppModel) {
        self.model = model
    }

    func isReachable() async -> Bool {
        do {
            _ = try await model.withFailover { client in try await client.fetchIdentity(timeout: 3) }
            return true
        } catch {
            return false
        }
    }

    func createPlan(_ request: OfflinePlanRequest) async throws -> OfflinePlanBundle {
        try await model.withFailover { try await $0.createOfflinePlan(request) }
    }

    func acknowledge(_ bundle: OfflinePlanBundle, receipts: [ContractSchemas.AssetReceipt]) async throws {
        try await model.withFailover { try await $0.acknowledgeOfflinePlan(bundle, receipts: receipts) }
    }

    func activate(_ bundle: OfflinePlanBundle) async throws -> UInt64 {
        try await model.withFailover { try await $0.activateOfflinePlan(bundle) }
    }

    func report(_ batch: ContractSchemas.OfflineReconcileBatch, sessionId: String) async throws {
        try await model.withFailover { try await $0.reportOfflineBatch(batch, sessionId: sessionId) }
    }

    func retire(_ bundle: OfflinePlanBundle) async throws {
        try await model.withFailover { try await $0.retireOfflinePlan(bundle) }
    }

    func revise(_ base: OfflinePlanBundle, with revision: ContractSchemas.OfflinePlaybackPlanRevision) async throws -> OfflinePlanBundle {
        try await model.withFailover { try await $0.reviseOfflinePlan(base, with: revision) }
    }
}

enum OfflineAssetError: Error, Equatable {
    case songUnknown(trackId: String)
    case verificationFailed(trackId: String)
}

/// `OfflineAssetStoring` over the downloaded-tracks folder: a manifest entry is satisfied by the
/// downloaded file when its size and SHA-256 match what Go wrote in the manifest; otherwise the
/// file is fetched again.
@MainActor
final class DownloadedAssetStore: OfflineAssetStoring {
    private let downloadManager: DownloadManager
    private let songLookup: (String) -> Song?
    private let download: (Song) async -> Void

    init(downloadManager: DownloadManager, songLookup: @escaping (String) -> Song?, download: @escaping (Song) async -> Void) {
        self.downloadManager = downloadManager
        self.songLookup = songLookup
        self.download = download
    }

    func localSong(trackId: String) -> Song? {
        guard let song = downloadManager.downloadedSongs[trackId] else { return nil }
        return song.withPath(downloadManager.localPathString(songId: trackId))
    }

    func ensureAsset(for entry: ContractSchemas.OfflineManifestEntry) async throws -> ContractSchemas.AssetReceipt {
        if matches(entry) { return receipt(for: entry) }
        guard let song = songLookup(entry.trackId) else { throw OfflineAssetError.songUnknown(trackId: entry.trackId) }
        downloadManager.remove(songId: entry.trackId)
        await download(song)
        guard matches(entry) else { throw OfflineAssetError.verificationFailed(trackId: entry.trackId) }
        return receipt(for: entry)
    }

    private func receipt(for entry: ContractSchemas.OfflineManifestEntry) -> ContractSchemas.AssetReceipt {
        .init(assetId: entry.assetId, sha256: entry.sha256, byteSize: entry.byteSize)
    }

    private func matches(_ entry: ContractSchemas.OfflineManifestEntry) -> Bool {
        guard downloadManager.isDownloaded(songId: entry.trackId) else { return false }
        let url = URL(fileURLWithPath: downloadManager.localPathString(songId: entry.trackId))
        guard let size = (try? FileManager.default.attributesOfItem(atPath: url.path))?[.size] as? NSNumber,
              String(size.uint64Value) == entry.byteSize,
              let hash = Self.sha256(of: url)
        else { return false }
        return hash == entry.sha256
    }

    static func sha256(of url: URL) -> String? {
        guard let handle = try? FileHandle(forReadingFrom: url) else { return nil }
        defer { try? handle.close() }
        var hasher = SHA256()
        while let chunk = try? handle.read(upToCount: 1 << 20), !chunk.isEmpty {
            hasher.update(data: chunk)
        }
        return hasher.finalize().map { String(format: "%02x", $0) }.joined()
    }
}

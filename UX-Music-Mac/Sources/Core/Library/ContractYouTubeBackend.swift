import Foundation
import UXMAPIClient
import UXMAPITypes

// P4-K6-M7: adding a YouTube link and importing a playlist. Both are jobs Go runs: the result is read back when the job ends.
// Only official embed playback remains, so no caption choice is sent (the captions no longer produce lyrics).

/// The YouTube writes the Mac makes. `ContractYouTubeBackend` is the app's; tests stand in for it.
protocol YouTubeLibraryBackend: Sendable {
    /// `resolveYouTube` for the link, then `registerYouTube` with the resolution job's id.
    func add(url: String) async throws -> YouTubeAddOutcome
    /// `importYouTubePlaylist` for the playlist link. The skipped items are read from the job's items.
    func importPlaylist(url: String) async throws -> YouTubePlaylistOutcome
}

struct ContractYouTubeBackend: YouTubeLibraryBackend {
    private let client: Client
    private let waiter: ContractJobWaiter

    init(transport: ContractTransport) {
        client = ContractClient.make(transport: transport)
        waiter = ContractJobWaiter(client: client, transport: transport)
    }

    func add(url: String) async throws -> YouTubeAddOutcome {
        try await contractCall {
            let job = try await client.resolveYouTube(.init(body: .json(Components.Schemas.YouTubeResolve(url: url)))).accepted.body.json.result
            let ended = try await finish(job.jobId)
            guard case .youTubeResolutionResult(let resolved)? = ended.result else {
                throw ContractFailure(code: "internal_error", message: "動画の情報を取得できませんでした", retryable: false)
            }
            let track = try await client.registerYouTube(.init(body: .json(
                Components.Schemas.YouTubeRegistration(resolutionJobId: job.jobId)))).ok.body.json.result
            return YouTubeAddOutcome(trackID: track.id, title: resolved.title)
        }
    }

    func importPlaylist(url: String) async throws -> YouTubePlaylistOutcome {
        try await contractCall {
            let job = try await client.importYouTubePlaylist(.init(body: .json(
                Components.Schemas.YouTubePlaylistImport(url: url)))).accepted.body.json.result
            let ended = try await finish(job.jobId)
            guard case .youTubePlaylistImportResult(let result)? = ended.result else {
                throw ContractFailure(code: "internal_error", message: "プレイリストを取り込めませんでした", retryable: false)
            }
            // The import has already happened when the job ends, so a failed read of its items must not
            // report the import itself as failed (a retry would import the playlist again). The counts
            // come from the job result; only the skipped detail is lost.
            let items = (try? await waiter.items(of: job.jobId)) ?? []
            let skipped: [YouTubePlaylistOutcome.Skipped] = items.compactMap { item in
                guard item.status.rawValue == "skipped", case .youTubeImportItemResult(let entry)? = item.result else { return nil }
                return .init(title: entry.title ?? entry.videoId, reason: entry.skipReason)
            }
            return YouTubePlaylistOutcome(playlistID: result.playlistId, playlistTitle: result.playlistTitle,
                                          importedCount: result.importedCount, updatedCount: result.updatedCount,
                                          skippedCount: result.skippedCount, skipped: skipped)
        }
    }

    /// Waits for the job; a job that failed, was cancelled or was interrupted throws its error.
    private func finish(_ id: String) async throws -> Components.Schemas.Job {
        let job = try await waiter.wait(id)
        if ["failed", "cancelled", "interrupted"].contains(job.status.rawValue) {
            throw ContractFailure(code: job.error?.code.rawValue ?? job.status.rawValue,
                                  message: job.error?.message ?? "処理に失敗しました",
                                  retryable: job.error?.retryable ?? false)
        }
        return job
    }
}

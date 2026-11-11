import Foundation
import UXMAPIClient
import UXMAPITypes

/// Waits for a job through the `jobs` topic. The subscription is opened before the job is read, so an end in between is not
/// missed.
struct ContractJobWaiter {
    static let terminalStatuses: Set<String> = ["succeeded", "partiallySucceeded", "failed", "cancelled", "interrupted"]

    let client: Client
    let transport: ContractTransport

    /// Waits until the job ends and returns it, whatever its outcome. `onProgress` gets each `syncTransferProgress` the job
    /// reports, in order, before this returns.
    func wait(_ id: String, onProgress: (@Sendable (SyncProgressSnapshot) async -> Void)? = nil) async throws -> Components.Schemas.Job {
        while true {
            let subscription = try await transport.subscribe(topics: ["jobs"])
            let job = try await client.getJob(.init(path: .init(id: id))).ok.body.json.result
            if Self.terminalStatuses.contains(job.status.rawValue) { return job }
            var completed = false
            for await frame in subscription.frames {
                guard case .data(let data) = frame else { continue }
                if let progress = SyncProgressEvent.parse(data), progress.jobID == id {
                    await onProgress?(progress.progress)
                } else if case .completed(let jobID, _)? = NormalizeJobEvent.parse(data), jobID == id {
                    completed = true
                    break
                }
            }
            try Task.checkCancellation()
            // The subscription closed without this job ending: read it again after a moment.
            if !completed { try await Task.sleep(for: .seconds(1)) }
        }
    }

    /// Every item of a job, through all pages.
    func items(of id: String) async throws -> [Components.Schemas.JobItem] {
        var items: [Components.Schemas.JobItem] = []
        var cursor: String?
        repeat {
            let page = try await client.listJobItems(.init(path: .init(id: id), query: .init(cursor: cursor, limit: 200))).ok.body.json.result
            items += page.items
            cursor = page.nextCursor
        } while cursor != nil
        return items
    }
}

/// The image types a cover may be chosen as, shared by the track and album covers.
enum ContractArtwork {
    static let imageFilters = ["jpg", "jpeg", "png", "gif", "bmp", "tif", "tiff", "webp", "heic"]
}

extension ContractJobWaiter {
    /// Waits for a job and returns its items. A job that failed or was cancelled with no items throws its error; with items,
    /// the items say which entries failed.
    func finish(_ job: Components.Schemas.Job, onProgress: (@Sendable (SyncProgressSnapshot) async -> Void)? = nil) async throws -> [Components.Schemas.JobItem] {
        let ended = try await wait(job.jobId, onProgress: onProgress)
        let collected = try await self.items(of: job.jobId)
        if collected.isEmpty, ["failed", "cancelled", "interrupted"].contains(ended.status.rawValue) {
            throw Self.failure(of: ended)
        }
        return collected
    }

    /// The error a job ended with, as the contract reports it.
    static func failure(of job: Components.Schemas.Job) -> ContractFailure {
        ContractFailure(code: job.error?.code.rawValue ?? job.status.rawValue,
                        message: job.error?.message ?? "処理に失敗しました",
                        retryable: job.error?.retryable ?? false)
    }

    /// Imports one image grant as artwork (`importLocalFiles`, purpose artwork) and returns the artwork id Go gives it.
    func importArtwork(grantID: String) async throws -> String {
        let body = Components.Schemas.LocalFileImport(grantIds: [grantID], purpose: .artwork)
        let job = try await client.importLocalFiles(.init(body: .json(body))).accepted.body.json.result
        let imported = try await finish(job)
        for item in imported where item.status.rawValue == "succeeded" {
            if case .artworkImportItemResult(let result)? = item.result { return result.artworkId }
        }
        throw ContractFailure(code: "internal_error", message: imported.first?.error?.message ?? "画像を読み込めませんでした", retryable: false)
    }
}

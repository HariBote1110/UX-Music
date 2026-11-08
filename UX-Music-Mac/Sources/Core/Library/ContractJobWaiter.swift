import Foundation
import UXMAPIClient
import UXMAPITypes

/// Waits for a job through the `jobs` topic. The subscription is opened before the job is read, so an end in between is not
/// missed.
struct ContractJobWaiter {
    static let terminalStatuses: Set<String> = ["succeeded", "partiallySucceeded", "failed", "cancelled", "interrupted"]

    let client: Client
    let transport: ContractTransport

    /// Waits until the job ends and returns it, whatever its outcome.
    func wait(_ id: String) async throws -> Components.Schemas.Job {
        while true {
            let subscription = try await transport.subscribe(topics: ["jobs"])
            let job = try await client.getJob(.init(path: .init(id: id))).ok.body.json.result
            if Self.terminalStatuses.contains(job.status.rawValue) { return job }
            var completed = false
            for await frame in subscription.frames {
                if case .data(let data) = frame, case .completed(let jobID, _)? = NormalizeJobEvent.parse(data), jobID == id {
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

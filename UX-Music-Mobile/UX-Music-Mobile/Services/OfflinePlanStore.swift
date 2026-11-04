import Foundation
import UXMAPITypes

/// Everything Go prepared for one offline plan, kept whole so playback works with no host.
struct OfflinePlanBundle: Codable, Equatable, Sendable {
    var plan: ContractSchemas.OfflinePlaybackPlan
    var entries: [ContractSchemas.OfflineManifestEntry]
    var transitions: [ContractSchemas.OfflineTransition]
}

/// A plan the device has replaced but whose plays the host has not yet heard about.
struct OfflineUnreportedPlan: Codable, Equatable, Sendable {
    var bundle: OfflinePlanBundle
    var journal: [OfflinePlayRecord]
    var finalState: ContractSchemas.OfflineState?
}

/// Files under one directory: the active plan, where playback is in it, and the journal of plays
/// still to be reported. Plans the device moved on from while their plays are unreported wait in
/// `unreportedPlans`.
@MainActor
final class OfflinePlanStore: OfflineExecutionStoring {
    private let directory: URL
    private let allocateSequence: () -> UInt64
    private let encoder = JSONEncoder()
    private let decoder = JSONDecoder()

    private(set) var activeBundle: OfflinePlanBundle?
    private(set) var savedState: ContractSchemas.OfflineState?
    private(set) var journal: [OfflinePlayRecord] = []
    private(set) var unreportedPlans: [OfflineUnreportedPlan] = []

    init(directory: URL, allocateSequence: @escaping () -> UInt64) {
        self.directory = directory
        self.allocateSequence = allocateSequence
        activeBundle = read(OfflinePlanBundle.self, "active-bundle.json")
        savedState = read(ContractSchemas.OfflineState.self, "active-state.json")
        journal = read([OfflinePlayRecord].self, "active-journal.json") ?? []
        unreportedPlans = read([OfflineUnreportedPlan].self, "unreported.json") ?? []
    }

    /// A device-wide sequence number for a record that closes an execution (the final batch's
    /// boundary).
    func allocateBoundarySequence() -> UInt64 {
        allocateSequence()
    }

    func activate(_ bundle: OfflinePlanBundle) {
        if let old = activeBundle, !journal.isEmpty {
            unreportedPlans.append(OfflineUnreportedPlan(bundle: old, journal: journal, finalState: savedState))
            write(unreportedPlans, "unreported.json")
        }
        activeBundle = bundle
        savedState = bundle.plan.initialState
        journal = []
        write(bundle, "active-bundle.json")
        write(bundle.plan.initialState, "active-state.json")
        write(journal, "active-journal.json")
    }

    func saveState(_ state: ContractSchemas.OfflineState) {
        savedState = state
        write(state, "active-state.json")
    }

    func appendJournal(_ record: OfflinePlayRecord) {
        var record = record
        record.deviceSequence = allocateSequence()
        journal.append(record)
        write(journal, "active-journal.json")
    }

    func removeJournal(through sequence: UInt64) {
        journal.removeAll { $0.deviceSequence <= sequence }
        write(journal, "active-journal.json")
    }

    func removeUnreported(planId: String) {
        unreportedPlans.removeAll { $0.bundle.plan.planId == planId }
        write(unreportedPlans, "unreported.json")
    }

    func clear() {
        activeBundle = nil
        savedState = nil
        journal = []
        unreportedPlans = []
        try? FileManager.default.removeItem(at: directory)
    }

    private func read<T: Decodable>(_ type: T.Type, _ name: String) -> T? {
        guard let data = try? Data(contentsOf: directory.appendingPathComponent(name)) else { return nil }
        return try? decoder.decode(T.self, from: data)
    }

    private func write<T: Encodable>(_ value: T, _ name: String) {
        do {
            try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
            try encoder.encode(value).write(to: directory.appendingPathComponent(name), options: .atomic)
        } catch {
            NSLog("UXMusic: offline plan store write failed (%@): %@", name, String(describing: error))
        }
    }
}

import DiskArbitration
import Foundation

/// What the CD import page cares about in DiskArbitration's stream.
enum OpticalDiscEvent: Equatable, Sendable {
    case appeared
    case disappeared
}

/// The pure decision layer: a DiskArbitration description (`DADiskCopyDescription`) becomes an event, or nothing.
enum OpticalDiscClassifier {
    static func event(for description: [String: Any], appeared: Bool) -> OpticalDiscEvent? {
        // Only the whole disc counts: its slices and the mounted "Audio CD" volume would repeat the same event.
        guard description[kDADiskDescriptionMediaKindKey as String] as? String == "IOCDMedia",
              description[kDADiskDescriptionMediaWholeKey as String] as? Bool == true
        else { return nil }
        return appeared ? .appeared : .disappeared
    }
}

/// When a freshly inserted disc is read, and how long a drive that is still spinning up (or held by another app) is given.
enum CDAutoScanPolicy {
    /// macOS keeps answering "no disc" for a moment after the media appears.
    static let settleDelay: TimeInterval = 1.5
    /// Waits between retries; with the settle delay the whole attempt is about ten seconds.
    static let retryDelays: [TimeInterval] = [2, 3, 4]

    static func retryDelay(afterAttempt attempt: Int) -> TimeInterval? {
        retryDelays.indices.contains(attempt) ? retryDelays[attempt] : nil
    }

    /// The two answers a drive gives while it is not ready yet; any other failure will not fix itself.
    static func isRetryable(_ message: String) -> Bool {
        message == CDRipWording.noDisc || message == CDRipWording.driveBusy
    }
}

/// Reports optical media coming and going while the app runs. Callbacks arrive on the main queue.
@MainActor
final class OpticalDiscWatcher {
    /// `isInitial` is true for discs that were already in the drive when watching began.
    var onEvent: (@MainActor (_ event: OpticalDiscEvent, _ isInitial: Bool) -> Void)?

    private var session: DASession?
    private var startedAt = Date.distantFuture
    /// The registration context. DiskArbitration keeps only this raw pointer, so the watcher is retained
    /// through it (`passRetained`, balanced in `stop()`): with an unretained pointer a callback that
    /// arrives after the owner released the watcher would dereference freed memory. The retain also means
    /// `deinit` cannot run while callbacks are registered, so teardown belongs in `stop()`, not `deinit`.
    private var context: UnsafeMutableRawPointer?
    /// DiskArbitration replays the current disks right after registering; those arrive within this window.
    private static let replayWindow: TimeInterval = 1

    func start() {
        guard session == nil, let session = DASessionCreate(kCFAllocatorDefault) else { return }
        self.session = session
        startedAt = Date()
        let context = Unmanaged.passRetained(self).toOpaque()
        self.context = context
        DARegisterDiskAppearedCallback(session, nil, { disk, context in
            guard let context else { return }
            Unmanaged<OpticalDiscWatcher>.fromOpaque(context).takeUnretainedValue().receive(disk, appeared: true)
        }, context)
        DARegisterDiskDisappearedCallback(session, nil, { disk, context in
            guard let context else { return }
            Unmanaged<OpticalDiscWatcher>.fromOpaque(context).takeUnretainedValue().receive(disk, appeared: false)
        }, context)
        DASessionSetDispatchQueue(session, DispatchQueue.main)
    }

    func stop() {
        guard let session else { return }
        DASessionSetDispatchQueue(session, nil)
        self.session = nil
        if let context {
            self.context = nil
            Unmanaged<OpticalDiscWatcher>.fromOpaque(context).release()
        }
    }

    private nonisolated func receive(_ disk: DADisk, appeared: Bool) {
        let description = DADiskCopyDescription(disk) as? [String: Any] ?? [:]
        // The session is scheduled on the main queue, so this is already the main actor's turf.
        guard let event = OpticalDiscClassifier.event(for: description, appeared: appeared) else { return }
        MainActor.assumeIsolated {
            // A callback already enqueued on the main queue can still land after `stop()` unscheduled
            // the session; it must not deliver for a watcher that has been stopped.
            guard session != nil else { return }
            onEvent?(event, Date().timeIntervalSince(startedAt) < Self.replayWindow)
        }
    }
}

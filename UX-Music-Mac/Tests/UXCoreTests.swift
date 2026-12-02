import Foundation
import os.lock
import Testing
@testable import UX_Music

private final class RecordedBridgeCalls: @unchecked Sendable {
    private let lock = NSLock()
    private var entries: [String] = []

    func append(_ entry: String) {
        lock.withLock { entries.append(entry) }
    }

    var all: [String] {
        lock.withLock { entries }
    }
}

@MainActor
struct UXCoreTests {
    /// N-05: `UXCore.shutdown()` must clear the legacy C event, async, and dialog handlers
    /// before tearing down the v2 core so no callbacks arrive during or after shutdown.
    @Test func shutdownClearsLegacyHandlersBeforeV2Shutdown() throws {
        let log = RecordedBridgeCalls()
        let bindings = UXCore.Bindings(
            setEventHandler: { log.append($0 == nil ? "setEventHandler:nil" : "setEventHandler:set") },
            setAsyncHandler: { log.append($0 == nil ? "setAsyncHandler:nil" : "setAsyncHandler:set") },
            setDialogHandler: { log.append($0 == nil ? "setDialogHandler:nil" : "setDialogHandler:set") },
            startGUI: { _, _ in
                log.append("startGUI")
                return 0
            },
            setCompletionHandler: { _, _ in
                log.append("setCompletionHandler")
                return 0
            },
            setV2EventHandler: { _, _ in
                log.append("setV2EventHandler")
                return 0
            },
            setV2DialogHandler: { _, _ in
                log.append("setV2DialogHandler")
                return 0
            },
            v2Shutdown: { _ in
                log.append("v2Shutdown")
                return 0
            }
        )

        let core = UXCore(bindings: bindings)
        try core.start()
        core.shutdown()

        let calls = log.all
        let eventNil = try #require(calls.firstIndex(of: "setEventHandler:nil"))
        let asyncNil = try #require(calls.firstIndex(of: "setAsyncHandler:nil"))
        let dialogNil = try #require(calls.firstIndex(of: "setDialogHandler:nil"))
        let v2Down = try #require(calls.firstIndex(of: "v2Shutdown"))
        #expect(eventNil < v2Down)
        #expect(asyncNil < v2Down)
        #expect(dialogNil < v2Down)
    }

    /// N-06: Legacy C callbacks arrive from Go's thread and must deliver to the main actor in FIFO order.
    @Test func legacyEventCallbackDeliversEventsInFIFOOrder() async {
        let prefix = "uxcore-fifo-\(UUID().uuidString)-"
        let stream = UXCore.shared.events.stream()
        let count = 40
        let backgroundQueue = DispatchQueue(label: "uxcore.legacy.callback.fifo.test")

        let collector = Task { () -> [String] in
            var names: [String] = []
            for await event in stream where event.name.hasPrefix(prefix) {
                names.append(String(event.name.dropFirst(prefix.count)))
                if names.count == count + 1 { break }
            }
            return names
        }

        // Let the stream registration settle before dispatching from the background queue.
        await Task.yield()

        backgroundQueue.async {
            for index in 0..<count {
                let name = "\(prefix)\(index)"
                name.withCString { namePtr in
                    "{}".withCString { payloadPtr in
                        UXCoreLegacyCallbacks.event(namePtr, payloadPtr)
                    }
                }
            }
            DispatchQueue.main.async {
                MainActor.assumeIsolated {
                    UXCore.shared.events.emit(CoreEvent(name: "\(prefix)barrier", data: Data()))
                }
            }
        }

        let received = await collector.value
        let expected = (0..<count).map(String.init) + ["barrier"]
        #expect(received == expected)
    }
}

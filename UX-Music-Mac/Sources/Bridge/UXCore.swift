import AppKit
import Foundation
import os.lock
import UniformTypeIdentifiers

private func copyString(_ pointer: UnsafePointer<CChar>?) -> String {
    pointer.map { String(cString: $0) } ?? ""
}

enum UXCoreLegacyCallbacks {
    static let event: @convention(c) (UnsafePointer<CChar>?, UnsafePointer<CChar>?) -> Void = { name, payload in
        let event = CoreEvent(name: copyString(name), data: Data(copyString(payload).utf8))
        DispatchQueue.main.async { MainActor.assumeIsolated { UXCore.shared.events.emit(event) } }
    }
    static let async: @convention(c) (UInt64, UnsafePointer<CChar>?) -> Void = { id, payload in
        let data = Data(copyString(payload).utf8)
        DispatchQueue.main.async { MainActor.assumeIsolated { UXCore.shared.finish(id: id, data: data) } }
    }
    static let dialog: @convention(c) (UInt64, UnsafePointer<CChar>?, UnsafePointer<CChar>?) -> Void = { id, kind, payload in
        let copiedKind = copyString(kind)
        let data = Data(copyString(payload).utf8)
        DispatchQueue.main.async { MainActor.assumeIsolated { UXCore.shared.presentDialog(id: id, kind: copiedKind, data: data) } }
    }
}

private struct DialogOptions: Decodable {
    let Title: String?
    let Filters: [FileFilter]?
    let DefaultDirectory: String?
    struct FileFilter: Decodable { let DisplayName: String; let Pattern: String }
}
private struct DialogResponse: Encodable {
    let paths: [String]?
    let cancelled: Bool?
    let error: String?
}

@MainActor
final class UXCore {
    struct Bindings: Sendable {
        var setEventHandler: @Sendable ((@convention(c) (UnsafePointer<CChar>?, UnsafePointer<CChar>?) -> Void)?) -> Void
        var setAsyncHandler: @Sendable ((@convention(c) (UInt64, UnsafePointer<CChar>?) -> Void)?) -> Void
        var setDialogHandler: @Sendable ((@convention(c) (UInt64, UnsafePointer<CChar>?, UnsafePointer<CChar>?) -> Void)?) -> Void
        var startGUI: @Sendable (UnsafePointer<UInt8>?, UInt64) -> Int32
        var setCompletionHandler: @Sendable (uxm_completion_fn?, UnsafeMutableRawPointer?) -> Int32
        var setV2EventHandler: @Sendable (uxm_event_fn?, UnsafeMutableRawPointer?) -> Int32
        var setV2DialogHandler: @Sendable (uxm_dialog_fn?, UnsafeMutableRawPointer?) -> Int32
        var v2Shutdown: @Sendable (UInt32) -> Int32

        static let live = Bindings(
            setEventHandler: { uxm_set_event_handler($0) },
            setAsyncHandler: { uxm_set_async_handler($0) },
            setDialogHandler: { uxm_set_dialog_handler($0) },
            startGUI: { uxm_v2_start_gui($0, $1) },
            setCompletionHandler: { uxm_set_completion_handler($0, $1) },
            setV2EventHandler: { uxm_v2_set_event_handler($0, $1) },
            setV2DialogHandler: { uxm_v2_set_dialog_handler($0, $1) },
            v2Shutdown: { uxm_v2_shutdown($0) }
        )
    }

    static let shared = UXCore()
    let events = CoreEvents()
    private let bindings: Bindings
    private let requestCounter = OSAllocatedUnfairLock(initialState: UInt64(0))
    private var pending: [UInt64: CheckedContinuation<Data, Error>] = [:]
    private var started = false
    /// The contract transport (`uxm_invoke`), usable once `start()` has returned.
    let transport = ContractTransport(invoker: NativeContractInvoker())
    private(set) var playbackAPI: (any PlaybackAPI)?
    private(set) var libraryAPI: GeneratedLibraryAPI?
    private(set) var embedAPI: GeneratedEmbedAPI?

    init(bindings: Bindings = .live) {
        self.bindings = bindings
    }

    func start() throws {
        guard !started else { return }
        // The Go GUI start opts in to the host audio executor itself (Swift setenv is not seen by Go).
        // LEGACY(P4-B1): these callbacks (and `uxm_call` below) serve the features the library unit has not moved to the
        // contract yet; the contract's own event and dialog handlers are registered after the start.
        bindings.setEventHandler(UXCoreLegacyCallbacks.event)
        bindings.setAsyncHandler(UXCoreLegacyCallbacks.async)
        bindings.setDialogHandler(UXCoreLegacyCallbacks.dialog)
        // A build with UXM_DATA_DIRECTORY_NAME passes its own data directory; the default build passes no config.
        let startConfig = Array((DataDirectoryOverride.currentStartConfigJSON() ?? "").utf8)
        let status = startConfig.withUnsafeBufferPointer { buffer in
            bindings.startGUI(buffer.baseAddress, UInt64(buffer.count))
        }
        guard status == 0 else {
            // The contract start reports every failure as UXM_FAILED, so a lock conflict is recognised by the holder record.
            if let holder = NativeLockHolder.read() { throw InstanceLockedError(holderJSON: holder) }
            throw CoreError(code: "start_failed", message: "Go core could not start")
        }
        ContractBridge.activate(transport)
        _ = bindings.setCompletionHandler(ContractBridge.completionCallback, nil)
        _ = bindings.setV2EventHandler(ContractBridge.eventCallback, nil)
        _ = bindings.setV2DialogHandler(ContractBridge.dialogCallback, nil)
        playbackAPI = GeneratedPlaybackAPI(transport: transport)
        libraryAPI = GeneratedLibraryAPI(transport: transport)
        embedAPI = GeneratedEmbedAPI(transport: transport)
        started = true
    }

    /// Playback events for the lifetime of the core: the subscription is reopened if Go closes it.
    func playbackEvents() -> AsyncStream<PlaybackEvent> {
        PlaybackEventSource.stream { [transport] in try await transport.subscribe(topics: PlaybackEventSource.topics) }
    }
    /// Another process holds the data directory's instance lock (the start failed and the lock holder is recorded).
    struct InstanceLockedError: Error { let holderJSON: String? }
    func shutdown() {
        guard started else { return }
        started = false
        for continuation in pending.values { continuation.resume(throwing: CancellationError()) }
        pending.removeAll()
        bindings.setEventHandler(nil)
        bindings.setAsyncHandler(nil)
        bindings.setDialogHandler(nil)
        transport.shutdown()
        ContractBridge.activate(nil)
        _ = bindings.v2Shutdown(5000)
    }
    nonisolated static func runHeadlessIfRequested(arguments: [String]) -> Bool {
        guard arguments.contains("--serve") else { return false }
        let status = uxm_run_headless()
        if status == 2, case .alert(let title, let message) = InstanceLockConflict.resolve(holderJSON: NativeLockHolder.read()) {
            FileHandle.standardError.write(Data("\(title)\n\(message)\n".utf8))
        } else if status == 2 {
            FileHandle.standardError.write(Data("UX Music Native はすでに起動しています\n".utf8))
        }
        exit(Int32(status))
    }

    func call<Value: Decodable>(_ method: String, args: [any Encodable], as type: Value.Type) throws -> Value {
        let argsData = try encodeArguments(args)
        let response = method.withCString { name in
            argsData.withCString { json in uxm_call(name, json) }
        }
        guard let response else { throw CoreError(code: "malformed", message: "Empty core response") }
        defer { uxm_free(response) }
        return try CoreEnvelope.decode(type, from: Data(String(cString: response).utf8))
    }

    func callAsync<Value: Decodable>(_ method: String, args: [any Encodable], as type: Value.Type) async throws -> Value {
        let argsData = try encodeArguments(args)
        let id = requestCounter.withLock { value in value += 1; return value }
        let data = try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Data, Error>) in
                if Task.isCancelled { continuation.resume(throwing: CancellationError()); return }
                pending[id] = continuation
                method.withCString { name in
                    argsData.withCString { json in uxm_call_async(id, name, json) }
                }
            }
        } onCancel: {
            Task { @MainActor in UXCore.shared.cancel(id: id) }
        }
        return try CoreEnvelope.decode(type, from: data)
    }

    private func encodeArguments(_ args: [any Encodable]) throws -> String {
        let values = args.map { AnyEncodable(value: $0) }
        return String(decoding: try JSONEncoder().encode(values), as: UTF8.self)
    }
    private struct AnyEncodable: Encodable {
        let value: any Encodable
        func encode(to encoder: Encoder) throws { try value.encode(to: encoder) }
    }
    func finish(id: UInt64, data: Data) {
        pending.removeValue(forKey: id)?.resume(returning: data)
    }
    private func cancel(id: UInt64) {
        // Go continues processing. A late completion has no pending continuation.
        pending.removeValue(forKey: id)?.resume(throwing: CancellationError())
    }
    /// LEGACY(P4-B1): the dialogs of the `uxm_call` features that have not moved to the contract (library path, artwork,
    /// normalise). Contract dialogs (`selectLocalFiles`) are answered by `FileSelectionDialogs`.
    func presentDialog(id: UInt64, kind: String, data: Data) {
        let options = try? JSONDecoder().decode(DialogOptions.self, from: data)
        let panel = NSOpenPanel()
        panel.title = options?.Title ?? ""
        panel.directoryURL = options?.DefaultDirectory.flatMap { $0.isEmpty ? nil : URL(fileURLWithPath: $0) }
        panel.canChooseDirectories = kind == "openDirectory"
        panel.canChooseFiles = kind != "openDirectory"
        panel.allowsMultipleSelection = kind == "openMultipleFiles"
        let extensions = (options?.Filters ?? []).flatMap { filter in
            filter.Pattern.split(whereSeparator: { $0 == ";" || $0 == "," }).compactMap { pattern -> String? in
                let value = pattern.trimmingCharacters(in: .whitespacesAndNewlines)
                guard value.hasPrefix("*."), value.count > 2 else { return nil }
                return String(value.dropFirst(2))
            }
        }
        if !extensions.isEmpty {
            panel.allowedContentTypes = extensions.compactMap { UTType(filenameExtension: $0) }
        }
        guard ["openFile", "openMultipleFiles", "openDirectory"].contains(kind) else {
            sendDialog(id: id, response: .init(paths: nil, cancelled: nil, error: "Unknown dialog kind"))
            return
        }
        panel.begin { [id] result in
            let response = result == .OK
                ? DialogResponse(paths: panel.urls.map(\.path), cancelled: nil, error: nil)
                : DialogResponse(paths: nil, cancelled: true, error: nil)
            Task { @MainActor in UXCore.shared.sendDialog(id: id, response: response) }
        }
    }
    private func sendDialog(id: UInt64, response: DialogResponse) {
        guard let data = try? JSONEncoder().encode(response) else { return }
        String(decoding: data, as: UTF8.self).withCString { uxm_dialog_result(id, $0) }
    }
}

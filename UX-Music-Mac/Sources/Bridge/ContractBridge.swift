import Foundation
import os.lock

/// The C side of the contract ABI: `uxm_invoke` / `uxm_cancel`, and the completion, event and dialog callbacks.
/// The callbacks run on Go's single delivery queue, so they only copy the buffers out and hand them on.
struct NativeContractInvoker: ContractInvoker {
    func invoke(request: Data, handle: UInt64) -> Int32 {
        request.withUnsafeBytes { raw in
            uxm_invoke(raw.bindMemory(to: UInt8.self).baseAddress, UInt64(request.count), handle)
        }
    }

    func cancel(handle: UInt64) -> Int32 { uxm_cancel(handle) }
}

enum ContractBridge {
    /// The transport the callbacks deliver to. Set once the core has started, cleared at shutdown.
    private static let active = OSAllocatedUnfairLock<ContractTransport?>(initialState: nil)

    static func activate(_ transport: ContractTransport?) { active.withLock { $0 = transport } }
    static var transport: ContractTransport? { active.withLock { $0 } }

    static let completionCallback: uxm_completion_fn = { completion, _ in
        guard let completion = completion?.pointee else { return }
        let json = copy(completion.json, completion.length)
        transport?.deliver(completion: ContractCompletion(handle: completion.requestHandle, status: completion.status, json: json))
    }

    static let eventCallback: uxm_event_fn = { event, _ in
        guard let event = event?.pointee else { return }
        let json = copy(event.json, event.length)
        transport?.deliver(event: ContractEvent(handle: event.subscriptionHandle, action: event.action, json: json))
    }

    /// File selection through the contract (`selectLocalFiles`) is not used by the playback path; answer "cancelled"
    /// so a request that arrives is not left hanging. The library unit implements the real panel.
    static let dialogCallback: uxm_dialog_fn = { dialog, _ in
        guard let dialog = dialog?.pointee, dialog.action == 1 else { return }
        let handle = dialog.requestHandle
        Task.detached {
            let answer = Data(#"{"grants":[],"status":"cancelled"}"#.utf8)
            answer.withUnsafeBytes { raw in
                _ = uxm_v2_dialog_result(handle, raw.bindMemory(to: UInt8.self).baseAddress, UInt64(answer.count))
            }
        }
    }

    private static func copy(_ pointer: UnsafePointer<UInt8>?, _ length: UInt64) -> Data {
        guard let pointer, length > 0 else { return Data() }
        return Data(bytes: pointer, count: Int(length))
    }
}

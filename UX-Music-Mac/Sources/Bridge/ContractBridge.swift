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

    /// `selectLocalFiles`: Go opens a dialog (`UXM_DIALOG_OPEN`, the request as JSON) and closes it again on timeout,
    /// cancellation or shutdown (`UXM_DIALOG_CLOSE`). Both are handed to the main actor in the order they arrive.
    static let dialogCallback: uxm_dialog_fn = { dialog, _ in
        guard let dialog = dialog?.pointee else { return }
        let handle = dialog.requestHandle
        switch dialog.action {
        case 1:
            let json = copy(dialog.json, dialog.length)
            DispatchQueue.main.async { MainActor.assumeIsolated { ContractBridge.dialogs.open(handle: handle, json: json) } }
        case 2:
            DispatchQueue.main.async { MainActor.assumeIsolated { ContractBridge.dialogs.close(handle: handle) } }
        default:
            break
        }
    }

    @MainActor static let dialogs = FileSelectionDialogs(presenter: AppKitFilePanel(), grants: FileGrantRegistry(), send: { handle, answer in
        answer.withUnsafeBytes { raw in
            _ = uxm_v2_dialog_result(handle, raw.bindMemory(to: UInt8.self).baseAddress, UInt64(answer.count))
        }
    })

    private static func copy(_ pointer: UnsafePointer<UInt8>?, _ length: UInt64) -> Data {
        guard let pointer, length > 0 else { return Data() }
        return Data(bytes: pointer, count: Int(length))
    }
}

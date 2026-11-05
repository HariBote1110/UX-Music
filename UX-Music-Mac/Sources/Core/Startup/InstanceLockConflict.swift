import Foundation

/// Decides what to do when the Go core could not start because another process already holds the data
/// directory's instance lock (the holder is read with the contract ABI's `uxm_instance_lock_holder`).
enum InstanceLockConflict {
    /// The record the lock holder call returns: who holds the lock.
    struct Holder: Decodable, Equatable {
        let app: String
        let mode: String
        let pid: Int32
    }

    enum Resolution: Equatable {
        /// Tell the user and quit.
        case alert(title: String, message: String)
        /// Another Native window is already open: bring it forward and quit quietly.
        case activateRunningInstance(pid: Int32)
    }

    static func resolve(holderJSON: String?) -> Resolution {
        guard let holderJSON, let holder = try? JSONDecoder().decode(Holder.self, from: Data(holderJSON.utf8)) else {
            return generic
        }
        let isServer = holder.mode == "serve" || holder.mode == "headless"
        switch holder.app {
        case "wails":
            if isServer {
                return .alert(title: "UX-Music のサーバーモード（--serve）が起動中です", message: serverMessage)
            }
            return .alert(title: "UX-Music（Wails 版）が起動中です",
                          message: "同じライブラリを使うため、同時には開けません。UX-Music を終了してから、もう一度開いてください。")
        case "native":
            // A server-mode process has no window to bring forward.
            if isServer {
                return .alert(title: "UX Music Native のサーバーモード（--serve）が起動中です", message: serverMessage)
            }
            return .activateRunningInstance(pid: holder.pid)
        default:
            return generic
        }
    }

    private static let serverMessage = "同じライブラリを使うため、同時には開けません。サーバーモードを停止してから、もう一度開いてください。"

    private static let generic = Resolution.alert(
        title: "UX Music Native を開けません",
        message: "同じライブラリを別の UX Music が使っています。起動中の UX Music を終了してから、もう一度開いてください。")
}

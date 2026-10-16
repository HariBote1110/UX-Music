import Foundation

/// The single toast of `notification.ts`: a new message replaces the old one, it disappears after
/// `duration` seconds (default 4), and a `nil` duration keeps it until it is replaced or dismissed.
struct ToastState: Equatable {
    struct Toast: Equatable {
        let id: UInt64
        let message: String
        let duration: TimeInterval?
    }

    static let defaultDuration: TimeInterval = 4

    private(set) var current: Toast?
    private var counter: UInt64 = 0

    /// Returns the id to pass to `expire` when the timer fires.
    @discardableResult
    mutating func show(_ message: String, duration: TimeInterval? = ToastState.defaultDuration) -> UInt64 {
        counter += 1
        current = Toast(id: counter, message: message, duration: duration)
        return counter
    }

    /// Ignored when a newer toast has replaced the one the timer belonged to.
    mutating func expire(_ id: UInt64) {
        if current?.id == id { current = nil }
    }

    mutating func dismiss() { current = nil }
}

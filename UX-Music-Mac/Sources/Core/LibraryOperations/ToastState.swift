import Foundation

/// The single toast of `notification.ts`: a new message replaces the old one, it disappears after
/// `duration` seconds (default 4), and a `nil` duration keeps it until it is replaced or dismissed.
/// One button on a toast (「Finder で表示」). Compared by title: a toast is identified by its id anyway.
struct ToastAction: Equatable {
    let title: String
    let handler: @MainActor () -> Void

    static func == (lhs: ToastAction, rhs: ToastAction) -> Bool { lhs.title == rhs.title }
}

struct ToastState: Equatable {
    struct Toast: Equatable {
        let id: UInt64
        let message: String
        let duration: TimeInterval?
        var action: ToastAction?
    }

    static let defaultDuration: TimeInterval = 4

    private(set) var current: Toast?
    private var counter: UInt64 = 0

    /// Returns the id to pass to `expire` when the timer fires.
    @discardableResult
    mutating func show(_ message: String, duration: TimeInterval? = ToastState.defaultDuration, action: ToastAction? = nil) -> UInt64 {
        counter += 1
        current = Toast(id: counter, message: message, duration: duration, action: action)
        return counter
    }

    /// Ignored when a newer toast has replaced the one the timer belonged to.
    mutating func expire(_ id: UInt64) {
        if current?.id == id { current = nil }
    }

    mutating func dismiss() { current = nil }
}

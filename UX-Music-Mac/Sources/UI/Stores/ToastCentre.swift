import Foundation
import Observation

/// Owns the single toast (`showNotification`): shows a message and removes it after its duration.
@MainActor
@Observable
final class ToastCentre {
    private(set) var state = ToastState()
    @ObservationIgnored private var timer: Task<Void, Never>?

    var current: ToastState.Toast? { state.current }

    /// `duration` is in seconds; `nil` keeps the toast until another one replaces it.
    func show(_ message: String, duration: TimeInterval? = ToastState.defaultDuration, action: ToastAction? = nil) {
        timer?.cancel()
        let id = state.show(message, duration: duration, action: action)
        guard let duration else { return }
        timer = Task { [weak self] in
            try? await Task.sleep(for: .seconds(duration))
            guard !Task.isCancelled else { return }
            self?.state.expire(id)
        }
    }

    func dismiss() {
        timer?.cancel()
        state.dismiss()
    }
}

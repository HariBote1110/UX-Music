import AppKit
import Observation
import SwiftUI

/// State of the fullscreen now-playing view (`fullscreen-view.ts`): open or not, the lyrics / queue tab and the
/// background colours taken from the artwork. The real window full screen is entered and left here, following
/// `FullscreenWindowPolicy`.
@MainActor
@Observable
final class FullscreenStore {
    enum Tab { case lyrics, queue }

    private(set) var isOpen = false
    var tab: Tab = .lyrics
    private(set) var backgroundStart = Color(red: 0, green: 0, blue: 0)
    private(set) var backgroundEnd = Color(red: 0, green: 0, blue: 0)

    @ObservationIgnored private var policy = FullscreenWindowPolicy()
    @ObservationIgnored private var exitObserver: NSObjectProtocol?
    @ObservationIgnored private var paletteTask: Task<Void, Never>?
    /// The window `open()` put into full screen; `close()` leaves full screen on this one, not on whichever
    /// window a fresh search happens to find.
    @ObservationIgnored private weak var fullscreenWindow: NSWindow?
    @ObservationIgnored private weak var app: AppModel?

    /// DEBUG: keeps the view in the normal window (a background app cannot always be captured in real full screen).
    #if DEBUG
    var staysInWindow = false
    #endif

    init() { apply(pair: nil) }

    func attach(_ app: AppModel) { self.app = app }

    private var window: NSWindow? {
        NSApp.windows.first { $0.isVisible && $0.level == .normal && $0.styleMask.contains(.titled) }
    }

    func open(tab: Tab = .lyrics) {
        guard !isOpen, app?.player.currentItem != nil else { return }
        self.tab = tab
        isOpen = true
        refreshPalette()
        #if DEBUG
        if staysInWindow { return }
        #endif
        guard let window else { return }
        fullscreenWindow = window
        if policy.open(windowIsFullScreen: window.styleMask.contains(.fullScreen)) { window.toggleFullScreen(nil) }
        exitObserver = NotificationCenter.default.addObserver(forName: NSWindow.didExitFullScreenNotification, object: window, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.windowDidExitFullScreen() }
        }
    }

    func close() {
        guard isOpen else { return }
        isOpen = false
        paletteTask?.cancel()
        removeObserver()
        let target = fullscreenWindow ?? window
        fullscreenWindow = nil
        if let target, policy.close(windowIsFullScreen: target.styleMask.contains(.fullScreen)) { target.toggleFullScreen(nil) }
    }

    private func windowDidExitFullScreen() {
        if policy.windowDidExitFullScreen() {
            isOpen = false
            fullscreenWindow = nil
            removeObserver()
        }
    }

    private func removeObserver() {
        if let exitObserver { NotificationCenter.default.removeObserver(exitObserver) }
        exitObserver = nil
    }

    func songDidChange(to item: QueueItem?) {
        guard isOpen else { return }
        if item == nil { close() } else { refreshPalette() }
    }

    /// `syncColours`: the two dominant artwork colours, mixed 30% into `#0e0e1a`.
    private func refreshPalette() {
        paletteTask?.cancel()
        let artworkId = app?.player.currentItem?.artworkId ?? ""
        paletteTask = Task { [weak self] in
            var pair: (QuantisedColour, QuantisedColour)?
            if !artworkId.isEmpty, let image = await ArtworkStore.shared.image(for: artworkId, bucket: .medium) {
                pair = ArtworkPaletteImage.dominantPair(of: image)
            }
            guard !Task.isCancelled, let self else { return }
            withAnimation(.easeInOut(duration: 1.2)) { self.apply(pair: pair) }
        }
    }

    private func apply(pair: (QuantisedColour, QuantisedColour)?) {
        let background = FullscreenPalette.background(for: pair)
        func colour(_ channels: [Double]) -> Color { Color(.sRGB, red: channels[0] / 255, green: channels[1] / 255, blue: channels[2] / 255) }
        backgroundStart = colour(background.start)
        backgroundEnd = colour(background.end)
    }
}

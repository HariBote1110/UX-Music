import AppKit
import SwiftUI

/// The playing indicator of the current song row (`.playing-indicator`): six bars that follow the music
/// (active mode: the core's six band levels, moved linearly by `VisualiserAnimator`) or the looping
/// decorative bars (static mode).
///
/// It is a layer-backed `NSView`, not SwiftUI: a 60 Hz redraw of a SwiftUI view invalidated the window
/// (earlier work measured 15-30% of the main thread for per-frame redraws). Here a timer sets six layer
/// frames; nothing else is touched. The timer only runs while the indicator is playing and on screen
/// (`VisualiserPolicy`), and the static loop runs as Core Animation animations without any timer.
struct VisualiserBars: NSViewRepresentable {
    let isPlaying: Bool
    let mode: VisualiserPolicy.Mode
    /// Eco mode (default on): stop while the indicator is scrolled out of view or its window is hidden.
    let eco: Bool
    var colours = VisualiserColours.resolve(artwork: nil)

    static let size = VisualiserGeometry.size

    func makeNSView(context: Context) -> VisualiserBarsView { VisualiserBarsView() }

    func updateNSView(_ view: VisualiserBarsView, context: Context) {
        view.configure(isPlaying: isPlaying, mode: mode, eco: eco, colours: colours)
    }

    func sizeThatFits(_ proposal: ProposedViewSize, nsView: VisualiserBarsView, context: Context) -> CGSize? { Self.size }
}

@MainActor
final class VisualiserBarsView: NSView {
    private var barLayers: [CAGradientLayer] = []
    private var staticLayers: [CALayer] = []
    private var timer: Timer?
    private var animator = VisualiserAnimator()
    /// The raw buffer from the last tick that changed the targets; a new update is a change in these values.
    private var lastCoreValues: [Float] = []
    /// Whether the bars were last laid out at rest (every move finished), so a settled state is not re-laid out.
    private var laidOutSettled = false
    private var isPlaying = false
    private var mode = VisualiserPolicy.Mode.active
    private var eco = true
    private var observers: [NSObjectProtocol] = []
    private var shown: VisualiserPolicy.Activity?

    /// Test and measurement hook: ticks since the view was created (read by the debug harness).
    private(set) var pollCount = 0
    nonisolated(unsafe) static var totalPolls = 0

    override init(frame: NSRect) {
        super.init(frame: frame)
        wantsLayer = true
        layer?.masksToBounds = false
        for _ in 0..<VisualiserAnimator.barCount {
            let layer = CAGradientLayer()
            layer.startPoint = CGPoint(x: 0, y: 0)
            layer.endPoint = CGPoint(x: 1, y: 1)
            layer.cornerRadius = CGFloat(VisualiserGeometry.barWidth / 2)
            self.layer?.addSublayer(layer)
            barLayers.append(layer)

            let rect = CALayer()
            rect.backgroundColor = NSColor(srgbRed: 0x88 / 255, green: 0x88 / 255, blue: 0x88 / 255, alpha: 1).cgColor
            rect.cornerRadius = 0.75
            rect.isHidden = true
            self.layer?.addSublayer(rect)
            staticLayers.append(rect)
        }
        apply(colours: .resolve(artwork: nil))
        layoutBars(heights: restingHeights)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

    override var intrinsicContentSize: NSSize { VisualiserBars.size }

    func configure(isPlaying: Bool, mode: VisualiserPolicy.Mode, eco: Bool, colours: VisualiserColours) {
        apply(colours: colours)
        self.isPlaying = isPlaying
        self.mode = mode
        self.eco = eco
        reevaluate()
    }

    /// Update existing layers even if the playback/visibility policy has not changed.
    private func apply(colours: VisualiserColours) {
        func cgColour(_ colour: QuantisedColour) -> CGColor {
            NSColor(srgbRed: Double(colour.red) / 255, green: Double(colour.green) / 255, blue: Double(colour.blue) / 255, alpha: 1).cgColor
        }
        let gradient = [cgColour(colours.start), cgColour(colours.end)]
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        barLayers.forEach { $0.colors = gradient }
        CATransaction.commit()
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        observers.forEach { NotificationCenter.default.removeObserver($0) }
        observers = []
        if let window {
            observers.append(NotificationCenter.default.addObserver(forName: NSWindow.didChangeOcclusionStateNotification, object: window, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.reevaluate() }
            })
        }
        if let clip = enclosingScrollView?.contentView {
            clip.postsBoundsChangedNotifications = true
            observers.append(NotificationCenter.default.addObserver(forName: NSView.boundsDidChangeNotification, object: clip, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.reevaluate() }
            })
        }
        reevaluate()
    }

    /// On screen: in a visible window and (for a scrolled list) not clipped away.
    private var isOnScreen: Bool {
        guard let window, window.isVisible, window.occlusionState.contains(.visible) else { return false }
        return !visibleRect.isEmpty
    }

    private var restingHeights: [Double] {
        [Double](repeating: VisualiserGeometry.minHeight, count: VisualiserAnimator.barCount)
    }

    private func reevaluate() {
        let activity = window == nil ? VisualiserPolicy.Activity.idle : VisualiserPolicy.activity(mode: mode, isPlaying: isPlaying, isVisible: isOnScreen, eco: eco)
        guard activity != shown else { return }
        shown = activity
        stopTimer()
        removeStaticAnimations()
        switch activity {
        case .idle:
            animator.reset()
            lastCoreValues = []
            laidOutSettled = false
            setStaticVisible(false)
            layoutBars(heights: restingHeights)
        case .live:
            animator.reset()
            lastCoreValues = []
            laidOutSettled = false
            setStaticVisible(false)
            layoutBars(heights: restingHeights)
            let timer = Timer(timeInterval: Double(VisualiserPolicy.pollIntervalMs) / 1000, repeats: true) { [weak self] timer in
                guard let view = self else { timer.invalidate(); return }
                nonisolated(unsafe) let owner = view
                MainActor.assumeIsolated { owner.tick() }
            }
            RunLoop.main.add(timer, forMode: .common)
            self.timer = timer
            tick()
        case .staticAnimation:
            setStaticVisible(true)
            startStaticAnimations()
        }
    }

    private func stopTimer() { timer?.invalidate(); timer = nil }

    private func tick() {
        // A scroll may have taken the indicator off screen between notifications.
        if eco, !isOnScreen { reevaluate(); return }
        let now = CACurrentMediaTime()
        pollCount += 1
        Self.totalPolls += 1
        let values = NativeFFT.read()?.values ?? []
        if values != lastCoreValues {
            let levels = VisualiserGeometry.levels(fromCore: values) ?? [Double](repeating: 0, count: VisualiserAnimator.barCount)
            animator.setTargets(levels, at: now)
            lastCoreValues = values
        }
        let settled = animator.isSettled(at: now)
        if !(settled && laidOutSettled) {
            layoutBars(heights: animator.levels(at: now).map(VisualiserGeometry.height))
        }
        laidOutSettled = settled
    }

    /// Six thin bars centred on the middle line of the box, each growing symmetrically up and down.
    private func layoutBars(heights: [Double]) {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        let pitch = CGFloat(VisualiserGeometry.pitch)
        let width = CGFloat(VisualiserGeometry.barWidth)
        for (index, layer) in barLayers.enumerated() {
            let height = CGFloat(heights[index])
            layer.frame = CGRect(x: CGFloat(index) * pitch, y: (VisualiserBars.size.height - height) / 2, width: width, height: height)
        }
        CATransaction.commit()
    }

    private func setStaticVisible(_ visible: Bool) {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        barLayers.forEach { $0.isHidden = visible }
        staticLayers.forEach { $0.isHidden = !visible }
        CATransaction.commit()
    }

    /// `static-visualizer.svg` (15x16): 1.5px bars at a 2.7 pitch scaling 0.25 → 1 → 0.25 in 1.2s, each
    /// 0.2s further along; the layers animate in the render server, with no timer here.
    private func startStaticAnimations() {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        let originX = (VisualiserBars.size.width - 15) / 2
        let originY = (VisualiserBars.size.height - StaticBars.height) / 2
        for (index, layer) in staticLayers.enumerated() {
            layer.frame = CGRect(x: originX + CGFloat(index) * StaticBars.pitch, y: originY, width: StaticBars.barWidth, height: StaticBars.height)
            let animation = CAKeyframeAnimation(keyPath: "transform.scale.y")
            animation.values = [StaticBars.minScale, 1, StaticBars.minScale]
            animation.keyTimes = [0, 0.5, 1]
            animation.timingFunctions = [CAMediaTimingFunction(controlPoints: 0.42, 0, 0.58, 1), CAMediaTimingFunction(controlPoints: 0.42, 0, 0.58, 1)]
            animation.duration = StaticBars.period
            animation.repeatCount = .infinity
            animation.beginTime = CACurrentMediaTime() - 0.2 * Double(index + 1)
            animation.fillMode = .backwards
            layer.add(animation, forKey: "static")
        }
        CATransaction.commit()
    }

    private func removeStaticAnimations() { staticLayers.forEach { $0.removeAllAnimations() } }
}

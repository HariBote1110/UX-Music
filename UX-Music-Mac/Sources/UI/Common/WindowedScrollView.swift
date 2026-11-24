import AppKit
import SwiftUI

/// `#music-list` scrolls a fixed extent while offscreen rows leave the SwiftUI graph.
struct WindowedScrollView<Row: View, Header: View>: View {
    let itemIDs: [String]
    let page: String
    let rowHeight: CGFloat
    var columns = 1
    var spacing: CGFloat = 0
    var overscan = 10
    var leadingPadding: CGFloat = 0
    var trailingPadding: CGFloat = 0
    var scrollTarget: String?
    var isLayoutReady = true
    @ViewBuilder var header: Header
    @ViewBuilder var row: (Int) -> Row

    @Environment(AppModel.self) private var model
    @State private var offset: CGFloat?
    @State private var headerHeight: CGFloat = 0

    private var count: Int { (itemIDs.count + columns - 1) / columns }

    var body: some View {
        GeometryReader { proxy in
            let remembered = RowWindow.row(for: model.scrollAnchors.recall(page) ?? "", in: itemIDs, columns: columns)
            let target = RowWindow.row(for: scrollTarget ?? "", in: itemIDs, columns: columns)
            let initialOffset = remembered.map { headerHeight + CGFloat($0) * (rowHeight + spacing) }
                ?? target.map { centredOffset(for: $0, viewport: proxy.size.height) } ?? 0
            let window = RowWindow(count: count, rowHeight: rowHeight, spacing: spacing,
                                   offset: offset ?? initialOffset, viewport: proxy.size.height,
                                   headerHeight: headerHeight, overscan: overscan)
            ScrollView {
                VStack(spacing: 0) {
                    header
                        .background {
                            GeometryReader { geometry in
                                Color.clear.preference(key: WindowHeaderHeight.self, value: geometry.size.height)
                            }
                        }
                    Color.clear.frame(height: window.leadingHeight).accessibilityHidden(true)
                    VStack(spacing: spacing) {
                        ForEach(Array(window.range), id: \.self) { index in
                            row(index)
                                .frame(height: rowHeight, alignment: .top)
                                .environment(\.artworkIsVisible, window.visibleRange.contains(index))
                                .id(itemIDs[index * columns])
                        }
                    }
                    Color.clear.frame(height: window.trailingHeight).accessibilityHidden(true)
                }
                .padding(.leading, leadingPadding)
                .padding(.trailing, trailingPadding)
                .padding(.bottom, Theme.Metrics.footerHeight)
                .background {
                    ScrollViewportProbe(initialOffset: initialOffset,
                                        targetID: scrollTarget,
                                        targetOffset: target.map { centredOffset(for: $0, viewport: proxy.size.height) },
                                        headerHeight: headerHeight,
                                        isLayoutReady: isLayoutReady) { value in
                        // Fullscreen destroys the scroll view; its final bounds must not replace the anchor.
                        guard !model.fullscreen.isOpen else { return }
                        let stride = rowHeight + spacing
                        let first = stride > 0
                            ? min(max(0, count - 1), max(0, Int(floor(max(0, value - headerHeight) / stride))))
                            : 0
                        if !itemIDs.isEmpty {
                            let id = itemIDs[first * columns]
                            if model.scrollAnchors.recall(page) != id { model.scrollAnchors.remember(id, for: page) }
                        }
                        // Sub-row movement needs no new views.
                        let next = RowWindow(count: count, rowHeight: rowHeight, spacing: spacing, offset: value,
                                             viewport: proxy.size.height, headerHeight: headerHeight, overscan: overscan)
                        if offset == nil || next.range != window.range || next.visibleRange != window.visibleRange { offset = value }
                    }
                    .frame(width: 0, height: 0)
                }
            }
            .onPreferenceChange(WindowHeaderHeight.self) { headerHeight = $0 }
            .onAppear { model.scrollAnchors.validate(page, itemIDs: itemIDs) }
            .onChange(of: itemIDs) {
                model.scrollAnchors.validate(page, itemIDs: itemIDs)
            }
        }
    }

    private func centredOffset(for row: Int, viewport: CGFloat) -> CGFloat {
        RowWindow.centredOffset(row: row, rowHeight: rowHeight, spacing: spacing,
                                viewport: viewport, headerHeight: headerHeight)
    }
}

extension WindowedScrollView where Header == EmptyView {
    init(itemIDs: [String], page: String, rowHeight: CGFloat, columns: Int = 1, spacing: CGFloat = 0,
         overscan: Int = 10, leadingPadding: CGFloat = 0, trailingPadding: CGFloat = 0,
         scrollTarget: String? = nil, @ViewBuilder row: @escaping (Int) -> Row) {
        self.itemIDs = itemIDs
        self.page = page
        self.rowHeight = rowHeight
        self.columns = columns
        self.spacing = spacing
        self.overscan = overscan
        self.leadingPadding = leadingPadding
        self.trailingPadding = trailingPadding
        self.scrollTarget = scrollTarget
        self.header = EmptyView()
        self.row = row
    }
}

private struct WindowHeaderHeight: PreferenceKey {
    static let defaultValue: CGFloat = 0
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) { value = nextValue() }
}

/// Reads the existing SwiftUI scroll view on macOS 14 too, without a geometry graph per row.
private struct ScrollViewportProbe: NSViewRepresentable {
    let initialOffset: CGFloat
    let targetID: String?
    let targetOffset: CGFloat?
    let headerHeight: CGFloat
    let isLayoutReady: Bool
    let changed: (CGFloat) -> Void

    func makeNSView(context: Context) -> Probe { Probe() }

    func updateNSView(_ view: Probe, context: Context) {
        view.initialOffset = initialOffset
        view.targetOffset = targetOffset
        view.headerHeight = headerHeight
        view.isLayoutReady = isLayoutReady
        view.changed = changed
        view.setTarget(targetID)
        view.scheduleUpdate()
    }

    static func dismantleNSView(_ view: Probe, coordinator: ()) { view.detach() }

    @MainActor
    final class Probe: NSView {
        var initialOffset: CGFloat = 0
        var targetOffset: CGFloat?
        var headerHeight: CGFloat = 0
        var isLayoutReady = true
        var changed: ((CGFloat) -> Void)?
        private weak var observed: NSScrollView?
        private var notification: NSObjectProtocol?
        private var targetID: String?
        private var needsTarget = false
        private var scheduled = false
        private var restored = false
        /// The header height the last restoration was computed with. The header reports its height
        /// only after the first layout, so a restoration done at height 0 is corrected by the delta
        /// once the real height arrives.
        private var appliedHeaderHeight: CGFloat?
        private var active = true

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            if window != nil { scheduleUpdate() }
        }

        func setTarget(_ id: String?) {
            if restored, id != targetID, id != nil { needsTarget = true }
            targetID = id
        }

        func scheduleUpdate() {
            guard !scheduled, active else { return }
            scheduled = true
            Task { @MainActor [weak self] in
                guard let self, active else { return }
                scheduled = false
                attachAndUpdate()
            }
        }

        private func attachAndUpdate() {
            guard isLayoutReady, let scroll = enclosingScrollView,
                  let document = scroll.documentView, document.frame.height > 0,
                  scroll.contentView.bounds.height > 0 else { return }
            if observed !== scroll {
                detachObserver()
                observed = scroll
                // A different scroll view has not been restored to this page's position yet.
                restored = false
                needsTarget = false
                appliedHeaderHeight = nil
                scroll.contentView.postsBoundsChangedNotifications = true
                notification = NotificationCenter.default.addObserver(forName: NSView.boundsDidChangeNotification,
                                                                      object: scroll.contentView, queue: .main) { [weak self] _ in
                    Task { @MainActor [weak self] in self?.scheduleUpdate() }
                }
            }
            if !restored || needsTarget {
                let requested = restored ? (targetOffset ?? initialOffset) : initialOffset
                let limit = max(0, document.frame.height - scroll.contentView.bounds.height)
                let point = NSPoint(x: scroll.contentView.bounds.minX, y: min(requested, limit))
                if restored {
                    NSAnimationContext.runAnimationGroup { context in
                        context.duration = 0.3
                        context.timingFunction = CAMediaTimingFunction(name: .easeInEaseOut)
                        scroll.contentView.animator().setBoundsOrigin(point)
                    }
                } else {
                    scroll.contentView.scroll(to: point)
                }
                scroll.reflectScrolledClipView(scroll.contentView)
                restored = true
                needsTarget = false
                appliedHeaderHeight = headerHeight
            } else if let applied = appliedHeaderHeight, applied != headerHeight {
                // Restoration ran before the header reported its height (offsets are computed with
                // it): shift by the difference so the same row stays at the top.
                let limit = max(0, document.frame.height - scroll.contentView.bounds.height)
                let y = min(limit, max(0, scroll.contentView.bounds.minY + (headerHeight - applied)))
                scroll.contentView.scroll(to: NSPoint(x: scroll.contentView.bounds.minX, y: y))
                scroll.reflectScrolledClipView(scroll.contentView)
                appliedHeaderHeight = headerHeight
            }
            publish()
        }

        private func publish() {
            guard active, restored, let scroll = observed else { return }
            changed?(scroll.contentView.bounds.minY)
        }

        func detach() {
            active = false
            changed = nil
            detachObserver()
        }

        private func detachObserver() {
            if let notification { NotificationCenter.default.removeObserver(notification) }
            notification = nil
            observed = nil
        }
    }
}

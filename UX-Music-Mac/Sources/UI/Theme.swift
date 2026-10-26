import SwiftUI

/// Colour and metric tokens mirrored from the web UI (`src/renderer/styles/base.css`, `layout.css`,
/// `components.css`, `views.css`). The app is dark-only, like the web UI.
enum Theme {
    // Base text follows base.css; raised surfaces and glass use brighter text.
    static let textPrimary = Color(hex: 0xFFFFFF)
    static let textSecondary = Color(hex: 0xA1A1AA)
    static let textMuted = Color(hex: 0x71717A)
    static let textSecondaryRaised = Color(hex: 0xE0E0E6)
    static let textMutedRaised = Color(hex: 0xC0C0C8)
    static let bgDarkest = Color(hex: 0x161618)
    static let bgDark = Color(hex: 0x1C1C1E)
    static let bgMedium = Color(hex: 0x2C2C2E)
    static let bgLight = Color(hex: 0x3A3A3C)
    static let bgHover = Color(hex: 0x444446)
    /// A dark veil between glass and text; even a white backdrop stays below the raised surfaces.
    static let glassTextBacking = bgDark.opacity(0.8)
    static let highlightPink = Color(hex: 0xFF5D77)
    static let highlightBlue = Color(hex: 0x3B82F6)
    static let accent = Color(hex: 0x0A84FF)

    /// `.sidebar { background-color: #1a1a1c }` (layout.css).
    static let sidebarBackground = Color(hex: 0x1A1A1C)
    /// `#progress-bar { background: #4d4d4d }` (components.css).
    static let sliderTrack = Color(hex: 0x4D4D4D)
    /// `.queue-item.playing { background-color: rgba(255, 255, 255, 0.1) }` (views.css).
    static let currentRowBackground = Color.white.opacity(0.1)
    /// `.title-bar { background-color: var(--bg-light) }` height (layout.css).
    static let titleBarBackground = bgLight
    /// `#music-list-header .song-hires { color: #D9A300 }` (views.css) and the HR badge stroke.
    static let hiResGold = Color(hex: 0xD9A300)
    /// `.song-item.selected { background-color: rgba(80, 120, 220, 0.25) }` (views.css).
    static let selectedRowBackground = Color(red: 80 / 255, green: 120 / 255, blue: 220 / 255, opacity: 0.25)
    static let selectedRowHoverBackground = Color(red: 80 / 255, green: 120 / 255, blue: 220 / 255, opacity: 0.4)
    static let selectedRowEdge = Color(red: 90 / 255, green: 130 / 255, blue: 255 / 255, opacity: 0.7)
    /// `.play-all-btn { background: linear-gradient(90deg, pink, blue) }` (views.css).
    static let accentGradient = LinearGradient(colors: [highlightPink, highlightBlue], startPoint: .leading, endPoint: .trailing)
    /// The cream music note drawn on the default artwork.
    static let placeholderNote = Color(hex: 0xFBE9DF)

    enum Metrics {
        static let sidebarWidth: CGFloat = 220
        static let rightPaneDefaultWidth: CGFloat = 300
        static let rightPaneMinWidth: CGFloat = 240
        static let rightPaneMaxWidth: CGFloat = 600
        /// `.title-bar { height: 32px }` (layout.css).
        static let titleBarHeight: CGFloat = 32
        /// Space the floating playback bar takes at the window's bottom (`--footer-height`):
        /// the bar's own height plus its 20px offset, measured from the web UI's layout.
        static let footerHeight: CGFloat = 86
        static let songRowHeight: CGFloat = 56
        static let gridSpacing: CGFloat = 24
        /// `.main-content .view-container { padding: 10px }` (layout.css).
        static let contentPadding: CGFloat = 10
    }
}

extension View {
    /// Preserve the system glass rim while bounding the backdrop brightness underneath text.
    @ViewBuilder
    func readableGlass<S: Shape, F: ShapeStyle>(in shape: S, interactive: Bool = false, fallback: F) -> some View {
        if #available(macOS 26.0, *) {
            background(shape.fill(Theme.glassTextBacking))
                .liquidGlass(in: shape, interactive: interactive, fallback: fallback)
        } else {
            liquidGlass(in: shape, interactive: interactive, fallback: fallback)
        }
    }

    /// Keeps the scroll indicators above the floating playback bar. The content itself still scrolls
    /// underneath it (the Liquid Glass bar needs something to refract); only the indicator's track and thumb stop
    /// at the bar's top edge. Applied once to each region the bar overlaps, and read by every scroll view inside.
    func scrollIndicatorsAboveFloatingBar() -> some View {
        contentMargins(.bottom, Theme.Metrics.footerHeight, for: .scrollIndicators)
    }
}

extension Color {
    init(hex: UInt32, opacity: Double = 1) {
        self.init(.sRGB,
                  red: Double((hex >> 16) & 0xFF) / 255,
                  green: Double((hex >> 8) & 0xFF) / 255,
                  blue: Double(hex & 0xFF) / 255,
                  opacity: opacity)
    }
}

/// Hover / press feedback shared by the sidebar rows, grid cards and list rows.
struct HoverHighlightStyle: ButtonStyle {
    var isSelected = false
    var normal: Color = .clear
    var hovered: Color = Theme.bgLight
    var selected: Color = Theme.bgLight
    var cornerRadius: CGFloat = 4

    func makeBody(configuration: Configuration) -> some View {
        HoverHighlightBody(configuration: configuration, style: self)
    }

    private struct HoverHighlightBody: View {
        let configuration: ButtonStyleConfiguration
        let style: HoverHighlightStyle
        @State private var isHovered = false

        var body: some View {
            configuration.label
                .contentShape(RoundedRectangle(cornerRadius: style.cornerRadius))
                .background(
                    RoundedRectangle(cornerRadius: style.cornerRadius)
                        .fill(style.isSelected ? style.selected : (isHovered ? style.hovered : style.normal))
                )
                .opacity(configuration.isPressed ? 0.8 : 1)
                .onHover { hovering in
                    withAnimation(.easeOut(duration: 0.15)) { isHovered = hovering }
                }
        }
    }
}

/// Icon-only transport buttons: secondary grey, white on hover, `scale(1.1)` like the web UI.
struct IconButtonStyle: ButtonStyle {
    var tint: Color = Theme.textSecondary
    var hoverScale: CGFloat = 1.1

    func makeBody(configuration: Configuration) -> some View {
        IconButtonBody(configuration: configuration, tint: tint, hoverScale: hoverScale)
    }

    private struct IconButtonBody: View {
        let configuration: ButtonStyleConfiguration
        let tint: Color
        let hoverScale: CGFloat
        @State private var isHovered = false

        var body: some View {
            configuration.label
                .foregroundStyle(isHovered && (tint == Theme.textSecondary || tint == Theme.textSecondaryRaised) ? Theme.textPrimary : tint)
                .contentShape(Rectangle())
                .scaleEffect(configuration.isPressed ? 0.95 : (isHovered ? hoverScale : 1))
                .onHover { isHovered = $0 }
                .animation(.easeOut(duration: 0.15), value: isHovered)
        }
    }
}

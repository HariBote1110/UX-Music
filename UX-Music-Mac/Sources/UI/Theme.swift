import SwiftUI

/// Colour and metric tokens mirrored from the web UI (`src/renderer/styles/base.css`, `layout.css`,
/// `components.css`, `views.css`). The app is dark-only, like the web UI.
enum Theme {
    // base.css palette
    static let textPrimary = Color(hex: 0xFFFFFF)
    static let textSecondary = Color(hex: 0xA1A1AA)
    static let textMuted = Color(hex: 0x71717A)
    static let bgDarkest = Color(hex: 0x161618)
    static let bgDark = Color(hex: 0x1C1C1E)
    static let bgMedium = Color(hex: 0x2C2C2E)
    static let bgLight = Color(hex: 0x3A3A3C)
    static let bgHover = Color(hex: 0x444446)
    static let highlightPink = Color(hex: 0xFF5D77)
    static let highlightBlue = Color(hex: 0x3B82F6)
    static let accent = Color(hex: 0x0A84FF)

    /// `.sidebar { background-color: #1a1a1c }` (layout.css).
    static let sidebarBackground = Color(hex: 0x1A1A1C)
    /// `#progress-bar { background: #4d4d4d }` (components.css).
    static let sliderTrack = Color(hex: 0x4D4D4D)
    /// `.queue-item.playing { background-color: rgba(255, 255, 255, 0.1) }` (views.css).
    static let currentRowBackground = Color.white.opacity(0.1)
    /// The cream music note drawn on the default artwork.
    static let placeholderNote = Color(hex: 0xFBE9DF)

    enum Metrics {
        static let sidebarWidth: CGFloat = 220
        static let rightPaneDefaultWidth: CGFloat = 300
        static let rightPaneMinWidth: CGFloat = 240
        static let rightPaneMaxWidth: CGFloat = 600
        static let gridSpacing: CGFloat = 24
        static let contentPadding: CGFloat = 24
        static let footerHeight: CGFloat = 72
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
                .onHover { isHovered = $0 }
                .animation(.easeOut(duration: 0.15), value: isHovered)
        }
    }
}

/// Icon-only transport buttons: secondary grey, white on hover, `scale(1.1)` like the web UI.
struct IconButtonStyle: ButtonStyle {
    var tint: Color = Theme.textSecondary

    func makeBody(configuration: Configuration) -> some View {
        IconButtonBody(configuration: configuration, tint: tint)
    }

    private struct IconButtonBody: View {
        let configuration: ButtonStyleConfiguration
        let tint: Color
        @State private var isHovered = false

        var body: some View {
            configuration.label
                .foregroundStyle(isHovered && tint == Theme.textSecondary ? Theme.textPrimary : tint)
                .contentShape(Rectangle())
                .scaleEffect(configuration.isPressed ? 0.95 : (isHovered ? 1.1 : 1))
                .onHover { isHovered = $0 }
                .animation(.easeOut(duration: 0.15), value: isHovered)
        }
    }
}

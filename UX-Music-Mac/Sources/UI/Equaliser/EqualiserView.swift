import SwiftUI

/// The shared graphic equaliser (`graphic-equaliser.ts`): ON/OFF switch, preset menu, リセット, the curve
/// editor on a canvas and the per-band readout. `Layout` only changes the canvas height
/// (`.graphic-eq--sidebar` / `.graphic-eq--settings`).
struct EqualiserView: View {
    enum Layout {
        case sidebar, settings
        /// `clamp(180px, 32vh, 260px)` / `clamp(220px, 40vh, 320px)` against the window height.
        func canvasHeight(windowHeight: CGFloat) -> CGFloat {
            switch self {
            case .sidebar: min(260, max(180, windowHeight * 0.32))
            case .settings: min(320, max(220, windowHeight * 0.40))
            }
        }
    }

    let layout: Layout
    var windowHeight: CGFloat = 800
    @Environment(AppModel.self) private var model

    var body: some View {
        let store = model.equaliser
        VStack(spacing: 12) {
            HStack(spacing: 10) {
                EqualiserSwitch(isOn: Binding(get: { store.settings.active }, set: { store.setActive($0) }))
                PresetMenu()
                Button { store.reset() } label: {
                    Text("リセット")
                        .font(.system(size: 12))
                        .foregroundStyle(Theme.textSecondary)
                        .padding(.horizontal, 8).padding(.vertical, 4)
                        .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(Theme.bgLight, lineWidth: 1))
                }
                .buttonStyle(.plain)
                .accessibilityLabel("イコライザーをリセット")
            }
            Group {
                EqualiserCurve(layout: layout)
                    .frame(height: layout.canvasHeight(windowHeight: windowHeight))
                Readout(bands: store.settings.bands, fontSize: layout == .settings ? 12 : 11)
            }
            .opacity(store.settings.active ? 1 : 0.4)
            .allowsHitTesting(store.settings.active)
        }
        .animation(.easeOut(duration: 0.3), value: store.settings.active)
    }
}

/// `.switch`: a 34x20 pill, `--bg-light` off and the pink → blue gradient on, with a 14px white knob.
struct EqualiserSwitch: View {
    @Binding var isOn: Bool

    var body: some View {
        Button { isOn.toggle() } label: {
            ZStack(alignment: .leading) {
                Capsule().fill(isOn ? AnyShapeStyle(Theme.accentGradient) : AnyShapeStyle(Theme.bgLight))
                Circle().fill(Color.white).frame(width: 14, height: 14).offset(x: isOn ? 17 : 3)
            }
            .frame(width: 34, height: 20)
            .animation(.easeInOut(duration: 0.4), value: isOn)
        }
        .buttonStyle(.plain)
        .accessibilityLabel("イコライザー")
        .accessibilityValue(isOn ? "オン" : "オフ")
        .accessibilityAddTraits(.isToggle)
    }
}

/// `.graphic-eq-preset-select`: カスタム and the seven presets; the matching one is selected.
private struct PresetMenu: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let store = model.equaliser
        let current = store.matchedPreset
        Menu {
            Button { } label: { Label("カスタム", systemImage: current == nil ? "checkmark" : "") }.disabled(true)
            ForEach(EqualiserMaths.presets, id: \.name) { preset in
                Button { store.applyPreset(preset.name) } label: { Label(preset.name, systemImage: current == preset.name ? "checkmark" : "") }
            }
        } label: {
            HStack {
                Text(current ?? "カスタム").font(.system(size: 13)).foregroundStyle(Theme.textPrimary)
                Spacer(minLength: 4)
                Image(systemName: "chevron.up.chevron.down").font(.system(size: 9)).foregroundStyle(Theme.textSecondary)
            }
            .padding(.horizontal, 8).padding(.vertical, 5)
            .frame(maxWidth: .infinity)
            .background(RoundedRectangle(cornerRadius: 4).fill(Theme.bgLight))
            .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(Theme.bgMedium, lineWidth: 1))
        }
        .menuStyle(.borderlessButton)
        .menuIndicator(.hidden)
        .accessibilityLabel("プリセット")
    }
}

/// `.graphic-eq-readout`: `31Hz+0.0dB` per band, the frequency bold and secondary.
private struct Readout: View {
    let bands: [Double]
    let fontSize: CGFloat

    var body: some View {
        FlowLayout(spacing: 4, lineSpacing: 4) {
            ForEach(Array(EqualiserMaths.bandFrequencies.enumerated()), id: \.offset) { index, frequency in
                let value = index < bands.count ? bands[index] : 0
                HStack(spacing: 4) {
                    Text("\(EqualiserMaths.frequencyLabel(frequency))Hz").fontWeight(.semibold).foregroundStyle(Theme.textSecondary)
                    Text("\(value > 0 ? "+" : "")\(String(format: "%.1f", value))dB").foregroundStyle(Theme.textMuted)
                }
                .font(.system(size: fontSize))
                .fixedSize()
                .padding(.trailing, 6)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("各帯域のゲイン")
        .accessibilityValue(zip(EqualiserMaths.bandFrequencies, bands).map { EqualiserMaths.readoutText(frequency: $0, db: $1) }.joined(separator: "、"))
    }
}

/// Wraps its children onto lines like `flex-wrap: wrap`.
struct FlowLayout: Layout {
    var spacing: CGFloat = 4
    var lineSpacing: CGFloat = 4

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        arrange(width: proposal.width ?? .infinity, subviews: subviews).size
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let result = arrange(width: bounds.width, subviews: subviews)
        for (index, origin) in result.origins.enumerated() {
            subviews[index].place(at: CGPoint(x: bounds.minX + origin.x, y: bounds.minY + origin.y), proposal: .unspecified)
        }
    }

    private func arrange(width: CGFloat, subviews: Subviews) -> (size: CGSize, origins: [CGPoint]) {
        var origins: [CGPoint] = []
        var x: CGFloat = 0, y: CGFloat = 0, lineHeight: CGFloat = 0, maxX: CGFloat = 0
        for subview in subviews {
            let size = subview.sizeThatFits(.unspecified)
            if x > 0, x + size.width > width { x = 0; y += lineHeight + lineSpacing; lineHeight = 0 }
            origins.append(CGPoint(x: x, y: y))
            x += size.width + spacing
            maxX = max(maxX, x - spacing)
            lineHeight = max(lineHeight, size.height)
        }
        return (CGSize(width: maxX, height: y + lineHeight), origins)
    }
}

/// The curve editor canvas, drawn exactly as the web canvas renders: faint dB / band grid lines with
/// `#888` labels, the curve and the band points (the web's `var(--highlight-pink)` is not a valid canvas
/// colour, so the browser keeps the grid's faint white stroke and `#888` fill — reproduced as seen).
private struct EqualiserCurve: View {
    let layout: EqualiserView.Layout
    @Environment(AppModel.self) private var model
    @State private var activeBand: Int?

    var body: some View {
        let store = model.equaliser
        GeometryReader { proxy in
            let width = Double(proxy.size.width), height = Double(proxy.size.height)
            Canvas { context, size in
                draw(&context, size: size, bands: store.settings.bands, dragging: store.draggingBand)
            }
            .contentShape(Rectangle())
            .gesture(
                DragGesture(minimumDistance: 0)
                    .onChanged { value in
                        if activeBand == nil {
                            activeBand = EqualiserMaths.nearestBandIndex(x: Double(value.startLocation.x), y: Double(value.startLocation.y),
                                                                         width: width, height: height, bands: store.settings.bands)
                        }
                        if let band = activeBand {
                            store.drag(band: band, db: EqualiserMaths.draggedDB(forY: Double(value.location.y), height: height))
                        }
                    }
                    .onEnded { _ in activeBand = nil; store.endDrag() }
            )
        }
        .accessibilityHidden(true)
    }

    private func draw(_ context: inout GraphicsContext, size: CGSize, bands: [Double], dragging: Int?) {
        let width = Double(size.width), height = Double(size.height)
        let gridColour = Color.white.opacity(0.12)
        let labelColour = Color(hex: 0x888888)
        var db = EqualiserMaths.minDB
        while db <= EqualiserMaths.maxDB {
            let y = EqualiserMaths.dbToY(db, height: height)
            context.stroke(Path { $0.move(to: CGPoint(x: 0, y: y)); $0.addLine(to: CGPoint(x: width, y: y)) }, with: .color(gridColour), lineWidth: 1)
            if db != 0 {
                context.draw(Text("\(Int(db))").font(.system(size: 10)).foregroundStyle(labelColour), at: CGPoint(x: 4, y: y - 2), anchor: .bottomLeading)
            }
            db += 6
        }
        for frequency in EqualiserMaths.bandFrequencies {
            let x = EqualiserMaths.freqToX(frequency, width: width)
            context.stroke(Path { $0.move(to: CGPoint(x: x, y: 0)); $0.addLine(to: CGPoint(x: x, y: height)) }, with: .color(gridColour), lineWidth: 1)
            context.draw(Text(EqualiserMaths.frequencyLabel(frequency)).font(.system(size: 10)).foregroundStyle(labelColour),
                         at: CGPoint(x: x + 4, y: height - 4), anchor: .bottomLeading)
        }
        let points = EqualiserMaths.bandFrequencies.enumerated().map { index, frequency in
            CGPoint(x: EqualiserMaths.freqToX(frequency, width: width), y: EqualiserMaths.dbToY(index < bands.count ? bands[index] : 0, height: height))
        }
        var curve = Path()
        curve.move(to: CGPoint(x: 0, y: points[0].y))
        points.forEach { curve.addLine(to: $0) }
        curve.addLine(to: CGPoint(x: width, y: points[points.count - 1].y))
        context.stroke(curve, with: .color(gridColour), lineWidth: 2)
        for (index, point) in points.enumerated() {
            context.fill(Path(ellipseIn: CGRect(x: point.x - 5, y: point.y - 5, width: 10, height: 10)),
                         with: .color(index == dragging ? .white : labelColour))
        }
    }
}

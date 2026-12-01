import SwiftUI

/// `#mtp-device-button` and `#mtp-device-popup` in the playback bar: shown only while a device is connected.
struct MTPDeviceControl: View {
    @Environment(AppModel.self) private var model
    @State private var popupHeight: CGFloat = 200

    var body: some View {
        Button {
            model.isDevicePopupOpen = false
            model.mtp.isPopupOpen.toggle()
        } label: {
            // While a transfer runs, the button itself is the progress sign: it is
            // visible from every screen, unlike the device pages' progress panel.
            if model.mtp.activity != nil {
                ProgressView().controlSize(.small).padding(5)
            } else {
                Image(systemName: "iphone").font(.system(size: 20)).padding(5)
            }
        }
        .buttonStyle(IconButtonStyle(tint: Theme.textSecondaryRaised))
        .padding(.leading, 8)
        .help("MTPデバイス")
        .accessibilityLabel("MTPデバイス")
        .overlay(alignment: .topTrailing) {
            if model.mtp.isPopupOpen {
                MTPDevicePopup()
                    .fixedSize()
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { popupHeight = $0 }
                    // Bottom edge 15px above the button, like `.device-popup { bottom: calc(100% + 15px) }`.
                    .offset(y: -(popupHeight + 15))
                    .transition(.opacity.combined(with: .offset(y: 10)))
            }
        }
        .animation(.easeOut(duration: 0.2), value: model.mtp.isPopupOpen)
        .zIndex(3)
    }
}

private struct MTPDevicePopup: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let mtp = model.mtp
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 6) {
                Text(mtp.deviceName).font(.system(size: 14, weight: .bold)).lineLimit(1)
                MTPGradientBar(fraction: mtp.usage.usedFraction)
                Text(mtp.usage.popupLabel).font(.system(size: 11)).foregroundStyle(Theme.textSecondaryRaised).lineLimit(1)
            }
            .padding(.horizontal, 12).padding(.vertical, 10)
            if let activity = mtp.activity {
                VStack(alignment: .leading, spacing: 6) {
                    Text(activity.label).font(.system(size: 12)).lineLimit(1).truncationMode(.middle)
                    MTPGradientBar(fraction: activity.fraction)
                }
                .padding(.horizontal, 12).padding(.bottom, 10)
                .accessibilityElement(children: .combine)
                .accessibilityLabel("転送の進行状況")
            }
            VStack(spacing: 0) {
                PopupRow(title: "ストレージを参照") { model.openMTPBrowser() }
                PopupRow(title: "キューを転送") { model.openMTPQueueTransfer() }
                PopupRow(title: "デバイスを取り外す") { Task { await mtp.eject() } }
            }
        }
        .padding(8)
        .frame(width: 250)
        .readableGlass(in: RoundedRectangle(cornerRadius: 12), fallback: Theme.bgLight)
        .shadow(color: .black.opacity(0.5), radius: 6, y: 4)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("MTPデバイス")
    }
}

private struct PopupRow: View {
    let title: String
    let action: () -> Void
    @State private var isHovered = false

    var body: some View {
        Button(action: action) {
            Text(title)
                .font(.system(size: 14))
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 12).padding(.vertical, 10)
                .background(RoundedRectangle(cornerRadius: 4).fill(isHovered ? Theme.bgHover : .clear))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
    }
}

import SwiftUI

/// `#notification-toast`: a `--bg-light` card, 8px radius, bottom 110px / right 20px, fading in with a
/// 20px rise. macOS 26 draws it as Liquid Glass; macOS 14/15 keep the web's flat fill and shadow.
struct ToastHost: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        ZStack(alignment: .bottomTrailing) {
            if let toast = model.toasts.current {
                ToastCard(message: toast.message, action: toast.action) { model.toasts.dismiss() }
                    .id(toast.id)
                    .padding(.trailing, 20)
                    .padding(.bottom, 110)
                    .transition(.opacity.combined(with: .offset(y: 20)))
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomTrailing)
        .animation(.easeOut(duration: 0.3), value: model.toasts.current?.id)
    }
}

private struct ToastCard: View {
    let message: String
    let action: ToastAction?
    let dismiss: () -> Void

    private var label: some View {
        Text(message)
            .font(.system(size: 16))
            .foregroundStyle(Theme.textPrimary)
            .multilineTextAlignment(.leading)
    }

    private var content: some View {
        HStack(spacing: 16) {
            label
            if let action {
                Button { action.handler(); dismiss() } label: {
                    Text(action.title)
                        .font(.system(size: 14, weight: .bold))
                        .padding(.horizontal, 12).padding(.vertical, 6)
                        .background(RoundedRectangle(cornerRadius: 4).fill(Theme.bgHover))
                }
                .buttonStyle(.plain)
            }
        }
    }

    var body: some View {
        // As wide as the text, up to 420pt (then it wraps), like the web toast's shrink-to-fit box.
        ViewThatFits(in: .horizontal) {
            content.fixedSize()
            content.frame(width: 420, alignment: .leading)
        }
            .padding(.horizontal, 20).padding(.vertical, 12)
            .readableGlass(in: RoundedRectangle(cornerRadius: 8), fallback: Theme.bgLight)
            .shadow(color: .black.opacity(0.5), radius: 12, y: 4)
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.updatesFrequently)
            .allowsHitTesting(action != nil)
    }
}

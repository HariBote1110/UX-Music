import CoreGraphics

/// Only `.playback-bar` itself absorbs input; its outer margin stays transparent.
enum PlaybackBarHitRegion {
    static let cornerRadius: CGFloat = 16

    static func contains(_ point: CGPoint, in bounds: CGRect) -> Bool {
        CGPath(roundedRect: bounds, cornerWidth: cornerRadius, cornerHeight: cornerRadius, transform: nil).contains(point)
    }
}

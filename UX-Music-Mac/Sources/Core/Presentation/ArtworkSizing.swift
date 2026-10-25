import CoreGraphics

/// Thumbnail sizes for `createArtwork`: cover the drawn pixels without decoding the original.
enum ArtworkSizing {
    enum Bucket: Int, CaseIterable, Sendable {
        case tiny = 64, row = 96, small = 128, compact = 256, medium = 384, standard = 512, large = 768, full = 1200

        init(pointSize: CGFloat, displayScale: CGFloat) {
            let pixels = (max(0, pointSize) * max(1, displayScale)).rounded(.up)
            self = Self.allCases.first { CGFloat($0.rawValue) >= pixels } ?? .full
        }
    }

    static let cacheByteLimit = 48 * 1024 * 1024
    static let cacheCountLimit = 24
    static func byteCost(bytesPerRow: Int, height: Int) -> Int { bytesPerRow * height }
}

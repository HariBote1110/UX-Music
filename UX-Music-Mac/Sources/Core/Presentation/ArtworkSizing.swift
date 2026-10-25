import CoreGraphics

/// Thumbnail sizes for `createArtwork`: cover the drawn pixels without decoding the original.
enum ArtworkSizing {
    enum Bucket: Int, CaseIterable, Sendable {
        case tiny = 64, row = 96, small = 128, compact = 256, gridSmall = 336, medium = 384
        case gridLarge = 480, standard = 512, large = 768, full = 1200

        init(pointSize: CGFloat, displayScale: CGFloat) {
            let pixels = (max(0, pointSize) * max(1, displayScale)).rounded(.up)
            self = Self.allCases.first { CGFloat($0.rawValue) >= pixels } ?? .full
        }
    }

    struct CacheBudget: Equatable, Sendable {
        let countLimit: Int
        let byteLimit: Int

        init(viewport: CGSize, density: GridDensity, displayScale: CGFloat) {
            let layout = CollectionGridLayout(width: viewport.width, minimum: density.minItemWidth, padding: 10, spacing: 24)
            let screenRows = max(1, Int(ceil(max(0, viewport.height) / (layout.cardWidth + 50 + 24))))
            let pixels = Bucket(pointSize: max(1, layout.cardWidth - 2 * 16), displayScale: displayScale).rawValue
            // One visible screen (including a partial row) and one screen of decoded margin.
            countLimit = layout.columns * (2 * screenRows + 1)
            byteLimit = countLimit * pixels * pixels * 4
        }
    }

    // 1400x900, with the 220pt sidebar, 300pt pane, 7pt divider and 32pt title strip.
    static let referenceCacheBudget = CacheBudget(viewport: CGSize(width: 1400 - 220 - 300 - 7, height: 900 - 32),
                                                  density: .large, displayScale: 2)
    static let cacheByteLimit = referenceCacheBudget.byteLimit
    static let cacheCountLimit = referenceCacheBudget.countLimit
    static func byteCost(bytesPerRow: Int, height: Int) -> Int { bytesPerRow * height }
}

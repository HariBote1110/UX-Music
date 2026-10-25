import CoreGraphics
import Testing
@testable import UX_Music

struct ArtworkMemoryTests {
    @Test func choosesTheSmallestBucketCoveringTheDrawnPixels() {
        let buckets = [64, 96, 128, 256, 384, 512, 768, 1200]
        #expect(ArtworkSizing.Bucket.allCases.map(\.rawValue) == buckets)
        for scale: CGFloat in [1, 1.5, 2, 3] {
            for points: CGFloat in [32, 40, 96, 128, 160, 220, 320, 600] {
                let pixels = Int((points * scale).rounded(.up))
                let expected = buckets.first { $0 >= pixels } ?? buckets.last!
                #expect(ArtworkSizing.Bucket(pointSize: points, displayScale: scale).rawValue == expected)
            }
        }
    }

    @Test func exactBoundariesDoNotJumpToTheNextBucket() {
        for bucket in ArtworkSizing.Bucket.allCases {
            let scale: CGFloat = 2
            #expect(ArtworkSizing.Bucket(pointSize: CGFloat(bucket.rawValue) / scale, displayScale: scale) == bucket)
        }
    }

    @Test func bitmapCostIncludesRowPaddingAndCacheHasAByteBudget() {
        let width = 127
        let height = 93
        let bytesPerRow = ((width * 4 + 63) / 64) * 64
        #expect(ArtworkSizing.byteCost(bytesPerRow: bytesPerRow, height: height) == bytesPerRow * height)
        #expect(ArtworkSizing.cacheByteLimit == 48 * 1024 * 1024)
        #expect(ArtworkSizing.cacheCountLimit == 24)
    }
}

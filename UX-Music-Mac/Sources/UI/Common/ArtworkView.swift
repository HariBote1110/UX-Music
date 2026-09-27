import AppKit
import ImageIO
import SwiftUI

/// Loads artwork files named by `GetArtworkFilePath` and keeps decoded thumbnails in memory.
/// Decoding happens off the main thread; the cache key is artwork id + size bucket.
@MainActor
final class ArtworkStore {
    static let shared = ArtworkStore()

    enum Bucket: Int {
        case small = 96, medium = 480, large = 1200

        /// Picks the smallest bucket that still covers `pointSize` on a Retina display.
        init(pointSize: CGFloat) {
            let pixels = pointSize * 2
            self = pixels <= 96 ? .small : (pixels <= 480 ? .medium : .large)
        }
    }

    private let cache = NSCache<NSString, NSImage>()
    private var paths: [String: String] = [:]
    private var inFlight: [String: Task<NSImage?, Never>] = [:]
    private let client = CoreClient()

    private init() { cache.countLimit = 1500 }

    func cachedImage(for artworkId: String, bucket: Bucket) -> NSImage? {
        cache.object(forKey: Self.key(artworkId, bucket))
    }

    func image(for artworkId: String, bucket: Bucket) async -> NSImage? {
        guard !artworkId.isEmpty else { return nil }
        let key = Self.key(artworkId, bucket)
        if let image = cache.object(forKey: key) { return image }
        if let task = inFlight[key as String] { return await task.value }
        let task = Task<NSImage?, Never> { [client] in
            let path: String
            if let known = paths[artworkId] {
                path = known
            } else {
                path = (try? await client.getArtworkFilePath(artworkId)) ?? ""
                paths[artworkId] = path
            }
            guard !path.isEmpty else { return nil }
            let maxPixels = bucket.rawValue
            let decoded = await Task.detached(priority: .utility) { DecodedImage.load(path: path, maxPixels: maxPixels) }.value
            guard let decoded else { return nil }
            return NSImage(cgImage: decoded.image, size: NSSize(width: decoded.image.width, height: decoded.image.height))
        }
        inFlight[key as String] = task
        let image = await task.value
        inFlight[key as String] = nil
        if let image { cache.setObject(image, forKey: key) }
        return image
    }

    private static func key(_ artworkId: String, _ bucket: Bucket) -> NSString { "\(artworkId)#\(bucket.rawValue)" as NSString }
}

/// A decoded, immutable bitmap handed from the decoding task to the main actor.
private struct DecodedImage: @unchecked Sendable {
    let image: CGImage

    static func load(path: String, maxPixels: Int) -> DecodedImage? {
        guard let source = CGImageSourceCreateWithURL(URL(fileURLWithPath: path) as CFURL, nil) else { return nil }
        let options: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceShouldCacheImmediately: true,
            kCGImageSourceThumbnailMaxPixelSize: maxPixels
        ]
        guard let image = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) else { return nil }
        return DecodedImage(image: image)
    }
}

/// Square (or circular) artwork with the web UI's pink → blue music-note placeholder.
struct ArtworkView: View {
    enum Shape { case rounded(CGFloat), circle }

    let artworkId: String?
    /// The largest side this view is expected to be drawn at, in points (chooses the cache bucket).
    var pointSize: CGFloat = 200
    var shape: Shape = .rounded(4)

    @State private var image: NSImage?

    private var bucket: ArtworkStore.Bucket { .init(pointSize: pointSize) }
    private var taskKey: String { "\(artworkId ?? "")#\(bucket.rawValue)" }

    var body: some View {
        Color.clear
            .aspectRatio(1, contentMode: .fit)
            .overlay {
                if let image {
                    Image(nsImage: image).resizable().interpolation(.high).aspectRatio(contentMode: .fill)
                } else {
                    ArtworkPlaceholder()
                }
            }
            .clipShape(clipShape)
            .accessibilityHidden(true)
            .task(id: taskKey) {
                guard let artworkId, !artworkId.isEmpty else { image = nil; return }
                if let cached = ArtworkStore.shared.cachedImage(for: artworkId, bucket: bucket) {
                    image = cached
                    return
                }
                image = nil
                image = await ArtworkStore.shared.image(for: artworkId, bucket: bucket)
            }
    }

    private var clipShape: AnyShape {
        switch shape {
        case .rounded(let radius): AnyShape(RoundedRectangle(cornerRadius: radius, style: .continuous))
        case .circle: AnyShape(Circle())
        }
    }
}

struct ArtworkPlaceholder: View {
    var body: some View {
        GeometryReader { proxy in
            ZStack {
                Theme.bgMedium
                LinearGradient(colors: [Theme.highlightPink.opacity(0.55), Theme.highlightBlue.opacity(0.35)],
                               startPoint: .topLeading, endPoint: .bottomTrailing)
                Image(systemName: "music.note")
                    .resizable()
                    .aspectRatio(contentMode: .fit)
                    .frame(width: proxy.size.width * 0.45, height: proxy.size.height * 0.45)
                    .foregroundStyle(Theme.placeholderNote)
                    .fontWeight(.bold)
            }
        }
    }
}

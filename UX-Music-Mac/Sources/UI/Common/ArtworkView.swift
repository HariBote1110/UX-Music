import AppKit
import ImageIO
import SwiftUI

private struct ArtworkVisibility: EnvironmentKey {
    static let defaultValue = true
}

extension EnvironmentValues {
    var artworkIsVisible: Bool {
        get { self[ArtworkVisibility.self] }
        set { self[ArtworkVisibility.self] = newValue }
    }
}

/// Loads artwork files named by `GetArtworkFilePath` and keeps decoded thumbnails in memory.
/// Decoding happens off the main thread; the cache key is artwork id + size bucket.
@MainActor
final class ArtworkStore {
    static let shared = ArtworkStore()

    typealias Bucket = ArtworkSizing.Bucket

    private let cache = NSCache<NSString, NSImage>()
    private var paths: [String: String] = [:]
    private var inFlight: [String: Task<NSImage?, Never>] = [:]
    private let client = CoreClient()
    private var memoryPressureSource: (any DispatchSourceMemoryPressure)?
    private var cacheGeneration = 0

    private init() {
        cache.countLimit = ArtworkSizing.cacheCountLimit
        cache.totalCostLimit = ArtworkSizing.cacheByteLimit
        let source = DispatchSource.makeMemoryPressureSource(eventMask: [.warning, .critical], queue: .main)
        source.setEventHandler { [weak self] in
            Task { @MainActor [weak self] in
                guard let self else { return }
                cacheGeneration += 1
                cache.removeAllObjects()
            }
        }
        source.resume()
        memoryPressureSource = source
    }

    func cachedImage(for artworkId: String, bucket: Bucket) -> NSImage? {
        cache.object(forKey: Self.key(artworkId, bucket))
    }

    func image(for artworkId: String, bucket: Bucket) async -> NSImage? {
        guard !artworkId.isEmpty else { return nil }
        let key = Self.key(artworkId, bucket)
        if let image = cache.object(forKey: key) { return image }
        if let task = inFlight[key as String] { return await task.value }
        let generation = cacheGeneration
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
        if let image, generation == cacheGeneration,
           let bitmap = image.cgImage(forProposedRect: nil, context: nil, hints: nil) {
            cache.setObject(image, forKey: key,
                            cost: ArtworkSizing.byteCost(bytesPerRow: bitmap.bytesPerRow, height: bitmap.height))
        }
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
    /// A size hint for callers; the laid-out size takes precedence when choosing the thumbnail.
    var pointSize: CGFloat = 200
    var shape: Shape = .rounded(4)

    @Environment(\.displayScale) private var displayScale
    @Environment(\.artworkIsVisible) private var artworkIsVisible
    @State private var image: NSImage?
    @State private var isVisible = false

    var body: some View {
        Color.clear
            .aspectRatio(1, contentMode: .fit)
            .overlay {
                GeometryReader { proxy in
                    let drawnSize = max(proxy.size.width, proxy.size.height)
                    let bucket = ArtworkStore.Bucket(pointSize: drawnSize > 0 ? drawnSize : pointSize, displayScale: displayScale)
                    ZStack {
                        if let image, artworkIsVisible {
                            Image(nsImage: image).resizable().interpolation(.high).aspectRatio(contentMode: .fill)
                        } else {
                            ArtworkPlaceholder()
                        }
                    }
                    .task(id: "\(artworkId ?? "")#\(bucket.rawValue)#\(drawnSize > 0)#\(isVisible)#\(artworkIsVisible)") {
                        guard !Task.isCancelled else { return }
                        guard isVisible, drawnSize > 0, let artworkId, !artworkId.isEmpty else { image = nil; return }
                        if let cached = ArtworkStore.shared.cachedImage(for: artworkId, bucket: bucket) {
                            image = artworkIsVisible ? cached : nil
                            return
                        }
                        image = nil
                        // Overscan still prefetches into the bounded cache, without retaining a card bitmap.
                        let loaded = await ArtworkStore.shared.image(for: artworkId, bucket: bucket)
                        guard isVisible, artworkIsVisible, !Task.isCancelled else { return }
                        image = loaded
                    }
                }
            }
            .clipShape(clipShape)
            .accessibilityHidden(true)
            .onAppear { isVisible = true }
            .onDisappear { isVisible = false; image = nil }
            .onChange(of: artworkIsVisible) { if !artworkIsVisible { image = nil } }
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

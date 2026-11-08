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

/// Where artwork bytes come from. The contract resolves artwork with `resolveMedia` (purpose `artwork`), whose
/// answer is a lease, and the bytes come from `readMedia`; the in-process transport cannot carry those yet.
protocol ArtworkBackend: Sendable {
    /// The encoded image of `artworkId`, or nil when the library holds none. Throws when the fetch fails.
    func imageData(artworkId: String) async throws -> Data?
}

/// Reads the artwork file the legacy core names. The ids are the ones the migrated contract data keeps.
// LEGACY(P4-K6-artwork-bytes): remove once the Mac transport can read `readMedia` bytes; until then the bytes stay here.
struct LegacyArtworkBackend: ArtworkBackend {
    let client: CoreClient

    func imageData(artworkId: String) async throws -> Data? {
        // LEGACY(P4-K6-M2): `GetArtworkFilePath` names the file; an empty path means there is no file.
        let path = try await client.getArtworkFilePath(artworkId)
        guard !path.isEmpty else { return nil }
        return try await Task.detached(priority: .utility) { try Data(contentsOf: URL(fileURLWithPath: path)) }.value
    }
}

/// Loads artwork through an `ArtworkBackend` and keeps decoded thumbnails in memory.
/// Decoding happens off the main thread; the cache key is artwork id + size bucket. A failed or missing fetch is
/// not cached, so the next appearance asks again.
@MainActor
final class ArtworkStore {
    static let shared = ArtworkStore(backend: LegacyArtworkBackend(client: CoreClient()))

    typealias Bucket = ArtworkSizing.Bucket

    private let backend: any ArtworkBackend
    private let cache = NSCache<NSString, NSImage>()
    /// Decodes in flight, by artwork id and size bucket: concurrent requests for one key share one decode.
    private var inFlight: [String: Task<NSImage?, Never>] = [:]
    /// Byte fetches in flight, by artwork id: a cell and a large view of one artwork share one fetch.
    private var fetches: [String: Task<Data?, any Error>] = [:]
    private var memoryPressureSource: (any DispatchSourceMemoryPressure)?
    private var cacheGeneration = 0

    init(backend: any ArtworkBackend) {
        self.backend = backend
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
        let task = Task<NSImage?, Never> {
            guard let data = try? await self.bytes(for: artworkId) else { return nil }
            let maxPixels = bucket.rawValue
            let decoded = await Task.detached(priority: .utility) { DecodedImage.load(data: data, maxPixels: maxPixels) }.value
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

    /// The encoded bytes of one artwork; concurrent callers for the same id wait for one fetch.
    private func bytes(for artworkId: String) async throws -> Data? {
        if let pending = fetches[artworkId] { return try await pending.value }
        let backend = self.backend
        let task = Task<Data?, any Error> { try await backend.imageData(artworkId: artworkId) }
        fetches[artworkId] = task
        defer { fetches[artworkId] = nil }
        return try await task.value
    }

    private static func key(_ artworkId: String, _ bucket: Bucket) -> NSString { "\(artworkId)#\(bucket.rawValue)" as NSString }
}

/// A decoded, immutable bitmap handed from the decoding task to the main actor.
private struct DecodedImage: @unchecked Sendable {
    let image: CGImage

    static func load(data: Data, maxPixels: Int) -> DecodedImage? {
        guard let source = CGImageSourceCreateWithData(data as CFData, nil) else { return nil }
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

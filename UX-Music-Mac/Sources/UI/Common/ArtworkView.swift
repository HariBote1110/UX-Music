import AppKit
import ImageIO
import SwiftUI
import UXMAPIClient
import UXMAPITypes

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
/// answer is a lease, and `uxm_read_media` reads the bytes the lease names. No file path is involved.
protocol ArtworkBackend: Sendable {
    /// The encoded image of `artworkId`, or nil when the library holds none. Throws when the fetch fails.
    func imageData(artworkId: String) async throws -> Data?
}

/// The lease `resolveMedia` gave for one artwork's original rendition: what `readMedia` needs.
struct ArtworkLease: Equatable, Sendable {
    let assetID: String
    let renditionID: String
    /// The `lease` query value of `MediaLease.url`. The secret lives only in that query.
    let token: String

    /// The `ReadMediaRequest` JSON: the rendition's path and the lease. No headers, so the whole rendition is read.
    var readRequest: Data {
        let object: [String: Any] = ["path": ["id": assetID, "renditionId": renditionID], "query": ["lease": token]]
        return (try? JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])) ?? Data()
    }

    /// The `lease` query value of an origin-relative lease URL such as `/v1/assets/{id}/renditions/original?lease=…`.
    static func token(fromURL url: String) -> String? {
        guard let item = URLComponents(string: "contract://host" + url)?.queryItems?.first(where: { $0.name == "lease" }),
              let value = item.value, !value.isEmpty else { return nil }
        return value
    }
}

/// Asks Go for an artwork's lease (`resolveMedia`). `nil` when there is nothing to read: no such artwork, or the media is not ready.
protocol ArtworkLeasing: Sendable {
    func lease(forArtworkID artworkID: String) async throws -> ArtworkLease?
}

struct ContractArtworkLeasing: ArtworkLeasing {
    let client: Client

    init(transport: ContractTransport) { client = ContractClient.make(transport: transport) }

    func lease(forArtworkID artworkID: String) async throws -> ArtworkLease? {
        do {
            let body = Components.Schemas.MediaResolve(resource: .artwork(.init(kind: .artwork, artworkId: artworkID)),
                                                       acceptedProfiles: [.original], purpose: .artwork)
            let resolution = try await contractCall { try await client.resolveMedia(.init(body: .json(body))).ok.body.json.result }
            switch resolution {
            case .ready(let ready):
                guard let token = ArtworkLease.token(fromURL: ready.lease.url) else {
                    throw ContractError.malformed("resolveMedia answered ready without a lease token")
                }
                return ArtworkLease(assetID: ready.assetId, renditionID: ready.renditionId ?? "original", token: token)
            default:
                return nil
            }
        } catch let error where ContractError.failure(in: error)?.code == "not_found" {
            return nil
        }
    }
}

/// Artwork bytes through the contract: `resolveMedia` gives the lease, then `readMedia` reads it off the main thread.
struct ContractArtworkBackend: ArtworkBackend {
    let leasing: any ArtworkLeasing
    let reader: any MediaByteReading

    func imageData(artworkId: String) async throws -> Data? {
        guard let lease = try await leasing.lease(forArtworkID: artworkId) else { return nil }
        let request = lease.readRequest
        let reader = self.reader
        do {
            return try await Task.detached(priority: .utility) { try reader.readMedia(request: request) }.value
        } catch let error where ContractError.failure(in: error)?.code == "not_found" {
            return nil
        }
    }
}

/// Loads artwork through an `ArtworkBackend` and keeps decoded thumbnails in memory.
/// Decoding happens off the main thread; the cache key is artwork id + size bucket. A failed or missing fetch is
/// not cached, so the next appearance asks again.
@MainActor
final class ArtworkStore {
    static let shared = ArtworkStore(backend: ArtworkStore.productionBackend(transport: UXCore.shared.transport))

    /// The app's backend: artwork through the contract, over the running core's transport.
    static func productionBackend(transport: ContractTransport) -> any ArtworkBackend {
        ContractArtworkBackend(leasing: ContractArtworkLeasing(transport: transport), reader: NativeMediaReader())
    }

    typealias Bucket = ArtworkSizing.Bucket

    private let backend: any ArtworkBackend
    private let cache = NSCache<NSString, NSImage>()
    /// Decodes in flight, by artwork id and size bucket: concurrent requests for one key share one decode.
    private var inFlight: [String: Task<NSImage?, Never>] = [:]
    /// Byte fetches in flight, by artwork id: a cell and a large view of one artwork share one fetch.
    private var fetches: [String: Task<Data?, any Error>] = [:]
    private var memoryPressureSource: (any DispatchSourceMemoryPressure)?
    private var cacheGeneration = 0
    /// Bumped per artwork by `invalidate`: a fetch or decode that started before the bump must not
    /// write its (stale) result into the cache when it finishes.
    private var artworkGenerations: [String: Int] = [:]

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

    /// Drops every size of one artwork from the cache, so the next view of it asks the backend again.
    /// Work already in flight for the artwork is detached from the shared slots and barred from the
    /// cache by the generation bump, so it cannot resurrect the old rendition when it finishes; the
    /// original caller still receives the image it asked for.
    func invalidate(artworkId: String) {
        for bucket in Bucket.allCases {
            cache.removeObject(forKey: Self.key(artworkId, bucket))
            inFlight[Self.key(artworkId, bucket) as String] = nil
        }
        fetches[artworkId] = nil
        artworkGenerations[artworkId, default: 0] += 1
    }

    func image(for artworkId: String, bucket: Bucket) async -> NSImage? {
        guard !artworkId.isEmpty else { return nil }
        let key = Self.key(artworkId, bucket)
        if let image = cache.object(forKey: key) { return image }
        if let task = inFlight[key as String] { return await task.value }
        let generation = cacheGeneration
        let artworkGeneration = artworkGenerations[artworkId] ?? 0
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
        if let image, generation == cacheGeneration, artworkGeneration == (artworkGenerations[artworkId] ?? 0),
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
    /// The artwork the shown image belongs to. A resize crosses size buckets and restarts the load;
    /// while the new bucket decodes, the image of the same artwork stays up (rescaled) instead of
    /// blanking to the placeholder. A different artwork still clears at once.
    @State private var imageArtworkId: String?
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
                        guard isVisible, drawnSize > 0, let artworkId, !artworkId.isEmpty else { image = nil; imageArtworkId = nil; return }
                        if let cached = ArtworkStore.shared.cachedImage(for: artworkId, bucket: bucket) {
                            image = artworkIsVisible ? cached : nil
                            imageArtworkId = artworkIsVisible ? artworkId : nil
                            return
                        }
                        // Keep the same artwork's image up while this bucket loads; only a different
                        // artwork (or none shown yet) starts from the placeholder.
                        if imageArtworkId != artworkId { image = nil; imageArtworkId = nil }
                        // Overscan still prefetches into the bounded cache, without retaining a card bitmap.
                        let loaded = await ArtworkStore.shared.image(for: artworkId, bucket: bucket)
                        guard isVisible, artworkIsVisible, !Task.isCancelled else { return }
                        if let loaded { image = loaded; imageArtworkId = artworkId }
                    }
                }
            }
            .clipShape(clipShape)
            .accessibilityHidden(true)
            .onAppear { isVisible = true }
            .onDisappear { isVisible = false; image = nil; imageArtworkId = nil }
            .onChange(of: artworkIsVisible) { if !artworkIsVisible { image = nil; imageArtworkId = nil } }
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

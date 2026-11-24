import AppKit
import ImageIO
import Testing
@testable import UX_Music

struct ArtworkMemoryTests {
    @Test func choosesTheSmallestBucketCoveringTheDrawnPixels() {
        let buckets = [64, 96, 128, 256, 336, 384, 480, 512, 768, 1200]
        #expect(ArtworkSizing.Bucket.allCases.map(\.rawValue) == buckets)
        for scale: CGFloat in [1, 1.5, 2, 3] {
            for points: CGFloat in [32, 40, 96, 128, 160, 163.25, 220, 236.333, 320, 600] {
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
        #expect(ArtworkSizing.cacheByteLimit == ArtworkSizing.referenceCacheBudget.byteLimit)
        #expect(ArtworkSizing.cacheCountLimit == ArtworkSizing.referenceCacheBudget.countLimit)
        #expect(ArtworkSizing.cacheByteLimit < 48 * 1024 * 1024)
    }

    @Test func cacheBudgetCoversTheVisibleGridAndOneScreenOfMargin() {
        for density in GridDensity.allCases {
            for width: CGFloat in [573, 873, 1180] {
                let viewport = CGSize(width: width, height: 900 - 32)
                let budget = ArtworkSizing.CacheBudget(viewport: viewport, density: density, displayScale: 2)
                let available = width - 2 * Theme.Metrics.contentPadding
                let columns = Int((available + Theme.Metrics.gridSpacing) / (density.minItemWidth + Theme.Metrics.gridSpacing))
                let cardWidth = (available - CGFloat(columns - 1) * Theme.Metrics.gridSpacing) / CGFloat(columns)
                let pitch = cardWidth + 50 + Theme.Metrics.gridSpacing
                let screenRows = Int(ceil(viewport.height / pitch))
                let pixels = ArtworkSizing.Bucket(pointSize: cardWidth - 2 * 16, displayScale: 2).rawValue
                let expectedCards = columns * (2 * screenRows + 1)
                let expectedBytes = expectedCards * pixels * pixels * 4
                #expect(budget.countLimit == expectedCards)
                #expect(budget.byteLimit == expectedBytes)
            }
        }
        let reference = ArtworkSizing.CacheBudget(
            viewport: CGSize(width: 1400 - Theme.Metrics.sidebarWidth - Theme.Metrics.rightPaneDefaultWidth - 7,
                             height: 900 - Theme.Metrics.titleBarHeight), density: .large, displayScale: 2)
        #expect(ArtworkSizing.referenceCacheBudget == reference)
    }
}

struct WindowMemoryTests {
    @Test @MainActor func mainWindowDisablesSnapshotsAndStaysRestorableWithoutAddingFrameAutosave() {
        let window = SnapshotTrackingWindow(contentRect: NSRect(x: 100, y: 100, width: 700, height: 500),
                                            styleMask: [.titled, .resizable], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        defer { window.close() }
        let originalFrame = window.frame
        #expect(window.isRestorable)
        #expect(window.frameAutosaveName.isEmpty)
        #expect(!window.snapshotRestorationWasDisabled)
        WindowPersistence.configure(window)
        #expect(window.snapshotRestorationWasDisabled)
        #expect(window.isRestorable)
        #expect(window.frameAutosaveName.isEmpty)
        #expect(window.frame == originalFrame)
    }

    @Test @MainActor func snapshotSuppressionKeepsExistingFrameAutosaveAndRestoration() {
        let name = "WindowMemoryTests.\(UUID().uuidString)"
        defer { NSWindow.removeFrame(usingName: name) }
        let frame = NSRect(x: 100, y: 100, width: 700, height: 500)
        let window = SnapshotTrackingWindow(contentRect: frame, styleMask: [.titled, .resizable], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        defer { window.close() }
        window.setFrameAutosaveName(name)
        let originalFrame = window.frame
        WindowPersistence.configure(window)
        WindowPersistence.configure(window)
        #expect(window.snapshotRestorationWasDisabled)
        #expect(window.isRestorable)
        #expect(window.frameAutosaveName == name)
        #expect(window.frame == originalFrame)
        window.saveFrame(usingName: name)
        let restored = NSWindow(contentRect: frame.offsetBy(dx: 50, dy: 50), styleMask: [.titled, .resizable],
                                backing: .buffered, defer: true)
        restored.isReleasedWhenClosed = false
        defer { restored.close() }
        #expect(restored.setFrameUsingName(name))
        #expect(restored.frame == originalFrame)
    }

    @Test @MainActor func snapshotSuppressionAlsoPreservesAnExistingNonRestorableWindow() {
        let window = SnapshotTrackingWindow(contentRect: NSRect(x: 100, y: 100, width: 700, height: 500),
                                            styleMask: [.titled, .resizable], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        defer { window.close() }
        window.isRestorable = false
        WindowPersistence.configure(window)
        #expect(window.snapshotRestorationWasDisabled)
        #expect(!window.isRestorable)
        #expect(window.frameAutosaveName.isEmpty)
    }

    @MainActor
    private final class SnapshotTrackingWindow: NSWindow {
        private(set) var snapshotRestorationWasDisabled = false

        override func disableSnapshotRestoration() {
            super.disableSnapshotRestoration()
            snapshotRestorationWasDisabled = true
        }
    }
}

struct CollectionToolTipTests {
    @Test @MainActor func tooltipUpdatesReusedCardsWithoutInterceptingTheirClicks() {
        let view = CollectionToolTip.ToolTipView(frame: NSRect(x: 0, y: 0, width: 220, height: 270))
        view.update(text: "Album — Artist")
        #expect(view.toolTip == "Album — Artist")
        #expect(view.hitTest(NSPoint(x: 20, y: 20)) == nil)
        #expect(!view.isAccessibilityElement())
        view.update(text: "Next album — Next artist")
        #expect(view.toolTip == "Next album — Next artist")
        view.update(text: "")
        #expect(view.toolTip == nil)
    }
}

// MARK: - ArtworkStore over an ArtworkBackend (P4-K6-M2)

private enum FakeArtworkError: Error { case unavailable }

/// Serves encoded images by artwork id, counts the fetches, and can fail the first `failures` of them.
private final class FakeArtworkBackend: ArtworkBackend, @unchecked Sendable {
    private let lock = NSLock()
    private let images: [String: Data]
    private let delay: Duration
    private var failuresLeft: Int
    private var fetched: [String] = []

    init(images: [String: Data], failures: Int = 0, delay: Duration = .zero) {
        self.images = images
        self.failuresLeft = failures
        self.delay = delay
    }

    var fetchedIDs: [String] { lock.withLock { fetched } }

    func imageData(artworkId: String) async throws -> Data? {
        let fails = lock.withLock { () -> Bool in
            fetched.append(artworkId)
            guard failuresLeft > 0 else { return false }
            failuresLeft -= 1
            return true
        }
        if delay > .zero { try await Task.sleep(for: delay) }
        if fails { throw FakeArtworkError.unavailable }
        return images[artworkId]
    }
}

private func pngData(side: Int) -> Data {
    let context = CGContext(data: nil, width: side, height: side, bitsPerComponent: 8, bytesPerRow: 0,
                            space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
    context.setFillColor(red: 0.9, green: 0.2, blue: 0.4, alpha: 1)
    context.fill(CGRect(x: 0, y: 0, width: side, height: side))
    let output = NSMutableData()
    let destination = CGImageDestinationCreateWithData(output, "public.png" as CFString, 1, nil)!
    CGImageDestinationAddImage(destination, context.makeImage()!, nil)
    CGImageDestinationFinalize(destination)
    return output as Data
}

private func pixelWidth(_ image: NSImage?) -> Int? {
    image?.cgImage(forProposedRect: nil, context: nil, hints: nil)?.width
}

@MainActor
struct ArtworkStoreTests {
    @Test func aCellAndALargeViewOfOneArtworkShareOneFetchAndDecodeAtTheirOwnSizes() async throws {
        let backend = FakeArtworkBackend(images: ["art": pngData(side: 512)], delay: .milliseconds(30))
        let store = ArtworkStore(backend: backend)
        async let cell = store.image(for: "art", bucket: .row)
        async let large = store.image(for: "art", bucket: .compact)
        let (cellImage, largeImage) = await (cell, large)
        #expect(backend.fetchedIDs == ["art"])
        // The original is 512 pixels: each view decodes it down to its own size.
        #expect(pixelWidth(cellImage) == 96)
        #expect(pixelWidth(largeImage) == 256)
    }

    @Test func twoConcurrentRequestsForOneIDCauseOneFetch() async throws {
        let backend = FakeArtworkBackend(images: ["art": pngData(side: 256)], delay: .milliseconds(30))
        let store = ArtworkStore(backend: backend)
        async let first = store.image(for: "art", bucket: .compact)
        async let second = store.image(for: "art", bucket: .compact)
        let (a, b) = await (first, second)
        #expect(backend.fetchedIDs.count == 1)
        #expect(pixelWidth(a) == 256)
        #expect(pixelWidth(b) == 256)
    }

    @Test func aFailedFetchShowsNoImageAndIsRetriedNotCachedAsSuccess() async throws {
        let backend = FakeArtworkBackend(images: ["art": pngData(side: 64)], failures: 1)
        let store = ArtworkStore(backend: backend)
        #expect(await store.image(for: "art", bucket: .row) == nil)
        #expect(store.cachedImage(for: "art", bucket: .row) == nil)
        #expect(await store.image(for: "art", bucket: .row) != nil)
        #expect(backend.fetchedIDs.count == 2)
    }

    @Test func aMissingArtworkIsNotCachedAndAnEmptyIDNeverFetches() async throws {
        let backend = FakeArtworkBackend(images: [:])
        let store = ArtworkStore(backend: backend)
        #expect(await store.image(for: "", bucket: .row) == nil)
        #expect(backend.fetchedIDs.isEmpty)
        #expect(await store.image(for: "none", bucket: .row) == nil)
        #expect(await store.image(for: "none", bucket: .row) == nil)
        #expect(backend.fetchedIDs == ["none", "none"])
    }
}

// MARK: - Artwork over the contract: resolveMedia, then uxm_read_media (P4-K6-M2b)

private let artworkLeaseURL = "/v1/assets/asset-7f3a/renditions/original?lease=Qz9kT3vN_ab-CD12eF34gH56iJ78kL90mN12"

/// A `MediaResolution` of kind `ready`, as `resolveMedia` answers it: the lease URL is the one Go issues.
private let mediaReadyJSON = #"""
{"kind":"ready","assetId":"asset-7f3a","renditionId":"original","contentType":"image/jpeg","byteSize":"3","sha256":"ab12","lease":{"leaseId":"lease-1","assetId":"asset-7f3a","renditionId":"original","subjectDeviceId":"dev-1","credentialGeneration":"0","etag":"sha-ab12","expiresAt":"2026-11-08T00:05:00Z","ttlSeconds":300,"url":"\#(artworkLeaseURL)","renewable":true},"etag":"\"ab12\"","profile":"original","seekable":true}
"""#

/// Answers `readMedia` with fixed bytes or a failure, and keeps the requests it was given.
private final class FakeMediaReader: MediaByteReading, @unchecked Sendable {
    private let lock = NSLock()
    private let answer: Result<Data, any Error>
    private var received: [Data] = []

    init(answer: Result<Data, any Error>) { self.answer = answer }

    var requests: [Data] { lock.withLock { received } }

    func readMedia(request: Data) throws -> Data {
        lock.withLock { received.append(request) }
        return try answer.get()
    }
}

/// Records the buffer capacities a fake bridge call was given.
private final class CapacityLog: @unchecked Sendable {
    private let lock = NSLock()
    private var values: [UInt64] = []

    func record(_ capacity: UInt64) { lock.withLock { values.append(capacity) } }
    var capacities: [UInt64] { lock.withLock { values } }
}

/// A leasing over a fake `uxm_invoke`: every `resolveMedia` is answered by `answer`.
private func leasing(answer: @escaping @Sendable (_ requestID: String) -> Data) -> (ContractArtworkLeasing, FakeInvoker) {
    let invoker = FakeInvoker()
    let transport = ContractTransport(invoker: invoker)
    invoker.respond = { request, handle in
        let requestID = request["requestId"] as? String ?? ""
        transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: answer(requestID)))
    }
    return (ContractArtworkLeasing(transport: transport), invoker)
}

private func resolved(_ mediaResolution: String) -> @Sendable (String) -> Data {
    { requestID in successCompletion(requestID, operation: "resolveMedia", result: mediaResolution) }
}

private func failedResolve(_ code: String) -> @Sendable (String) -> Data {
    { requestID in
        contractJSON(#"{"requestId":"\#(requestID)","ok":false,"status":404,"error":{"code":"\#(code)","message":"\#(code)","retryable":false}}"#)
    }
}

struct ContractArtworkBackendTests {
    @Test func theLeaseTokenIsTheLeaseQueryOfTheMediaLeaseURL() {
        #expect(ArtworkLease.token(fromURL: artworkLeaseURL) == "Qz9kT3vN_ab-CD12eF34gH56iJ78kL90mN12")
        #expect(ArtworkLease.token(fromURL: "/v1/assets/asset-7f3a/renditions/original") == nil)
        #expect(ArtworkLease.token(fromURL: "/v1/assets/asset-7f3a/renditions/original?lease=") == nil)
    }

    @Test func theReadRequestNamesOnlyTheRenditionPathAndTheLease() throws {
        let lease = ArtworkLease(assetID: "asset-7f3a", renditionID: "original", token: "tok")
        let object = try JSONSerialization.jsonObject(with: lease.readRequest) as? [String: Any]
        #expect(object?.count == 2)
        #expect(object?["path"] as? [String: String] == ["id": "asset-7f3a", "renditionId": "original"])
        #expect(object?["query"] as? [String: String] == ["lease": "tok"])
    }

    @Test func aHitResolvesTheArtworkAndReadsItsBytesWithTheLease() async throws {
        let (leasing, invoker) = leasing(answer: resolved(mediaReadyJSON))
        let reader = FakeMediaReader(answer: .success(Data([1, 2, 3])))
        let data = try await ContractArtworkBackend(leasing: leasing, reader: reader).imageData(artworkId: "art1")
        #expect(data == Data([1, 2, 3]))

        let resolve = try #require(invoker.sent.first?.request)
        #expect(resolve["operationId"] as? String == "resolveMedia")
        let body = (resolve["input"] as? [String: Any])?["body"] as? [String: Any]
        #expect(body?["purpose"] as? String == "artwork")
        #expect(body?["acceptedProfiles"] as? [String] == ["original"])
        #expect(body?["resource"] as? [String: String] == ["kind": "artwork", "artworkId": "art1"])

        #expect(reader.requests.count == 1)
        let read = try #require(reader.requests.first)
        let readObject = try JSONSerialization.jsonObject(with: read) as? [String: Any]
        #expect(readObject?["path"] as? [String: String] == ["id": "asset-7f3a", "renditionId": "original"])
        #expect(readObject?["query"] as? [String: String] == ["lease": "Qz9kT3vN_ab-CD12eF34gH56iJ78kL90mN12"])
    }

    @Test func anArtworkTheLibraryDoesNotHoldIsAPlaceholderAndReadsNothing() async throws {
        let (leasing, _) = leasing(answer: failedResolve("not_found"))
        let reader = FakeMediaReader(answer: .success(Data()))
        #expect(try await ContractArtworkBackend(leasing: leasing, reader: reader).imageData(artworkId: "none") == nil)
        #expect(reader.requests.isEmpty)
    }

    @Test func anUnavailableMediaIsAPlaceholder() async throws {
        let (leasing, _) = leasing(answer: resolved(#"{"kind":"unavailable","reason":"missing"}"#))
        let reader = FakeMediaReader(answer: .success(Data()))
        #expect(try await ContractArtworkBackend(leasing: leasing, reader: reader).imageData(artworkId: "art1") == nil)
        #expect(reader.requests.isEmpty)
    }

    @Test func aReadMediaNotFoundIsAPlaceholder() async throws {
        let (leasing, _) = leasing(answer: resolved(mediaReadyJSON))
        let reader = FakeMediaReader(answer: .failure(ContractError.failure(ContractFailure(code: "not_found", message: "gone", retryable: false))))
        #expect(try await ContractArtworkBackend(leasing: leasing, reader: reader).imageData(artworkId: "art1") == nil)
    }

    @Test func otherFailuresAreThrownSoTheStoreAsksAgain() async throws {
        let (leasing, _) = leasing(answer: resolved(mediaReadyJSON))
        let reader = FakeMediaReader(answer: .failure(ContractError.failure(ContractFailure(code: "payload_too_large", message: "big", retryable: false))))
        await #expect(throws: ContractError.self) {
            _ = try await ContractArtworkBackend(leasing: leasing, reader: reader).imageData(artworkId: "art1")
        }
    }

    @Test func aReadThatNeedsMoreRoomIsRetriedWithTheRequiredCapacity() throws {
        let log = CapacityLog()
        let reader = NativeMediaReader(call: { _, buffer in
            log.record(buffer.pointee.capacity)
            guard buffer.pointee.capacity >= 1000 else {
                buffer.pointee.length = 1000
                return NativeABI.bufferTooSmall
            }
            let payload = [UInt8](repeating: 7, count: 1000)
            payload.withUnsafeBufferPointer { buffer.pointee.data.update(from: $0.baseAddress!, count: 1000) }
            buffer.pointee.length = 1000
            return NativeABI.ok
        })
        let bytes = try reader.readMedia(request: Data("{}".utf8))
        #expect(bytes.count == 1000)
        #expect(log.capacities.count == 2)
    }

    @Test func aFailedReadCarriesTheApiErrorOfTheBridge() {
        let reader = NativeMediaReader(call: { _, buffer in
            let body = [UInt8](#"{"error":{"code":"not_found","message":"no such rendition","retryable":false}}"#.utf8)
            body.withUnsafeBufferPointer { buffer.pointee.data.update(from: $0.baseAddress!, count: body.count) }
            buffer.pointee.length = UInt64(body.count)
            return 1
        })
        do {
            _ = try reader.readMedia(request: Data("{}".utf8))
            Issue.record("a failed read must throw")
        } catch {
            #expect(ContractError.failure(in: error)?.code == "not_found")
        }
    }

    @MainActor @Test func theProductionArtworkStoreReadsThroughTheContract() {
        let backend = ArtworkStore.productionBackend(transport: ContractTransport(invoker: FakeInvoker()))
        #expect(backend is ContractArtworkBackend)
    }
}

// P4-K6-M8: a changed album's old artwork leaves the cache, so the next view asks the contract again.
@MainActor
struct ArtworkInvalidationTests {
    @Test func invalidatingAnArtworkDropsEverySizeOfIt() async throws {
        let backend = FakeArtworkBackend(images: ["art": pngData(side: 512)])
        let store = ArtworkStore(backend: backend)
        _ = await store.image(for: "art", bucket: .row)
        #expect(backend.fetchedIDs == ["art"])
        store.invalidate(artworkId: "art")
        #expect(store.cachedImage(for: "art", bucket: .row) == nil)
        _ = await store.image(for: "art", bucket: .row)
        #expect(backend.fetchedIDs == ["art", "art"])
    }

    @Test func aFetchInFlightDuringInvalidationDoesNotRecacheTheOldImage() async throws {
        let backend = FakeArtworkBackend(images: ["art": pngData(side: 512)], delay: .milliseconds(60))
        let store = ArtworkStore(backend: backend)
        let first = Task { await store.image(for: "art", bucket: .row) }
        // The fetch is under way; invalidate before it lands.
        try await Task.sleep(for: .milliseconds(10))
        store.invalidate(artworkId: "art")
        // The original caller still receives the image it asked for...
        #expect(await first.value != nil)
        // ...but it is not written back into the cache, and the next view asks again.
        #expect(store.cachedImage(for: "art", bucket: .row) == nil)
        _ = await store.image(for: "art", bucket: .row)
        #expect(backend.fetchedIDs == ["art", "art"])
        #expect(store.cachedImage(for: "art", bucket: .row) != nil)
    }
}

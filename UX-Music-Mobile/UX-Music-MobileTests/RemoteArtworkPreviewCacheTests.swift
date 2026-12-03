import CryptoKit
import Foundation
import XCTest
@testable import UX_Music_Mobile

final class RemoteArtworkPreviewCacheTests: XCTestCase {
    func testStorageFileName_isStableHexDigest() {
        let name = RemoteArtworkPreviewCache.storageFileName(for: "my-artwork-key")
        let digest = SHA256.hash(data: Data("my-artwork-key".utf8))
        let hex = digest.map { String(format: "%02x", $0) }.joined()
        XCTAssertEqual(name, "\(hex).img")
    }

    func testStoreThenFileURLIfPresent_returnsFileURL() throws {
        let tmp = FileManager.default.temporaryDirectory
            .appendingPathComponent("RemoteArtworkPreviewTests-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: tmp) }

        let cache = RemoteArtworkPreviewCache(rootURL: tmp)
        let id = "artwork-test-id"
        let payload = Data("fake-jpeg-bytes".utf8)

        XCTAssertNil(cache.fileURLIfPresent(artworkId: id))

        try cache.store(data: payload, artworkId: id)
        let u = try XCTUnwrap(cache.fileURLIfPresent(artworkId: id))
        XCTAssertTrue(FileManager.default.fileExists(atPath: u.path))
        let roundtrip = try Data(contentsOf: u)
        XCTAssertEqual(roundtrip, payload)
    }

    func testStore_replacesExistingArtwork() throws {
        let tmp = FileManager.default.temporaryDirectory
            .appendingPathComponent("RemoteArtworkPreviewTests-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: tmp) }

        let cache = RemoteArtworkPreviewCache(rootURL: tmp)
        let id = "artwork-replace-id"

        try cache.store(data: Data("first-version".utf8), artworkId: id)
        try cache.store(data: Data("second-version".utf8), artworkId: id)

        let u = try XCTUnwrap(cache.fileURLIfPresent(artworkId: id))
        XCTAssertEqual(try Data(contentsOf: u), Data("second-version".utf8))
    }

    func testFileURLIfPresent_emptyId_returnsNil() {
        let tmp = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        let cache = RemoteArtworkPreviewCache(rootURL: tmp)
        XCTAssertNil(cache.fileURLIfPresent(artworkId: ""))
    }
}

final class RemoteArtworkPreviewCacheRemovalTests: XCTestCase {
    func testRemoveDeletesStoredFileForArtworkId() throws {
        let tmp = FileManager.default.temporaryDirectory
            .appendingPathComponent("RemoteArtworkPreviewRemoval-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: tmp) }

        let cache = RemoteArtworkPreviewCache(rootURL: tmp)
        let id = "artwork-removal-id"
        try cache.store(data: Data("bytes".utf8), artworkId: id)
        XCTAssertNotNil(cache.fileURLIfPresent(artworkId: id))

        cache.remove(artworkId: id)
        XCTAssertNil(cache.fileURLIfPresent(artworkId: id))
    }

    func testRemoveOfMissingIdIsNoOp() {
        let tmp = FileManager.default.temporaryDirectory
            .appendingPathComponent("RemoteArtworkPreviewRemoval-\(UUID().uuidString)", isDirectory: true)
        let cache = RemoteArtworkPreviewCache(rootURL: tmp)
        cache.remove(artworkId: "never-stored")
        XCTAssertNil(cache.fileURLIfPresent(artworkId: "never-stored"))
    }
}

import AVFoundation
import Foundation
import Testing
@testable import UXMPinnedTransport

@Suite("Lease download and Range", .serialized)
struct MediaTests {
    private func tempFile(_ name: String) -> URL {
        FileManager.default.temporaryDirectory.appendingPathComponent("uxm-\(UUID().uuidString)-\(name)")
    }

    @Test("Bearer -> lease -> download to a file; SHA-256 equals ETag and the source file")
    func downloadMatchesETag() async throws {
        let (session, delegate) = makeSession()
        let lease = try await fetchLease(session)
        let (tmp, response) = try await session.download(for: leaseRequest(lease))
        let http = response as! HTTPURLResponse
        #expect(http.statusCode == 200)
        let dest = tempFile("full.aac")
        try FileManager.default.moveItem(at: tmp, to: dest)
        let hash = try sha256Hex(ofFile: dest)
        let etag = try #require(http.value(forHTTPHeaderField: "ETag"))
        #expect(etag == "\"\(hash)\"")
        #expect(hash == sha256Hex(Env.mediaData))
        #expect((try FileManager.default.attributesOfItem(atPath: dest.path)[.size] as! NSNumber).intValue == Env.mediaData.count)
        let m = await delegate.waitForMetrics(count: 1)
        evidence("download task: protocol=\(m.last?.transactionMetrics.last?.networkProtocolName ?? "nil") bytes=\(Env.mediaData.count) lease expiresAt=\(lease.expiresAt)")
        try? FileManager.default.removeItem(at: dest)
    }

    @Test("HEAD, Range, suffix Range, If-Range, 304, 416, multi-range as seen through URLSession")
    func httpSemantics() async throws {
        let (session, _) = makeSession()
        let lease = try await fetchLease(session)
        let media = Env.mediaData
        let size = media.count
        let etag = "\"\(sha256Hex(media))\""

        let (headBody, head) = try await session.data(for: leaseRequest(lease, method: "HEAD"))
        #expect((head as! HTTPURLResponse).statusCode == 200)
        #expect(headBody.isEmpty)
        #expect(header(head, "Content-Length") == String(size))
        #expect(header(head, "Accept-Ranges") == "bytes")
        #expect(header(head, "ETag") == etag)

        let (range, rangeResponse) = try await session.data(for: leaseRequest(lease, headers: ["Range": "bytes=100-199"]))
        #expect((rangeResponse as! HTTPURLResponse).statusCode == 206)
        #expect(header(rangeResponse, "Content-Range") == "bytes 100-199/\(size)")
        #expect(range == media[100..<200])

        let (suffix, suffixResponse) = try await session.data(for: leaseRequest(lease, headers: ["Range": "bytes=-100"]))
        #expect((suffixResponse as! HTTPURLResponse).statusCode == 206)
        #expect(header(suffixResponse, "Content-Range") == "bytes \(size - 100)-\(size - 1)/\(size)")
        #expect(suffix == media.suffix(100))

        let (ifRangeMatch, matchResponse) = try await session.data(for: leaseRequest(lease, headers: ["Range": "bytes=10-19", "If-Range": etag]))
        #expect((matchResponse as! HTTPURLResponse).statusCode == 206)
        #expect(ifRangeMatch == media[10..<20])

        let (ifRangeMismatch, mismatchResponse) = try await session.data(for: leaseRequest(lease, headers: ["Range": "bytes=10-19", "If-Range": "\"stale\""]))
        #expect((mismatchResponse as! HTTPURLResponse).statusCode == 200)
        #expect(ifRangeMismatch == media)

        let (notModifiedBody, notModified) = try await session.data(for: leaseRequest(lease, headers: ["If-None-Match": etag]))
        #expect((notModified as! HTTPURLResponse).statusCode == 304)
        #expect(notModifiedBody.isEmpty)

        let (_, unsatisfiable) = try await session.data(for: leaseRequest(lease, headers: ["Range": "bytes=\(size + 10)-"]))
        #expect((unsatisfiable as! HTTPURLResponse).statusCode == 416)
        #expect(header(unsatisfiable, "Content-Range") == "bytes */\(size)")

        let (multi, multiResponse) = try await session.data(for: leaseRequest(lease, headers: ["Range": "bytes=0-1,5-6"]))
        #expect((multiResponse as! HTTPURLResponse).statusCode == 200) // server downgrades multi-range to a full response
        #expect(multi == media)
        evidence("HEAD/Range/suffix/If-Range/304/416/multi-range behaved as specified via URLSession (lease reused for 8 requests)")
    }

    @Test("interrupted download resumes with Range + If-Range from the partial file; final SHA-256 equals ETag")
    func resumeFromPartialFile() async throws {
        let (session, _) = makeSession()
        let lease = try await fetchLease(session)
        let dest = tempFile("resume.aac")
        FileManager.default.createFile(atPath: dest.path, contents: nil)
        let handle = try FileHandle(forWritingTo: dest)
        var etag: String?

        // First attempt: take ~60 kB then abandon the connection.
        let (bytes, first) = try await session.bytes(for: leaseRequest(lease))
        etag = header(first, "ETag")
        var buffer = Data()
        var written = 0
        for try await byte in bytes {
            buffer.append(byte)
            if buffer.count == 4096 { try handle.write(contentsOf: buffer); written += buffer.count; buffer.removeAll(keepingCapacity: true) }
            if written >= 60_000 { break }
        }
        bytes.task.cancel()
        let partial = written
        #expect(partial >= 60_000 && partial < Env.mediaData.count)

        // Second attempt: resume exactly where the file ends.
        let (rest, second) = try await session.data(for: leaseRequest(lease, headers: ["Range": "bytes=\(partial)-", "If-Range": try #require(etag)]))
        #expect((second as! HTTPURLResponse).statusCode == 206)
        #expect(header(second, "Content-Range")?.hasPrefix("bytes \(partial)-") == true)
        try handle.write(contentsOf: rest)
        try handle.close()

        let hash = try sha256Hex(ofFile: dest)
        #expect(etag == "\"\(hash)\"")
        #expect(hash == sha256Hex(Env.mediaData))
        evidence("resume: partial=\(partial) bytes, resumed with Range bytes=\(partial)- + If-Range -> 206, final sha256==ETag")
        try? FileManager.default.removeItem(at: dest)
    }

    @Test("downloaded file is locally playable (download-first design)")
    func localFilePlayable() async throws {
        let (session, _) = makeSession()
        let lease = try await fetchLease(session)
        let (tmp, _) = try await session.download(for: leaseRequest(lease))
        let dest = tempFile("play.aac")
        try FileManager.default.moveItem(at: tmp, to: dest)
        let asset = AVURLAsset(url: dest)
        let playable = try await asset.load(.isPlayable)
        let duration = try await asset.load(.duration).seconds
        evidence("local file asset: isPlayable=\(playable) duration=\(duration)s")
        #expect(playable)
        #expect(duration > 0)
        try? FileManager.default.removeItem(at: dest)
    }

    #if os(iOS) || os(tvOS)
    @Test("UNSUPPORTED: AVURLAsset handed the self-signed HTTPS lease URL directly cannot load")
    func unsupportedAVPlayerDirectSelfSignedHTTPS() async throws {
        let (session, _) = makeSession()
        let lease = try await fetchLease(session)
        let asset = AVURLAsset(url: lease.url)
        let item = AVPlayerItem(asset: asset)
        let player = AVPlayer(playerItem: item)
        player.isMuted = true
        player.volume = 0
        var outcome = "unknown"
        do {
            let playable = try await withTimeout(seconds: 20) { try await asset.load(.isPlayable) }
            outcome = "loaded isPlayable=\(playable)"
        } catch {
            let ns = error as NSError
            outcome = "failed domain=\(ns.domain) code=\(ns.code) \(ns.localizedDescription) underlying=\((ns.userInfo[NSUnderlyingErrorKey] as? NSError).map { "\($0.domain)/\($0.code)" } ?? "-")"
        }
        evidence("AVPlayer direct self-signed HTTPS: \(outcome); item.status=\(item.status.rawValue) error=\(item.error.map { String(describing: $0) } ?? "nil")")
        #expect(outcome.hasPrefix("failed"), "\(outcome)")
        player.pause()
    }
    #endif
}

struct TimeoutError: Error {}

func withTimeout<T: Sendable>(seconds: Double, _ body: @escaping @Sendable () async throws -> T) async throws -> T {
    try await withThrowingTaskGroup(of: T.self) { group in
        group.addTask { try await body() }
        group.addTask { try await Task.sleep(for: .seconds(seconds)); throw TimeoutError() }
        let first = try await group.next()!
        group.cancelAll()
        return first
    }
}

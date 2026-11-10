import AppKit
import CoreImage
import Foundation

/// A device found by Bonjour (`SyncPeer` in `ux-sync-settings.ts`). `paired` is not sent by Go; it is filled in
/// by merging with the saved devices.
struct SyncPeer: Equatable, Identifiable, Sendable {
    var deviceId: String
    var displayName: String
    var host: String?
    var hosts: [String]
    var port: Int?
    var roles: [String]
    var reachableBaseUrl: String?
    var paired = false
    var id: String { deviceId }
}

/// A device Go remembers (`ListSyncDevices`).
struct SyncDevice: Equatable, Identifiable, Sendable {
    var deviceId: String
    var displayName: String
    var baseUrl: String?
    var roles: [String]
    var paired: Bool
    var id: String { deviceId }
}

struct SyncPairingStart: Equatable, Sendable {
    var baseUrl: String
    var sessionId: String
    var localDeviceId: String
    var remoteDeviceId: String
    var remoteDisplayName: String
    var code: String
    var expiresAt: String
}

struct SyncPairingConfirm: Equatable, Sendable {
    var remoteDeviceId: String
    var remoteDisplayName: String
    var tokenSaved: Bool
}

struct SyncPullResult: Equatable, Sendable {
    var remoteDeviceId: String
    var remoteDisplayName: String
    var downloaded: Int
    var skipped: Int
    var failed: Int
    var importedPaths: [String]
    var errors: [String]
}

struct SyncPushResult: Equatable, Sendable {
    var remoteDeviceId: String
    var remoteDisplayName: String
    var transferred: Int
    var skipped: Int
    var failed: Int
    var encodingMode: String
    var importedPaths: [String]
    var errors: [String]
}

/// `ux-sync-transfer-progress`.
struct SyncTransferProgress: Equatable, Sendable {
    var direction: String
    var stage: String
    var trackId: String
    var title: String
    var fileName: String
    var current: Int
    var total: Int
    var bytesDone: Int
    var bytesTotal: Int
    var bytesPerSecond: Double
    var encodingMode: String
}

/// `ux-sync-auto-result`.
struct SyncAutoResult: Equatable, Sendable {
    var checkedDevices: Int
    var syncedDevices: Int
    var failedDevices: Int
    var pushedPlayEvents: Int
    var syncedArtwork: Int
    var pulledTracks: Int
    var skippedTracks: Int
    var paused: Bool
    var pauseReason: String
}

/// `GetLANServerStatus` / `lan-server-status`.
struct LANServerStatus: Codable, Equatable, Sendable {
    var listening: Bool
    var port: Int
    var preferredPort: Int
    var hopped: Bool
    var error: String
    var address: String
}

enum UXSyncError: Error, Equatable, LocalizedError {
    case invalidPairingStart, invalidPairingConfirm, tokenNotSaved, invalidPullResponse, invalidPushResponse

    var errorDescription: String? {
        switch self {
        case .invalidPairingStart: "ペアリング開始応答が不正です。"
        case .invalidPairingConfirm: "ペアリング確定応答が不正です。"
        case .tokenNotSaved: "トークン保存に失敗しました。"
        case .invalidPullResponse: "音源取得応答が不正です。"
        case .invalidPushResponse: "音源転送応答が不正です。"
        }
    }
}

/// The `normalise*` functions of `ux-sync-settings.ts`: Go's payloads are read leniently (trimmed strings,
/// non-negative whole counts), and an entry missing its identifying fields is dropped.
enum UXSync {
    static func peers(from raw: JSONValue) -> [SyncPeer] {
        guard case .array(let entries) = raw else { return [] }
        return entries.compactMap(peer)
    }

    static func devices(from raw: JSONValue) -> [SyncDevice] {
        guard case .array(let entries) = raw else { return [] }
        return entries.compactMap(device)
    }

    static func pairingStart(from raw: JSONValue) -> SyncPairingStart? {
        guard let record = Record(raw) else { return nil }
        let start = SyncPairingStart(baseUrl: record.string("baseUrl"), sessionId: record.string("sessionId"),
                                     localDeviceId: record.string("localDeviceId"), remoteDeviceId: record.string("remoteDeviceId"),
                                     remoteDisplayName: record.string("remoteDisplayName"), code: record.string("code"),
                                     expiresAt: record.string("expiresAt"))
        let required = [start.baseUrl, start.sessionId, start.localDeviceId, start.remoteDeviceId, start.code]
        return required.contains("") ? nil : start
    }

    static func pairingConfirm(from raw: JSONValue) -> SyncPairingConfirm? {
        guard let record = Record(raw) else { return nil }
        let confirm = SyncPairingConfirm(remoteDeviceId: record.string("remoteDeviceId"),
                                         remoteDisplayName: record.string("remoteDisplayName"),
                                         tokenSaved: record.bool("tokenSaved"))
        return confirm.remoteDeviceId.isEmpty ? nil : confirm
    }

    /// The confirmation, or why the pairing did not complete (a missing token means it did not).
    static func confirmedPairing(from raw: JSONValue) throws -> SyncPairingConfirm {
        guard let confirm = pairingConfirm(from: raw) else { throw UXSyncError.invalidPairingConfirm }
        guard confirm.tokenSaved else { throw UXSyncError.tokenNotSaved }
        return confirm
    }

    static func pullResult(from raw: JSONValue) -> SyncPullResult? {
        guard let record = Record(raw) else { return nil }
        let result = SyncPullResult(remoteDeviceId: record.string("remoteDeviceId"), remoteDisplayName: record.string("remoteDisplayName"),
                                    downloaded: record.count("downloaded"), skipped: record.count("skipped"), failed: record.count("failed"),
                                    importedPaths: record.strings("importedPaths"), errors: record.strings("errors"))
        return result.remoteDeviceId.isEmpty ? nil : result
    }

    static func pushResult(from raw: JSONValue) -> SyncPushResult? {
        guard let record = Record(raw) else { return nil }
        let mode = record.string("encodingMode")
        let result = SyncPushResult(remoteDeviceId: record.string("remoteDeviceId"), remoteDisplayName: record.string("remoteDisplayName"),
                                    transferred: record.count("transferred"), skipped: record.count("skipped"), failed: record.count("failed"),
                                    encodingMode: mode.isEmpty ? "original" : mode,
                                    importedPaths: record.strings("importedPaths"), errors: record.strings("errors"))
        return result.remoteDeviceId.isEmpty ? nil : result
    }

    static func transferProgress(from raw: JSONValue) -> SyncTransferProgress? {
        guard let record = Record(raw) else { return nil }
        let mode = record.string("encodingMode")
        let progress = SyncTransferProgress(direction: record.string("direction"), stage: record.string("stage"),
                                            trackId: record.string("trackId"), title: record.string("title"), fileName: record.string("fileName"),
                                            current: record.count("current"), total: record.count("total"),
                                            bytesDone: record.count("bytesDone"), bytesTotal: record.count("bytesTotal"),
                                            bytesPerSecond: record.positiveNumber("bytesPerSecond"),
                                            encodingMode: mode.isEmpty ? "original" : mode)
        return progress.direction.isEmpty || progress.stage.isEmpty ? nil : progress
    }

    static func autoResult(from raw: JSONValue) -> SyncAutoResult? {
        guard let record = Record(raw) else { return nil }
        return SyncAutoResult(checkedDevices: record.count("checkedDevices"), syncedDevices: record.count("syncedDevices"),
                              failedDevices: record.count("failedDevices"), pushedPlayEvents: record.count("pushedPlayEvents"),
                              syncedArtwork: record.count("syncedArtwork"), pulledTracks: record.count("pulledTracks"),
                              skippedTracks: record.count("skippedTracks"), paused: record.bool("paused"),
                              pauseReason: record.string("pauseReason"))
    }

    private static func peer(_ raw: JSONValue) -> SyncPeer? {
        guard let record = Record(raw) else { return nil }
        let deviceId = record.string("deviceId")
        let displayName = record.string("displayName")
        guard !deviceId.isEmpty, !displayName.isEmpty else { return nil }
        let host = record.string("host")
        var hosts = record.strings("hosts")
        if !host.isEmpty, !hosts.contains(host) { hosts.insert(host, at: 0) }
        return SyncPeer(deviceId: deviceId, displayName: displayName, host: host.nonEmptyString, hosts: hosts,
                        port: record.wholeNumber("port"), roles: record.strings("roles"),
                        reachableBaseUrl: record.string("reachableBaseUrl").nonEmptyString, paired: record.bool("paired"))
    }

    private static func device(_ raw: JSONValue) -> SyncDevice? {
        guard let record = Record(raw) else { return nil }
        let deviceId = record.string("deviceId")
        let name = record.string("displayName")
        guard !deviceId.isEmpty else { return nil }
        return SyncDevice(deviceId: deviceId, displayName: name.isEmpty ? deviceId : name,
                          baseUrl: record.string("baseUrl").nonEmptyString, roles: record.strings("roles"), paired: record.bool("paired"))
    }

    /// An object payload read field by field (`readString`, `readCount`, ... in `ux-sync-settings.ts`).
    private struct Record {
        private let fields: [String: JSONValue]
        init?(_ value: JSONValue) {
            guard case .object(let fields) = value else { return nil }
            self.fields = fields
        }
        func string(_ key: String) -> String {
            if case .string(let value)? = fields[key] { return value.trimmingCharacters(in: .whitespacesAndNewlines) }
            return ""
        }
        func strings(_ key: String) -> [String] {
            guard case .array(let values)? = fields[key] else { return [] }
            return values.compactMap { value -> String? in
                guard case .string(let text) = value else { return nil }
                let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
                return trimmed.isEmpty ? nil : trimmed
            }
        }
        func bool(_ key: String) -> Bool {
            if case .bool(true)? = fields[key] { return true }
            return false
        }
        func positiveNumber(_ key: String) -> Double {
            if case .number(let value)? = fields[key], value.isFinite, value > 0 { return value }
            return 0
        }
        func count(_ key: String) -> Int { Int(positiveNumber(key).rounded(.down)) }
        func wholeNumber(_ key: String) -> Int? {
            if case .number(let value)? = fields[key], value.isFinite { return Int(value) }
            return nil
        }
    }
}

private extension String {
    var nonEmptyString: String? { isEmpty ? nil : self }
}

/// Draws the pairing QR from the `pairingUri` that Go builds in `createPairingInvitation`. Swift only renders
/// it; the payload itself is never assembled on this side.
enum PairingQR {
    static func image(for payload: String) -> NSImage? {
        guard let filter = CIFilter(name: "CIQRCodeGenerator") else { return nil }
        filter.setValue(Data(payload.utf8), forKey: "inputMessage")
        filter.setValue("M", forKey: "inputCorrectionLevel")
        guard let output = filter.outputImage else { return nil }
        let scaled = output.transformed(by: CGAffineTransform(scaleX: 8, y: 8))
        let representation = NSCIImageRep(ciImage: scaled)
        let image = NSImage(size: representation.size)
        image.addRepresentation(representation)
        return image
    }
}

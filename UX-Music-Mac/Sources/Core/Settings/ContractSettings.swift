import Foundation
import OpenAPIRuntime
import UXMAPIClient
import UXMAPITypes

/// The part of the contract's `Settings` the Mac reads and writes (`getSettings` / `updateSettings`), as plain values.
struct ContractSettings: Equatable, Sendable {
    var revision: String
    /// `playback.selectionPolicy` is `analysed`.
    var analysedQueueEnabled: Bool
    /// `playback.defaultVolume`, 0...1.
    var defaultVolume: Double
    /// `import.cdRipMode`: `secure` (the page's 高品質) or `burst`.
    var cdRipMode: String
    /// `import.discEncoding.format`.
    var discFormat: CDRipFormat
    /// `import.discEncoding.bitrateKbps`, kept as Go holds it when only the format changes.
    var discBitrateKbps: Int?
    /// `platform.hiddenOutputIds`.
    var hiddenOutputIds: [String]
}

/// One change the settings page makes. Each one patches a single contract field.
enum SettingsChange: Equatable, Sendable {
    case analysedQueue(Bool)
    case cdRipMode(String)
    case cdRipFormat(CDRipFormat)
    case hiddenOutputIds([String])
    case defaultVolume(Double)
}

/// The contract's settings, as the settings store needs them. Tests stand a fake in for it.
protocol SettingsBackend: Sendable {
    func load() async throws -> ContractSettings
    /// Applies `change` on `expectedRevision` and returns the settings Go reports afterwards.
    func apply(_ change: SettingsChange, expectedRevision: String) async throws -> ContractSettings
}

/// `getSettings` / `updateSettings` over the generated client and the in-process transport.
struct GeneratedSettingsBackend: SettingsBackend {
    let client: Client

    init(transport: ContractTransport) { client = ContractClient.make(transport: transport) }

    func load() async throws -> ContractSettings {
        try await call { Self.map(try await client.getSettings(.init()).ok.body.json.result) }
    }

    func apply(_ change: SettingsChange, expectedRevision: String) async throws -> ContractSettings {
        try await call {
            var patch = Components.Schemas.SettingsPatch(expectedRevision: expectedRevision)
            switch change {
            case .analysedQueue(let enabled):
                patch.playback = Components.Schemas.PlaybackSettingsPatch(
                    selectionPolicy: .set(.init(kind: .set, value: enabled ? .analysed : .normal)))
            case .defaultVolume(let volume):
                patch.playback = Components.Schemas.PlaybackSettingsPatch(defaultVolume: .set(.init(kind: .set, value: volume)))
            case .cdRipMode(let mode):
                guard let value = Components.Schemas.SetImportSettingsCdRipMode.valuePayload(rawValue: mode) else {
                    throw ContractError.unsupported("cdRipMode \(mode)")
                }
                patch._import = Components.Schemas.ImportSettingsPatch(cdRipMode: .set(.init(kind: .set, value: value)))
            case .cdRipFormat(let format):
                // The bitrate belongs to the same object, so Go's current one goes along with the new format.
                let current = try await client.getSettings(.init()).ok.body.json.result._import.discEncoding
                guard let wire = Components.Schemas.DiscEncoding.formatPayload(rawValue: format.rawValue) else {
                    throw ContractError.unsupported("discEncoding \(format.rawValue)")
                }
                let encoding = Components.Schemas.DiscEncoding(format: wire, bitrateKbps: current.bitrateKbps)
                patch._import = Components.Schemas.ImportSettingsPatch(discEncoding: .set(.init(kind: .set, value: encoding)))
            case .hiddenOutputIds(let ids):
                patch.platform = Components.Schemas.PlatformSettingsPatch(hiddenOutputIds: .set(.init(kind: .set, value: ids)))
            }
            return Self.map(try await client.updateSettings(.init(body: .json(patch))).ok.body.json.result)
        }
    }

    static func map(_ settings: Components.Schemas.Settings) -> ContractSettings {
        ContractSettings(revision: settings.revision,
                         analysedQueueEnabled: settings.playback.selectionPolicy.rawValue == "analysed",
                         defaultVolume: settings.playback.defaultVolume,
                         cdRipMode: settings._import.cdRipMode.rawValue,
                         discFormat: CDRipFormat(rawValue: settings._import.discEncoding.format.rawValue) ?? .flac,
                         discBitrateKbps: settings._import.discEncoding.bitrateKbps,
                         hiddenOutputIds: settings.platform.hiddenOutputIds)
    }

    /// Unwraps the generated client's `ClientError` so callers see `ContractError` / `ContractFailure`.
    private func call<Value>(_ work: () async throws -> Value) async throws -> Value {
        do {
            return try await work()
        } catch {
            if let failure = ContractError.failure(in: error) { throw ContractError.failure(failure) }
            if ContractError.isCancellation(error) { throw CancellationError() }
            if let client = error as? ClientError { throw client.underlyingError }
            throw error
        }
    }
}

/// The contract's `local.settings.changed` event, which says the settings moved (Go or another client changed them).
enum ContractSettingsEvent {
    static func isSettingsChanged(_ data: Data) -> Bool {
        guard let envelope = try? JSONDecoder().decode(Envelope.self, from: data) else { return false }
        return envelope.payload?.kind == "local.settings.changed"
    }

    private struct Envelope: Decodable { let payload: Payload? }
    private struct Payload: Decodable { let kind: String }
}

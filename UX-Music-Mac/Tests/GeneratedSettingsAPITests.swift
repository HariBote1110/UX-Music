import Foundation
import Testing
import UXMAPIClient
@testable import UX_Music

/// The contract-backed settings backend against a fake `uxm_invoke`: which fields the Mac reads, and that each
/// change patches only its own field on the revision it was given.
struct GeneratedSettingsAPITests {
    private let settingsJSON = #"""
    {"revision":"3","playback":{"defaultShuffle":false,"defaultRepeat":"off","defaultVolume":0.8,"normalisation":true,"liveCorrection":false,"targetLufs":-18,"equaliser":{"enabled":false,"preampDb":2,"bands":[]},"selectionPolicy":"analysed"},"library":{"scanPolicy":"manual","importPolicy":"copy"},"import":{"cdRipMode":"burst","discEncoding":{"format":"wav","bitrateKbps":256}},"cache":{"minimumFreeBytes":"0","quotaBytes":"0","evictionPolicy":"lru","preferredProfile":"original"},"platform":{"hiddenOutputIds":["x","y"],"preferredOutputId":"o2"}}
    """#

    /// A backend whose replies come from `reply(operation)`; every request is recorded by the invoker.
    private func backend(_ invoker: FakeInvoker, reply: @escaping @Sendable (_ operation: String) -> String) -> GeneratedSettingsBackend {
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let operation = request["operationId"] as? String ?? ""
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: successCompletion(id, operation: operation, result: reply(operation))))
        }
        return GeneratedSettingsBackend(transport: transport)
    }

    private func sentBody(_ invoker: FakeInvoker) throws -> [String: Any] {
        let request = try #require(invoker.sent.last?.request)
        return try #require((request["input"] as? [String: Any])?["body"] as? [String: Any])
    }

    @Test func theMacReadsItsFieldsFromTheContractSettings() async throws {
        let invoker = FakeInvoker()
        let json = settingsJSON
        let settings = try await backend(invoker) { _ in json }.load()
        #expect(settings == ContractSettings(revision: "3", analysedQueueEnabled: true, defaultVolume: 0.8, cdRipMode: "burst",
                                             discFormat: .wav, discBitrateKbps: 256, hiddenOutputIds: ["x", "y"]))
        #expect(invoker.sent.first?.request["operationId"] as? String == "getSettings")
    }

    @Test func turningTheAnalysedQueueOnSetsTheSelectionPolicyOnly() async throws {
        let invoker = FakeInvoker()
        let json = settingsJSON
        _ = try await backend(invoker) { _ in json }.apply(.analysedQueue(true), expectedRevision: "3")
        let body = try sentBody(invoker)
        #expect(body["expectedRevision"] as? String == "3")
        #expect(Set(body.keys) == ["expectedRevision", "playback"])
        let policy = try #require((body["playback"] as? [String: Any])?["selectionPolicy"] as? [String: Any])
        #expect(policy["kind"] as? String == "set")
        #expect(policy["value"] as? String == "analysed")
    }

    @Test func turningTheAnalysedQueueOffSetsNormal() async throws {
        let invoker = FakeInvoker()
        let json = settingsJSON
        _ = try await backend(invoker) { _ in json }.apply(.analysedQueue(false), expectedRevision: "3")
        let policy = try #require(((try sentBody(invoker))["playback"] as? [String: Any])?["selectionPolicy"] as? [String: Any])
        #expect(policy["value"] as? String == "normal")
    }

    @Test func thePatchesCarryTheGivenRevision() async throws {
        let invoker = FakeInvoker()
        let json = settingsJSON
        _ = try await backend(invoker) { _ in json }.apply(.defaultVolume(0.5), expectedRevision: "9")
        #expect(try sentBody(invoker)["expectedRevision"] as? String == "9")
    }

    @Test func theCDRipModeIsSentAsSecureOrBurst() async throws {
        let invoker = FakeInvoker()
        let json = settingsJSON
        _ = try await backend(invoker) { _ in json }.apply(.cdRipMode("secure"), expectedRevision: "3")
        let mode = try #require((try sentBody(invoker)["import"] as? [String: Any])?["cdRipMode"] as? [String: Any])
        #expect(mode["kind"] as? String == "set")
        #expect(mode["value"] as? String == "secure")
    }

    @Test func aFormatChangeKeepsTheBitrateGoHolds() async throws {
        let invoker = FakeInvoker()
        let json = settingsJSON
        _ = try await backend(invoker) { _ in json }.apply(.cdRipFormat(.mp3), expectedRevision: "3")
        #expect(invoker.sent.map { $0.request["operationId"] as? String } == ["getSettings", "updateSettings"])
        let encoding = try #require((try sentBody(invoker)["import"] as? [String: Any])?["discEncoding"] as? [String: Any])
        #expect(encoding["kind"] as? String == "set")
        let value = try #require(encoding["value"] as? [String: Any])
        #expect(value["format"] as? String == "mp3")
        #expect(value["bitrateKbps"] as? Int == 256)
    }

    @Test func theHiddenDevicesAreSentAsTheWholeListOfOutputIds() async throws {
        let invoker = FakeInvoker()
        let json = settingsJSON
        _ = try await backend(invoker) { _ in json }.apply(.hiddenOutputIds(["a"]), expectedRevision: "3")
        let list = try #require((try sentBody(invoker)["platform"] as? [String: Any])?["hiddenOutputIds"] as? [String: Any])
        #expect(list["kind"] as? String == "set")
        #expect(list["value"] as? [String] == ["a"])
    }

    @Test func theVolumeIsSentAsPlaybackDefaultVolume() async throws {
        let invoker = FakeInvoker()
        let json = settingsJSON
        _ = try await backend(invoker) { _ in json }.apply(.defaultVolume(0.5), expectedRevision: "3")
        let volume = try #require((try sentBody(invoker)["playback"] as? [String: Any])?["defaultVolume"] as? [String: Any])
        #expect(volume["value"] as? Double == 0.5)
    }

    @Test func theResultIsTheSettingsGoReportsAfterTheChange() async throws {
        let invoker = FakeInvoker()
        let json = settingsJSON
        let updated = try await backend(invoker) { operation in
            operation == "updateSettings" ? json.replacingOccurrences(of: #""revision":"3""#, with: #""revision":"4""#) : json
        }.apply(.analysedQueue(true), expectedRevision: "3")
        #expect(updated.revision == "4")
    }
}

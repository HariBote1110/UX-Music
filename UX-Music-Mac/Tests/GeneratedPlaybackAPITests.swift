import Foundation
import Testing
import UXMAPIClient
@testable import UX_Music

/// The generated-client-backed `PlaybackAPI` against a fake `uxm_invoke`: what goes over the wire and how replies are read.
struct GeneratedPlaybackAPITests {
    private func api(_ invoker: FakeInvoker, reply: @escaping @Sendable (_ operation: String) -> String) -> GeneratedPlaybackAPI {
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let operation = request["operationId"] as? String ?? ""
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: successCompletion(id, operation: operation, result: reply(operation))))
        }
        return GeneratedPlaybackAPI(transport: transport)
    }

    private let sessionWithEntry = #"""
    {"sessionId":"s1","revision":"3","state":"open","phase":"playing","authorityDeviceId":"dev","targetDeviceId":"dev","engineInstanceId":"eng","authorityEpoch":"1","bootEpoch":"boot","queueRevision":"2","executionMode":"online","directiveWatermark":"0","ackedDirectiveWatermark":"0","pendingDirectiveCount":0,"resolvedPolicy":{"shuffle":true,"repeat":"all","analysed":false},"currentEntryId":"e7","outputId":"hostAudio","volume":0.4,"positionAnchor":{"positionMs":1500,"durationMs":240000,"anchoredAt":"2026-11-05T00:00:00Z","playing":true,"rate":1}}
    """#

    @Test func theSessionCarriesTheCurrentEntryAndTheVolume() async throws {
        let invoker = FakeInvoker()
        let state = try await api(invoker) { _ in sessionWithEntry }.session(id: "s1")
        #expect(state.currentEntryID == "e7")
        #expect(state.volume == 0.4)
    }

    @Test func theSessionCarriesTheOutputAndTheTrackLengthGoReports() async throws {
        let invoker = FakeInvoker()
        let state = try await api(invoker) { _ in sessionWithEntry }.session(id: "s1")
        #expect(state.outputID == "hostAudio")
        #expect(state.durationSeconds == 240)
    }

    @Test func anUnclaimedOutputAndAnUnknownLengthReadAsNil() async throws {
        let invoker = FakeInvoker()
        let bare = sessionWithEntry
            .replacingOccurrences(of: #""outputId":"hostAudio""#, with: #""outputId":null"#)
            .replacingOccurrences(of: #""durationMs":240000"#, with: #""durationMs":null"#)
        let state = try await api(invoker) { _ in bare }.session(id: "s1")
        #expect(state.outputID == nil)
        #expect(state.durationSeconds == nil)
    }

    @Test func aSessionWithoutACurrentEntryHasNone() async throws {
        let invoker = FakeInvoker()
        let bare = sessionWithEntry.replacingOccurrences(of: #""currentEntryId":"e7""#, with: #""currentEntryId":null"#)
        let state = try await api(invoker) { _ in bare }.session(id: "s1")
        #expect(state.currentEntryID == nil)
        #expect(state.volume == 0.4)
    }

    @Test func theHostSessionIsReadWithTargetHost() async throws {
        let invoker = FakeInvoker()
        let page = #"{"items":[\#(sessionWithEntry)],"revision":"1","snapshotCursor":"c","eventWatermark":"0"}"#
        let state = try await api(invoker) { _ in page }.hostSession()
        #expect(state?.sessionID == "s1")
        #expect(state?.currentEntryID == "e7")
        let request = try #require(invoker.sent.first?.request)
        #expect(request["operationId"] as? String == "listPlaybackSessions")
        let query = try #require((request["input"] as? [String: Any])?["query"] as? [String: Any])
        #expect(query["target"] as? String == "host")
    }

    @Test func noHostSessionReadsAsNil() async throws {
        let invoker = FakeInvoker()
        let page = #"{"items":[],"revision":"1","snapshotCursor":"c","eventWatermark":"0"}"#
        #expect(try await api(invoker) { _ in page }.hostSession() == nil)
    }

    @Test func theQueueIsRequestedInPlayOrderAndKeptAsReturned() async throws {
        let invoker = FakeInvoker()
        let page = #"{"items":[{"entryId":"e2","trackId":"t2","position":1,"playPosition":0},{"entryId":"e1","trackId":"t1","position":0,"playPosition":1}],"revision":"1","snapshotCursor":"c","eventWatermark":"0","queueRevision":"2"}"#
        let entries = try await api(invoker) { _ in page }.queueEntries(sessionID: "s1")
        #expect(entries.map(\.entryID) == ["e2", "e1"])
        let query = try #require((invoker.sent.first?.request["input"] as? [String: Any])?["query"] as? [String: Any])
        #expect(query["order"] as? String == "play")
    }

    @Test func anAlbumIsSentAsACollectionRefWithItsRevision() async throws {
        let invoker = FakeInvoker()
        let receipt = #"{"sessionId":"s1","queueRevision":"5","policy":{"shuffle":false,"repeat":"off","analysed":false},"totalEntries":2,"firstPageRef":{"resource":"r","cursor":"c","snapshotRevision":"5"}}"#
        try await api(invoker) { _ in receipt }.replaceQueue(sessionID: "s1", expectedRevision: "3",
                                                              source: .collection(PlaybackCollection(kind: .album, id: "alb1", revision: "7")), startIndex: 2)
        let body = try #require((invoker.sent.first?.request["input"] as? [String: Any])?["body"] as? [String: Any])
        let source = try #require(body["source"] as? [String: Any])
        #expect(source["kind"] as? String == "album")
        #expect(source["id"] as? String == "alb1")
        #expect(source["revision"] as? String == "7")
        #expect(source["trackIds"] == nil)
        #expect(body["startTrackIndex"] as? Int == 2)
    }

    @Test func aPlaylistIsSentAsACollectionRef() async throws {
        let invoker = FakeInvoker()
        let receipt = #"{"sessionId":"s1","queueRevision":"5","policy":{"shuffle":false,"repeat":"off","analysed":false},"totalEntries":2,"firstPageRef":{"resource":"r","cursor":"c","snapshotRevision":"5"}}"#
        try await api(invoker) { _ in receipt }.replaceQueue(sessionID: "s1", expectedRevision: "3",
                                                              source: .collection(PlaybackCollection(kind: .playlist, id: "pl1", revision: "2")), startIndex: 0)
        let source = try #require(((invoker.sent.first?.request["input"] as? [String: Any])?["body"] as? [String: Any])?["source"] as? [String: Any])
        #expect(source["kind"] as? String == "playlist")
        #expect(source["id"] as? String == "pl1")
    }

    @Test func aRecommendationIsSentAsACollectionRefWithItsSelectionVersion() async throws {
        let invoker = FakeInvoker()
        let receipt = #"{"sessionId":"s1","queueRevision":"5","policy":{"shuffle":false,"repeat":"off","analysed":false},"totalEntries":2,"firstPageRef":{"resource":"r","cursor":"c","snapshotRevision":"5"}}"#
        try await api(invoker) { _ in receipt }.replaceQueue(sessionID: "s1", expectedRevision: "3",
                                                              source: .collection(PlaybackCollection(kind: .recommendation, id: "rb", revision: "v4")), startIndex: 1)
        let source = try #require(((invoker.sent.first?.request["input"] as? [String: Any])?["body"] as? [String: Any])?["source"] as? [String: Any])
        #expect(source["kind"] as? String == "recommendation")
        #expect(source["id"] as? String == "rb")
        #expect(source["revision"] as? String == "v4")
    }

    @Test func inlineTracksStillGoAsInlineTrackIds() async throws {
        let invoker = FakeInvoker()
        let receipt = #"{"sessionId":"s1","queueRevision":"5","policy":{"shuffle":false,"repeat":"off","analysed":false},"totalEntries":2,"firstPageRef":{"resource":"r","cursor":"c","snapshotRevision":"5"}}"#
        try await api(invoker) { _ in receipt }.replaceQueue(sessionID: "s1", expectedRevision: "3", source: .tracks(["a", "b"]), startIndex: 1)
        let source = try #require(((invoker.sent.first?.request["input"] as? [String: Any])?["body"] as? [String: Any])?["source"] as? [String: Any])
        #expect(source["kind"] as? String == "inlineTrackIds")
        #expect(source["trackIds"] as? [String] == ["a", "b"])
    }

    // MARK: Settings, outputs and processing

    private let processingJSON = #"{"equaliser":{"enabled":true,"preampDb":0,"bands":[]},"normalisation":true,"liveCorrection":false,"targetLufs":-18}"#

    private let settingsJSON = #"""
    {"revision":"3","playback":{"defaultShuffle":false,"defaultRepeat":"off","defaultVolume":0.8,"normalisation":true,"liveCorrection":false,"targetLufs":-18,"equaliser":{"enabled":false,"preampDb":2,"bands":[{"frequencyHz":31,"gainDb":0,"q":1},{"frequencyHz":62,"gainDb":0,"q":1.2}]},"selectionPolicy":"normal"},"library":{"scanPolicy":"manual","importPolicy":"copy"},"import":{"cdRipMode":"secure","discEncoding":{"format":"flac"}},"cache":{"minimumFreeBytes":"0","quotaBytes":"0","evictionPolicy":"lru","preferredProfile":"original"},"platform":{"hiddenOutputIds":["x"],"preferredOutputId":"o2"}}
    """#

    @Test func theDefaultVolumeIsSavedAsASettingsPatchOnTheCurrentRevision() async throws {
        let invoker = FakeInvoker()
        let settings = settingsJSON
        try await api(invoker) { _ in settings }.setDefaultVolume(0.5)
        let sent = invoker.sent.map { $0.request }
        #expect(sent.map { $0["operationId"] as? String } == ["getSettings", "updateSettings"])
        let body = try #require((sent[1]["input"] as? [String: Any])?["body"] as? [String: Any])
        #expect(body["expectedRevision"] as? String == "3")
        let volume = try #require((body["playback"] as? [String: Any])?["defaultVolume"] as? [String: Any])
        #expect(volume["kind"] as? String == "set")
        #expect(volume["value"] as? Double == 0.5)
    }

    @Test func outputsAreListedWithGosIdsAndNames() async throws {
        let invoker = FakeInvoker()
        let page = #"{"items":[{"outputId":"o1","targetDeviceId":"dev","displayName":"Speakers","kind":"hostAudio","isDefault":true,"availability":"available","capabilities":[]},{"outputId":"o2","targetDeviceId":"dev","displayName":"DAC","kind":"hostAudio","isDefault":false,"availability":"available","capabilities":[]}],"revision":"1","snapshotCursor":"c","eventWatermark":"0"}"#
        let outputs = try await api(invoker) { _ in page }.listOutputs()
        #expect(outputs.map(\.id) == ["o1", "o2"])
        #expect(outputs.map(\.name) == ["Speakers", "DAC"])
        #expect(outputs.map(\.isDefault) == [true, false])
    }

    @Test func outputsKeepTheirKindSoHostDevicesAreToldApartFromReceivers() async throws {
        let invoker = FakeInvoker()
        let page = #"{"items":[{"outputId":"hostAudio","targetDeviceId":"dev","displayName":"System","kind":"hostAudio","isDefault":true,"availability":"available","capabilities":[]},{"outputId":"hostDevice/USB DAC","targetDeviceId":"dev","displayName":"USB DAC","kind":"hostDevice","isDefault":false,"availability":"available","capabilities":[]},{"outputId":"receiver/r1","targetDeviceId":"dev","displayName":"Living room","kind":"receiver","isDefault":false,"availability":"available","capabilities":[]}],"revision":"1","snapshotCursor":"c","eventWatermark":"0"}"#
        let outputs = try await api(invoker) { _ in page }.listOutputs()
        #expect(outputs.map(\.id) == ["hostAudio", "hostDevice/USB DAC", "receiver/r1"])
        #expect(outputs.map(\.name) == ["System", "USB DAC", "Living room"])
        #expect(outputs.map(\.kind) == [.hostAudio, .hostDevice, .receiver])
    }

    @Test func theOutputIsSetOnTheSessionWithItsRevision() async throws {
        let invoker = FakeInvoker()
        try await api(invoker) { _ in sessionWithEntry }.setOutput(sessionID: "s1", expectedRevision: "3", outputID: "o2")
        let request = try #require(invoker.sent.first?.request)
        #expect(request["operationId"] as? String == "setPlaybackOutput")
        let input = try #require(request["input"] as? [String: Any])
        #expect((input["path"] as? [String: String]) == ["id": "s1"])
        let body = try #require(input["body"] as? [String: Any])
        #expect(body["outputId"] as? String == "o2")
        #expect(body["expectedRevision"] as? String == "3")
    }

    @Test func theEqualiserKeepsGosBandsAndSetsTheirGains() async throws {
        let invoker = FakeInvoker()
        let settings = settingsJSON
        let processing = processingJSON
        let reply = api(invoker) { $0 == "getSettings" ? settings : processing }
        try await reply.setEqualiser(sessionID: "s1", expectedRevision: "9", payload: EqualiserBackendPayload(active: true, preamp: 0, bands: [3, -2, 5]))
        let sent = invoker.sent.map { $0.request }
        #expect(sent.map { $0["operationId"] as? String } == ["getSettings", "setPlaybackProcessing"])
        let body = try #require((sent[1]["input"] as? [String: Any])?["body"] as? [String: Any])
        #expect(body["expectedRevision"] as? String == "9")
        let sentProcessing = try #require(body["processing"] as? [String: Any])
        #expect(sentProcessing["normalisation"] as? Bool == true)
        #expect(sentProcessing["targetLufs"] as? Double == -18)
        let equaliser = try #require(sentProcessing["equaliser"] as? [String: Any])
        #expect(equaliser["enabled"] as? Bool == true)
        let bands = try #require(equaliser["bands"] as? [[String: Any]])
        #expect(bands.count == 2)
        #expect(bands.map { $0["gainDb"] as? Double } == [3, -2])
        #expect(bands.map { $0["frequencyHz"] as? Double } == [31, 62])
        #expect(bands.map { $0["q"] as? Double } == [1, 1.2])
    }

    @Test func theProcessingCarriesThePreampTheEqualiserHoldsNotTheStoredOne() async throws {
        let invoker = FakeInvoker()
        let settings = settingsJSON
        let processing = processingJSON
        let reply = api(invoker) { $0 == "getSettings" ? settings : processing }
        try await reply.setEqualiser(sessionID: "s1", expectedRevision: "9", payload: EqualiserBackendPayload(active: true, preamp: 4.5, bands: [3, -2]))
        let sent = invoker.sent.map { $0.request }
        let body = try #require((sent[1]["input"] as? [String: Any])?["body"] as? [String: Any])
        let equaliser = try #require((body["processing"] as? [String: Any])?["equaliser"] as? [String: Any])
        #expect(equaliser["preampDb"] as? Double == 4.5)
    }

    @Test func settingTheEqualiserCreatesTheTenBandsWhenGoHoldsNone() async throws {
        let invoker = FakeInvoker()
        let empty = settingsJSON.replacingOccurrences(of: #""bands":[{"frequencyHz":31,"gainDb":0,"q":1},{"frequencyHz":62,"gainDb":0,"q":1.2}]"#, with: #""bands":[]"#)
        let processing = processingJSON
        let reply = api(invoker) { $0 == "getSettings" ? empty : processing }
        try await reply.setEqualiser(sessionID: "s1", expectedRevision: "9", payload: EqualiserBackendPayload(active: true, preamp: 0, bands: [1, 2, 3, 4, 5, 6, 7, 8, 9, 10]))
        let body = try #require((invoker.sent.map { $0.request }[1]["input"] as? [String: Any])?["body"] as? [String: Any])
        let equaliser = try #require((body["processing"] as? [String: Any])?["equaliser"] as? [String: Any])
        let bands = try #require(equaliser["bands"] as? [[String: Any]])
        #expect(bands.map { $0["frequencyHz"] as? Double } == EqualiserMaths.bandFrequencies)
        #expect(bands.map { $0["gainDb"] as? Double } == [1, 2, 3, 4, 5, 6, 7, 8, 9, 10])
    }

    @Test func aFlatPayloadSendsAZeroPreamp() async throws {
        let invoker = FakeInvoker()
        let settings = settingsJSON
        let processing = processingJSON
        let reply = api(invoker) { $0 == "getSettings" ? settings : processing }
        try await reply.setEqualiser(sessionID: "s1", expectedRevision: "9", payload: EqualiserBackendPayload(active: false, preamp: 0, bands: [0, 0]))
        let body = try #require((invoker.sent.map { $0.request }[1]["input"] as? [String: Any])?["body"] as? [String: Any])
        let equaliser = try #require((body["processing"] as? [String: Any])?["equaliser"] as? [String: Any])
        #expect(equaliser["preampDb"] as? Double == 0)
        #expect(equaliser["enabled"] as? Bool == false)
    }


    // MARK: The equaliser the contract's settings keep

    @Test func theEqualiserIsLoadedFromThePlaybackSettingsWithGosBandGains() async throws {
        let invoker = FakeInvoker()
        let settings = settingsJSON
        let loaded = try await api(invoker) { _ in settings }.loadEqualiser()
        #expect(invoker.sent.map { $0.request["operationId"] as? String } == ["getSettings"])
        #expect(loaded == EqualiserBackendPayload(active: false, preamp: 2, bands: [0, 0]))
    }

    @Test func savingTheEqualiserPatchesPlaybackEqualiserOnTheCurrentRevisionKeepingGosBands() async throws {
        let invoker = FakeInvoker()
        let settings = settingsJSON
        try await api(invoker) { _ in settings }.saveEqualiser(EqualiserBackendPayload(active: true, preamp: -3.5, bands: [4, -1, 9]))
        let sent = invoker.sent.map { $0.request }
        #expect(sent.map { $0["operationId"] as? String } == ["getSettings", "updateSettings"])
        let body = try #require((sent[1]["input"] as? [String: Any])?["body"] as? [String: Any])
        #expect(body["expectedRevision"] as? String == "3")
        let patch = try #require((body["playback"] as? [String: Any])?["equaliser"] as? [String: Any])
        #expect(patch["kind"] as? String == "set")
        let equaliser = try #require(patch["value"] as? [String: Any])
        #expect(equaliser["enabled"] as? Bool == true)
        #expect(equaliser["preampDb"] as? Double == -3.5)
        let bands = try #require(equaliser["bands"] as? [[String: Any]])
        #expect(bands.map { $0["frequencyHz"] as? Double } == [31, 62])
        #expect(bands.map { $0["gainDb"] as? Double } == [4, -1])
        #expect(bands.map { $0["q"] as? Double } == [1, 1.2])
    }

    @Test func whenGoHoldsNoBandsTheGraphicEqualisersTenAreCreated() async throws {
        let invoker = FakeInvoker()
        let empty = settingsJSON.replacingOccurrences(of: #""bands":[{"frequencyHz":31,"gainDb":0,"q":1},{"frequencyHz":62,"gainDb":0,"q":1.2}]"#, with: #""bands":[]"#)
        try await api(invoker) { _ in empty }.saveEqualiser(EqualiserBackendPayload(active: true, preamp: 0, bands: [1, 2, 3, 4, 5, 6, 7, 8, 9, 10]))
        let body = try #require((invoker.sent.map { $0.request }[1]["input"] as? [String: Any])?["body"] as? [String: Any])
        let equaliser = try #require(((body["playback"] as? [String: Any])?["equaliser"] as? [String: Any])?["value"] as? [String: Any])
        let bands = try #require(equaliser["bands"] as? [[String: Any]])
        #expect(bands.map { $0["frequencyHz"] as? Double } == EqualiserMaths.bandFrequencies)
        #expect(bands.map { $0["gainDb"] as? Double } == [1, 2, 3, 4, 5, 6, 7, 8, 9, 10])
    }
}

import Foundation
import Testing
@testable import UX_Music

/// Records what the reporter sends; `delay` makes an earlier call finish after a later one would have started.
private actor FakeEmbedAPI: EmbedAPI {
    private(set) var reports: [EmbedEngineReport] = []
    private(set) var ended: [String] = []
    private(set) var order: [String] = []
    var failNextReports = 0
    var delayFirstReport = false
    var onBegin: (@Sendable () async -> Void)?

    func script(failNextReports: Int) { self.failNextReports = failNextReports }
    func script(delayFirstReport: Bool) { self.delayFirstReport = delayFirstReport }
    func script(onBegin: (@Sendable () async -> Void)?) { self.onBegin = onBegin }

    func youTubeSource(trackID: String) async throws -> EmbedTrackSource? { EmbedTrackSource(videoID: "AAAAAAAAAAA", hasVideo: true) }
    func begin(videoID: String, playbackSessionID: String) async throws -> EmbedDescriptor {
        if let onBegin { await onBegin() }
        return descriptor
    }
    func report(_ report: EmbedEngineReport) async throws {
        if delayFirstReport, reports.isEmpty { try await Task.sleep(for: .milliseconds(80)) }
        if failNextReports > 0 {
            failNextReports -= 1
            reports.append(report)
            throw ContractFailure(code: "precondition_failed", message: "stale", retryable: false)
        }
        reports.append(report)
        order.append("report:\(report.deviceSequence)")
    }
    func end(sessionID: String) async throws {
        ended.append(sessionID)
        order.append("end")
    }
    func pendingDirectives(playbackSessionID: String, engineInstanceID: String) async throws -> [EmbedDirective] { [] }
    func directiveFrames(engineInstanceID: String) async throws -> AsyncStream<ContractEventFrame> { AsyncStream { _ in } }
}

private let descriptor = EmbedDescriptor(sessionID: "embed_1", videoID: "AAAAAAAAAAA", engineInstanceID: "engine-9", authorityEpoch: "7",
                                         deviceSequence: "5", documentURL: "http://127.0.0.1:5000/embed/secret")
private let target = EmbedTarget(playbackSessionID: "ps_1", entryID: "e3", trackID: "t3", deviceID: "dev")

@MainActor
struct EmbedReporterTests {
    private func reporter(_ api: FakeEmbedAPI, now: @escaping () -> Date = { Date(timeIntervalSince1970: 1_800_000_000) },
                          errors: ErrorBox = ErrorBox()) -> EmbedReporter {
        let reporter = EmbedReporter(api: api, descriptor: descriptor, target: target, now: now, makeID: { UUID().uuidString })
        reporter.errorReporter = { errors.messages.append($0) }
        return reporter
    }

    final class ErrorBox: @unchecked Sendable { var messages: [String] = [] }

    @Test func everyReportCarriesTheDescriptorsEngineEpochAndSession() async {
        let api = FakeEmbedAPI()
        let reporter = reporter(api)
        reporter.report(.started(position: 1.5))
        await reporter.settle()
        let sent = await api.reports
        #expect(sent.count == 1)
        #expect(sent[0].sessionID == "embed_1")
        #expect(sent[0].engineInstanceID == "engine-9")
        #expect(sent[0].authorityEpoch == "7")
        #expect(sent[0].kind == .started)
        #expect(sent[0].state == .active)
        #expect(sent[0].positionSeconds == 1.5)
    }

    @Test func theFirstSequenceIsTheDescriptorsAndEachReportIncreasesIt() async {
        let api = FakeEmbedAPI()
        let reporter = reporter(api)
        reporter.report(.started(position: 0))
        reporter.report(.position(1))
        reporter.report(.paused(position: 2))
        await reporter.settle()
        #expect(await api.reports.map(\.deviceSequence) == ["5", "6", "7"])
        #expect(await api.reports.map(\.kind) == [.started, .position, .paused])
    }

    @Test func reportsGoOutInTheOrderTheyWereMadeEvenWhenTheFirstIsSlow() async {
        let api = FakeEmbedAPI()
        await api.script(delayFirstReport: true)
        let reporter = reporter(api)
        reporter.report(.started(position: 0))
        reporter.report(.position(1))
        await reporter.settle()
        #expect(await api.order == ["report:5", "report:6"])
    }

    @Test func theEndedReportCarriesTheObservationOfThePlay() async {
        let api = FakeEmbedAPI()
        let clock = Clock(Date(timeIntervalSince1970: 1_800_000_000))
        let reporter = reporter(api, now: { clock.date })
        clock.date = Date(timeIntervalSince1970: 1_800_000_000 + 187.25)
        reporter.report(.ended(position: 187))
        await reporter.settle()
        let report = try? #require(await api.reports.first)
        #expect(report?.kind == .ended)
        let observation = report?.observation
        #expect(observation?.finishReason == "ended")
        #expect(observation?.playbackSessionID == "ps_1")
        #expect(observation?.entryID == "e3")
        #expect(observation?.trackID == "t3")
        #expect(observation?.originDeviceID == "dev")
        #expect(observation?.deviceSequence == report?.deviceSequence)
        #expect(observation?.elapsedMilliseconds == 187_250)
        #expect(observation?.occurredAt == clock.date)
        #expect(observation?.observationID.isEmpty == false)
    }

    @Test func otherReportsCarryNoObservation() async {
        let api = FakeEmbedAPI()
        let reporter = reporter(api)
        reporter.report(.paused(position: 3))
        await reporter.settle()
        #expect(await api.reports.first?.observation == nil)
    }

    @Test func aPlayerErrorIsAFailedReportWithTheCodeInItsMessage() async {
        let api = FakeEmbedAPI()
        let reporter = reporter(api)
        reporter.report(.failed(code: 150))
        await reporter.settle()
        let report = await api.reports.first
        #expect(report?.kind == .failed)
        #expect(report?.state == .failed)
        #expect(report?.failureMessage?.contains("150") == true)
    }

    @Test func aRefusedReportIsShownAndTheNextOneStillGoesOutWithAHigherSequence() async {
        let api = FakeEmbedAPI()
        await api.script(failNextReports: 1)
        let errors = ErrorBox()
        let reporter = reporter(api, errors: errors)
        reporter.report(.started(position: 0))
        reporter.report(.position(1))
        await reporter.settle()
        #expect(errors.messages.count == 1)
        #expect(await api.reports.map(\.deviceSequence) == ["5", "6"])
    }

    @Test func endingTheSessionWaitsForTheReportsAndSilencesTheRest() async {
        let api = FakeEmbedAPI()
        let reporter = reporter(api)
        reporter.report(.started(position: 0))
        reporter.end()
        reporter.report(.position(9))
        await reporter.settle()
        #expect(await api.order == ["report:5", "end"])
        #expect(await api.ended == ["embed_1"])
    }

    final class Clock: @unchecked Sendable {
        var date: Date
        init(_ date: Date) { self.date = date }
    }


    @Test func aDirectiveAckIsAReportWithTheNextSequenceAndTheOutcome() async {
        let api = FakeEmbedAPI()
        let reporter = reporter(api)
        reporter.report(.directiveAck(directiveID: "d1", directiveSequence: "3", applied: true))
        reporter.report(.directiveAck(directiveID: "d2", directiveSequence: "4", applied: false))
        await reporter.settle()
        let sent = await api.reports
        #expect(sent.map(\.kind) == [.directiveAck, .directiveAck])
        #expect(sent.map(\.deviceSequence) == ["5", "6"])
        #expect(sent[0].directiveAck == EmbedDirectiveAck(directiveID: "d1", directiveSequence: "3", outcome: .applied, failureMessage: nil))
        #expect(sent[1].directiveAck?.outcome == .failed)
        #expect(sent[1].directiveAck?.failureMessage != nil)
        #expect(sent[1].state == .active)
    }
}

@MainActor
struct YouTubeEmbedSessionBeginTests {
    /// F126: a throw after `beginEmbedSession` succeeded (here `deviceID()`) must end the session
    /// it just opened instead of leaking it on the Go side or leaving the machine in a zombie state.
    @Test func aFailureAfterBeginEndsTheSessionItJustOpened() async {
        let api = FakeEmbedAPI()
        let session = YouTubeEmbedSession()
        let errors = EmbedReporterTests.ErrorBox()
        session.errorReporter = { errors.messages.append($0) }
        session.connect(api: api, deviceID: { throw CoreError(code: "internal_error", message: "no identity") })
        let item = QueueItem(id: "song-a", type: "youtube", path: "", title: "T", artist: "", album: "", artworkId: "")
        session.currentItemChanged(item, play: (sessionID: "ps_1", entryID: "e1"))
        var waited = 0
        while (await api.ended.isEmpty || errors.messages.isEmpty), waited < 100 {
            try? await Task.sleep(for: .milliseconds(10))
            waited += 1
        }
        #expect(await api.ended == ["embed_1"])
        #expect(session.activeSongID == nil)
        #expect(errors.messages == ["no identity"])
    }

    /// N-02: switching away from the YouTube track while `deviceID()` is awaiting must end the newly opened
    /// session at Go without loading the stale page or installing a reporter for it.
    @Test func switchingAwayWhileAwaitingDeviceIDEndsTheStaleSessionWithoutLoadingIt() async {
        let api = FakeEmbedAPI()
        let session = YouTubeEmbedSession()
        let startedDeviceID = AsyncGate()
        let releaseDeviceID = AsyncGate()
        session.connect(api: api, deviceID: {
            startedDeviceID.open()
            await releaseDeviceID.wait()
            return "dev"
        })

        let youtubeItem = QueueItem(id: "song-a", type: "youtube", path: "", title: "T", artist: "", album: "", artworkId: "")
        let localItem = QueueItem(id: "local-1", type: "file", path: "/local.flac", title: "L", artist: "", album: "", artworkId: "")
        session.currentItemChanged(youtubeItem, play: (sessionID: "ps_1", entryID: "e1"))
        await startedDeviceID.wait()

        // Switch away to a local track before `deviceID()` returns.
        session.currentItemChanged(localItem, play: nil)
        releaseDeviceID.open()

        var waited = 0
        while await api.ended.isEmpty, waited < 100 {
            try? await Task.sleep(for: .milliseconds(10))
            waited += 1
        }
        #expect(await api.ended == ["embed_1"])
        #expect(session.activeSongID == nil)
        #expect(session.webView == nil)
    }
}

@MainActor
struct EmbedWebViewPlacementTests {
    /// F101: a second `makeWebView` releases the first view instead of stranding it in the
    /// hierarchy with its script handler still registered.
    @Test func makingASecondWebViewReleasesTheFirst() {
        let placement = EmbedWebViewPlacement()
        let relay = EmbedMessageRelay(owner: YouTubeEmbedSession())
        let first = placement.makeWebView(relay: relay)
        #expect(first.superview != nil)
        let second = placement.makeWebView(relay: relay)
        #expect(placement.webView === second)
        #expect(first.superview == nil)
    }
}

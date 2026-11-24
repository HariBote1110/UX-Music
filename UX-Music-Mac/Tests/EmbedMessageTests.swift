import Foundation
import Testing
@testable import UX_Music

/// The page posts `{source:'ux-embed', type, ...}`; the app answers with `{source:'ux-embed-cmd', cmd, seconds}`.
struct EmbedMessageTests {
    @Test func parsesReadyStateErrorAndTime() {
        #expect(EmbedMessageParser.parse(["source": "ux-embed", "type": "ready"]) == .ready)
        #expect(EmbedMessageParser.parse(["source": "ux-embed", "type": "state", "state": NSNumber(value: 1)]) == .state(1))
        #expect(EmbedMessageParser.parse(["source": "ux-embed", "type": "error", "code": NSNumber(value: 150)]) == .error(150))
        #expect(EmbedMessageParser.parse(["source": "ux-embed", "type": "time", "currentTime": 12.5, "duration": 200.0, "state": 2])
                == .time(position: 12.5, duration: 200, state: 2))
    }

    @Test func timeWithoutStateKeepsItNil() {
        #expect(EmbedMessageParser.parse(["source": "ux-embed", "type": "time", "currentTime": 1, "duration": 2])
                == .time(position: 1, duration: 2, state: nil))
    }

    @Test func rejectsForeignOrMalformedBodies() {
        #expect(EmbedMessageParser.parse(["source": "other", "type": "ready"]) == nil)
        #expect(EmbedMessageParser.parse(["type": "ready"]) == nil)
        #expect(EmbedMessageParser.parse(["source": "ux-embed", "type": "unknown"]) == nil)
        #expect(EmbedMessageParser.parse(["source": "ux-embed", "type": "state"]) == nil)
        #expect(EmbedMessageParser.parse(["source": "ux-embed", "type": "error"]) == nil)
        #expect(EmbedMessageParser.parse("ux-embed") == nil)
        #expect(EmbedMessageParser.parse(42) == nil)
    }

    @Test func outOfRangeIntegersAreDroppedInsteadOfTrapping() {
        #expect(EmbedMessageParser.parse(["source": "ux-embed", "type": "state", "state": NSNumber(value: 1e300)]) == nil)
        #expect(EmbedMessageParser.parse(["source": "ux-embed", "type": "error", "code": NSNumber(value: -1e30)]) == nil)
        #expect(EmbedMessageParser.parse(["source": "ux-embed", "type": "time", "currentTime": 1, "duration": 2, "state": NSNumber(value: 1e300)])
                == .time(position: 1, duration: 2, state: nil))
        // In-range values keep the old truncation behaviour.
        #expect(EmbedMessageParser.parse(["source": "ux-embed", "type": "state", "state": NSNumber(value: 1.9)]) == .state(1))
    }

    @Test func nonFiniteTimesBecomeZero() {
        let parsed = EmbedMessageParser.parse(["source": "ux-embed", "type": "time", "currentTime": Double.nan, "duration": Double.infinity, "state": 1])
        #expect(parsed == .time(position: 0, duration: 0, state: 1))
    }

    /// The JSON object between `postMessage(` and `,'*')`.
    private func payload(_ command: EmbedPageCommand) throws -> [String: Any] {
        let script = EmbedScript.source(for: command)
        let prefix = "window.postMessage("
        #expect(script.hasPrefix(prefix))
        #expect(script.hasSuffix(",'*');"))
        let json = String(script.dropFirst(prefix.count).dropLast(",'*');".count))
        return try #require(try JSONSerialization.jsonObject(with: Data(json.utf8)) as? [String: Any])
    }

    @Test func buildsCommandScripts() throws {
        for (command, name) in [(EmbedPageCommand.play, "play"), (.pause, "pause"), (.unmute, "unmute")] {
            let body = try payload(command)
            #expect(body["source"] as? String == "ux-embed-cmd")
            #expect(body["cmd"] as? String == name)
            #expect(body["seconds"] == nil)
        }
        let seek = try payload(.seek(12.5))
        #expect(seek["cmd"] as? String == "seek")
        #expect(seek["seconds"] as? Double == 12.5)
    }

    @Test func seekSecondsAreSanitised() throws {
        #expect(try payload(.seek(-5))["seconds"] as? Double == 0)
        #expect(try payload(.seek(.nan))["seconds"] as? Double == 0)
        #expect(try payload(.seek(.infinity))["seconds"] as? Double == 0)
    }

    @Test func muteScriptAlsoReachesTheYouTubeIframe() {
        let script = EmbedScript.source(for: .mute)
        #expect(script.hasPrefix("window.postMessage("))
        #expect(script.contains(#""cmd":"mute""#))
        #expect(script.contains("querySelector('iframe')"))
        #expect(script.contains(#""func":"mute""#))
    }
}

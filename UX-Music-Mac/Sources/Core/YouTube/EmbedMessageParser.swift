import Foundation

enum EmbedMessageParser {
    /// Parses a `WKScriptMessage` body (a dictionary bridged from JavaScript). Anything that is not a
    /// well-formed `ux-embed` message is dropped.
    static func parse(_ body: Any) -> EmbedPageMessage? {
        guard let data = body as? [String: Any], data["source"] as? String == "ux-embed",
              let type = data["type"] as? String else { return nil }
        switch type {
        case "ready": return .ready
        case "state": return integer(data["state"]).map(EmbedPageMessage.state)
        case "error": return integer(data["code"]).map(EmbedPageMessage.error)
        case "time":
            return .time(position: finite(data["currentTime"]), duration: finite(data["duration"]), state: integer(data["state"]))
        default: return nil
        }
    }

    private static func integer(_ value: Any?) -> Int? {
        guard let number = value as? NSNumber else { return nil }
        let double = number.doubleValue
        guard double.isFinite else { return nil }
        // `Int(double)` traps on a finite but out-of-range value (a page can post e.g. 1e300);
        // `Int(exactly:)` on the truncated value yields nil instead, so the message is dropped.
        return Int(exactly: double.rounded(.towardZero))
    }

    private static func finite(_ value: Any?) -> Double {
        guard let double = (value as? NSNumber)?.doubleValue, double.isFinite else { return 0 }
        return double
    }
}

enum EmbedScript {
    /// The JavaScript that posts `command` to the page (`window.postMessage`, which the page listens to).
    /// The object is serialised as JSON, so nothing from a caller can break out of the literal.
    static func source(for command: EmbedPageCommand) -> String {
        var body: [String: Any] = ["source": "ux-embed-cmd"]
        switch command {
        case .play: body["cmd"] = "play"
        case .pause: body["cmd"] = "pause"
        case .unmute: body["cmd"] = "unmute"
        case .mute: body["cmd"] = "mute"
        case .seek(let seconds):
            body["cmd"] = "seek"
            body["seconds"] = seconds.isFinite ? max(0, seconds) : 0
        }
        let data = (try? JSONSerialization.data(withJSONObject: body, options: [.sortedKeys])) ?? Data("{}".utf8)
        let line = "window.postMessage(\(String(decoding: data, as: UTF8.self)),'*');"
        guard command == .mute else { return line }
        // The loopback page has no `mute` command of its own, so mute through the YouTube iframe API as well
        // (the player is created with `enablejsapi=1`, which accepts `command` messages from the parent page).
        let iframe = #"var f=document.querySelector('iframe');if(f&&f.contentWindow){f.contentWindow.postMessage('{"event":"command","func":"mute","args":[]}','*');}"#
        return line + iframe
    }
}

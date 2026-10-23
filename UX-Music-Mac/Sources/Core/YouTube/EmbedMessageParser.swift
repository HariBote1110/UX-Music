import Foundation

enum EmbedMessageParser {
    /// Parses a `WKScriptMessage` body (a dictionary bridged from JavaScript). Anything that is not a
    /// well-formed `ux-embed` message is dropped.
    static func parse(_ body: Any) -> EmbedPageMessage? {
        nil
    }
}

enum EmbedScript {
    /// The JavaScript that posts `command` to the page (`window.postMessage`, which the page listens to).
    static func source(for command: EmbedPageCommand) -> String {
        ""
    }
}

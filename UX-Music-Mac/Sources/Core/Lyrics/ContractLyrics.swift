import Foundation
import UXMAPIClient
import UXMAPITypes

// The lyrics of a track through the contract (`getLyrics` / `putLyrics`). Go stores one document per track, so
// nothing here names a file; the revision a save quotes is the one the lyrics were read at.

/// The lyrics calls the Mac makes. `ContractLyricsBackend` is the app's; tests stand in for it.
protocol LyricsBackend: Sendable {
    /// `getLyrics` for one track.
    func lyrics(trackID: String) async throws -> SongLyrics
    /// `putLyrics`. Only the texts set in `save` are sent; the others stay as Go has them.
    func save(_ save: LyricsSave) async throws -> SongLyrics
}

/// One `putLyrics` call. A nil `text` or `translation` is an absent patch, so that text is left alone.
struct LyricsSave: Equatable, Sendable {
    let trackID: String
    /// The revision the lyrics were read at. Go refuses the save when they changed since.
    let expectedRevision: String
    /// The format of the main text. `LyricsUpdate.format` is required, so every save sends the format the text has.
    let format: String
    var text: String?
    var translation: String?
    /// `lrc` or `plain`.
    var translationFormat: String?
}

/// The generated client over the in-process transport.
struct ContractLyricsBackend: LyricsBackend {
    private let client: Client

    init(transport: ContractTransport) { client = ContractClient.make(transport: transport) }

    func lyrics(trackID: String) async throws -> SongLyrics {
        try await contractCall {
            SongLyrics(try await client.getLyrics(.init(path: .init(id: trackID))).ok.body.json.result)
        }
    }

    func save(_ save: LyricsSave) async throws -> SongLyrics {
        try await contractCall {
            guard let format = Components.Schemas.LyricsUpdate.formatPayload(rawValue: save.format) else {
                throw ContractError.malformed("lyrics format \(save.format)")
            }
            var body = Components.Schemas.LyricsUpdate(expectedRevision: save.expectedRevision, format: format)
            if let text = save.text { body.text = .set(.init(kind: .set, value: text)) }
            if let translation = save.translation { body.translation = .set(.init(kind: .set, value: translation)) }
            if let raw = save.translationFormat {
                guard let translationFormat = Components.Schemas.LyricsUpdate.translationFormatPayload(rawValue: raw) else {
                    throw ContractError.malformed("translation format \(raw)")
                }
                body.translationFormat = translationFormat
            }
            return SongLyrics(try await client.putLyrics(.init(path: .init(id: save.trackID), body: .json(body))).ok.body.json.result)
        }
    }
}

extension SongLyrics {
    /// A `LyricsDocument` as the views read it. Srt and vtt show as plain text; the timed view only takes lrc.
    init(_ document: Components.Schemas.LyricsDocument) {
        let format = document.format?.rawValue
        self.init(revision: document.revision,
                  found: document.available,
                  type: document.available ? (format == "lrc" ? "lrc" : "txt") : nil,
                  format: format,
                  content: document.text,
                  translationContent: document.translation,
                  translationFormat: document.translationFormat?.rawValue)
    }
}

import Foundation

@MainActor
struct CoreClient {
    struct Method: Sendable { let name: String; let argumentCount: Int }
    nonisolated static let methodNames: [Method] = [
        .init(name: "Ping", argumentCount: 0),
        .init(name: "GetLibrarySongs", argumentCount: 0),
        .init(name: "GetLibraryCollections", argumentCount: 0),
        .init(name: "GetPlaylistSummaries", argumentCount: 0),
        .init(name: "GetArtworkFilePath", argumentCount: 1),
        .init(name: "GetSongLyrics", argumentCount: 1),
        .init(name: "QueuePlaySongIDs", argumentCount: 4),
        .init(name: "QueueNext", argumentCount: 0),
        .init(name: "QueuePrev", argumentCount: 0),
        .init(name: "QueueJump", argumentCount: 1),
        .init(name: "QueueGetState", argumentCount: 0),
        .init(name: "QueueSetShuffle", argumentCount: 1),
        .init(name: "QueueSetLoopMode", argumentCount: 1),
        .init(name: "AudioPause", argumentCount: 0),
        .init(name: "AudioResume", argumentCount: 0),
        .init(name: "AudioStop", argumentCount: 0),
        .init(name: "AudioSeek", argumentCount: 1),
        .init(name: "AudioSetVolume", argumentCount: 1),
        .init(name: "GetSettings", argumentCount: 0),
        .init(name: "SaveSettings", argumentCount: 1),
        .init(name: "ScanLibrary", argumentCount: 1),
        .init(name: "SetLibraryPath", argumentCount: 0),
        .init(name: "LoadPlayCounts", argumentCount: 0)
    ]
    private let core: UXCore
    init(core: UXCore = .shared) { self.core = core }
    func ping() throws -> String { try core.call("Ping", args: [], as: String.self) }
    func getLibrarySongs() async throws -> [Song] { try await core.callAsync("GetLibrarySongs", args: [], as: [Song].self) }
    func getLibraryCollections() async throws -> LibraryCollections { try await core.callAsync("GetLibraryCollections", args: [], as: LibraryCollections.self) }
    func getPlaylistSummaries() async throws -> [PlaylistSummary] { try await core.callAsync("GetPlaylistSummaries", args: [], as: [PlaylistSummary].self) }
    func getArtworkFilePath(_ id: String) async throws -> String { try await core.callAsync("GetArtworkFilePath", args: [id], as: String.self) }
    func getSongLyrics(_ id: String) async throws -> SongLyrics { try await core.callAsync("GetSongLyrics", args: [id], as: SongLyrics.self) }
    func queuePlaySongIDs(_ ids: [String], startIndex: Int, kind: String, key: String) async throws { let _: JSONValue = try await core.callAsync("QueuePlaySongIDs", args: [ids, startIndex, kind, key], as: JSONValue.self) }
    func queueNext() async throws { let _: JSONValue = try await core.callAsync("QueueNext", args: [], as: JSONValue.self) }
    func queuePrev() async throws { let _: JSONValue = try await core.callAsync("QueuePrev", args: [], as: JSONValue.self) }
    func queueJump(_ index: Int) async throws { let _: JSONValue = try await core.callAsync("QueueJump", args: [index], as: JSONValue.self) }
    func queueGetState() throws -> QueueState { try core.call("QueueGetState", args: [], as: QueueState.self) }
    func queueSetShuffle(_ shuffled: Bool) throws { let _: JSONValue = try core.call("QueueSetShuffle", args: [shuffled], as: JSONValue.self) }
    func queueSetLoopMode(_ mode: QueueLoopMode) throws { let _: JSONValue = try core.call("QueueSetLoopMode", args: [mode.rawValue], as: JSONValue.self) }
    func audioPause() throws { let _: JSONValue = try core.call("AudioPause", args: [], as: JSONValue.self) }
    func audioResume() async throws { let _: JSONValue = try await core.callAsync("AudioResume", args: [], as: JSONValue.self) }
    func audioStop() async throws { let _: JSONValue = try await core.callAsync("AudioStop", args: [], as: JSONValue.self) }
    func audioSeek(_ seconds: Double) async throws { let _: JSONValue = try await core.callAsync("AudioSeek", args: [seconds], as: JSONValue.self) }
    func audioSetVolume(_ volume: Double) throws { let _: JSONValue = try core.call("AudioSetVolume", args: [volume], as: JSONValue.self) }
    func getSettings() throws -> [String: JSONValue] { try core.call("GetSettings", args: [], as: [String: JSONValue].self) }
    /// Go merges `partial` into the saved settings (conditional sync: writes a small file).
    func saveSettings(_ partial: [String: JSONValue]) throws { let _: JSONValue = try core.call("SaveSettings", args: [partial], as: JSONValue.self) }
    func scanLibrary(_ paths: [String]) async throws -> JSONValue { try await core.callAsync("ScanLibrary", args: [paths], as: JSONValue.self) }
    func setLibraryPath() async throws -> String { try await core.callAsync("SetLibraryPath", args: [], as: String.self) }
    /// Asks Go to publish the play counts; they arrive as the `play-counts-updated` event.
    func loadPlayCounts() async throws { let _: JSONValue = try await core.callAsync("LoadPlayCounts", args: [], as: JSONValue.self) }
}

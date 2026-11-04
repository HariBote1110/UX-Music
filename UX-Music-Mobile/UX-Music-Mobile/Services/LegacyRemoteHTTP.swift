import Foundation

/// LEGACY(P4-B2): the few `/v1/remote/*` calls that have no contract operation yet. Everything else
/// goes through the generated client (`RemoteAPIClient`). Each call below names why it stays; the
/// whole type disappears when the contract gains the missing reads (Phase 5) or the TV control
/// server it also talks to is removed (unit C2).
struct LegacyRemoteHTTP: Sendable {
    private let baseURLString: String
    private let token: String
    private let session: URLSession

    init(baseURLString: String, token: String = "", session: URLSession = RemoteLANURLSession.shared) {
        self.baseURLString = baseURLString.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        self.token = token
        self.session = session
    }

    private func authorizedRequest(path: String, queryItems: [URLQueryItem]? = nil) throws -> URLRequest {
        guard var components = URLComponents(string: baseURLString) else { throw URLError(.badURL) }
        components.path = path
        components.queryItems = queryItems
        guard let url = components.url else { throw URLError(.badURL) }
        var request = URLRequest(url: url)
        if !token.isEmpty {
            request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        return request
    }

    /// LEGACY(P4-B2): `GET /v1/remote/state` — the contract has no read of the current track,
    /// playback position or sidecar assignment for a controller (only the event stream), so the
    /// Remote and Sidecar screens, the TV relay banner and iOS control of a TV still poll it.
    func fetchState(timeout: TimeInterval? = nil) async throws -> [String: Any] {
        var request = try authorizedRequest(path: "/v1/remote/state") // LEGACY(P4-B2)
        if let timeout {
            request.timeoutInterval = timeout
        }
        let (data, response) = try await session.data(for: request)
        try Self.throwIfNotOK(response, data: data)
        return try JSONSerialization.jsonObject(with: data) as? [String: Any] ?? [:]
    }

    /// LEGACY(P4-B2): `POST /v1/remote/command` — used only to command a TV's own control server
    /// (`TVRemoteControlServer`, removed in C2). The desktop is commanded through
    /// `RemoteAPIClient.sendCommand` (`commandPlayback`).
    func sendCommand(action: String, value: Double?) async throws -> Bool {
        var body: [String: Any] = ["action": action]
        if let value { body["value"] = value }
        var request = try authorizedRequest(path: "/v1/remote/command") // LEGACY(P4-B2)
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = try JSONSerialization.data(withJSONObject: body)
        let (data, _) = try await session.data(for: request)
        let object = try JSONSerialization.jsonObject(with: data) as? [String: Any]
        return object?["ok"] as? Bool ?? false
    }

    /// LEGACY(P4-B2): `GET /v1/remote/situation-playlists` — the contract lists recommendation
    /// buckets (`listPlaylistRecommendations`) but offers no operation that reads their tracks
    /// (`tracksPageRef` is only consumed by `replaceQueue`).
    func fetchSituationPlaylists() async throws -> [SituationPlaylist] {
        let request = try authorizedRequest(path: "/v1/remote/situation-playlists") // LEGACY(P4-B2)
        let (data, response) = try await session.data(for: request)
        try Self.throwIfNotOK(response, data: data)
        return try JSONDecoder().decode([SituationPlaylist].self, from: data)
    }

    /// LEGACY(P4-B2): `GET /v1/remote/file?stream=aac` — chunked ADTS stream-first playback for
    /// TV cache misses. The contract's only media profile is `original` (no live transcode), so
    /// this stays until unit C2 replaces stream-first playback.
    func songStreamRequest(songId: String) throws -> URLRequest {
        try authorizedRequest(path: "/v1/remote/file", queryItems: Self.songStreamQueryItems(songId: songId)) // LEGACY(P4-B2)
    }

    static func songStreamQueryItems(songId: String) -> [URLQueryItem] {
        [
            URLQueryItem(name: "id", value: songId),
            URLQueryItem(name: "stream", value: "aac"),
        ]
    }

    /// Throws `RemoteAPIError` for any non-2xx response, decoding the legacy `{"error":{...}}` body.
    private static func throwIfNotOK(_ response: URLResponse, data: Data) throws {
        guard let http = response as? HTTPURLResponse else {
            throw URLError(.badServerResponse)
        }
        guard !(200 ... 299).contains(http.statusCode) else { return }
        throw ContractMapping.failure(status: http.statusCode, data: data)
    }
}

import SwiftUI

/// Root shell for Phase 1-2: host discovery → pairing (large 6-digit code) → connected state.
/// Replaces `TVPlaceholderView` as the app's entry point.
struct TVRootView: View {
    @StateObject private var model = TVAppModel()

    var body: some View {
        Group {
            if model.isPaired, model.isStoredConnectionReady, case .idle = model.pairingState {
                TVConnectedView(model: model)
            } else {
                TVHostDiscoveryView(model: model)
            }
        }
        .onAppear { model.startDiscovery() }
        .onDisappear { model.stopDiscovery() }
        .task { await model.prepareStoredConnection() }
        .background(TVCinematicBackground(intensity: 0.5))
    }
}

/// Discovers hosts via mDNS (`LANDiscoveryService`, `_uxmusic-sync._tcp`) and lets the user pick
/// one to pair with. Focus-friendly list for the Siri Remote.
struct TVHostDiscoveryView: View {
    @ObservedObject var model: TVAppModel
    @State private var selectedPeer: LANDiscoveryPeer?
    @State private var invitationId = ""
    @State private var code = ""

    var body: some View {
        NavigationStack {
            content
                .navigationTitle("UX Music を選択")
        }
    }

    @ViewBuilder
    private var content: some View {
        if model.isPaired && !model.isStoredConnectionReady {
            VStack(spacing: 24) {
                ProgressView()
                Text("保存済みのデスクトップ接続を確認しています…")
                    .foregroundStyle(TVDesignTokens.textSecondary)
            }
            .padding()
        } else {
            switch model.pairingState {
            case .idle:
                if let peer = selectedPeer {
                    credentialForm(for: peer)
                } else {
                    hostList
                }
            case .starting, .awaitingConfirmation, .confirming, .probing:
                TVPairingCodeView(state: model.pairingState)
            case .awaitingVerification(let hostDisplayName, let phrase):
                TVPairingVerificationView(
                    hostDisplayName: hostDisplayName,
                    phrase: phrase,
                    onMatch: { Task { await model.confirmVerifiedPairing() } },
                    onCancel: { model.cancelVerifiedPairing() }
                )
            case .paired:
                TVPairingResultView(state: model.pairingState) { model.resetPairingFlow() }
            case .failed:
                TVPairingResultView(state: model.pairingState) { model.resetPairingFlow() }
            }
        }
    }

    /// The desktop's pairing screen shows an invitation id and a confirmation code; the person
    /// enters both here (the contract does not hand the code to the pairing device).
    private func credentialForm(for peer: LANDiscoveryPeer) -> some View {
        VStack(spacing: 32) {
            Text(peer.displayName)
                .font(.title2)
                .foregroundStyle(TVDesignTokens.textSecondary)
            Text("デスクトップのペアリング画面に表示された招待 ID とコードを入力してください")
                .font(.title3)
                .foregroundStyle(TVDesignTokens.textSecondary)
            TextField("招待 ID", text: $invitationId)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
            TextField("確認コード", text: $code)
                .autocorrectionDisabled()
            HStack(spacing: 24) {
                Button("キャンセル") { selectedPeer = nil }
                Button("ペアリング") {
                    let id = invitationId.trimmingCharacters(in: .whitespacesAndNewlines)
                    let confirmation = code.trimmingCharacters(in: .whitespacesAndNewlines)
                    selectedPeer = nil
                    invitationId = ""
                    code = ""
                    Task { await model.pair(with: peer, invitationId: id, code: confirmation) }
                }
                .disabled(invitationId.trimmingCharacters(in: .whitespaces).isEmpty
                    || code.trimmingCharacters(in: .whitespaces).isEmpty)
            }
        }
        .padding()
    }

    private var hostList: some View {
        VStack(spacing: 32) {
            Text("同じネットワーク上の UX Music を検索しています")
                .font(.title3)
                .foregroundStyle(TVDesignTokens.textSecondary)

            if model.discovery.peers.isEmpty {
                ProgressView()
            } else {
                List(model.discovery.peers) { peer in
                    Button {
                        selectedPeer = peer
                    } label: {
                        HStack {
                            VStack(alignment: .leading) {
                                Text(peer.displayName).font(.headline)
                                Text(peer.endpointDescription).font(.caption).foregroundStyle(TVDesignTokens.textSecondary)
                            }
                            Spacer()
                        }
                    }
                }
            }
        }
        .padding()
    }
}

/// Full-screen pairing progress, shown while `start`/`confirm` are in flight.
struct TVPairingCodeView: View {
    let state: TVPairingState

    var body: some View {
        VStack(spacing: 40) {
            Text(hostDisplayName)
                .font(.title2)
                .foregroundStyle(TVDesignTokens.textSecondary)

            if let code = code {
                Text(code)
                    .font(.system(size: 120, weight: .bold, design: .rounded))
                    .monospacedDigit()
                    .kerning(12)
                    .foregroundStyle(TVDesignTokens.signatureGradient)
            } else {
                ProgressView()
            }

            Text(statusText)
                .font(.title3)
                .foregroundStyle(TVDesignTokens.textSecondary)
        }
        .padding()
    }

    private var hostDisplayName: String {
        switch state {
        case .probing(let name), .starting(let name), .awaitingConfirmation(let name, _), .confirming(let name, _):
            return name
        default:
            return ""
        }
    }

    private var code: String? {
        switch state {
        case .awaitingConfirmation(_, let start), .confirming(_, let start):
            return start.code.isEmpty ? nil : start.code
        default:
            return nil
        }
    }

    private var statusText: String {
        switch state {
        case .probing:
            return "接続先を確認しています…"
        case .starting:
            return "コードを取得しています…"
        case .awaitingConfirmation, .confirming:
            return "ペアリングを確定しています…"
        default:
            return ""
        }
    }
}

/// Shows the phrase the host's pin produces. Nothing is sent to the host until the person taps 一致.
struct TVPairingVerificationView: View {
    let hostDisplayName: String
    let phrase: String
    let onMatch: () -> Void
    let onCancel: () -> Void

    var body: some View {
        VStack(spacing: 32) {
            Text(hostDisplayName)
                .font(.title2)
                .foregroundStyle(TVDesignTokens.textSecondary)
            Text(phrase)
                .font(.system(size: 96, weight: .bold, design: .rounded))
                .monospacedDigit()
                .foregroundStyle(TVDesignTokens.signatureGradient)
            Text("デスクトップに表示されている確認コードと同じなら「一致」を押してください")
                .font(.title3)
                .foregroundStyle(TVDesignTokens.textSecondary)
                .multilineTextAlignment(.center)
            HStack(spacing: 24) {
                Button("キャンセル", action: onCancel)
                Button("一致", action: onMatch)
            }
        }
        .padding()
    }
}

/// Success or failure terminal state, with a button to try again.
struct TVPairingResultView: View {
    let state: TVPairingState
    let onRetry: () -> Void

    var body: some View {
        VStack(spacing: 24) {
            switch state {
            case .paired(let hostDisplayName, _):
                Image(systemName: "checkmark.circle.fill")
                    .font(.system(size: 72))
                    .foregroundStyle(.green)
                Text("\(hostDisplayName) とペアリングしました")
                    .font(.title2)
                Button("開始", action: onRetry)
            case .failed(let message):
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.system(size: 72))
                    .foregroundStyle(.yellow)
                Text("ペアリングに失敗しました")
                    .font(.title2)
                Text(message)
                    .font(.body)
                    .foregroundStyle(TVDesignTokens.textSecondary)
                Button("もう一度試す", action: onRetry)
            default:
                EmptyView()
            }
        }
        .padding()
    }
}

/// Shown once a host token is persisted and no new pairing flow is active. Hosts the Phase 1-3/1-4
/// browse + playback UI (`TVBrowseView`) built against the paired `RemoteAPIClient`.
struct TVConnectedView: View {
    @ObservedObject var model: TVAppModel
    @StateObject private var browseModel: TVBrowseModel
    @StateObject private var playbackController: TVPlaybackController
    @StateObject private var relayModel: TVRelayModel
    @StateObject private var relayPlaybackController: TVRelayPlaybackController
    // `@State`, NOT `let` — see `progress/tvos-nowplaying.md` "再生開始レイテンシ" 追記 for the failure
    // mode this avoids: `TVConnectedView` is a plain `struct View`, so its `init` re-runs on every
    // re-render of the parent (`TVRootView`), and a bare `let` stored property is recomputed on
    // every one of those re-inits even though the view's on-screen identity is preserved. `player`
    // and `remoteControlServer` are reference types (classes), so a `let` would silently swap in a
    // brand-new `MusicPlayerService`/`TVRemoteControlServer` on every re-init while `playbackController`
    // (a `@StateObject`, whose `wrappedValue` autoclosure only ever runs once) stays pinned to the
    // *original* `sharedPlayer` from the very first init — `TVBrowseView`/`TVNowPlayingView` would then
    // observe a player instance that never actually plays anything, i.e. a permanently "dead" Now
    // Playing screen with no assertion or crash to surface it. `@State` (like `@StateObject`) only
    // uses its initial-value expression on the view's first appearance and preserves the same
    // instance across subsequent re-inits, so every re-render sees the SAME player that
    // `playbackController` drives.
    @State private var player: MusicPlayerService
    @State private var remoteControlServer: TVRemoteControlServer
    private let client: RemoteAPIClient

    init(model: TVAppModel) {
        self.model = model
        let config = model.serverConfig
        let apiClient = RemoteAPIClient(
            baseURLString: config.baseURLString,
            token: config.token,
            session: RemoteLANURLSession.pinned(spkiFingerprint: config.spkiFingerprint)
        )
        self.client = apiClient
        let sharedPlayer = MusicPlayerService()
        _browseModel = StateObject(wrappedValue: TVBrowseModel(client: apiClient))
        _player = State(initialValue: sharedPlayer)
        _playbackController = StateObject(
            wrappedValue: TVPlaybackController(client: apiClient, player: sharedPlayer)
        )
        // Phase 3-3 (TV side): YouTube LAN relay reception — see `progress/tvos-relay-reception.md`.
        _relayModel = StateObject(wrappedValue: TVRelayModel(client: apiClient))
        _relayPlaybackController = StateObject(wrappedValue: TVRelayPlaybackController(client: apiClient))
        // Phase 3-2: report natural track completions to the host for playcount convergence.
        let reporter = TVPlayEventReporter(client: apiClient)
        sharedPlayer.onTrackNaturallyFinished = { song in
            reporter.report(song: song)
        }
        // Phase 3-1 (TV side): let this TV itself be picked as a Connect-style playback target.
        // Security fix (`progress/tvos-connect.md` 2026-08-12 追記): authenticate with — and
        // advertise — this TV's own control token, NEVER the host pairing token (`config.token`),
        // so the mDNS broadcast can't leak a credential that grants Host library access.
        _remoteControlServer = State(initialValue: TVRemoteControlServer(
            player: sharedPlayer,
            token: TVControlTokenStore().loadOrCreate(),
            deviceName: DeviceIdentity.displayName
        ))
    }

    var body: some View {
        TVBrowseView(
            browseModel: browseModel,
            playbackController: playbackController,
            relayModel: relayModel,
            relayPlaybackController: relayPlaybackController,
            player: player,
            client: client,
            onSignOut: { model.forgetPairing() }
        )
        .task {
            remoteControlServer.start()
            relayModel.startPolling()
        }
        .onDisappear {
            remoteControlServer.stop()
            relayModel.stopPolling()
            relayPlaybackController.stop()
        }
    }
}

#Preview {
    TVRootView()
}

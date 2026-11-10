import AppKit
import Foundation
import Observation
import UXMAPIClient
import UXMAPITypes

enum UXSyncTab: String, CaseIterable, Identifiable {
    case devices, sync, storage
    var id: String { rawValue }
    var title: String {
        switch self {
        case .devices: "端末"
        case .sync: "同期"
        case .storage: "保存"
        }
    }
}

/// State behind the 連携 page and the UX Sync sheet (`init-settings.ts`): the LAN server status, the pairing QR,
/// the devices found, each device's pairing steps, the transfers and the storage settings. Go does the work;
/// this only sequences the calls and holds what the views show.
@MainActor
@Observable
final class SyncStore {
    // 連携 page
    private(set) var lanStatus: LANServerStatus?
    private(set) var qrImage: NSImage?
    private(set) var pairingURLText = ""
    private(set) var qrError: String?
    private(set) var pairingMode = PairingMode.qr
    private(set) var pairingCode: PairingCodePresentation?
    private(set) var verificationPhrase = ""
    private(set) var pairingSessionRows: [PairingSessionRow] = []
    private(set) var pairingSessionStatus = ""

    // UX Sync sheet
    private(set) var isSheetOpen = false
    var tab = UXSyncTab.devices

    // 端末
    private(set) var isDiscovering = false
    private(set) var discoveryStatus = "未探索"
    private(set) var peers: [SyncPeer] = []
    private(set) var devices: [SyncDevice] = []
    private(set) var flows: [String: PairingFlow] = [:]
    var manualHost = ""
    var manualPort = ""
    private(set) var isManualConnecting = false
    private(set) var manualStatus = ""
    private(set) var manualPeer: SyncPeer?

    // 同期
    var selectedBaseURL = ""
    var encodingMode = UXSyncSettings.EncodingMode.original
    private(set) var isTransferring = false
    private(set) var transferStatus = "同期元端末を選択してください"
    private(set) var transferLog = ""

    // 保存
    var minFreeSpaceText = "5"
    var cachePolicy = UXSyncSettings.CachePolicy.mirror
    var preferredFormat = UXSyncSettings.PreferredFormat.original
    private(set) var storageStatus = "未読み込み"

    /// Remote songs being downloaded for playback.
    private(set) var downloads = SyncDownloadTracker()

    @ObservationIgnored private let client = CoreClient()
    @ObservationIgnored private let contract = ContractClient.make(transport: UXCore.shared.transport)
    @ObservationIgnored private weak var settings: SettingsStore?
    @ObservationIgnored private var lastPairingSessions: [PairingSessionSnapshot] = []
    @ObservationIgnored private var pairingSessionBoard = PairingSessionBoard()
    @ObservationIgnored var onLibraryChanged: (@MainActor () async -> Void)?
    @ObservationIgnored var notify: (@MainActor (String) -> Void)?

    static let manualFlowKey = "manual"

    func attach(settings: SettingsStore) { self.settings = settings }

    var lanView: UXSyncSettings.LANStatusView { UXSyncSettings.describe(lanStatus) }
    var transferOptions: [UXSyncSettings.TransferPeerOption] { UXSyncSettings.transferPeerOptions(peers: peers) }
    var transferPlaceholder: String { UXSyncSettings.transferPlaceholder(hasPeersOrDevices: !peers.isEmpty || !devices.isEmpty) }
    var pullState: UXSyncSettings.ActionState { UXSyncSettings.pullActionState(selectedBaseURL: selectedBaseURL) }
    var pushState: UXSyncSettings.ActionState { UXSyncSettings.pushActionState(selectedBaseURL: selectedBaseURL) }

    func flow(for peer: SyncPeer) -> PairingFlow { flows[peer.id] ?? PairingFlow(peer: peer) }

    // MARK: - Events

    func handle(lanStatus status: LANServerStatus) {
        lanStatus = status
        fillAddressIfEmpty()
    }

    func handle(progress: SyncTransferProgress) {
        transferStatus = UXSyncSettings.transferProgressSummary(progress)
        transferLog = UXSyncSettings.transferProgressLog(progress)
    }

    func handle(download: SyncTrackDownload) -> SyncDownloadTracker.Effect { downloads.apply(download) }

    // MARK: - 連携 page

    /// Switches the 連携 page between the QR and the code and creates the matching invitation.
    func selectPairingMode(_ mode: PairingMode) async {
        pairingMode = mode
        await refreshPairing(mode: mode)
    }

    /// Creates an invitation for `mode` through `createPairingInvitation`, then reads the LAN server status
    /// (`refreshRemotePairingQR`). A QR is drawn from the `pairingUri` Go returns; Go omits it while the LAN is off.
    /// A code invitation shows the `code` and the `verificationPhrase` from the same result.
    func refreshPairing(mode: PairingMode = .qr) async {
        qrError = nil
        if mode == .code { resetPairingSessions() }
        let label = mode == .qr ? "QR" : "コード"
        do {
            let body = Components.Schemas.PairingInvitationCreate(mode: mode == .qr ? .qr : .code)
            let invitation = try await contract.createPairingInvitation(
                .init(body: .json(body))
            ).ok.body.json.result
            verificationPhrase = invitation.verificationPhrase
            if mode == .code {
                pairingCode = PairingCodePresentation(code: invitation.code, verificationPhrase: invitation.verificationPhrase)
                qrImage = nil
                pairingURLText = ""
                if pairingCode == nil { qrError = "コードを作れませんでした" }
            } else {
                pairingCode = nil
                let uri = invitation.pairingUri ?? ""
                pairingURLText = uri
                qrImage = uri.isEmpty ? nil : PairingQR.image(for: uri)
                if qrImage == nil {
                    qrError = uri.isEmpty ? "LAN が起動していないため QR を作れません" : "QR の生成に失敗しました: 画像を作れませんでした"
                }
            }
        } catch {
            qrImage = nil
            pairingCode = nil
            qrError = "\(label)の生成に失敗しました: \(error.localizedDescription)"
        }
        lanStatus = try? await client.getLANServerStatus()
        fillAddressIfEmpty()
    }

    // MARK: - Code-mode sessions

    /// Reads the code sessions waiting for this Mac's approval (`listPairingSessions`). The pairing screen polls this
    /// every few seconds while code mode is selected.
    func refreshPairingSessions() async {
        guard pairingMode == .code else { return }
        do {
            let page = try await contract.listPairingSessions(.init()).ok.body.json.result
            lastPairingSessions = page.items.map(Self.snapshot)
            pairingSessionStatus = ""
            publishPairingSessionRows()
        } catch {
            pairingSessionStatus = "承認待ちの一覧を取得できませんでした: \(error.localizedDescription)"
        }
    }

    /// Approves a session shown in the code-mode list (`approvePairingSession`).
    func approvePairingSession(_ id: String) async {
        do {
            let session = try await contract.approvePairingSession(.init(path: .init(id: id))).ok.body.json.result
            lastPairingSessions.removeAll { $0.sessionId == id }
            pairingSessionBoard.approve(Self.snapshot(session))
            pairingSessionStatus = ""
        } catch {
            pairingSessionStatus = "承認できませんでした: \(error.localizedDescription)"
        }
        publishPairingSessionRows()
    }

    /// Rejects a session shown in the code-mode list (`rejectPairingSession`).
    func rejectPairingSession(_ id: String) async {
        do {
            _ = try await contract.rejectPairingSession(.init(path: .init(id: id))).ok.body.json.result
            lastPairingSessions.removeAll { $0.sessionId == id }
            pairingSessionStatus = ""
        } catch {
            pairingSessionStatus = "拒否できませんでした: \(error.localizedDescription)"
        }
        publishPairingSessionRows()
    }

    private func resetPairingSessions() {
        pairingSessionBoard.reset()
        lastPairingSessions = []
        publishPairingSessionRows()
    }

    private func publishPairingSessionRows() {
        pairingSessionRows = pairingSessionBoard.rows(for: lastPairingSessions)
    }

    private static func snapshot(_ session: Components.Schemas.PairingSession) -> PairingSessionSnapshot {
        PairingSessionSnapshot(sessionId: session.sessionId, state: session.state.rawValue,
                               candidateName: session.candidate?.displayName ?? "")
    }

    /// The LAN address stands in for the pairing URL while that is empty (`renderLANServerStatus`).
    private func fillAddressIfEmpty() {
        let address = lanView.addressText
        if pairingURLText.isEmpty, !address.isEmpty { pairingURLText = address }
    }

    // MARK: - Sheet

    func openSheet() {
        tab = .devices
        isSheetOpen = true
        loadStorageSettings()
        Task { await discover() }
    }

    func closeSheet() { isSheetOpen = false }

    func select(tab newTab: UXSyncTab) {
        tab = newTab
        if newTab == .sync { refreshTransferSelection() }
        if newTab == .storage { loadStorageSettings() }
    }

    // MARK: - 端末

    /// Bonjour browse and the remembered devices together (`refreshUxSyncPeers`).
    func discover() async {
        guard !isDiscovering else { return }
        isDiscovering = true
        discoveryStatus = "LAN内のUX Musicを探索しています。"
        peers = []
        flows = [:]
        defer { isDiscovering = false }
        async let discovered = try? client.discoverSyncDevices(timeoutMs: 2500)
        async let remembered = try? client.listSyncDevices()
        let rawPeers = await discovered
        devices = (await remembered).map(UXSync.devices) ?? []
        peers = UXSyncSettings.mergePeers(rawPeers.map(UXSync.peers) ?? [], with: devices)
        refreshTransferSelection()
        discoveryStatus = peers.isEmpty ? "同期端末は見つかりませんでした。" : "\(peers.count)台の同期端末を表示しています。"
    }

    func startPairing(_ peer: SyncPeer) async {
        var flow = flow(for: peer)
        guard flow.canStart else { return }
        flow.begin()
        flows[peer.id] = flow
        do {
            let raw = try await client.startSyncPairing(baseURL: UXSyncSettings.pairingBaseURL(peer))
            guard let started = UXSync.pairingStart(from: raw) else { throw UXSyncError.invalidPairingStart }
            flow.started(started, peerName: peer.displayName)
        } catch {
            flow.startFailed(error.localizedDescription)
        }
        flows[peer.id] = flow
    }

    func confirmPairing(_ peer: SyncPeer) async { await confirm(key: peer.id, peer: peer) }
    func cancelPairing(_ peer: SyncPeer) { flows[peer.id]?.cancel() }

    func startManualConnection() async {
        guard !isManualConnecting else { return }
        isManualConnecting = true
        manualStatus = "手動入力した端末へ接続しています。"
        manualPeer = nil
        flows[Self.manualFlowKey] = nil
        defer { isManualConnecting = false }
        do {
            let result = try await UXSyncSettings.startManualPairing(host: manualHost, port: manualPort) { [client] baseURL in
                try await client.startSyncPairing(baseURL: baseURL)
            }
            guard let result else {
                manualStatus = "IP またはホスト名を入力してください。"
                return
            }
            manualStatus = "\(result.peer.reachableBaseUrl ?? "") から6桁コードを取得しました。"
            var flow = PairingFlow(peer: result.peer)
            flow.begin()
            flow.started(result.started, peerName: result.peer.displayName)
            manualPeer = result.peer
            flows[Self.manualFlowKey] = flow
        } catch {
            manualStatus = "手動接続に失敗しました: \(error.localizedDescription)"
        }
    }

    func confirmManualPairing() async {
        guard let peer = manualPeer else { return }
        await confirm(key: Self.manualFlowKey, peer: peer)
    }

    func cancelManualPairing() {
        manualPeer = nil
        flows[Self.manualFlowKey] = nil
    }

    private func confirm(key: String, peer: SyncPeer) async {
        guard var flow = flows[key], case .awaitingConfirmation(let started) = flow.phase else { return }
        flow.confirm()
        flows[key] = flow
        do {
            let raw = try await client.confirmSyncPairing(baseURL: started.baseUrl, sessionID: started.sessionId, code: started.code,
                                                          expectedRemoteDeviceID: started.remoteDeviceId)
            let confirmed = try UXSync.confirmedPairing(from: raw)
            flow.confirmed(confirmed, started: started, peerName: peer.displayName)
            flows[key] = flow
            notify?(flow.status)
            if key == Self.manualFlowKey { manualPeer = nil; flows[key] = nil }
            await discover()
        } catch {
            flow.confirmFailed(error.localizedDescription)
            flows[key] = flow
        }
    }

    // MARK: - 同期

    func refreshTransferSelection() {
        selectedBaseURL = UXSyncSettings.resolveTransferSelection(previous: selectedBaseURL, options: transferOptions)
        if !isTransferring { transferStatus = selectedBaseURL.isEmpty ? pullState.status : "待機中" }
    }

    func pull(limit: Int) async {
        guard !isTransferring, pullState.canRun else { return }
        beginTransfer(status: "取得中...")
        defer { isTransferring = false }
        do {
            guard let result = UXSync.pullResult(from: try await client.pullSyncLibraryAssets(baseURL: selectedBaseURL, limit: limit)) else {
                throw UXSyncError.invalidPullResponse
            }
            transferStatus = UXSyncSettings.pullSummary(result)
            transferLog = UXSyncSettings.resultLog(importedPaths: result.importedPaths, errors: result.errors)
            if result.downloaded > 0 { await onLibraryChanged?() }
        } catch {
            transferStatus = "取得に失敗しました: \(error.localizedDescription)"
        }
    }

    func push(limit: Int) async {
        guard !isTransferring, pushState.canRun else { return }
        beginTransfer(status: "転送中...")
        defer { isTransferring = false }
        do {
            let raw = try await client.pushSyncLibraryAssets(baseURL: selectedBaseURL, limit: limit, encodingMode: encodingMode)
            guard let result = UXSync.pushResult(from: raw) else { throw UXSyncError.invalidPushResponse }
            transferStatus = UXSyncSettings.pushSummary(result)
            transferLog = UXSyncSettings.resultLog(importedPaths: result.importedPaths, errors: result.errors)
        } catch {
            transferStatus = "転送に失敗しました: \(error.localizedDescription)"
        }
    }

    private func beginTransfer(status: String) {
        isTransferring = true
        transferStatus = status
        transferLog = ""
    }

    // MARK: - 保存

    func loadStorageSettings() {
        // LEGACY(P4-K6-M5-sync): the sync keys are not in the contract's settings (sync is deferred), so they are read from the legacy blob.
        guard let saved = try? client.getSettings() else { return }
        let stored = UXSyncSettings.StorageSettings(saved: saved)
        minFreeSpaceText = Self.format(stored.minFreeSpaceGB)
        cachePolicy = stored.cachePolicy
        preferredFormat = stored.preferredFormat
        storageStatus = UXSyncSettings.freeSpaceSafetyStatus(stored.minFreeSpaceGB)
    }

    func saveStorageSettings() {
        let value = UXSyncSettings.normaliseMinFreeSpaceGB(minFreeSpaceText)
        minFreeSpaceText = Self.format(value)
        do {
            // LEGACY(P4-K6-M5-sync): the sync keys are written through the legacy channel until sync moves to the contract.
            try client.saveSettings(UXSyncSettings.storagePatch(minFreeSpaceGB: value, cachePolicy: cachePolicy, preferredFormat: preferredFormat))
            storageStatus = UXSyncSettings.freeSpaceSafetyStatus(value)
        } catch {
            storageStatus = "設定の保存に失敗しました: \(error.localizedDescription)"
        }
    }

    /// The number as the field shows it: whole values without a decimal point (`String(value)` in the web).
    private static func format(_ value: Double) -> String {
        value == value.rounded() ? String(Int(value)) : String(value)
    }
}

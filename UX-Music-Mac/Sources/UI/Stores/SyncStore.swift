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

/// State behind the 連携 page and the UX Sync sheet: the LAN server status, the pairing QR and code, the devices, the
/// transfers and the storage settings. Go does the work through the contract; this sequences the calls and holds what the
/// views show.
@MainActor
@Observable
final class SyncStore {
    // 連携 page
    private(set) var lanStatus: LANServerStatus?
    private(set) var qrImage: NSImage?
    private(set) var pairingURLText = ""
    /// The invitation's `pairingUri` as Go built it; nil while the LAN is off or in code mode.
    private(set) var pairingURI: String?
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
    private(set) var rows: [SyncPeerRow] = []
    var pairingURIText = ""
    private(set) var isPairing = false
    private(set) var peerStatus = ""
    /// The paired peer the user asked to remove; the view confirms before `confirmRemoval`.
    private(set) var pendingRemoval: SyncPeerRow?

    // 同期
    var selectedPeerID = ""
    var encodingMode = UXSyncSettings.EncodingMode.original
    private(set) var isTransferring = false
    private(set) var transferStatus = "同期元端末を選択してください"

    // 保存
    var minFreeSpaceText = "5"
    var cachePolicy = UXSyncSettings.CachePolicy.mirror
    var preferredFormat = UXSyncSettings.PreferredFormat.original
    private(set) var storageStatus = "未読み込み"
    /// The revision the storage settings were read at; a save quotes it.
    private var storageRevision: String?

    /// Remote songs being downloaded for playback.
    private(set) var downloads = SyncDownloadTracker()

    @ObservationIgnored private let api: ContractSyncAPI
    @ObservationIgnored private let contract: Client
    @ObservationIgnored private let readLANServerStatus: @MainActor () async throws -> LANServerStatus
    @ObservationIgnored private weak var settings: SettingsStore?
    @ObservationIgnored private var lastPairingSessions: [PairingSessionSnapshot] = []
    @ObservationIgnored private var pairingSessionBoard = PairingSessionBoard()
    @ObservationIgnored private var pairingGeneration = 0
    @ObservationIgnored var onLibraryChanged: (@MainActor () async -> Void)?
    @ObservationIgnored var notify: (@MainActor (String) -> Void)?

    init(transport: ContractTransport = UXCore.shared.transport,
         lanStatusReader: (@MainActor () async throws -> LANServerStatus)? = nil) {
        self.api = ContractSyncAPI(transport: transport)
        self.contract = ContractClient.make(transport: transport)
        let client = CoreClient()
        self.readLANServerStatus = lanStatusReader ?? { try await client.getLANServerStatus() }
    }

    func attach(settings: SettingsStore) { self.settings = settings }

    var lanView: UXSyncSettings.LANStatusView { UXSyncSettings.describe(lanStatus) }
    /// The paired peers, the only rows a transfer can be run with.
    var pairedRows: [SyncPeerRow] { rows.filter(\.isPaired) }
    var canTransfer: Bool { !selectedPeerID.isEmpty && !isTransferring }

    // MARK: - Events

    func handle(lanStatus status: LANServerStatus) {
        lanStatus = status
        fillAddressIfEmpty()
    }

    /// The `jobs.progress` of the running sync, as the 同期 tab's line.
    func handle(progress: SyncProgressSnapshot) {
        transferStatus = SyncProgressText.line(progress)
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
        pairingGeneration += 1
        let mine = pairingGeneration
        qrError = nil
        if mode == .code { resetPairingSessions() }
        let label = mode == .qr ? "QR" : "コード"
        do {
            let body = Components.Schemas.PairingInvitationCreate(mode: mode == .qr ? .qr : .code)
            let invitation = try await contract.createPairingInvitation(
                .init(body: .json(body))
            ).ok.body.json.result
            guard mine == pairingGeneration, pairingMode == mode else { return }
            verificationPhrase = invitation.verificationPhrase
            if mode == .code {
                pairingCode = PairingCodePresentation(code: invitation.code, verificationPhrase: invitation.verificationPhrase)
                qrImage = nil
                pairingURLText = ""
                pairingURI = nil
                if pairingCode == nil { qrError = "コードを作れませんでした" }
            } else {
                pairingCode = nil
                let uri = invitation.pairingUri ?? ""
                pairingURLText = uri
                pairingURI = uri.isEmpty ? nil : uri
                qrImage = uri.isEmpty ? nil : PairingQR.image(for: uri)
                if qrImage == nil {
                    qrError = uri.isEmpty ? "LAN が起動していないため QR を作れません" : "QR の生成に失敗しました: 画像を作れませんでした"
                }
            }
        } catch {
            guard mine == pairingGeneration, pairingMode == mode else { return }
            qrImage = nil
            pairingCode = nil
            pairingURI = nil
            qrError = "\(label)の生成に失敗しました: \(error.localizedDescription)"
        }
        let status = try? await readLANServerStatus()
        guard mine == pairingGeneration, pairingMode == mode else { return }
        lanStatus = status
        fillAddressIfEmpty()
    }

    /// Copies the invitation's pairing URI, the text the other device pastes on its 端末 tab.
    func copyPairingURI() {
        guard let pairingURI else { return }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(pairingURI, forType: .string)
        notify?("ペアリング URI をコピーしました")
    }

    // MARK: - Code-mode sessions

    /// Reads the code sessions waiting for this Mac's approval (`listPairingSessions`). The pairing screen polls this
    /// every few seconds while code mode is selected.
    func refreshPairingSessions() async {
        guard pairingMode == .code else { return }
        let mine = pairingGeneration
        do {
            let page = try await contract.listPairingSessions(.init()).ok.body.json.result
            guard mine == pairingGeneration, pairingMode == .code else { return }
            lastPairingSessions = page.items.map(Self.snapshot)
            pairingSessionStatus = ""
            publishPairingSessionRows()
        } catch {
            guard mine == pairingGeneration, pairingMode == .code else { return }
            pairingSessionStatus = "承認待ちの一覧を取得できませんでした: \(error.localizedDescription)"
        }
    }

    /// Approves a session shown in the code-mode list (`approvePairingSession`).
    func approvePairingSession(_ id: String) async {
        let mine = pairingGeneration
        do {
            let session = try await contract.approvePairingSession(.init(path: .init(id: id))).ok.body.json.result
            guard mine == pairingGeneration, pairingMode == .code else { return }
            lastPairingSessions.removeAll { $0.sessionId == id }
            pairingSessionBoard.approve(Self.snapshot(session))
            pairingSessionStatus = ""
        } catch {
            guard mine == pairingGeneration, pairingMode == .code else { return }
            pairingSessionStatus = "承認できませんでした: \(error.localizedDescription)"
        }
        publishPairingSessionRows()
    }

    /// Rejects a session shown in the code-mode list (`rejectPairingSession`).
    func rejectPairingSession(_ id: String) async {
        let mine = pairingGeneration
        do {
            _ = try await contract.rejectPairingSession(.init(path: .init(id: id))).ok.body.json.result
            guard mine == pairingGeneration, pairingMode == .code else { return }
            lastPairingSessions.removeAll { $0.sessionId == id }
            pairingSessionStatus = ""
        } catch {
            guard mine == pairingGeneration, pairingMode == .code else { return }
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
        Task { await loadStorageSettings() }
        Task { await discover() }
    }

    func closeSheet() { isSheetOpen = false }

    func select(tab newTab: UXSyncTab) {
        tab = newTab
        if newTab == .sync { refreshTransferSelection() }
        if newTab == .storage { Task { await loadStorageSettings() } }
    }

    // MARK: - 端末

    /// The devices found on the LAN (`discoverDevices`) and the paired peers (`listDevices`, `getNetworkStatus`).
    /// Each part that fails leaves the others on screen.
    func discover() async {
        guard !isDiscovering else { return }
        isDiscovering = true
        discoveryStatus = "LAN内のUX Musicを探索しています。"
        defer { isDiscovering = false }
        async let found = outcome { try await self.api.discover(timeoutMilliseconds: 2500) }
        async let devices = outcome { try await self.api.devices() }
        async let reachable = outcome { try await self.api.reachableDeviceIDs() }
        let foundResult = await found
        let devicesResult = await devices
        let online = (try? await reachable.get()) ?? []
        if case .failure(let error) = devicesResult, case .failure = foundResult {
            discoveryStatus = SyncFailureText.message(for: error, action: .deviceList)
            return
        }
        rows = SyncPeerList.rows(candidates: (try? foundResult.get()) ?? [], devices: (try? devicesResult.get()) ?? [], reachable: online)
        refreshTransferSelection()
        if case .failure(let error) = foundResult {
            discoveryStatus = SyncFailureText.message(for: error, action: .discovery)
        } else {
            discoveryStatus = rows.isEmpty ? "同期端末は見つかりませんでした。" : "\(rows.count)台の同期端末を表示しています。"
        }
    }

    /// Runs `work` and keeps its outcome, so a failure can be shown as its sentence.
    private func outcome<Value>(_ work: () async throws -> Value) async -> Result<Value, any Error> {
        do { return .success(try await work()) } catch { return .failure(error) }
    }

    /// Pairs with the peer whose pairing URI the user pasted: `pairPeer` for each of its hosts in turn; the first that
    /// succeeds wins, and when none does the last failure is shown.
    func pairWithURI() async {
        guard !isPairing else { return }
        guard let uri = PeerPairingURI.parse(pairingURIText) else {
            peerStatus = SyncFailureText.invalidPairingURI
            return
        }
        isPairing = true
        peerStatus = "ペアリングしています..."
        defer { isPairing = false }
        var lastFailure = ""
        for address in uri.addresses {
            do {
                _ = try await api.pair(address: address, spkiFingerprint: uri.spkiFingerprint, invitationID: uri.invitationID, secret: uri.secret)
                pairingURIText = ""
                peerStatus = "ペアリングしました。"
                notify?(peerStatus)
                await discover()
                return
            } catch {
                lastFailure = SyncFailureText.message(for: error, action: .pairing)
            }
        }
        peerStatus = lastFailure
    }

    /// Asks for confirmation before a paired peer is removed.
    func requestRemoval(_ row: SyncPeerRow) { pendingRemoval = row }
    func cancelRemoval() { pendingRemoval = nil }

    /// Removes the pending peer (`revokeDevice`) and reads the list again.
    func confirmRemoval() async {
        guard let row = pendingRemoval else { return }
        pendingRemoval = nil
        do {
            try await api.revoke(deviceID: row.deviceId)
            peerStatus = "\(row.displayName) を解除しました。"
            await discover()
        } catch {
            peerStatus = SyncFailureText.message(for: error, action: .revoke)
        }
    }

    // MARK: - 同期

    /// Keeps the earlier choice while it is still a paired peer; with exactly one paired peer, that one is chosen.
    func refreshTransferSelection() {
        let paired = pairedRows
        if !selectedPeerID.isEmpty, paired.contains(where: { $0.deviceId == selectedPeerID }) { return }
        selectedPeerID = paired.count == 1 ? paired[0].deviceId : ""
        if !isTransferring { transferStatus = selectedPeerID.isEmpty ? "同期元端末を選択してください" : "待機中" }
    }

    /// Runs `runSync` with the selected peer. Progress arrives as it is reported; the summary replaces it at the end.
    func run(_ direction: SyncTransferDirection) async {
        guard canTransfer else { return }
        isTransferring = true
        transferStatus = "\(direction.label)を開始しています..."
        defer { isTransferring = false }
        do {
            let summary = try await api.runSync(peerID: selectedPeerID, direction: direction, encoding: encodingMode) { @MainActor [weak self] progress in
                self?.handle(progress: progress)
            }
            transferStatus = summary.text
            if direction != .push, summary.importedAny { await onLibraryChanged?() }
        } catch {
            transferStatus = SyncFailureText.message(for: error, action: .runSync)
        }
    }

    // MARK: - 保存

    /// Reads the cache policy (`getCache`) into the fields.
    func loadStorageSettings() async {
        do {
            apply(try await api.cache())
        } catch {
            storageStatus = SyncFailureText.message(for: error, action: .cacheLoad)
        }
    }

    /// Writes the fields with `setCachePolicy` on the revision they were read at. A revision Go has moved past reloads the
    /// settings and asks for another save.
    func saveStorageSettings() async {
        let gb = UXSyncSettings.normaliseMinFreeSpaceGB(minFreeSpaceText)
        minFreeSpaceText = Self.format(gb)
        guard let revision = storageRevision else {
            storageStatus = "保存設定を読み込めていないため保存できません。"
            await loadStorageSettings()
            return
        }
        let record = StorageRecord(revision: revision, evictionPolicy: cachePolicy.evictionPolicy,
                                   minimumFreeBytes: UXSyncSettings.minimumFreeBytes(gb: gb), preferredProfile: preferredFormat.profile)
        do {
            apply(try await api.saveCache(record))
        } catch {
            // A revision Go has moved past: reload the settings first, then say so (the reload sets its own status).
            if ContractError.failure(in: error)?.isRevisionConflict == true { await loadStorageSettings() }
            storageStatus = SyncFailureText.message(for: error, action: .cacheSave)
        }
    }

    private func apply(_ record: StorageRecord) {
        storageRevision = record.revision
        let gb = UXSyncSettings.minimumFreeSpaceGB(bytes: record.minimumFreeBytes)
        minFreeSpaceText = Self.format(gb)
        cachePolicy = UXSyncSettings.CachePolicy(evictionPolicy: record.evictionPolicy)
        preferredFormat = UXSyncSettings.PreferredFormat(profile: record.preferredProfile)
        storageStatus = UXSyncSettings.freeSpaceSafetyStatus(gb)
    }

    /// The number as the field shows it: whole values without a decimal point (`String(value)` in the web).
    private static func format(_ value: Double) -> String {
        value == value.rounded() ? String(Int(value)) : String(value)
    }
}

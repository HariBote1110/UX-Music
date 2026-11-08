import Foundation

/// Where the output goes: over the originals (上書き) or into another folder (別のフォルダ).
enum NormalizeOutputMode: String, Equatable, Sendable, CaseIterable { case overwrite, folder }

// MARK: - The contract's view of the list (previewNormalisation / normaliseAudio, grants, jobs)

/// A file or folder the user granted (`FileGrant`), as Go names it: `displayName` is the base name only.
struct NormalizeGrant: Equatable, Sendable {
    let id: String
    let name: String
    let isFolder: Bool

    init(id: String, name: String, isFolder: Bool) {
        self.id = id
        self.name = name
        self.isFolder = isFolder
    }
}

/// One source of the list: a library track, or a grant. The request sends `trackIds` for the first and `grantIds` for the rest.
struct NormalizeSource: Equatable, Sendable {
    enum Kind: Equatable, Sendable { case track, file, folder }
    let id: String
    let kind: Kind
}

/// One item of a preview or apply job, read from `listJobItems`. Preview items carry the measured values; apply items carry
/// `gainDb` as `appliedGainDb` and no measurement. Go decides every number here; the page only shows them.
struct NormalizeItem: Equatable, Sendable {
    enum Status: Equatable, Sendable { case succeeded, failed, skipped }

    let sourceID: String
    let sourcePath: String
    let outputPath: String
    let measuredValue: Double?
    let appliedGainDb: Double
    let clips: Bool
    let reencodesLossy: Bool
    let status: Status
    let error: String?

    init(sourceID: String, sourcePath: String, outputPath: String? = nil, measuredValue: Double? = nil, appliedGainDb: Double = 0,
         clips: Bool = false, reencodesLossy: Bool = false, status: Status = .succeeded, error: String? = nil) {
        self.sourceID = sourceID
        self.sourcePath = sourcePath
        self.outputPath = outputPath ?? sourcePath
        self.measuredValue = measuredValue
        self.appliedGainDb = appliedGainDb
        self.clips = clips
        self.reencodesLossy = reencodesLossy
        self.status = status
        self.error = error
    }
}

/// How a job ended (`jobs.completed`, or the job's status once it is terminal).
struct NormalizeJobEnd: Equatable, Sendable {
    let status: String

    var succeeded: Bool { status == "succeeded" || status == "partiallySucceeded" }
    var cancelled: Bool { status == "cancelled" }
}

/// A `jobs` topic event, for the job it names.
enum NormalizeJobEvent: Equatable, Sendable {
    case itemChanged(jobID: String)
    case completed(jobID: String, status: String)

    /// The event envelope as delivered on the `jobs` topic; other events and events without a job are not decoded.
    static func parse(_ data: Data) -> NormalizeJobEvent? {
        guard let envelope = try? JSONDecoder().decode(Envelope.self, from: data), let payload = envelope.payload,
              let jobID = payload.jobId, !jobID.isEmpty else { return nil }
        switch payload.kind {
        case "jobs.itemChanged": return .itemChanged(jobID: jobID)
        case "jobs.completed": return .completed(jobID: jobID, status: payload.status ?? "")
        default: return nil
        }
    }

    private struct Envelope: Decodable { let payload: Payload? }
    private struct Payload: Decodable {
        let kind: String
        let jobId: String?
        let status: String?
    }
}

enum NormalizeEntryState: Equatable, Sendable {
    /// Measured by the latest preview; nothing applied yet.
    case measured
    case applied
    case failed
}

/// One row of the list, built from one preview (or apply) item. The id is the source plus the file, since a folder grant
/// yields several rows under one source.
struct NormalizeEntry: Identifiable, Equatable, Sendable {
    let id: String
    let sourceID: String
    let sourcePath: String
    let outputPath: String
    var loudness: Double?
    var gainDb: Double
    var clips: Bool
    var reencodesLossy: Bool
    var state: NormalizeEntryState
    var busy = false
    var message: String?

    init(item: NormalizeItem) {
        id = Self.key(sourceID: item.sourceID, sourcePath: item.sourcePath)
        sourceID = item.sourceID
        sourcePath = item.sourcePath
        outputPath = item.outputPath
        loudness = item.measuredValue
        gainDb = item.appliedGainDb
        clips = item.clips
        reencodesLossy = item.reencodesLossy
        if item.status == .succeeded {
            state = .measured
        } else {
            state = .failed
            message = item.error.flatMap { $0.isEmpty ? nil : $0 } ?? NormalizeWording.unknownError
        }
    }

    static func key(sourceID: String, sourcePath: String) -> String { sourceID + "\n" + sourcePath }

    var name: String { (sourcePath as NSString).lastPathComponent }

    /// Takes the result of this file's apply item.
    mutating func applied(_ item: NormalizeItem, mode: NormalizeOutputMode) {
        busy = false
        switch item.status {
        case .succeeded:
            state = .applied
            gainDb = item.appliedGainDb
            message = mode == .overwrite ? NormalizeWording.appliedNote(gain: item.appliedGainDb) : NormalizeWording.savedNote(path: item.outputPath)
        case .failed, .skipped:
            state = .failed
            message = item.error.flatMap { $0.isEmpty ? nil : $0 } ?? NormalizeWording.unknownError
        }
    }
}

/// The tracks of the library that can be normalised: file-source tracks whose audio is on this Mac.
/// The contract's source kind decides, not the path (Track has none).
enum NormalizeLibrarySource {
    static func trackIDs(in songs: [Song]) -> [String] {
        songs.filter { $0.sourceType == .local && $0.hasLocalAudio == true }.map(\.id)
    }
}

enum NormalizeWording {
    /// The error Go puts on every file a cancelled job did not process; that file keeps its row as it was.
    static let cancelledError = "キャンセルしました"
    static let unknownError = "原因不明のエラーです"
    static let ffmpegMissing = "ffmpeg が見つかりません。Homebrew で `brew install ffmpeg` を実行してから開き直してください。"
    static let ffmpegUnknown = "ffmpeg の有無を確認できませんでした。"
    static let clippingTitle = "音割れの警告"
    static let lossyTitle = "再エンコードの警告"
    static let lossyMessage =
        "警告: リストに再エンコードされる形式（MP3・AAC など）のファイルが含まれています。\n\n" +
        "これらの形式の音量調整は再エンコードを伴うため、音質がわずかに劣化する可能性があります。\n" +
        "上書きの場合、この操作は元に戻せません（バックアップ作成時を除く）。\n\n続行しますか？"
    static let cancelledNotice = "処理を中止しました。"

    static func clippingMessage(count: Int) -> String {
        "警告: \(count)個のWAV/FLACファイルで音割れ（クリッピング）が発生する可能性があります。\n\n" +
        "これらのファイルの音量をクリッピングしない最大限の音量に自動で調整しますか？\n\n" +
        "「OK」を押すと自動調整して続行します。\n「キャンセル」を押すと処理を中止します。"
    }
    static func finishedNotice(succeeded: Int, failed: Int) -> String {
        failed == 0 ? "適用が完了しました（\(succeeded)件）" : "適用が完了しました（成功 \(succeeded)件、失敗 \(failed)件）"
    }
    static func previewFailed(_ status: String) -> String { "音量を計算できませんでした（\(status)）" }
    static func jobFailed(_ status: String) -> String { "ノーマライズを完了できませんでした（\(status)）" }
    static func removeTitle(isFolder: Bool, count: Int) -> String {
        isFolder ? "フォルダ全体をリストから削除（\(count)件）" : "リストから削除"
    }
    static func appliedNote(gain: Double) -> String { "適用済み (\(NormalizeGain.gainText(gain)))" }
    static func savedNote(path: String) -> String { "保存先: \(path)" }
}

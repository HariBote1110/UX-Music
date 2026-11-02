# Phase 3 の実装単位案

2026-11-03。P3-00 は分析と検証のみ。以下は後続作業の**提案所有範囲**であり、今回これらの package/契約/動作は変更していない。

## 所有と統合の規則

各 unit は記載した新 package 配下（実装・test・testdata）だけを独占する。旧 server/App や低層 package は読取り・再利用対象であり、並列に編集しない。非公開 App receiver を別 package から呼ぶことはできないため、利用可能な scanner/playlist/lyrics/cdrip/mtp/normalize 等の公開低層実装を呼び、必要な処理を service に抽出する。旧 App からの配線変更は P3-16 が行う。API/生成物は P1-01、module 変更は orchestrator が所有する。

LibraryService は大きいため P3-01/02/03/04/05/12 が各部分を実装し、P3-16 の composite adapter が一つの LibraryService を満たす。PlatformService も MTP/CD/platform の composite とする。各 unit の constructor は repository・jobs・clock・外部 provider・隣接 unit の狭い interface を受け取る。具体 package の相互 import を避け、fake で単独の Go テストを実行できるようにする。

`internal/application/{ports,facade,playback}.go`、`server/apiruntime*.go`、`internal/contracttest/phase3_*.go` は P3-16 だけが編集する。既存 `internal/storage/layout.go` の追補は P1-01 と orchestrator に依頼し、各 unit が独自 collection を追加しない。共有 repository の専用 Jobs/Receipts/ChangeLog/Appends を使い、legacy store への二重書込を増やさない。

104 個の既存契約 operation を以下に一意割当てした。残る 39 operation は Phase 1–2 の担当であり再実装しない。GAP の追加 operation は P1-01 の裁定後に所有数を更新する。`phase3Unit` は複数 target がある行の完了責任者を一つ示し、利用する他 unit はここで依存として示す。`done` は既存契約・core/境界による対応済みを示すが、製品 UI への接続完了を意味しない。

新しい package の fixture は operation request/response envelope、Job result/item/progress、event payload、repository の更新を生成型と OpenAPI validator で照合する。P3-16 はその証拠を旧名に対応付け、全 GAP を解消して `UXM_LEDGER_STRICT=1` を有効にする。台帳テスト単体の合格だけで全 fixture の完成を宣言しない。

## P3-01：ライブラリ読取・順序・CollectionResolver

- 操作（13 件）：`getAlbum`、`getArtist`、`getTrack`、`listAlbumTracks`、`listAlbums`、`listArtists`、`listLoudness`、`listTracks`、`getLibraryRoots`、`setLibraryRoots`、`setAlbumTrackOrder`、`getCollectionPreferences`、`setCollectionPreferences`。
- 独占 package：`internal/librarycatalog/**`。
- 包装・置換元：server/library_collections.go、server/native_ui_api.go、server/app_collection_shuffle.go、server/app_library.go、server/app_sync_unified.go。
- 書込：libraryRoots、libraryRootLocators、albums（trackOrder）、collectionPreferences。list/get は書込なし。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：P3-06 の recommendation/playlist resolver を注入。初回は fake で独立試験可能。P3-11 の grant を受け取る。
- 契約前提：追加 operation 不要。LibraryService.TrackInventory と playback.CollectionResolver を提供し、既存 ProjectTrack を再利用。
- 必須 fixture：snapshot/cursor、同名 album/artist、missing locator、5000 ID 上限、全 CollectionRef kind、順序 revision・preference。

## P3-02：scan・import・delete の Job

- 操作（3 件）：`scanLibrary`、`importLocalFiles`、`deleteTracks`。
- 独占 package：`internal/libraryjobs/**`。
- 包装・置換元：server/app_scanner.go、server/app_library.go、internal/scanner、internal/analyzer、internal/store、internal/migration。
- 書込：tracks、albums、artists、fileLocators、fileProvenance、assets、artworkAssociations、artworkDescriptors、trackStatistics。削除時は関連 entity と tombstone を一括 commit。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：P3-01 の ID/分類規則、P3-11 の grant。Job runner は既存 internal/jobs を注入。
- 契約前提：追加 operation 不要。deleteFiles と entity 削除の失敗・部分成功を typed JobItem へ投影。
- 必須 fixture：scan 重複、import 再試行、原本残し/物理削除、job cancellation、entity/change log/receipt の atomicity。

## P3-03：metadata・tags・artwork

- 操作（4 件）：`getTrackMetadata`、`updateTrackMetadata`、`reloadTrackTags`、`setAlbumArtwork`。
- 独占 package：`internal/librarymetadata/**`。
- 包装・置換元：server/app_song_metadata.go、server/app_artwork.go、internal/analyzer、internal/scanner。
- 書込：tracks、albums、artists、fileLocators、assets、artworkAssociations、artworkDescriptors。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：P3-01 の ID と revision、P3-02 の import service、P3-11 の artwork grant。
- 契約前提：P1-01：GAP:inspectTrackTagComparison。clear artwork、file tag 比較、書込不能理由、bitrate を保持。
- 必須 fixture：mixed/clear/set、libraryOnly、file tag mismatch、artwork keep/replace/remove、file 書込失敗時の JobItem。

## P3-04：loudness 分析・normalise

- 操作（2 件）：`analyseLoudness`、`normaliseAudio`。
- 独占 package：`internal/loudnessjobs/**`。
- 包装・置換元：server/app_normalize.go、server/app_live_loudness.go、pkg/normalize、internal/analyzer。
- 書込：tracks（loudness）、assets、fileLocators（原本更新後の hash）。Job/JobItem を同一 repository へ保存。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：P3-01 の track/locator、P3-11 の grant と依存検査。再生 gain 計算は既存 internal/playback を利用。
- 契約前提：P1-01：GAP:getPlaybackGainDiagnostics。必要なら再生の diagnostic port を追加し、UI に gain 決定を戻さない。
- 必須 fixture：各 metric、backup/output mode、cancel、partial failure、適用中 gain と計測 unavailable、normalisation の再生成。

## P3-05：lyrics

- 操作（4 件）：`getLyrics`、`putLyrics`、`importLyrics`、`exportLyrics`。
- 独占 package：`internal/lyricsservice/**`。
- 包装・置換元：server/app_lyrics.go、server/song_lyrics.go、internal/lyrics。
- 書込：lyrics、assets（export text asset）。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：P3-01 の TrackId、P3-11 の lyrics grant。Job runner を注入。
- 契約前提：追加 operation 不要。translation の format をどう保存するかは P1-01 と確認（LyricsDocument は translation:string のみ）。
- 必須 fixture：plain/lrc/srt/vtt、translation、見つからない曲と歌詞なしの差、import 部分失敗、export。

## P3-06：playlist・recommendation

- 操作（10 件）：`addPlaylistEntries`、`createPlaylist`、`deletePlaylist`、`getPlaylist`、`listPlaylistEntries`、`listPlaylistRecommendations`、`listPlaylists`、`removePlaylistEntry`、`setPlaylistEntryOrder`、`updatePlaylist`。
- 独占 package：`internal/playlistservice/**`。
- 包装・置換元：server/app_playlist.go、internal/playlist、server/app_remote_lyrics_playlists.go。
- 書込：playlists、playlistEntries。推薦は selectionStatistics/trackStatistics を読む。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：P3-01 の Track/Album 読取を interface 注入。P3-01 resolver とは具体型を相互 import しない。
- 契約前提：追加 operation 不要。pathsNotInLibrary は import/grant 又は unavailable item とし、未登録曲を黙って捨てない。
- 必須 fixture：playlist 永続 ID、rename/delete/order、重複曲、album 追加、recommendation、失効 event と page。

## P3-07：pairing・TLS・credential

- 操作（10 件）：`createPairingInvitation`、`startPairingSession`、`confirmPairingSession`、`redeemPairingInvitation`、`getPairingInvitation`、`getPairingSession`、`listPairingInvitations`、`cancelPairingInvitation`、`rotateCredential`、`revokeDevice`。
- 独占 package：`internal/pairingservice/**`。
- 包装・置換元：server/app_pairing.go、server/app_apierror.go、server/app_sync.go、internal/uxsync/pairing.go、api_redesign_research の TLS spike。
- 書込：pairingInvitations、credentials、devices、localIdentity。TLS key と対向 token は secret port の私有領域。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：既存 repository/jobs/media。P3-17 の Device port を interface で通知し、revoke から MediaLease を失効。
- 契約前提：README §1.1 の簡素化が優先。secret 消費と登録を一括 commit。SPKI/secret store の永続型・保持場所を P1-01 と先に固定。
- 必須 fixture：QR 5 分/code 2 分/5 試行、source IP rate limit、公開 start に code 不在、365 日 rotation、即時 revoke、TLS pin/期限/競合。

## P3-08：Sync runner・owner proposal・policy

- 操作（5 件）：`runSync`、`proposeSyncMutation`、`setSyncPeerAuthorisation`、`getSyncPolicy`、`setSyncPolicy`。
- 独占 package：`internal/syncrunner/**`。
- 包装・置換元：server/app_sync_auto.go、server/app_sync_unified.go、server/app_sync_assets.go、internal/uxsync。
- 書込：settings（sync policy）、devices、replicaProvenance。peer allowlist/relay 設定の collection は P1-01 の配置決定後に追加。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：P3-18 の protocol、P3-07 の認証、P3-17 の discovery、P3-13/P3-15 の媒体転送。fake peer で先行可能。
- 契約前提：PeerAuthorisation/SyncPolicy の永続 collection が internal/storage/layout.go にない。P1-01 に x-internal schema と配置の追補を依頼。
- 必須 fixture：auto/catalogOnly/pull/push、encoding/limit、pauseReason/resumable、owner 拒否と proposal、空き容量、同じ由来の再転送。

## P3-09：MTP session・directory・transfer Job

- 操作（10 件）：`listMtpDevices`、`openMtpSession`、`listMtpStorages`、`listMtpEntries`、`closeMtpSession`、`createMtpDirectory`、`ejectMtpDevice`、`deleteMtpEntry`、`planMtpTransfer`、`transferMtpFiles`。
- 独占 package：`internal/mtpservice/**`。
- 包装・置換元：server/app_mtp.go、pkg/mtp。
- 書込：library entity は直接書かない。JobDefinitions/JobItems と repository Job/receipt。session/device handle はプロセス内。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：P3-11 の grant。download 後の library 取込は P3-02 への明示連携。
- 契約前提：P1-01：GAP:getMtpDeviceInformation。MtpTransferPlan に unmatched library song の理由を typed item で保持。
- 必須 fixture：fake device、storages/entries page、upload/download、hierarchy/duplicate policy、cancel/disconnect、untransferred songs、eject。

## P3-10：CD metadata・rip Job

- 操作（5 件）：`listDiscs`、`searchDiscMetadata`、`selectDiscMetadata`、`ripDisc`、`ejectDisc`。
- 独占 package：`internal/discservice/**`。
- 包装・置換元：server/app_cdrip.go、pkg/cdrip。
- 書込：tracks、albums、artists、fileLocators、fileProvenance、assets、artworkAssociations、artworkDescriptors（P3-02 の import service 経由）。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：P3-02 の import、P3-11 の output grant。metadata provider は interface 注入。
- 契約前提：DiscRipResult.failedItemsRef の参照先に track number/title と ApiError を保持。既存 JobItem で足りるか fixture で確定し、不足時は P1-01。
- 必須 fixture：TOC/text/VocaDB、metadata 選択、secure/burst、artworkWarning、完了済み track の保持、cancel/eject。

## P3-11：platform file selection・diagnostics・shutdown

- 操作（6 件）：`selectLocalFiles`、`shutdownLocalInstance`、`getDependencies`、`getDiagnostics`、`getVisualisation`、`getLocalInstanceStatus`。
- 独占 package：`internal/platformservice/**`。
- 包装・置換元：server/app_dialogs.go、server/app_perf.go、server/app_shutdown.go、server/app_park.go、server/app_handoff.go、internal/diagnostics、internal/nativebridge/dialogs.go。
- 書込：uiPreferences（UI-local 移管が必要な値のみ）。grant・dialog・window handle・clock/FFT はプロセス内、業務 entity は書かない。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：既存 nativebridge/localipc。P3-16 が bootstrap と drain を接続。
- 契約前提：P1-01：GAP:getPerformanceDiagnostics。grant の永続性を約束しない。FileFilter の displayName/title は adapter 内部表示。
- 必須 fixture：userInteraction cancel/timeout、headless unavailable、許可外 path 拒否、diagnostic source failure、drain/lock 解放、callback barrier。

## P3-12：YouTube 公式 metadata・登録・embed

- 操作（6 件）：`resolveYouTube`、`registerYouTube`、`importYouTubePlaylist`、`beginEmbedSession`、`endEmbedSession`、`reportEmbedEngine`。
- 独占 package：`internal/officialyoutube/**`。
- 包装・置換元：server/app_youtube.go、server/app_youtube_playlist.go、server/app_embed_native.go、server/app_youtube_embed.go、server/embed_host.go、internal/youtube。
- 書込：tracks、albums、artists、assets/artworkDescriptors（公式 artwork 取得が許可される場合）、playlists/playlistEntries（P3-06 経由）。embed 状態は既存 playback core へ。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：P3-01/P3-02 の登録、P3-06 playlist、P3-14 tap/relay。provider と engine は fake で独立試験。
- 契約前提：P1-01：GAP:resolveYouTubeMetadata、GAP:listYouTubeCaptionTracks、GAP:getYouTubeLoudnessDiagnostics。公式提供経路が無ければ typed unavailable、非公式 fallback 禁止。
- 必須 fixture：resolve/register/playlist skip reason、officialOnly、embed begin/end/report、caption 選択、loudness unavailable、非公式 URL 抽出拒否。

## P3-13：media download・prefetch・eviction

- 操作（5 件）：`downloadTracks`、`evictCache`、`planPrefetch`、`getCache`、`setCachePolicy`。
- 独占 package：`internal/mediadownloads/**`。
- 包装・置換元：server/app_sync_unified.go、server/app_queue_sync.go、server/app_sync_auto.go、server/app_sync_assets.go、internal/media。
- 書込：assets、fileLocators、replicaProvenance、settings（cache）、tracks（必要な availability の元データのみ）。pin/download 状態は P1-01 の配置決定に従う。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：P3-18 の peer inventory、P3-07 credentials、既存 media asset/lease。P3-15 の upload とは interface で共有。
- 契約前提：cache pin/eviction/index の永続 collection が未定。P1-01 に型・配置を依頼。新規依存 module は要求しない。
- 必須 fixture：download-first、hash 検証、途中中断、空き容量、lease 使用中 asset の eviction、pin、Go が選ぶ prefetch 順序。

## P3-14：relay source・AAC frame 配信

- 操作（4 件）：`createRelay`、`readRelay`、`listRelays`、`stopRelay`。
- 独占 package：`internal/relayservice/**`。
- 包装・置換元：server/app_remote_relay.go、server/app_remote_stream.go、server/app_audio.go、server/app_embed_native.go、pkg/audio。
- 書込：永続 collection なし。Relay registry/ring/tap はプロセス内、既存 session は playback service のみが更新。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：既存 PlaybackService と P3-12 official embed adapter（interface 注入）。GUI tap 実接続は Phase 4/5。
- 契約前提：公開操作は既存。relay.receiver_lagged は EventPayload の kind にないので新 event が必要なら P1-01。初版で黙って別 kind を使用しない。
- 必須 fixture：完全 ADTS frame、Range 拒否、slow subscriber 切断、generation、last subscriber grace、headless、source/session close。

## P3-15：upload lifecycle・asset commit

- 操作（4 件）：`createUpload`、`writeUpload`、`commitUpload`、`cancelUpload`。
- 独占 package：`internal/uploadservice/**`。
- 包装・置換元：server/app_sync_assets.go（旧 multipart import）、internal/media。
- 書込：assets。未完 upload の私有記録の型・collection は P1-01 決定待ち。entity import は P3-02/P3-18 が担当。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：既存 media asset service、repository。P3-18/P3-13 は本 unit の完成 interface を利用。
- 契約前提：Upload の durable offset/hash/expiry と collection が layout.go にない。P1-01 に x-internal 記録を依頼。
- 必須 fixture：offset/length/hash、resume、cancel、commit 再試行、未完成 asset が library に出ないこと、容量不足。

## P3-16：application 合成・fixture 統合・移行確認

- 操作（1 件）：`importLegacyDevicePreferences`。
- 独占 package：`internal/phase3adapters/**`。
- 包装・置換元：server/apiruntime*.go、internal/application/{ports,facade,playback}.go、internal/migration、internal/contracttest、internal/nativebridge、internal/wailsapi。
- 書込：devicePlaybackDefaults、migrations、migrationIdMappings、unresolvedHistory/legacy base など（既存 internal/migration 経由）。新しい並列 store を作らない。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：全 service unit の interface。adapter の骨格は先行作成可、最終統合は全 unit 完了後。
- 契約前提：全 GAP の解決と API 生成物は P1-01 が所有。contract 143 操作と依頼文 148 操作の差異も P1-01 が裁定。
- 必須 fixture：全 ledger 行の型付き fixture/削除証拠、全 transport parity、local 非公開、旧データ再変換、strict ledger、callback と store atomicity。

## P3-17：device discovery・管理・network・sidecar

- 操作（7 件）：`discoverDevices`、`pairPeer`、`listDevices`、`updateDevice`、`getNetworkStatus`、`getSidecarAssignment`、`setSidecarAssignment`。
- 独占 package：`internal/deviceservice/**`。
- 包装・置換元：server/app_sync.go、server/app_sidecar.go、server/app_remote.go、server/app_identity.go、internal/uxsync/mdns.go。
- 書込：devices、localIdentity、settings（sidecar が Settings 所有である場合のみ）。sidecar 永続 collection は P1-01 が配置を決定。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：P3-07 pairing/TLS/credential、既存 getIdentity。P3-08 に paired DeviceId を供給。
- 契約前提：sidecar assignment、peer reachability/address/pin の private record の配置が layout.go にない。P1-01 に依頼。
- 必須 fixture：discovery Job、paired identity 検証、local/devices.manage、任意 baseURL 拒否、default grant、network hop、sidecar 未接続。

## P3-18：Sync snapshot・delta・import・ack protocol

- 操作（5 件）：`createSyncSnapshot`、`readSyncSnapshot`、`listSyncChanges`、`importSyncChanges`、`ackSyncChanges`。
- 独占 package：`internal/syncprotocol/**`。
- 包装・置換元：server/app_sync.go、server/app_sync_assets.go、internal/uxsync、internal/migration/history.go。
- 書込：tracks、albums、artists、playlists、playlistEntries、observations、trackStatistics、replicaProvenance、remoteArtworkAvailability。change log/receipt は Repository.Commit の専用欄。snapshot/checkpoint/ack 記録は P1-01 決定待ち。全 unit 共通で Job 操作は `jobDefinitions`/`jobItems` と repository の Jobs/Receipts、entity 更新は ChangeLog を同一 commit に含める。
- 依存：P3-07 の peer identity。媒体受領は P3-15。原子 entity commit は repository を直接使用し、runner へ依存しない。
- 契約前提：owner/origin/relay の署名なし検査。snapshot checkpoint と連続 ack の永続型・collection は P1-01 に追補依頼。
- 必須 fixture：固定 checkpoint、page/cursor、owner 拒否、relay peer 検査、欠番/重複/異内容、tombstone、履歴二重計上防止、crash atomicity。

## 推奨着手順とホスト確認

P1-01 の GAP/保存配置の追補を先行させ、P3-16 の adapter 骨格と P3-01/P3-07/P3-11/P3-15 の interface を固定する。次に P3-02/03/04/05/06/09/10/12/14/17/18 を fake で実装し、最後に P3-08/P3-13 と実サービスを統合する。P3-01 と P3-06 の相互依存は interface injection で解消し、一方の実装完了を待って作業を止めない。

ホストで確認するのは OS file dialog/ACL、TLS pin と rotation、MTP 接続・取り外し、CD secure/burst と排出、official embed/tap と relay の実音、GUI/headless drain、Mac/iPhone/Watch/TV/Wails の DTO compile/受信である。Go の fake で transport と domain を確認した後、Phase 4/5 の製品接続・実機検証へ渡す。

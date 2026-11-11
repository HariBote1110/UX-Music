# API 契約確定事項

2026-11-02。設計判断書。実装・生成器・実機試験の成功報告ではない。[README.md](README.md) §1–3 を最上位とし、[astra-proposal.md](astra-proposal.md) を本書で改訂する。[sol-review.md](sol-review.md) §1.2、§1.3、§1.4、§4.2 の各項目に処置を与える。今回の変更対象は本書だけである。

既存のローカル TrackId と `dev_` DeviceId は保持する。Album・Artist・Playlist・QueueEntry の永続 ID を追加し、全 ID の再発行はしない。LAN は TLS 必須、QR の SPKI pin を secret 送信前に検証する。companion の既定 grant は `library.read`, `library.write`, `media.read`, `playback.read`, `playback.control`, `history.append`, `receiver.report`（自端末 engine 限定）の全部。`local` と `devices.manage` は端末へ絶対に付与しない。Sync peer の `sync.read` / `sync.write` はホストによる明示追加とする。

## 1. イベント台帳

以下の `topic / kind` は別々の envelope field である。`EventEnvelope{eventId,cursor,topic,kind,lane,resourceId,revision,occurredAt,causationId?,payload}` の payload は名前付き型と discriminator で閉じる。`revision` は該当 resource の Revision、cursor は opaque。`invalidation` は再取得通知、`progress` は欠落を許す途中経過、`directive` は対象 engine の実行指示。削除・内部化は公開 lane を持たない。終端 Job は途中経過ではなく invalidation とする。配送・権限は §3 C03、payload の共通 field は表の後で固定する。

|番号|旧名|処置：topic / kind、payload 型、lane 又は移設先|現行根拠|
|---|---|---|---|
|E01|`album-order-saved`|`library / albumChanged`、`AlbumChanged`、invalidation。順序 revision を再取得|`server/app_library.go:123`|
|E02|`app-visibility-changed`|内部化：platform window adapter の `VisibilityChanged`。park/復帰は同一プロセス内|`server/app_media.go:47`|
|E03|`artwork-changed`|`library / albumChanged`、`AlbumChanged`、invalidation。新 ArtworkId と revision|`server/app_artwork.go:92`|
|E04|`audio-default-device-changed`|`outputs / changed`、`OutputsChanged`、invalidation。defaultOutputId を含む|`server/app_audio.go:480`|
|E05|`audio-devices-changed`|`outputs / changed`、`OutputsChanged`、invalidation。Go が選んだ fallback を反映|`server/app_audio.go:458`|
|E06|`audio-playback-finished`|内部化：audio adapter → `EngineReport.ended` → Go transition。UI から next を呼ばない|`server/app_queue.go:533`|
|E07|`cd-rip-complete`|`library / changed`、`LibraryChanged`、invalidation。Job result と同じ commitId|`server/app_cdrip.go:167`|
|E08|`cd-rip-finished`|`jobs / completed`、`JobCompleted`（`DiscRipResult` 参照）、invalidation|`server/app_cdrip.go:181`|
|E09|`embed-command`|`engine / directive`、`PlaybackDirective`（officialEmbed action）、directive|`server/app_embed_native.go:111`|
|E10|`lan-server-status`|`local.network / changed`、`NetworkChanged`、invalidation。local principal のみ|`server/app.go:148`|
|E11|`load-library`|削除：初期読込は `listTracks` と snapshotCursor。二重の全件 payload を廃止|`server/app_playlist.go:30`|
|E12|`loudness-analysis-result`|`jobs / itemChanged`、`JobItemChanged`（`LoudnessAnalysisItemResult`）、invalidation。旧 success/error event は廃止|`server/app_normalize.go:488`|
|E13|`lyrics-added-notification`|新操作 `importLyrics` の `Job` → `LyricsImportResult{importedCount,failedCount}`。toast は UI が生成|`server/app_lyrics.go:21`|
|E14|`mtp-device-connected`|`local.mtp / changed`、`MtpChanged`、invalidation。session/storages 再取得|`server/app_mtp.go:490`|
|E15|`mtp-device-disconnected`|`local.mtp / changed`、`MtpChanged`、invalidation。関連 Job は同じ causationId で failed|`server/app_mtp.go:496`|
|E16|`mtp-download-preprocess`|`jobs / progress`、`MtpTransferProgress{direction:download,stage:preparing}`、progress|`server/app_mtp.go:78`|
|E17|`mtp-download-progress`|`jobs / progress`、`MtpTransferProgress{direction:download,stage:transferring}`、progress|`server/app_mtp.go:80`|
|E18|`mtp-upload-preprocess`|`jobs / progress`、`MtpTransferProgress{direction:upload,stage:preparing}`、progress|`server/app_mtp.go:63`|
|E19|`mtp-upload-progress`|`jobs / progress`、`MtpTransferProgress{direction:upload,stage:transferring}`、progress|`server/app_mtp.go:65`|
|E20|`native-tray-quit`|内部化：platform tray → local `shutdownLocalInstance` → drain 後に platform 終了|`server/app_native_adapter.go:29`|
|E21|`native-tray-show`|内部化：platform tray → window adapter の `showWindow`。業務 API にしない|`server/app_native_adapter.go:24`|
|E22|`normalize-job-finished`|`jobs / completed`、`JobCompleted`（`NormalisationResult`）、invalidation。受理前拒否は FailureResponse|`server/app_normalize.go:157`|
|E23|`normalize-worker-result`|`jobs / itemChanged`、`JobItemChanged`（`NormalisationItemResult` 又は `LoudnessAnalysisItemResult`）、invalidation|`server/app_normalize.go:182`|
|E24|`os-media-command`|内部化：OS/tray adapter → Go `commandPlayback`。UI 宛の命令は削除|`server/app_media.go:80`|
|E25|`play-counts-updated`|`library / statisticsChanged`、`StatisticsChanged`、invalidation。初期値は Track.statistics|`server/app_playlist.go:79`|
|E26|`playlists-updated`|`library / playlistChanged`、`PlaylistChanged{deleted}`、invalidation。初期 emit を削除|`server/app_playlist.go:228`|
|E27|`queue-advanced`|`playback / transitioned`、`PlaybackTransitioned`、invalidation。履歴計上は Go 内部で一回|`server/app_queue.go:197`|
|E28|`queue-play-embed`|`engine / directive`、`PlaybackDirective`（prepare/play officialEmbed）、directive|`server/app_queue.go:313`|
|E29|`queue-state-changed`|`queue / changed`、`QueueChanged`、invalidation。全曲を送らず queueRevision と pageRef|`server/app_queue.go:177`|
|E30|`remote-command`|削除：`commandPlayback` が常に Go で裁定。inactive 時の UI 委譲を廃止|`server/app_remote.go:604`|
|E31|`remote-embed-command`|`engine / directive`、`PlaybackDirective`、directive|`server/app_remote.go:566`|
|E32|`remote-play-song`|削除：`replaceQueue` と `commandPlayback` の typed command に移設。文字列 intent は廃止|`server/app_remote.go:639`|
|E33|`rip-progress`|`jobs / progress`、`DiscRipProgress`、progress|`server/app_cdrip.go:103`|
|E34|`scan-complete`|`jobs / completed`、`JobCompleted`（`ScanResult`）、invalidation。同じ commitId で library / changed|`server/app_scanner.go:26`|
|E35|`settings-loaded`|初期 emit は削除し `getSettings`。変更時は `local.settings / changed`、`SettingsChanged`、invalidation|`server/app_scanner.go:104`|
|E36|`show-notification`|削除：`ApiError` / typed Job result / CommandReceipt から UI が通知文を生成|`server/app_cdrip.go:163`|
|E37|`song-metadata-changed`|`library / tracksChanged`、`TracksChanged`、invalidation|`server/app_song_metadata.go:444`|
|E38|`song-metadata-progress`|`jobs / progress`、`MetadataUpdateProgress`、progress|`server/app_song_metadata.go:357`|
|E39|`songs-deleted`|`library / tracksDeleted`、`TracksDeleted`、invalidation。TrackId と tombstone revision|`server/app_library.go:78`|
|E40|`sync-track-download`|`jobs / progress`、`DownloadProgress`、progress。終端は jobs / completed（JobCompleted）、availability / changed（AvailabilityChanged）、双方 invalidation|`server/app_queue_sync.go:78`|
|E41|`ux-sync-auto-result`|`jobs / completed`、`JobCompleted`（`SyncRunResult{pauseReason,resumable}`）、invalidation|`server/app_sync_auto.go:282`|
|E42|`ux-sync-transfer-progress`|`jobs / progress`、`SyncTransferProgress`、progress。peer/transfer/rendition を識別|`server/app_sync_assets.go:994`|
|E43|`youtube-link-processed`|削除：`registerYouTube` の Track 結果と library / tracksChanged（TracksChanged、invalidation）に統合|`server/app_youtube.go:169`|
|E44|`youtube-playlist-import-progress`|`jobs / progress`、`YouTubePlaylistImportProgress`、progress。skip 理由は永続 item result|`server/app_youtube_playlist.go:142`|
|E45|`app-info-response`|削除：Go emit のない旧 listener。表示は `getIdentity` / `getDependencies`|`src/renderer/js/core/bridge.ts:287`|
|E46|`force-reload-playlist`|削除：旧 listener を除去し library / playlistChanged で失効|`src/renderer/js/core/bridge.ts:293`|
|E47|`navigate-back`|内部化：renderer navigation store の画面遷移|`src/renderer/js/core/bridge.ts:297`|
|E48|`request-mtp-transfer`|内部化：renderer modal → `planMtpTransfer` / `transferMtpFiles`|`src/renderer/js/core/ipc.ts:123`|
|E49|`request-new-playlist-with-songs`|内部化：renderer modal の初期選択 → `createPlaylist` / `addPlaylistEntries`|`src/renderer/js/core/ipc.ts:80`|
|E50|`show-edit-metadata-modal`|内部化：renderer inspector → `getTrackMetadata`|`src/renderer/js/core/ipc.ts:92`|

台帳は Go emit E01–E44、renderer-only E45–E50。二つの通知が必要な行も旧名として一件と数える。

`LibraryChanged{libraryRevision,commitId}`、`AlbumChanged{albumId,albumRevision,artworkId?}`、`TracksChanged/TracksDeleted/StatisticsChanged{libraryRevision,trackIds?,selectionRef?,commitId}`、`PlaylistChanged{playlistId,playlistRevision,deleted}`、`OutputsChanged{outputsRevision,defaultOutputId?,selectedOutputId?}`、`QueueChanged{sessionId,queueRevision,totalEntries,pageRef}`、`PlaybackTransitioned{sessionId,previousEntryId?,entryId?,reason,authorityEpoch}`、`AvailabilityChanged{trackId,availabilityRevision,jobId?}` を定義する。ID 列挙が200件を超える通知は selectionRef を使うか library 全体を失効させ、イベントを巨大化しない。

`JobCompleted{jobId,jobRevision,status,resultKind,commitId?}` と `JobItemChanged{jobId,itemId,resultKind}` は結果への参照であり、結果本文は Job/JobItemPage に保存する。各 progress 型は `jobId,stage,itemsDone,itemsTotal?,bytesDone?,bytesTotal?` を共有し、MTP は direction、Sync は peerId/transferId/renditionId、rip は trackNumber/sectorsDone/sectorsTotal、metadata/YouTube は currentItemId を追加する。`NetworkChanged{networkRevision}`、`MtpChanged{mtpRevision,sessionId?,connected,affectedJobIds}`、`SettingsChanged{settingsRevision,sections}` は local 専用で、path/secret を含めない。

## 2. 保存項目台帳

`Go` は repository 所有（public DTO に投影できるものも含む）、`secret` は非公開 credential store、`Settings` は型付き local 設定、`廃止` は active schema から除去を意味する。元データの読取り専用 backup は全行に適用する。raw migration archive は互換 API でも任意 Settings map でもない。

変換は `MigrationCommit{migrationId,inputDigest,schemaVersion,completedAt,issues}` と entity・ID 対応・履歴・receipt を同一 commit に保存し、再実行では同じ入力を二度加算しない。既存 local TrackId/DeviceId を維持し、曲名・同一 hash による独立 Track の自動統合を禁止する。Album は既存 grouping、Artist は原文、Playlist は旧ファイルの identity、QueueEntry は出現位置ごとに一回だけ ID を発行し、その対応を保存する。曖昧な grouping は統合せず migration issue にする。

|番号|旧 field path|保存先・型|一回移行規則|現行根拠|
|---|---|---|---|---|
|F01|`song.id`|Go `Track.id:TrackId`|既存 ID を保持。空値だけ発行し参照を同一 commit で修復|`server/app_scanner.go:187`|
|F02|`song.path`|Go private `FileLocator.path`|正規化後に存在検査。不存在も locator を保持し unavailable|`internal/scanner/scanner.go:17`|
|F03|`song.title`|Go `Track.title:string`|原文保持。空文字を未知 title と勝手に置換しない|`internal/scanner/scanner.go:18`|
|F04|`song.artist`|Go `Track.artists:ArtistCredit[]`, `TrackMetadata.artistText`|原文を保持し一つの credit にする。区切り文字で自動分割しない|`internal/scanner/scanner.go:19`|
|F05|`song.album`|Go `Album.title`, `Track.albumId`|旧 grouping 対応で Album に結合。名称変更で ID を変えない|`internal/scanner/scanner.go:20`|
|F06|`song.albumartist`|Go `Album.artists`, `TrackMetadata.albumArtistText`|track artist と別の原文/credit として保存|`internal/scanner/scanner.go:21`|
|F07|`song.year`|Go `TrackMetadata.releaseDate:PartialDate?`|1–9999 を `{precision:year,year}`、0/不正は null＋原値を archive。月日を捏造しない|`internal/scanner/scanner.go:22`|
|F08|`song.trackTotal`|Go `TrackMetadata.trackTotal:integer?`|正数保持、0 は null、不正は issue|`internal/scanner/scanner.go:26`|
|F09|`song.discTotal`|Go `TrackMetadata.discTotal:integer?`|正数保持、0 は null、不正は issue|`internal/scanner/scanner.go:27`|
|F10|`song.trackNumber`|Go `TrackMetadata.trackNumber:integer?`|正数保持。custom order と独立、total 超過も archive して要修復表示|`internal/scanner/scanner.go:28`|
|F11|`song.discNumber`|Go `TrackMetadata.discNumber:integer?`|正数保持。disc 順序の基礎とする|`internal/scanner/scanner.go:29`|
|F12|`song.duration`|Go `Track.durationSeconds:number?`|有限非負値を保持。未知/負/非有限は null|`internal/scanner/scanner.go:24`|
|F13|`song.genre`|Go `TrackMetadata.genres:string[]`, `genreText`|空なら []、非空は原文一要素。自動分割しない|`internal/scanner/scanner.go:23`|
|F14|`song.composer`|Go `TrackMetadata.composers:Credit[]`, `composerText`|artist に混ぜず原文一要素を保持|`internal/scanner/scanner.go:25`|
|F15|`song.fileType`|Go `OriginalTechnicalMetadata.format`|既知形式 enum＋unknown、元文字列は formatLabel。rendition format と分離|`internal/scanner/scanner.go:31`|
|F16|`song.fileSize`|Go `OriginalTechnicalMetadata.byteSize:ByteSize?`|非負整数を精度損失なく decimal string。原本値であり転送量ではない|`internal/scanner/scanner.go:30`|
|F17|`song.sampleRate`|Go `OriginalTechnicalMetadata.sampleRateHz:integer?`|正数保持、0/未知は null。再検査可能|`internal/scanner/scanner.go:32`|
|F18|`song.bitDepth`|Go `OriginalTechnicalMetadata.bitDepth:integer?`|PCM 正数保持。非 PCM/未知は null、0 を偽の精度にしない|`internal/scanner/scanner.go:33`|
|F19|`song.artwork`|Go `ArtworkAssociation{artworkId,renditions}`|map は子項目 F42/F43、URL string は private provenance とし画像取得/検証後 asset 化|`internal/scanner/scanner.go:34`|
|F20|`song.artworkId`|Go `Track.artworkId:ArtworkId?`|旧 stem は内容検証で hash に対応。欠損画像は null と issue|`server/app_remote.go:282`|
|F21|`song.hasLocalAudio`|Go `TrackAvailability` 投影|値を移植せず locator/asset 存在・再生能力から再計算|`server/app_remote.go:289`|
|F22|`song.type`|Go `TrackSource.kind:file/youtube`|既知 kind を変換。不明は quarantine し勝手に file にしない|`server/app_youtube.go:225`|
|F23|`song.sourceURL`|Go `TrackSource.youtube.canonicalUrl` / private `FileProvenance.sourceUrl`|YouTube は videoId 検証・正規化、通常 file の由来 URL は private 保存|`server/app_youtube.go:226`|
|F24|`song.hasVideo`|Go `TrackSource.youtube.presentationHint:video/audioOnly`|true→video、false→audioOnly、未設定→video。再生経路・download 許可ではない|`server/app_youtube.go:227`|
|F25|`song.hubUrl`|廃止|非公式 provider 接続先を active DTO から除去。Track/通常音源は残す|`server/app_youtube.go:228`|
|F26|`song.customOrder`|Go `Album.trackOrder:TrackId[]`|旧数値で安定ソートし同値は旧順、欠損は disc/track/旧順。ID 対応保存|`server/app_library.go:87`|
|F27|`song.syncAvailability`|Go `TrackAvailability` 投影|旧 local/remote を信頼せず locator/replica inventory から再計算|`server/app_sync_unified.go:447`|
|F28|`song.syncSourceDeviceId`|Go private `ReplicaProvenance.originDeviceId`|元 DeviceId 保持。owner と origin は同一と推定せず出自記録を照合|`server/app_sync_unified.go:448`|
|F29|`song.syncSourcePeerName`|Go `Device.displayName`, private `ReplicaProvenance.lastKnownDisplayName`|既知 peer 名優先。削除 peer は保存済み表示名＋unavailable、identity に使わない|`server/app_sync_unified.go:449`|
|F30|`song.syncSourceTrackId`|Go `ReplicaProvenance.originTrackId`, canonical `Track.id`|明示的由来が証明できる replica だけ結合。独立登録は保持|`server/app_sync_unified.go:450`|
|F31|`song.syncArtwork`|Go `ArtworkDescriptor` 投影|F54–F57 に分解し endpoint を保存 API に流さない|`server/app_sync_assets.go:143`|
|F32|`song.syncPlayCount`|Go `TrackStatistics` 投影＋private origin base|F58/F59 の規則。local count と単純加算しない|`server/app_sync_assets.go:1493`|
|F33|`settings.cdRipMode`|Settings `import.cdRipMode:secure/burst`|paranoia→secure、burst→burst。不明は secure＋issue|`server/app_cdrip.go:77`|
|F34|`settings.isShuffled`|Settings `playback.defaultShuffle:boolean`|bool を移し、session の現在値とは分離。無効値は false＋issue|`server/app_queue.go:50`|
|F35|`settings.youtubeDownloadQuality`|廃止|公式再生のみのため品質設定を移さない。原値は backup のみ|`server/app_youtube.go:125`|
|F36|`settings.deviceAuthTokens`|secret `deviceAuthTokens[DeviceId]:CredentialRecord`|旧平文 credential は cutover で失効、DeviceId/表示名保持、pin 付き再ペア。新規 record は hash/365日期限/世代/scopes|`server/app_apierror.go:183`|
|F37|`settings.syncDeviceId`|Go private `LocalIdentity.deviceId`|既存 dev_ 値保持、欠損のみ生成。TLS key の更新で DeviceId を変えない|`server/app_sync.go:25`|
|F38|`analysed.score`|Go private `SelectionStatistic.score`|数値を legacy algorithmVersion とともに保持、loudness と混同しない|`server/app_playlist.go:175`|
|F39|`analysed.lastSkipped`|Go private `SelectionStatistic.lastSkippedAt`|元時刻を保持し UTC 化。解釈不能は raw archive、時刻の捏造なし|`server/app_playlist.go:217`|
|F40|`playcounts.count`|Go `LegacyCountBase` と `Track.statistics.playCount:Sequence`|累積値 minus 計上済み observation 数を base とする。詳細は下記|`internal/uxsync/events.go:25`|
|F41|`playcounts.history`|Go `LegacyHistoryEntry[]`＋`PlayHistoryPage`|全保存時刻を保持、解決済み event と一致確認できる分だけ表示重複除外|`internal/uxsync/events.go:27`|
|F42|`song.artwork.full`|Go original `ArtworkRendition`|ファイル内容 hash 検証して元 asset を登録。消失時は欠損記録|`server/app_sync_assets.go:1395`|
|F43|`song.artwork.thumbnail`|Go thumbnail `ArtworkRendition`|親 ArtworkId と関連付け、親不明なら独立画像として保持し再生成可|`server/app_sync_assets.go:1395`|
|F44|`PlayEvent.eventId`|Go `PlayObservation.observationId`|既存 ID 保持、同 ID 異内容は quarantine。空 ID は migration source offset 由来の固定 ID|`internal/uxsync/events.go:13`|
|F45|`PlayEvent.trackId`|Go `PlayObservation.trackId`|既存 ID 対応を優先、解けなければ unresolved history に保持|`internal/uxsync/events.go:14`|
|F46|`PlayEvent.matchKey`|Go private `LegacyHistoryReference.matchKey`|ID→明示 replica 対応→一意 matchKey の順で一回解決。複数候補は結合しない|`internal/uxsync/events.go:15`|
|F47|`PlayEvent.deviceId`|Go `PlayObservation.originDeviceId`|由来を保存、受信 peer と区別。既存値の移行は新規署名の証明と扱わない|`internal/uxsync/events.go:16`|
|F48|`PlayEvent.playbackSessionId`|Go `PlayObservation.playbackSessionId?`|既存参照保持、存在しない session は legacyReference として許す|`internal/uxsync/events.go:17`|
|F49|`PlayEvent.deviceSequence`|Go `PlayObservation.deviceSequence:Sequence`|整数を decimal string、origin ごとに dedup。重複異内容は issue|`internal/uxsync/events.go:18`|
|F50|`PlayEvent.playedAt`|Go `PlayObservation.occurredAt:date-time`|UTC RFC3339、元精度維持。無効時刻は unresolved、移行時刻で埋めない|`internal/uxsync/events.go:19`|
|F51|`PlayEvent.countedAt`|Go `ObservationReceipt.appliedAt`, `legacyCountedAt?`|非零値を legacyCountedAt に保持。appliedAt は移行 commit 時刻、実再生日時と分離|`internal/uxsync/events.go:20`|
|F52|`PlayEvent.durationPlayedMs`|Go `PlayObservation.elapsedMilliseconds:integer`|0以上かつ安全整数内で保存、範囲外は quarantine。秒への丸め禁止|`internal/uxsync/events.go:21`|
|F53|`PlayEvent.completed`|Go `PlayObservation.finishReason:ended/unknown`|true→ended、false→unknown。false を userSkip と推定しない|`internal/uxsync/events.go:22`|
|F54|`song.syncArtwork.available`|Go `ArtworkAvailability`|remote の advertised 状態を保持、検証前は remoteUnverified|`server/app_sync_assets.go:1372`|
|F55|`song.syncArtwork.endpoint`|廃止|旧 path は捨てて新 asset/rendition 解決を要求。任意 URL を追跡しない|`server/app_sync_assets.go:1373`|
|F56|`song.syncArtwork.full`|Go original `ArtworkRendition` ref|source peer＋原名の private 対応を保存、取得時に hash 検証|`server/app_sync_assets.go:1395`|
|F57|`song.syncArtwork.thumbnail`|Go thumbnail `ArtworkRendition` ref|full と別 rendition、取得時 hash 検証し親に関連付け|`server/app_sync_assets.go:1395`|
|F58|`song.syncPlayCount.count`|Go private `LegacyOriginCountBase`＋統計投影|同じ由来の再転送を加算しない。由来不明の重複累積値は remote display snapshot として隔離|`server/app_sync_assets.go:1501`|
|F59|`song.syncPlayCount.history`|Go `LegacyOriginHistoryEntry[]`|origin＋原値＋発生順を保持。eventId が無いだけで別 peer 分を同一履歴と断定しない|`server/app_sync_assets.go:1496`|

### 2.1 累積回数・履歴の変換を固定する

現行にも累積値から event 分を引く処理がある（`server/app_sync_auto.go:586`、`:601`、`:607`）。新移行では、legacy の `completed == true || durationPlayedMs >= 30000` を凍結した migration policy（`server/app_sync_auto.go:649`）で、重複除去し Track に一意解決できた計上済み event 数を `E`、旧累積値を `C` とし、`LegacyCountBase.count=max(0,C-E)` とする。`C<E` は隠さず `MigrationIssue{kind:countUnderflow,legacyCount,countedObservationCount}` を保存する。新投影は base＋計上済み observation 数であり、base を架空の completed observation に置き換えない。既に有効な `playcounts-base-migration` がある入力では、保存 base と event から一度だけ再構築し、現在の総数から base をもう一度引かない。

同じ由来の `syncPlayCount` が local 投影のコピーなら別 base を作らない。由来不明では local 累積を優先して remote 累積を隔離保存し、勝手な加算・最大値選択はしない。`UnresolvedHistoryRecord{sourceStore,sourceOffset,rawTrackId,matchKey,rawEvent,reason}` と未対応の日時一覧を保持する。後の解決では base へ既に含まれるかの証拠を必要とし、対応する base→observation の移替えを同一 commit で行う。証拠不十分なら表示履歴に追加しても回数を増やさない。履歴には `countContribution:counted/baseCovered/notCounted/unresolved` を持たせる。履歴全体を新たに間引かず、表示は page 化する。重複除去できない同時刻の複数再生を潰さない。

### 2.2 metadata と設定 patch

`TrackMetadata{artistText,albumArtistText,genreText,composerText,releaseDate?,trackNumber?,trackTotal?,discNumber?,discTotal?,genres,composers,originalTechnicalMetadata}`。`PartialDate` は precision と year/month?/day? を持つ。原文欄の変更だけで既存 credit を曖昧に分割しない。明示 credit 編集時は原文も Go の決めた表記で更新し、タグ書戻しは Job result の `libraryOnly` と item error を返す。LAN inspector は原本 format/byteSize を表示できるが path は返さない。

全 patch は「省略＝維持、clear＝消去、set＝値設定」の意味を固定する。Go/TS spike と Swift fixture が optional＋nullable の三状態を lossless に往復できれば nullable field を使う。一言語でも省略と null が潰れるなら `field?: SetField{action:set,value} | ClearField{action:clear}` の named oneOf にする。required な設定の clear は Go の schema default へ戻す、消去可能 metadata は null/空 credit へ戻す。任意 map / untyped JSON に逃がさない。採択は初回 schema 凍結前、意味はどちらでも同じ。

## 3. 意味の不足に対する契約決定

C01–C13 は sol-review §4.2 の掲載順と一対一である。A01–A06 は同 §1.4 と一対一。以下のテスト名は実装時に追加する受入テストであり、今回は未実行である。全 JSON error は `FailureResponse{requestId,error:ApiError}`。code と HTTP status は原案 §7.1 を維持し、新しい状態差は named `details` で表す。未知 operation/variant を別機能として推定実行しない。

### C01（P0）TV receiver の権威と転送

`PlaybackSession{sessionId,revision,state,authorityDeviceId,targetDeviceId,engineInstanceId?,authorityEpoch,bootEpoch,queueRevision,executionMode,directiveWatermark,ackedDirectiveWatermark,pendingDirectives,offlineExecution?}` を固定する。authority は常にホスト Go。`authorityEpoch:Sequence` は永続単調増加し、bootEpoch はホスト起動ごとの opaque ID。target は出力先 Device、engineInstanceId は attach ごとの新しい ID であり DeviceId と区別する。

TV がオンラインなら `commandPlayback`、queue 操作、target 操作を host Go へ転送する。TV は next、gain、曲選択を裁定しない。現行の TV が player.next 等へ直接 dispatch する箇所（`UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:154`）は汎用 executor 呼出しに置換する。転送結果は同一 CommandReceipt/requestId、切断時に独自の成功を返さない。

別の companion が TV endpoint を操作するときは `createReceiverControlGrant` で host が発行した `ReceiverControlGrant{grantId,controllerDeviceId,targetDeviceId,sessionId,authorityEpoch,credentialGeneration,allowedActions,expiresAt,proof}` を使う。proof は host 署名、TTL 5分。TV の TLS pin は host が署名した Output.receiverTrust から取得する。host の Bearer を TV に渡さない。TV は自身の Bearer と grant と元 commandId/idempotencyKey を host へ転送し、host は controller と TV の双方、現在の scopes/revocation/target を検証する。grant は token scope を増やさない。TV 本体の操作も自身の playback.control を使い同じ Go 操作へ送る。

状態は `online → offlineExecuting → reconciling → online`。通信喪失だけで offline を許可せず、C02 の activated plan が必要。TV 本体入力は plan の allowedActions のみ。別端末からの offline 入力は有効な既存 grant と plan の積集合のみ（grant が切れたら再発行は host 接続が必要）。無 plan・queue 編集・未知 action は 409 `capability_unavailable`（details.reason=`offline_plan_required` / `offline_action_unavailable`）、他人 target/report は 403 `permission_denied`、epoch 不一致は 412 `precondition_failed`。受理済み command の応答喪失時に offline へ同じ command を作り直すことは禁止し、reconcile まで unknown と表示する。

WatchConnectivity等の代理輸送では `ForwardedEngineReportBatch{originDeviceId,relayDeviceId,reportBatch,originSignature}` を許す。hostは受信BearerのrelayDeviceIdと、local `updateDevice` でorigin deviceに登録した `reportRelayDeviceIds`、originのpairing publicKey、対象engine/planを全て検証する。実効report principalは署名したoriginであり、phoneのreceiver.reportをWatchに拡張しない。originのreceiver.report/history.appendの現行scopeを別途検査する。この包装はoffline report/plan ackにだけ使い、relayがオンラインpositionや履歴を生成してはならない。試験に無許可phone・改ざんbatch・origin失効を含める。

受入 `TestTVForwardAuthority`：TV の next を host receipt と照合し、host 不在時の plan-only、scope 縮小、偽 controller、応答喪失、別 target を検証する。

### C02（P0）OfflinePlaybackPlan と reconcile

`OfflinePlaybackPlan{planId,planRevision,sessionId,authorityDeviceId,targetDeviceId,engineProfile,authorityEpoch,executionEpoch,queueRevision,entryCount,manifestHash,manifestPageRef,transitionPageRef,initialState,allowedActions,createdAt,validUntil,signature}`。`planRevision:Revision`、`executionEpoch:Sequence`。plan 自体は immutable。修正は新 revision、再 activation は新 executionEpoch であり再利用しない。`OfflineManifestEntry{entryId,trackId,assetId,renditionId,byteSize,sha256,processing,downloadRequirement}` をページ化する。official YouTube/relay は offline file に変換しないので plan 作成で item unavailable とする。

Go は queue の通常順と固定 shuffle 順、repeat off/all/one ごとの `OfflineTransition{stateId,action,nextStateId,effect}` を生成する。current entry と mode による有限表であり、select は manifest 内 entryId のみを引数に取る組込み効果とする。play/pause/stop、next/previous、shuffle/repeat 切替、plan 内選択を許可し、queue の新規作成・挿入・削除・並替えは不可。shuffle 切替は現在 entry を維持する Go 指定表を適用し、クライアント乱数で並替えない。曲末尾・previous・repeat の判断は表に含める。seek/volume は初回 offline allowedActions には含めず、OS の物理音量だけは OS adapter に任せる。gain/prefetch/再生形式も plan に含める。

plan 状態は `preparing → ready → transferring → verified → active → retiring → retired（又は時計でexpired）`。Go が preparing/ready を確定し、receiver は全ページの manifestHash、全必須 asset の hash、schema version、target/engine profile を検証して `ackOfflinePlaybackPlan` を送る。Go は ack 後に `activateOfflinePlaybackPlan` の directive を発行し active を commit。receiver は activation をローカルへ原子的に保存してから実行する。asset 不足は `precondition_failed`（`assets_incomplete`）、期限切れ・未知 plan は `capability_unavailable`。有効期間の初期値は30日、credential の expiresAt を超えない。期限後は新しい曲を開始せず stop。ページを取り終える前の部分 plan 実行は禁止。

receiver は遷移を実行する前に `DurableEngineReportBatch{batchId,planId,planRevision,executionEpoch,deviceSequenceStart,deviceSequenceEnd,reports,observations,finalState,batchHash,isFinal}` をローカル journal に保存する。deviceSequence は origin Device 単位で永続単調増加し再インストールで失った場合は新しい Device identity として再ペアする。遷移 intent、実行結果を同じ sequence の phase として保存し、未知の発音結果を成功として捏造しない。batch は最大200 reports/1MiB、連番の区間を切り分ける。時刻は順序判定に使わない。

`reportPlaybackEngine` は `OnlineEngineReportBatch | OfflineReconcileBatch` の discriminator 付き入力とし、後者は `ReconcileResult{reconcileId,phase,reportReceipts,observationReceipts,durableThroughSequence,missingRanges,positionDisposition,authorityEpoch,sessionRevision,directiveWatermark,snapshotRef}` を返す。受信 host の処理順を次に固定する。

1. `collecting`：認可と plan 署名を確認し、batch/履歴の durable receipt を entity と同一 commit で保存。欠番があれば missingRanges。個別履歴の受理は可能だが位置はまだ確定しない。重複 batch は同じ receipt。
2. `finalising`：receiver は executor を停止点で凍結し isFinal を送る。連続した最終 sequence と finalState を検証する。target/epoch が現在と一致し session が閉じられていなければ位置を採用、一致しなければ `positionDisposition:rejectedStaleAuthority`。履歴は現在位置と独立して受理できる。
3. `completed`：Go は authorityEpoch を増やし offline execution を retired にし、選ばれた権威と必要な prepare/play/stop directive を同一 commit で確定する。新 directiveWatermark を返し、receiver が snapshot を適用してから online へ戻る。isFinal 後の新規 offline 遷移は不可。

activationには `startingDeviceSequence` を保存し、当該executionの連続範囲だけをreconcileする。同一Deviceのengine用outbox writerは一つとし、その範囲の全reportを同一journalへ入れる。再送batchは空白を隠すsequence採番をしない。activation前の未送信履歴は独立receiptとして送れ、新executionの欠番には数えない。

`PlayObservation{observationId,originDeviceId,deviceSequence,playbackSessionId,entryId,trackId,planId?,executionEpoch?,occurredAt,elapsedMilliseconds,finishReason}`。history.append がある本人 report、又は C05 の検証済み origin に限る。ended と UI append の二重経路は同じ observationId、または session/executionEpoch/entry occurrence の一意キーで dedup。古い engine の position は採用しなくても、真正な未計上履歴は保存する。receipt/dedup は24時間 command receipt と別の恒久 origin sequence index とし、offline report を24時間後に再加算しない。履歴 scope が取り消された端末は 403、credential revoke は401で受理せず、ローカル outbox を保持する。

受入 `TestOfflineReconcileDurability`：分割 batch の順序逆転・欠番・応答喪失・commit 前後 crash・再送、別 target に移った後の古い position と真正履歴、同じ曲の別 QueueEntry、activation 途中断を検証する。`TestOfflinePlanOnly` は新規 queue/並替え拒否、各 mode の全遷移と plan 期限を fixture で検証する。

### C03（P1）directive lane の配送と回復

`PlaybackDirective{directiveId,sessionId,authorityDeviceId,targetDeviceId,engineInstanceId,authorityEpoch,directiveSequence,action,entryId?,media?,processing?,dependsOnSequence?,supersedesThrough?}`。`directiveSequence:Sequence` は session 内で単調増加。action は prepare/play/pause/stop/seek/setVolume/setProcessing/activateOfflinePlan の named union。一般 UI event の unknown-kind 処理を engine へ流用しない。

Go は directive と session/outbox を atomic commit し、SSE/callback は at-least-once 通知にする。受信 engine は `(sessionId,authorityEpoch,directiveSequence)` を永続化して重複実行を抑える。`EngineReport.directiveAck{directiveId,directiveSequence,outcome:applied/failed/superseded,error?}` を返し、単なる受信では ack しない。ack された連続範囲まで watermark を進める。失敗は retry ループで隠さず Go が新 directive を決める。unknown action は `capability_unavailable` として再生を停止し snapshot を要求する。

sessionの公開snapshotはplayback.readで読めるが、pendingDirectives本文・lease・grantはreceiver.report＋本人engineのprojectionにだけ含める。他のcallerにはwatermarkとpending件数だけを返す。

本人engine向け `getPlaybackSession` は同一 revision の session、ackedDirectiveWatermark、directiveWatermark、pendingDirectives（最大200）、pendingDirectivesPageRef を返す。必要なら `listPlaybackDirectives` を同じ snapshotRevision で page 取得する。snapshot 回復前の SSE directive を先に実行しない。失効した過去 epoch は実行せず、Go が現状態を成立させる新 directive を発行する。任意の next を復元せず、次に鳴らす entry を明示する。

UI invalidation は取りこぼしたら snapshot 再取得、progress は同じ resource の最新へ coalesce 可。directive は黙って捨てない。subscription 上限であふれたら stream/callback を必ず close し、クライアントは切断を resyncRequired と扱う。最終 `resync_required` event の到達を前提にしない。replay の期限切れは410 `cursor_expired`＋snapshotRefs。scope 縮小/revoke では接続を閉じる。topic 権限は library/availability→library.read、queue/playback/outputs→playback.read、engine→receiver.report＋本人 engine、jobs→元操作 scope＋owner、local.*→local。全 read response に snapshotCursor/eventWatermark を付け、snapshot 取得中の変更を watermark 以降から replay する。

受入 `TestDirectiveRecovery`：progress 飽和で directive が消えない、最終通知なしの切断、ack 応答喪失、未知 action、pending 201件、host 再起動時の epoch fencing を確認する。発音の exactly-once は保証せず、重複抑止と安全な停止・再準備を保証する。

### C04（P1）host 承認 pairing、TLS、credential

`PairingInvitation{invitationId,mode:qr/code,state,candidate?,requestedScopes,grantedScopes,issuerDeviceId,expiresAt,verificationPhrase,spkiFingerprint}`。candidate は `DeviceCandidate{deviceId,displayName,publicKey,roles}`、公開される role は配列であって権限ではない。invitation の発行者・candidate・scope・secretHash・承認 revision を同一記録へ束縛する。

状態は local `createPairingInvitation` による `awaitingCandidate`、公開 redeem/start による `awaitingApproval`、local `approvePairingInvitation` による `approved`、正しい secret/code で `redeemed`。local `rejectPairingInvitation` で rejected、時計で expired。承認後に candidate/scopes を差し替えない。既知 candidate を事前に指定した招待では local approve を先行可能だが、QR の表示だけは承認にしない。未承認 redeem は token を返さず `PairingRedemption{status:pendingApproval,pairingSessionId,pollToken,expiresAt}`、承認後の再 redeem は `status:issued,credential`。pollToken は当該結果だけを読み出す短期 secret であり別 operation の認証に使えない。`getPairingSession` で状態を読める。local 一覧と詳細で候補を確認する。

QR は5分、code session は2分。code は local UI/CLI の承認済み invitation にのみ表示し、公開 start 応答に含めない。コード session は invitationId/candidate/publicKey/nonce/SPKI に固定し、公開 start に知らない invitation を作らせない。pin は QR から、code 方式は両画面/CLI で fingerprint と verificationPhrase を照合してから trust を保存する。候補 publicKey は nonce に署名して possession を証明する。

不正 code/secret は invitation あたり5回で失効。public pairing は source IP あたり毎分10回、host 全体毎分60回、同時 candidate は invitation あたり1件。上限は429 `rate_limited`＋Retry-After、不一致401 `unauthenticated`、未承認の confirm は409 `precondition_failed` ではなく409 `resource_busy`（reason=`approval_pending`）、承認 revision 競合は412 `precondition_failed`。承認済み scope は既定の全 companion scope、host は approval/updateDevice で縮小できる。requestedScopes を増やして devices.manage/local/sync を潜り込ませても採用しない。

token は365日、期限30日前から自動 rotate。`CredentialRecord{deviceId,tokenHash,scopes,createdAt,expiresAt,credentialGeneration,revokedAt?}`、key は deviceAuthTokens を維持。`CredentialRotate{replacementToken,expectedGeneration}`：client が新256bit token を先に secret store に保存し、旧 Bearer で送る。server は新 hash/期限/世代を commit 後に返す。応答喪失は新 token で `getCapabilities` を試して確認し、失敗したときだけ同一 rotation を旧 token で再送する。旧 token の猶予期間は設けない。PC revoke は hash無効化・generation更新と active SSE/relay/media の終了を行い、以後401。scope 縮小も permissionGeneration を更新して active stream/lease/grant を失効させ、次回Bearer認証で保存済みの縮小scopeを即時適用する。token期限は延ばさず、自動rotationも縮小後scopeを継承する。未失効 token の単なる期限延長で scope を復元しない。

PairingRedeem/PairingConfirmにも `replacementToken` を必須とし、clientが先に生成・secret storeへ保存する。serverはtokenHashだけを保存し、発行結果はcredentialのmetadataを返す（clientは自分が保存したtokenを採用）。再送は同じcandidate/nonce/replacementTokenHashに束縛し、承認済み発行receiptを返す。secret消費・device登録・hash・receiptは一commit。応答喪失後もclientは新tokenで認証確認でき、使用済みsecretで別tokenを発行しない。

TLS は必須、自己署名 SPKI を QR に含め、同じ key の証明書更新は pin 維持。予告なし key 変更は再ペア、mDNS の値だけで pin を更新しない。TV の receiver TLS key/publicKey は host approval 時に結合して host が trust descriptor を署名する。local 管理は OS user ACL の IPC で、CLI は同じバイナリの `--pairing-create`, `--pairing-list`, `--pairing-approve`, `--pairing-reject` に対応させる。

受入 `TestPairingApprovalBinding`：未承認・candidate置換・code公開なし・5回上限・期限・二重redeem・保存失敗・headless approve を確認。`TestCredentialRotationAndRevocation`：更新応答喪失と全 open stream の失効を確認。現行 start が code を返す根拠は `server/app_pairing.go:126`、confirm の発行は同 `:170`。

### C05（P1）Sync owner / origin / relay peer と ack

`SyncEntity{entityId,entityType,ownerDeviceId,ownerRevision,deleted,payload}`。`SyncChange{changeId,originDeviceId,originSequence,ownerDeviceId,ownerRevision,kind,entityId,payloadHash,payload,provenance}`。`Provenance{signerDeviceId,keyId,signature}` は canonical payloadHash と ID/owner/revision/sequence に署名する。publicKey は C04 の pin 付き pairing で登録し、本文の key を信頼しない。署名方式は Ed25519、署名対象は決まった順序の length-prefixed UTF-8 field＋SHA-256 canonical payload とし、JSON property 順序に依存しない。鍵更新は既存信頼鍵の証明か再ペア。TLS 認証だけで他 origin を名乗れない。

認可は三段階。受信 peer は sync.write と host 管理の `PeerAuthorisation{peerDeviceId,allowedOwnerIds,allowedOriginIds,mayRelay}` を要する。entity upsert/tombstone は owner の署名と連続 ownerRevision を要する（origin は owner）。history は origin 署名＋origin に付与済み history.append 又は明示 Sync history 権限を検証し、track owner になる必要はない。中継 peer は mayRelay と両 allowlist、変更されていない元署名を要する。本人 token だけで所有者・origin・中継権限を同時に満たしたことにしない。旧未署名履歴は移行入力としてのみ受け入れ、他 peer から送られた unsigned legacy 記録を新しい origin の証明にしない。

owner が local でない変更は `SyncMutationProposal{ownerDeviceId,entityId,expectedOwnerRevision,mutation}` → Job。`queued/waitingForOwner → running → succeeded/conflicted/failed/cancelled` を Job へ投影し、conflicted は Job.failed＋revision_conflict。owner が同じ scope/subject の委任を承認した mutation だけ commit し、結果を owner 署名 change で返す。caller は getJob/cancelJob で待機を照会/取消。owner 適用と取消が競合した場合、既適用は succeeded＋cancelOutcome=tooLate、取消が勝てば tombstone intent を保存し owner が後から実行しない。

`SyncSnapshot{snapshotId,checkpoint,ownerWatermarks,expiresAt}` は immutable view を15分固定、page cursor は snapshot に結合。`SyncImportResult{items:[{changeId,originSequence,status:applied/duplicate/rejected/deferred,error?}],ack}`。`SyncAck{streamId,originDeviceId,receivedThrough,appliedThrough,rejectedRanges,missingRanges,checkpoint}` の receivedThrough は「適用又は恒久拒否を durable に記録した連続範囲」、appliedThrough は「適用だけが連続する範囲」。deferred は ack を進めない。rejected は理由を保存し、sender は outbox から除いても failure archive を残す。最大 sequence を ack とみなさない。`ackSyncChanges` は caller が実際に durable 保存した範囲を sender が配布した範囲と照合し、未配布の ack は invalid_request。署名が不正で sequence 自体を信用できない batch は permission_denied、receipt を作らず watermark を動かさない。

tombstone は ownerRevision を進め、古い upsert の復活を禁止。削除後も最終 owner revision の graveyard は保持する。ログは認可済み全 replica の durable ack 後に compaction 可。長期不在 replica を除外するのは local 管理で行い、復帰時は cursor_expired→snapshot。entity、change log、dedup、ack/rejection、Job 結果は同一 repository commit。容量不足なら507、receipt も進めない。現行の履歴保存→回数更新→最大 sequence ack（`server/app_sync.go:515`、`:520`、`:530`）をこの単位へ置換する。

受入 `TestSyncThreePartyAuthorisation`：非 owner削除、origin偽造、無許可relay、scope縮小、正当relay。`TestSyncDurableAck`：1/3到着で2の欠番、拒否2、commit前後crash、重複、snapshot中の更新、tombstone後の旧upsert、owner不在取消を確認する。

### C06（P1）保存20欠落と移行

§2 の F01–F59 を schema/migration fixture の有限母集合とする。未決20件は F06–F11、F13–F18、F24–F25、F29、F34、F39、F46、F50–F51。`MigrationResult{status,sourceDigest,entityCounts,unresolvedHistoryCount,issues,backupRef}` を local diagnostics から読む。状態は `unstarted → validating → committing → complete`、失敗時は元世代を保持して failed。実行者は local bootstrap のみ。曖昧値は issue と private archive、read失敗は空 library とせず `internal_error`、容量不足は `insufficient_storage`。`TestMigrationAllFields` は59 field と code-only項目、欠損・既移行marker・C<E・重複event・未解決matchKey・再実行の総数/履歴/IDを比較する。

### C07（P1）Cursor と数値型

`Revision/Sequence/ByteSize` は各別 schema、canonical decimal string `^(0|[1-9][0-9]*)$`、上限 uint64。JSON number を受け付けない。日時は RFC3339 UTC、通常件数/index は安全な integer、elapsedMilliseconds は0–2^53−1、seek秒は有限非負 number。`Cursor` は opaque string、数値演算・decode を client に要求しない。

cursor は resource/snapshotRevision/filter/sort/subject/permissionGeneration/pagePosition/expiresAt に server で結合し MAC を検証する。limit は1–200、default100。sort には ID の tie-break を付ける。異なる filter/sort/resource への流用は400 invalid_request、改ざんも同様。期限（通常 page 15分、event replay 24時間又は100000件まで）・旧 permissionGeneration は410 cursor_expired、既に権限が無い resource は先に403。新 cursor を得る resetRef を details に含める。`TestCursorBindingsAndDecimals` は2^53超、先頭0、改ざん、filter変更、scope変更、expiry、同値sortを検証する。

### C08（P1）batch と大きい queue

`CollectionRef{kind:album/playlist/recommendation,id,revision}` は immutable selection を Go が解決する。手動多数選択は `Selection{selectionId,state:open/committed/expired,revision,itemCount,expiresAt,ownerDeviceId}`、`SelectionPageWrite{pageIndex,expectedRevision,items:[TrackSelectionItem{trackId,occurrenceId}],pageHash}` を作る。pageごと200件以下/1MiB以下、pageIndex と hash で冪等、全ページ受領後 `commitSelection{expectedRevision,expectedItemCount,contentHash}`。隙間・同じpageIndex異内容・欠損を412 precondition_failedにする。open は24時間、committed は参照先 queue/Job が materialise するまで保持する。commit 後の変更は禁止。

`QueueReplace{source:CollectionRef|SelectionRef|InlineTrackSelection,startOccurrence?,expectedRevision}` は200件を超す inline を拒否し切り詰めない。Go が source 全体を検証し、一回の queue commit で entry ごとの QueueEntryId を発行。大規模処理も5秒を保証できないため replaceQueue は Job 受理へ改訂し、旧 queue を保ったまま build、成功 commit 時だけ置換する。`QueueBuildResult{sessionId,queueRevision,entryCount,startEntryId}`。失敗は旧 queue維持。

`QueueSnapshot{sessionId,queueRevision,currentEntryId,policy,totalEntries,firstPageRef}` と `QueueEntryPage{queueRevision,items,nextCursor?}` を分け、getQueue は後者＋snapshot metadata を返す。`editQueue` は200操作以内、超える順序置換は SelectionRef を使う。plan manifest/transitions、playlist entries、Job items、sync snapshot もページ化し、単一結果に全項目を内包しない。`setAlbumTrackOrder` / `setPlaylistEntryOrder` も既存 entryId の SelectionRef を受ける。Selection の item は用途 discriminator (`track` / `playlistEntry` / `albumTrack`) で型を分ける。

`Capabilities{operations:[{operationId,available,unavailableReason?}],limits:{maxQueueEntries,maxPageSize:200,maxBatchItems:200,maxJsonBytes:1048576,maxSelectionEntries}}`。初期 maxQueueEntries=100000、maxSelectionEntries=100000。host が減らす場合も実値を必ず広告する。上限超過は413 payload_too_large（details に maximum/actual）、不足 media は typed unavailable、revision変化は412。`TestLargeQueueSelection` は201件・100001件・重複曲・ページ逆順・build取消・同時playlist変更・壊れたpageで未切詰めと原子置換を検証する。

### C09（P1）MediaLease 更新と Range 再開

`MediaResolve{resource:TrackMediaRef|AssetRef,acceptedProfiles,purpose,renewLeaseId?}` と `MediaResolution{state:ready/preparing/unavailable,assetId?,renditionId?,etag?,byteSize?,profile?,seekable?,lease?,jobId?,reason?}`。ready は不変 bytes が完成していること。preparing は Job を参照し、旧 endpoint のような別 format への黙った fallback はしない。

`MediaLease{leaseId,assetId,renditionId,subjectDeviceId,credentialGeneration,expiresAt,url,etag}` は5分。renew は現行 Bearer/media.read と同じ resource/representation を検証して新 lease を発行し、asset/rendition/etag を変えない。old lease は自身の期限まで有効（credential revoke/rotation は両方失効）、期限直前に更新して Range 再開する。expired lease は401 credential_expired、存在しない rendition は404、異なるresourceのrenewは400。短期 lease secret 以外を URL に置かない。長期tokenは Authorization のみ。

`readMedia` は ETag/Content-Length/Accept-Ranges を返す。保存済み offset と ETag を持って新 URL に `Range`＋`If-Range`。一致なら206、不一致なら200でローカル部分ファイルを破棄して再開、範囲不正は416。EOF後に全体hashを検証してから local file URL を executor へ渡す。206受信中に切断しても verified offset まで保持。downloadの取消は接続を止め Job.cancelled、再発行は新Job又は明示resumable Jobとし検証済み部分だけ共有。既存接続もlease expiry/revokeで切断する。redirect へ Bearer/lease を転送せず、登録先から再 resolve。別originへの透過redirectは禁止。

macOS/iOS/watchOS/tvOS の標準は pin 検証した URLSession download→hash検証→local再生。Watch に resource loader は要求しない。plan の prepare は download完了前に play へ進めない。relay は immutable Range 対象外（range_not_supported）、ADTS frame 単位、遅いreceiverは切断して新 generation へ接続する。relayは一台の primaryReceiverDeviceId に限定し、strict multiroom clock は提供しない。

受入 `TestLeaseRangeResume`：4分59秒後のrenew、期限切れ、途中切断、ETag変更、revocation、redirect、hash不一致。実機の pin/download/TV relay は §6 の実験で確認する。現行4096byte chunk配信の根拠は `server/app_remote_relay.go:213`。

### C10（P2）call class と provider Job

`x-call-class` は query / command / job / userInteraction / subscription / transfer。query/command は最大5秒、job は永続受理を5秒以内（202 Job）として実作業を分離する。userInteraction は既定5分・最大15分、GUI失効/CancelRequestでdialogを閉じ `FileSelection{status:cancelled,grants:[]}`、期限はdeadline_exceeded。`FileSelectionRequest{kind:file/files/folder,purpose,filters,timeoutMilliseconds}` は local＋GUI、同時dialog一つ（resource_busy）。headless は即409 capability_unavailable。キャンセル completion と Job取消は別。

`resolveYouTube`→`Job<YouTubeResolutionResult>`、`searchDiscMetadata`→`Job<DiscMetadataSearchResult{releasesPageRef,providers,errors}>` に変える。外部provider待機を5秒同期APIへ隠さない。初期実行期限は2分、timeoutはJob.failed＋dependency_unavailable/deadline_exceeded。公式提供経路で得られない情報は typed unavailable、非公式音声取得へfallbackしない。

共通 Job は `queued → running → succeeded/partiallySucceeded/failed`、caller cancel で cancelling→cancelled、再起動で未再開対応Jobは interrupted。Job runner だけが進行を変え、caller は cancel要求だけ。`Job{jobId,operationId,ownerDeviceId,status,revision,progress,resultKind,result?,itemsPageRef?,error?,cancelOutcome?,resumeCapability}`。`DiscRipResult{addedTrackIdsRef,failedItemsRef,cancelled,artworkWarning?}`、`MetadataUpdateResult{updatedTracksRef,libraryOnly,failedItemsRef}`、`SyncRunResult{pauseReason?,resumable,transfersRef}` を保存する。結果が大きい場合は page ref。`listJobItems` を設ける。

受入 `TestCallClasses`：dialogを5秒で誤取消しない、15分上限、native取消でpanel close、headless拒否、provider遅延がJob受理を塞がない、受理後request切断でJobが消えない。現行dialog待機は `internal/nativebridge/dialogs.go:30`、CD結果のwarningは `server/app_cdrip.go:172`。

### C11（P2）session close / engine attach-detach / target claim

session lifecycle は `open → closing → closed`、再生 phase は別に `idle/preparing/playing/paused/stopped/interrupted`。stop は queue/sessionを保持、close は終端resourceにして再利用不可。closeはplayback.control、pending stopをcommitし `closing`、engine停止ack又は接続終了確認でclosed。offline targetへ届かない場合はclosingを表示し停止済みと偽らない。管理上閉じても履歴receiptは保持する。

`EngineAttach{targetDeviceId,engineInstanceId,bootEpoch,profile,supportedActions}` は receiver.report＋本人target、Go が `EngineAttachment{attachmentId,state,authorityEpoch,reportSequence}` を発行。再起動の別 instance は旧instanceを fence。`EngineDetach{attachmentId,reason,lastReportSequence}` は本人又はlocal管理、GoがtargetUnavailable/interruptedへ移す。`TargetClaim{targetDeviceId,engineInstanceId,expectedRevision,expectedAuthorityEpoch,releasePrevious}` は playback.control。hostがtarget予約を直列化し、同じtargetDeviceIdでactive sessionは最大一つ。競合は409 resource_busy、staleは412、他人reportは403。reportでtargetを勝手に変更できない。

engine状態 `detached → attachedIdle → claimed → releasing → attachedIdle`。claimの成功でauthorityEpochを増やし、旧engineへのstopと新engineへのprepare/playをGoが決定。旧engineの停止ackが得られない場合は新engine発音を保留し、snapshotにpendingClaimを表示する。同じtargetのローカルexecutorも一つの音声slotを所有し、古いepochを再開しない。host restartではsessionをinterrupted、epoch増分をcommit、engine再attach/reconcile後に明示再開。bootEpochの変更だけで自動nextしない。

受入 `TestSessionTargetLifecycle`：stopとclose、二つのsessionの同時claim、instance再起動、detach後late report、close中offline再接続、同一deviceの二重発音抑止を確認する。

### C12（P2）outputs と device管理の分離

`Identity{deviceId,displayName,roles:[host/receiver/syncPeer],apiMajor,contractVersion,contractFingerprint}`。role単数は廃止、modeはlocal diagnosticsでgui/headlessを示す。公開 identity は credential/paired一覧を返さない。

`Output{outputId,targetDeviceId,displayName,kind:hostAudio/receiver,isDefault,availability,capabilities,receiverTrust?}` を playback.read の `listOutputs` で返す。callerが選択可能な出力だけ、paired管理情報・tokenHash・filesystem path は含めない。host OS outputはcapabilityによりGUI時のみ選択できる。`Device{deviceId,displayName,scopes,credentialExpiresAt,revokedAt,lastSeenAt,roles}` はlocal管理 read model。`listDevices/updateDevice/revokeDevice/discoverDevices/setSidecarAssignment` は local IPC/bridge/Wails だけにし、scopeはlocal＋devices.manage（local principalに限り保持）。端末へのdevices.manage付与は禁止。discoveryは未信頼候補であり出力一覧へ自動追加しない。

受入 `TestOutputReadModelIsolation`：既定companionがreceiverを選べる、管理APIはLANに登録されない、read modelにsecretが無い、untrusted mDNSで出力を追加できない。

### C13（P2）Settings の配置

`Settings{revision,playback,library,import,cache,platform}` はGo所有の型付きlocal DTO。`playback{defaultShuffle,defaultRepeat,defaultVolume,normalisation,liveCorrection,targetLufs,equaliser,selectionPolicy}`、`library{scanPolicy,importPolicy}`、`import{cdRipMode,discEncoding}`、`cache{minimumFreeBytes,quotaBytes,evictionPolicy,preferredProfile}`、`platform{preferredOutputId?,hiddenOutputIds}`。原案appearance sectionは削除し、theme/colour/density/visualiser表示/ウィンドウ位置/easter egg表示は `UiPreferences` として各UI-localへ置く。hiddenOutputIdsは選択可能性に影響するためGo、単なる一覧折畳みはUI-local。

sessionのshuffle/repeat/volumeはcommand/setQueuePolicy、永続既定はSettings、collection固有既定は `CollectionPreference{collectionId,shuffle:inherit/on/off}` で分離する。companionの設定変更は現在session又はcollection preferenceへ限定し、hostのlocal Settingsを暗黙変更しない。session作成時は「明示command→collection preference→targetのGo保存既定→host既定」の順でGoが解決し、resolvedPolicyを返す。clientはdefaultを再推定しない。設定変更はexpectedRevision必須、Goのみcommit、412 precondition_failed。秘匿pathはLibraryRoots/private locator、credentialはsecret、同期peerはPeerRepository。汎用key/value escape hatchは作らない。

受入 `TestSettingsOwnership`：Swift/TS再起動でもGo既定が採用される、scope変更でSettingsが漏れない、省略/clear/set、古いrevision、UI themeとdomain policyの分離。現行任意map mergeは `server/app_settings.go:35`、collection既定は `server/app_collection_shuffle.go:28`。

### 3.1 §1.4 の追加欠落台帳

|番号|レビューの項目|具体的な処置・状態・error・証明する試験|
|---|---|---|
|A01|補助 /embed、safe-artwork、safe-media|旧入口を削除。`beginEmbedSession`→`EmbedSessionDescriptor{sessionId,officialVideoId,originPolicy,localDocumentHandle,expiresAt}`、local byte adapter→`readMedia` の Asset/Rendition と leaseに統一。created→active→closed はlocal engineがreportしGoが管理。任意pathはpermission_denied。pprofは管理用local diagnosticsのみ、LAN非登録。`TestAuxiliarySurfaceRemoval`で旧3入口とpath traversalを拒否。現行は `asset_handler.go:18`、`:28`、`server/embed_host.go:129`、pprofは `internal/diagnostics/pprof.go:24`|
|A02|WatchConnectivity音源・画像・playlist metadata|`OfflineTransferBundle{contractVersion,planId,planRevision,executionEpoch,manifestHash,pages,assetRefs,playlistSummaryRefs}`。HTTPと同じ生成DTOをWCで渡す。receiving→verified→activated、受領ackは `OfflineTransferReceipt{bundleId,verifiedAssetIds,missingAssetIds,manifestHash}`、全必須検証後C02 activation。中継phoneはWatch本人署名receiptを転送し、phoneのidentityをWatchにしない。欠損はprecondition_failed、未知版はcapability_unavailable。`TestWatchBundleActivation`で順不同・重複・欠損・旧metadata拒否。現行受信分岐は `UX-Music-Mobile/UX-Music-Watch/WatchConnectivityReceiver.swift:81`、`:93`、`:104`|
|A03|CLIとGUI/headless handoff|`getLocalInstanceStatus`→`LocalInstanceStatus{instanceId,mode,bootEpoch,state,activeRequests,repositoryRevision}`、C04招待操作、shutdownLocalInstanceを同一バイナリのOS ACL付きlocal IPCへ。running→draining→stopped→新instance running。shutdown receiptだけでlockを奪わず、drain＋lock解放後に取得。異なるuserはpermission_denied、競合はresource_busy、期限はdeadline_exceeded。`--serve`維持、`--sync-serve` aliasはcutoverで削除。`TestLocalHandoff`でGUI→headless/逆方向・他user・drain失敗。現行CLI `server/app_sync_cli.go:20`、`:43`、handoff `server/app_handoff.go:65`、`:110`、`:143`|
|A04|inventoryに名前がない設定7キー|下のA04a–gで個別変換。Settings/peerの更新はlocalだけ、revision前提とatomic commit、invalid_request/insufficient_storage。`TestCodeOnlySettingsMigration`で7キーの保持・secret非公開・再実行を検証|
|A05|端末固有保存設定|`uxmusic.playback.repeatMode`/`shuffleEnabled` は一回 `LegacyDevicePreferenceImport{migrationId,targetDeviceId,defaultRepeat,defaultShuffle}` で本人からGoへ輸入。既にGoのtarget既定があればGo優先、import receiptを保存し以後UserDefaultsはprojection cacheのみ。`tv_control_token`は廃止してpin付き再ペア、secretをmDNSに載せない。未ペアはunauthenticated、二度目は同じreceipt。`TestDevicePreferenceCutover`。根拠 `UX-Music-Mobile/UX-Music-Mobile/Services/MusicPlayerService.swift:42`、`:43`、`UX-Music-Mobile/UX-Music-TV/TVControlTokenStore.swift:17`|
|A06|保存rootと一回migration marker|`playcounts-base`→LegacyCountBase、`playcounts-base-migration`→MigrationCommitの入力証跡、`sync-play-events`→ObservationRepository、`sync-remote-catalog`→ReplicaRepository、`collection-shuffle`→CollectionPreference。private storeをgeneric Settingsに混ぜない。markerとentityを同時commit、failedなら旧世代を読む。`TestMigrationRootsAtomicity`は各root読取失敗・crash・再実行・playlist改名後参照を検証。根拠 `server/app_sync.go:21`、`:22`、`:23`、`:24`、`server/app_collection_shuffle.go:9`|

|補足番号|旧key|新所有先と一回変換|現行根拠|
|---|---|---|---|
|A04a|syncKnownPeers|Go `PeerRepository`。deviceId/address/displayNameを保持、対向tokenはsecret、pin不明はneedsPairing。任意baseURLを信頼済みにしない|`server/app_sync.go:26`|
|A04b|syncMinFreeSpaceGB|Settings.cache.minimumFreeBytes。旧実装どおり `floor(value * 1024^3)` でByteSizeへ変換し、uint64内の有限非負だけ移す。原値もmigration記録|`server/app_sync.go:27`、`server/app_sync_auto.go:343`|
|A04c|syncCachePolicy|Settings.cache.evictionPolicy。既知enumへ変換し未知はGo既定＋issue|`server/app_sync.go:28`|
|A04d|syncPreferredFormat|Settings.cache.preferredProfile。既知formatをprofileに変換、不可対応はcapabilityで示しoriginalへ暗黙fallbackしない|`server/app_sync.go:29`|
|A04e|remoteDeviceNames|Go Device.displayName＋ReplicaProvenance.lastKnownDisplayName。IDをkeyとして移す|`server/app_sidecar.go:17`|
|A04f|libraryPath|Go private LibraryRoot.locator、local LibraryRoots DTOはgrant/rootId。移行時存在検査、missingでも忘れない|`server/app_scanner.go:100`|
|A04g|volume|Settings.playback.defaultVolume。有限値を0–1へclamp、元値をissueに保持、session開始時Goが適用|`server/app_audio.go:246`|

### 3.2 共通基盤と ABI の確定範囲

repository は `ReadSnapshot` と `Commit(expectedRevision,entityChanges,changeLog,dedupReceipts,outbox,jobUpdates)`。readはimmutable copy、commit成功後だけ公開projectionとeventを発行。entityだけ保存、receiptだけ保存という中間世代を観測させない。クラッシュ復旧は旧commit全体又は新commit全体。JSON方式なら一つのversioned commit documentをtempへ書きfsync→atomic rename→directory fsyncし、checksumとgenerationを検証して前世代へ復旧する。巨大化時の独自DB開発はしない。SQLiteなら単一transactionを使う。方式の測定基準は§6。現行Storeのmap返却と個別WriteFileは `internal/store/store.go:23`、`:77`、`:105`。

§1.1の既対応LAN25・TV3・App155は原案§4.4–4.5の対応を継承し、操作の入出力・scope・意味は本書§4で上書きする。App exported methodをソースに残しても、registry allowlistなしに公開しない。reflectionとApp全体bindはcutoverで廃止する。Wailsは `Invoke/Subscribe/Unsubscribe/CancelRequest` の四つだけ。call受理後のCancelRequestはrequest contextを取消し、受理済みJobはcancelJobで取消す。

C ABI14件の対応はbootstrap（start_gui/run_headless/instance_lock_holder/shutdown）、invoke/async completion（call/call_async/set_async_handler）、event（set_event_handler）、dialog（set_dialog_handler/dialog_result）、高速snapshot/FFT（audio_snapshot/audio_fft）、catalogue、free。旧symbolの現行宣言は `cmd/uxcore/uxcore.h:9`。新ABIは `abiVersion/structSize` と requestId↔uint64 requestHandle を固定、bufferはcaller所有/capacity必須、Go pointerを保持させない。callback中だけ有効なC bufferはSwiftが即copy、所有権移譲する戻り値だけfree。callbackは単一serial delivery queue、UI処理はmain actorへ移す。取消後late completionはhandleで捨ててもbufferを解放し、completion自体は一度だけ。shutdownはnew request拒否→context取消→dialog close→in-flight drain→callback登録解除のbarrierで、barrier後callbackゼロ。snapshotは同一generationのstructとしてpublish、FFTの返却長はcapacity以下。`TestABIRequestLifetime`とC/Swift sizeof/align/offsetof fixtureは§6実験で証明する。全ABI署名の実装は契約担当の生成wrapperと明示headerで行い、汎用C schema compilerは作らない。

typed Settingsの初回移行は既知の追加キーにも規則を適用する。`youtubePlaybackMode` は廃止、`importMode`→Settings.library.importPolicy、`visualizerMode`→UiPreferences.visualiserMode、`analysedQueue`→Settings.playback.selectionPolicy、`enableEasterEggs`→UiPreferences.enableEasterEggs、`uiTheme`→UiPreferences.theme、`hiddenDeviceIds`→Settings.platform.hiddenOutputIds（旧deviceからOutputIdへ対応）とする。元キー名の根拠は `src/renderer/js/ui/settings/settings-keys.ts:10`。`playbackMode` のloop-one/loop-all/その他をdefaultRepeatのone/all/offへ変換（`server/app_queue.go:50`周辺の復元と同じ入力）。不明値はGoの型付き既定とMigrationIssueを残す。target別legacy preferenceはA05のGo-owned DevicePlaybackDefaultsへ移し、UI-localの業務設定を存続させない。

## 4. 改訂後の操作カタログ

列は原案§4.2と同じ。pathは `/v1` を省略、`L/B/W` はLAN/bridge/Wails。`—` はLANに登録しない。local操作はすべてOS ACL付きlocal IPCにも登録できる。`G` はGUI又は該当platform capabilityが必要。`devices.manage` はlocal principalの管理allowlistにだけ存在する。全operationをregistryに定義し、transportごとの集合比較は無条件同数ではなく、`x-transports`で射影した許可集合が一致することを検査する。

operationId直後の括弧が **x-call-class**。`query`=200読取、`command`=200/201確定receipt（DELETEは原則200 MutationReceipt、session/planの終端待ちは表のsnapshot型）、`job`=202 Job受理、`userInteraction`=200対話結果、`subscription`=SSE/callback、`transfer`=byte stream（GETは200/206、PUTは200 UploadOffset）、inspectMediaのHEADは200でbodyなし。失敗は共通FailureResponse。scope列の並列表記はoperationの順に対応し、同じresourceのGETはread、変更はwriteが原則。queryにもsnapshot revision/watermarkを返す。要求revisionはHTTP If-Matchと同じ値、二重指定の不一致は400。

`Δ` は原案の行からpath/scope/result/意味が変わる行、`＝` は列の操作集合・結果を維持しcall classを明記した行、`＋` は追加。本文§1–3の共通型変更は＝行にも適用する。原案のoperationIdは一つも黙って削除しない。削除対象は旧API/旧event名であり、新operationの取りこぼしにしない。

| resource | HTTP 操作 → operationId | L/B/W | scope | request → result |
|---|---|---|---|---|
|＝ identity|GET `/identity` → `getIdentity`（query）|✓/✓/✓|public|Empty → Identity|
|＝ capability|GET `/capabilities` → `getCapabilities`（query）|✓/✓/✓|認証済み|Empty → Capabilities|
|＝ network status|GET `/local/network-status` → `getNetworkStatus`（query）|—/✓/✓|local|Empty → NetworkStatus（候補 address、実 port、8765 からの移動理由）|
|Δ pairing invitation|POST `/local/pairing-invitations` → `createPairingInvitation`（command）|—/✓/✓|local|PairingInvitationCreate → PairingInvitation（mode、candidate、requested/granted scopes、approval state。local approveが別途必要）|
|Δ pairing redemption|POST `/pairing/redeem` → `redeemPairingInvitation`（command）|✓/—/—|public＋secret＋pin|PairingRedeem（invitationId、candidate、secret、replacementToken、possessionProof）→ PairingRedemption（pendingApproval / issued。未承認でtokenを返さない）|
|Δ code pairing|POST `/pairing/sessions`、POST `/pairing/sessions/{id}/confirm` → `startPairingSession`（command）, `confirmPairingSession`（command）|✓/✓/✓|public＋ホスト承認|PairingStart（invitationId、candidate、nonce）/ PairingConfirm（sessionId、code、replacementToken、possessionProof）→ PairingSession / DeviceCredential。公開startにcodeなし|
|＋ pairing pending sessions|GET `/local/pairing-sessions` → `listPairingSessions`（query）|—/✓/✓|local|保留中の PairingSessionPage（candidate、invitationId は local のみ）|
|＋ pairing approval|POST `/local/pairing-sessions/{id}/approve` → `approvePairingSession`（command）|—/✓/✓|local|SessionIdRequest → PairingSession。コード確認前にホストが承認する|
|＋ pairing rejection|POST `/local/pairing-sessions/{id}/reject` → `rejectPairingSession`（command）|—/✓/✓|local|SessionIdRequest → PairingSession（cancelled）。対象 session だけを拒否する|
|Δ paired devices|GET `/local/devices`、PATCH/DELETE `/local/devices/{id}` → `listDevices`（query）, `updateDevice`（command）, `revokeDevice`（command）|—/✓/✓|local＋devices.manage|DeviceQuery / DevicePatch（expectedRevision、scopes）/ DeviceIdRequest → DevicePage / Device / MutationReceipt。revokeは即時|
|Δ discovery|POST `/local/discoveries` → `discoverDevices`（job）|—/✓/✓|local＋devices.manage|DiscoveryRequest → Job（DiscoveryResult。未信頼candidateのpage、roleはroles配列）|
|Δ own credential|POST `/credentials/rotate` → `rotateCredential`（command）|✓/—/—|認証済み本人|CredentialRotate（replacementToken、expectedGeneration）→ DeviceCredential。365日、30日前から自動更新、応答喪失規則C04|
|＝ local peer setup|POST `/local/peer-pairings` → `pairPeer`（job）|—/✓/✓|local|PeerPairingRequest → Job（PIN 確認を含む peer-side client flow）|
|＝ library tracks|GET `/tracks`、GET `/tracks/{id}` → `listTracks`（query）, `getTrack`（query）|✓/✓/✓|library.read|TrackQuery / TrackIdRequest → TrackPage / Track|
|＝ collections|GET `/albums`、GET `/albums/{id}`、GET `/artists`、GET `/artists/{id}` → `listAlbums`（query）, `getAlbum`（query）, `listArtists`（query）, `getArtist`（query）|✓/✓/✓|library.read|AlbumQuery / AlbumIdRequest / ArtistQuery / ArtistIdRequest → AlbumPage / Album / ArtistPage / Artist|
|Δ album ordering|PUT `/albums/{id}/track-order` → `setAlbumTrackOrder`（command）|✓/✓/✓|library.write|AlbumTrackOrderSet（expectedRevision、entryIds又はselectionRef）→ Album|
|Δ metadata inspector|POST `/track-metadata/query` → `getTrackMetadata`（query）|✓/✓/✓|library.read|TrackMetadataQuery（selectionRef又は200 trackIdsまで）→ TrackMetadataSnapshot（mixed、writable、technical metadata、pageRef）。pathはlocalでも別grant参照|
|＝ metadata update|POST `/track-metadata/updates` → `updateTrackMetadata`（job）|✓/✓/✓|library.write|TrackMetadataUpdate（revision、typed patch、artwork ref、writeTags）→ Job|
|＝ tag reload|POST `/track-metadata/reloads` → `reloadTrackTags`（job）|—/✓/✓|local|TrackSelection → Job|
|＝ delete tracks|POST `/track-deletions` → `deleteTracks`（job）|✓/✓/✓|library.write|TrackDeletion（removeMembership / trashLocalFile）→ Job。trashLocalFile は local のみ|
|＝ library roots|GET/PUT `/local/library-roots` → `getLibraryRoots`（query）, `setLibraryRoots`（command）|—/✓/✓|local|Empty / LibraryRootsSet（grant）→ LibraryRoots|
|＝ scan|POST `/local/scans` → `scanLibrary`（job）|—/✓/✓|local|ScanRequest（roots / grants）→ Job|
|＝ lyrics|GET/PUT `/tracks/{id}/lyrics` → `getLyrics`（query）, `putLyrics`（command）|✓/✓/✓|library.read / library.write|TrackIdRequest / LyricsUpdate → LyricsDocument（原文、訳、cue、format、availability）|
|＝ lyrics import/export|POST `/lyrics/imports`、GET `/tracks/{id}/lyrics/export` → `importLyrics`（job）, `exportLyrics`（query）|✓/✓/✓|library.write / library.read|LyricsImport（upload/grant、track mapping）/ LyricsExportQuery → Job / TextAssetDescriptor|
|＝ artwork association|PUT `/albums/{id}/artwork` → `setAlbumArtwork`（job）|✓/✓/✓|library.write|ArtworkAssignment（assetId / clear）→ Job|
|Δ playlists|GET/POST `/playlists`、GET/PATCH/DELETE `/playlists/{id}` → `listPlaylists`（query）, `createPlaylist`（command）, `getPlaylist`（query）, `updatePlaylist`（command）, `deletePlaylist`（command）|✓/✓/✓|library.read / library.write|PlaylistQuery / PlaylistCreate / PlaylistIdRequest / PlaylistPatch / PlaylistDelete → PlaylistPage / Playlist / Playlist / Playlist / MutationReceipt。PlaylistはentryCountとentriesPageRef、全entriesを内包しない|
|Δ playlist entries|POST `/playlists/{id}/entries`、PUT `/playlists/{id}/entry-order`、DELETE `/playlists/{id}/entries/{entryId}` → `addPlaylistEntries`（command）, `setPlaylistEntryOrder`（command）, `removePlaylistEntry`（command）|✓/✓/✓|library.write|PlaylistEntriesAdd（inline200件又はcollectionRef/selectionRef）/ PlaylistEntryOrder（inline又はselectionRef、expectedRevision）/ PlaylistEntryDelete → Playlist|
|＝ situation / analysed playlists|GET `/playlist-recommendations` → `listPlaylistRecommendations`（query）|✓/✓/✓|library.read|PlaylistRecommendationQuery → PlaylistRecommendationPage（recent、mostPlayed、random、analysed。selectionVersion 付き）|
|＋ recommendation tracks|GET `/playlist-recommendations/{id}/tracks` → `listPlaylistRecommendationTracks`（query）|✓/✓/✓|library.read|PageRef の cursor と selectionVersion → TrackPage（listTracks と同じ Track）|
|＝ collection preference|GET/PUT `/collection-preferences` → `getCollectionPreferences`（query）, `setCollectionPreferences`（command）|✓/✓/✓|playback.read / playback.control|CollectionPreferenceQuery / CollectionPreferenceSet → CollectionPreferencePage|
|Δ playback session|POST `/playback-sessions`、GET `/playback-sessions/{id}`、GET `/playback-sessions` → `createPlaybackSession`（command）, `getPlaybackSession`（query）, `listPlaybackSessions`（query）|✓/✓/✓|playback.control / playback.read|PlaybackSessionCreate（targetDeviceId、policyOverrides?）/ SessionIdRequest / SessionQuery → PlaybackSession / PlaybackSession / PlaybackSessionPage。authority/epoch/pending directives付き|
|Δ playback command|POST `/playback-sessions/{id}/commands` → `commandPlayback`（command）|✓/✓/✓|playback.control|PlaybackCommand（play/pause/stop/toggle/seek/next/previous/jump/setVolume、expectedRevision、idempotencyKey）→ CommandReceipt。TV転送とoffline制限はC01–02|
|Δ queue|GET/PUT `/playback-sessions/{id}/queue`、PATCH `/playback-sessions/{id}/queue-policy` → `getQueue`（query）, `replaceQueue`（job）, `setQueuePolicy`（command）|✓/✓/✓|playback.read / playback.control|QueuePageQuery / QueueReplace（collectionRef/selectionRef/inline、expectedRevision）/ QueuePolicyPatch（shuffle、repeat、analysed、expectedRevision）→ QueueEntryPage / Job（QueueBuildResult）/ QueueSnapshot|
|Δ queue editing|POST `/playback-sessions/{id}/queue-edits` → `editQueue`（command）|✓/✓/✓|playback.control|QueueEdit（insert/remove/move、entryId、selectionRef?、expectedRevision）→ QueueSnapshot。offline不可|
|Δ execution report|POST `/playback-sessions/{id}/reports` → `reportPlaybackEngine`（command）|✓/✓/✓|receiver.report（本人target、代理は署名originの同scopeを検証）|OnlineEngineReportBatch / OfflineReconcileBatch / ForwardedEngineReportBatch → ReportAck / ReconcileResult。directive ack、history receipt、position dispositionを分離|
|Δ output devices|GET `/outputs`、PUT `/playback-sessions/{id}/output` → `listOutputs`（query）, `setPlaybackOutput`（command）|✓/✓/✓|playback.read / playback.control|OutputQuery / PlaybackOutputSet（expectedRevision、outputId）→ OutputPage / PlaybackSession。利用可能receiver read model、target変更はclaimと同じ排他|
|＝ processing|PUT `/playback-sessions/{id}/processing` → `setPlaybackProcessing`（command）|✓/✓/✓|playback.control|PlaybackProcessingSet（equaliser、normalisation、liveCorrection、targetLufs）→ PlaybackProcessing。G 又は receiver capability|
|Δ sidecar|GET `/sidecar-assignment`、PUT `/local/sidecar-assignment` → `getSidecarAssignment`（query）, `setSidecarAssignment`（command）|GET ✓/✓/✓、PUT —/✓/✓|playback.read / local＋devices.manage|Empty / SidecarAssignmentSet（expectedRevision、primaryReceiverDeviceId）→ SidecarAssignment。GETはcompanion、PUTはlocal管理のみ|
|Δ play history|GET `/play-history`、POST `/play-observations` → `listPlayHistory`（query）, `appendPlayObservations`（command）|✓/✓/✓|library.read / history.append|PlayHistoryQuery / PlayObservationBatch（origin/sequence/occurredAt/elapsedMilliseconds）→ PlayHistoryPage / ObservationAck。legacy baseと未解決履歴保持|
|Δ YouTube resolution|POST `/youtube/resolutions` → `resolveYouTube`（job）|✓/✓/✓|library.read|YouTubeResolve（URL、caption preference）→ Job（YouTubeResolutionResult）。公式providerのみ|
|Δ YouTube registration|POST `/youtube/registrations`、POST `/youtube/playlist-imports` → `registerYouTube`（command）, `importYouTubePlaylist`（job）|✓/✓/✓|library.write|YouTubeRegistration（resolutionJobId又は検証済みvideoId）/ YouTubePlaylistImport → Track / Job（YouTubePlaylistImportResult）。同期登録中に外部検索をしない|
|＝ official embed|POST `/local/embed-sessions`、POST `/local/embed-sessions/{id}/reports`、DELETE `/local/embed-sessions/{id}` → `beginEmbedSession`（command）, `reportEmbedEngine`（command）, `endEmbedSession`（command）|—/✓/✓|local＋G|EmbedSessionCreate / EmbedEngineReport / EmbedSessionIdRequest → EmbedSessionDescriptor / ReportAck / MutationReceipt|
|Δ media negotiation|POST `/media-resolutions` → `resolveMedia`（command）|✓/✓/✓|media.read|MediaResolve（resource、acceptedProfiles、purpose、renewLeaseId?）→ MediaResolution（ready / preparing＋job / unavailable）。同じrenditionでlease更新|
|Δ immutable bytes|GET `/assets/{id}/renditions/{renditionId}` → `readMedia`（transfer）|✓/byte adapter/byte adapter|media.read 又は resource lease|MediaRead（Range、If-Range、lease又はBearer）→ bytes＋ETag/Content-Length/Accept-Ranges|
|＋ media headers|HEAD `/assets/{id}/renditions/{renditionId}` → `inspectMedia`（query）|✓/byte adapter/byte adapter|media.read 又は resource lease|MediaInspect → MediaHeaders（ETag、Content-Length、Accept-Ranges）。HTTPはbodyなし、bridgeは同じheader値のDTO|
|＝ uploads|POST `/uploads`、PUT `/uploads/{id}/content`、POST `/uploads/{id}/commit`、DELETE `/uploads/{id}` → `createUpload`（command）, `writeUpload`（transfer）, `commitUpload`（command）, `cancelUpload`（command）|✓/descriptor/descriptor|library.write 又は sync.write|UploadCreate / UploadBytes / UploadCommit / UploadIdRequest → Upload / UploadOffset / Asset / MutationReceipt|
|＝ local file ingestion|POST `/local/file-imports` → `importLocalFiles`（job）|—/✓/✓|local|LocalFileImport（grant、用途）→ Job。byte を JSON に載せない|
|Δ relay session|POST/GET `/relays`、DELETE `/relays/{id}` → `createRelay`（command）, `listRelays`（query）, `stopRelay`（command）|✓/✓/✓|playback.control / playback.read|RelayCreate（sessionId、source、primaryReceiverDeviceId）/ RelayQuery / RelayIdRequest → Relay / RelayPage / MutationReceipt。一台primary、sourceはG|
|Δ relay bytes|GET `/relays/{id}/stream` → `readRelay`（transfer）|✓/—/—|media.read|RelayRead → audio/aac ADTS frame stream。遅いreceiverは明示切断、Range不可、lease/revoke検査|
|＝ loudness|GET `/loudness` → `listLoudness`（query）|✓/✓/✓|library.read|LoudnessQuery（trackIds/page）→ LoudnessPage|
|＝ normalise jobs|POST `/local/loudness-analyses`、POST `/local/normalisations` → `analyseLoudness`（job）, `normaliseAudio`（job）|—/✓/✓|local|LoudnessAnalysisCreate / NormalisationCreate（selection、output grant、profile）→ Job|
|＝ dependency status|GET `/local/dependencies` → `getDependencies`（query）|—/✓/✓|local|Empty → DependencyStatus（ffmpeg 等）|
|Δ MTP lifecycle|GET `/local/mtp-devices`、POST `/local/mtp-sessions`、DELETE `/local/mtp-sessions/{id}`、POST `/local/mtp-sessions/{id}/eject` → `listMtpDevices`（query）, `openMtpSession`（command）, `closeMtpSession`（command）, `ejectMtpDevice`（command）|—/✓/✓|local＋G|MtpQuery / MtpSessionCreate / MtpSessionIdRequest / MtpSessionIdRequest → MtpDevicePage / MtpSession / MutationReceipt / MutationReceipt。DELETEはid付きpath|
|＝ MTP browsing|GET `/local/mtp-sessions/{id}/storages`、GET `/local/mtp-sessions/{id}/entries` → `listMtpStorages`（query）, `listMtpEntries`（query）|—/✓/✓|local＋G|MtpSessionIdRequest / MtpEntryQuery → MtpStoragePage / MtpEntryPage|
|＝ MTP mutations|POST `/local/mtp-sessions/{id}/directories`、DELETE `/local/mtp-sessions/{id}/entries/{entryId}` → `createMtpDirectory`（command）, `deleteMtpEntry`（job）|—/✓/✓|local＋G|MtpDirectoryCreate / MtpEntryDelete → MtpEntry / Job|
|Δ MTP planning / transfer|POST `/local/mtp-transfer-plans`、POST `/local/mtp-transfers` → `planMtpTransfer`（job）, `transferMtpFiles`（job）|—/✓/✓|local＋G|MtpTransferPlanCreate / MtpTransferCreate → Job（MtpTransferPlan）/ Job（MtpTransferResult）。両方向・階層・重複policy維持|
|Δ CD inspection|GET `/local/discs`、POST `/local/disc-metadata/searches`、POST `/local/disc-metadata/selections` → `listDiscs`（query）, `searchDiscMetadata`（job）, `selectDiscMetadata`（command）|—/✓/✓|local＋G|Empty / DiscMetadataSearch（TOC/text、provider）/ DiscMetadataSelect（searchJobId、releaseId）→ DiscPage / Job（DiscMetadataSearchResult）/ DiscMetadata|
|＝ CD rip/eject|POST `/local/disc-rips`、POST `/local/discs/{id}/eject` → `ripDisc`（job）, `ejectDisc`（command）|—/✓/✓|local＋G|DiscRipCreate（tracks、metadata、mode、output）/ DiscIdRequest → Job / MutationReceipt|
|Δ sync snapshot|POST `/sync/snapshots`、GET `/sync/snapshots/{id}` → `createSyncSnapshot`（command）, `readSyncSnapshot`（query）|✓/✓/✓|sync.read|SyncSnapshotCreate / SyncSnapshotPageQuery → SyncSnapshot / SyncSnapshotPage。checkpoint固定、ownerWatermarks付き|
|Δ sync changes|GET `/sync/changes`、POST `/sync/acks` → `listSyncChanges`（query）, `ackSyncChanges`（command）|✓/✓/✓|sync.read / sync.write|SyncChangeQuery / SyncAck → SyncChangePage / MutationReceipt。receivedThrough/appliedThrough/rejectedRanges/missingRanges|
|Δ sync import|POST `/sync/imports` → `importSyncChanges`（command）|✓/✓/✓|sync.write＋PeerAuthorisation＋owner/origin検証|SyncImportBatch（SyncChange、owner署名、origin、relay provenance）→ SyncImportResult。peer allowlistとowner/originを独立検証|
|＝ sync policy/run|GET/PUT `/sync/policy`、POST `/sync/runs` → `getSyncPolicy`（query）, `setSyncPolicy`（command）, `runSync`（job）|—/✓/✓|local|Empty / SyncPolicySet / SyncRunCreate（peerIds、push/pull/both、catalogOnly、encoding）→ SyncPolicy / SyncPolicy / Job|
|＝ track download/prefetch|POST `/downloads`、POST `/prefetch-plans` → `downloadTracks`（job）, `planPrefetch`（command）|✓/✓/✓|media.read|DownloadCreate（trackIds、target、pin）/ PrefetchPlanCreate（session）→ Job / TransferPlan|
|Δ cache|GET `/local/cache`、PATCH `/local/cache/policy`、POST `/local/cache/evictions` → `getCache`（query）, `setCachePolicy`（command）, `evictCache`（job）|—/✓/✓|local|Empty / CachePolicyPatch / CacheEviction → CacheState / CacheState / Job。Settings.cacheと同じrevision source、別の設定copyを作らない|
|Δ offline plan|POST `/offline-playback-plans` → `createOfflinePlaybackPlan`（job）|✓/✓/✓|library.read＋media.read＋playback.control|OfflinePlaybackPlanCreate（sessionId、targetDeviceId、source、engineProfile）→ Job（OfflinePlanBuildResult{planRef}）。manifest/transitionsはpage、署名付き|
|Δ jobs|GET `/jobs`、GET `/jobs/{id}`、POST `/jobs/{id}/cancel` → `listJobs`（query）, `getJob`（query）, `cancelJob`（command）|✓/✓/✓|元操作の scope＋owner|JobQuery / JobIdRequest / JobCancel → JobPage / Job / Job。operation別named result＋itemsPageRef|
|Δ settings|GET/PATCH `/local/settings` → `getSettings`（query）, `updateSettings`（command）|—/✓/✓|local|Empty / SettingsPatch（expectedRevision、三状態patch）→ Settings。playback/library/import/cache/platform、appearanceはUI-local|
|Δ events|GET `/events`、GET `/event-batches` → `subscribeEvents`（subscription）, `readEventBatch`（query）|✓/✓/✓|topic の scope|EventSubscription（topics、cursor、engineInstanceId?）/ EventBatchQuery → Event stream / EventBatch。directiveはsnapshot回復、cursor opaque|
|＝ diagnostics|GET `/local/diagnostics`、GET `/local/visualisation` → `getDiagnostics`（query）, `getVisualisation`（query）|—/✓/✓|local|DiagnosticQuery / VisualisationQuery → DiagnosticSnapshot（CPU/memory/RMS）/ VisualisationFrame（FFT）。後者 G|
|Δ platform dialog|POST `/local/file-selections` → `selectLocalFiles`（userInteraction）|—/✓/✓|local＋GUI|FileSelectionRequest（kind、purpose、filters、timeoutMilliseconds）→ FileSelection（cancelled / grants）。5分既定、最大15分、cancelでpanel close|
|Δ local lifecycle|POST `/local/shutdown` → `shutdownLocalInstance`（command）|local IPC/✓/✓|local|ShutdownRequest（drainDeadlineMilliseconds）→ MutationReceipt。LAN非登録、barrier後callbackゼロ|
|＋ pairing inspection|GET `/local/pairing-invitations` → `listPairingInvitations`（query）|—/✓/✓|local|PairingInvitationQuery → PairingInvitationPage|
|＋ pairing detail|GET `/local/pairing-invitations/{id}` → `getPairingInvitation`（query）|—/✓/✓|local|PairingInvitationIdRequest → PairingInvitation（localでのみcode表示）|
|＋ pairing approval|POST `/local/pairing-invitations/{id}/approve` → `approvePairingInvitation`（command）|—/✓/✓|local|PairingApproval（candidateHash、expectedRevision、grantedScopes）→ PairingInvitation|
|＋ pairing rejection|POST `/local/pairing-invitations/{id}/reject` → `rejectPairingInvitation`（command）|—/✓/✓|local|PairingRejection（expectedRevision）→ PairingInvitation|
|＋ pairing polling|GET `/pairing/sessions/{id}` → `getPairingSession`（query）|✓/✓/✓|public＋pollToken|PairingSessionQuery → PairingSession（stateのみ、credential/codeなし）|
|＋ receiver control grant|POST `/receiver-control-grants` → `createReceiverControlGrant`（command）|✓/✓/✓|playback.control|ReceiverControlGrantCreate（sessionId、targetDeviceId）→ ReceiverControlGrant|
|＋ session close|DELETE `/playback-sessions/{id}` → `closePlaybackSession`（command）|✓/✓/✓|playback.control|SessionClose（expectedRevision）→ PlaybackSession（closing / closed）|
|＋ engine attach|POST `/playback-engines` → `attachPlaybackEngine`（command）|✓/✓/✓|receiver.report＋本人target|EngineAttach → EngineAttachment|
|＋ engine detach|DELETE `/playback-engines/{id}` → `detachPlaybackEngine`（command）|✓/✓/✓|receiver.report＋本人target、又はlocal|EngineDetach → MutationReceipt|
|＋ target claim|POST `/playback-sessions/{id}/target-claims` → `claimPlaybackTarget`（command）|✓/✓/✓|playback.control|TargetClaim（expectedRevision、expectedAuthorityEpoch）→ PlaybackSession（pendingClaimを含む）|
|＋ directive recovery|GET `/playback-sessions/{id}/directives` → `listPlaybackDirectives`（query）|✓/✓/✓|receiver.report＋本人engine|DirectivePageQuery（snapshotRevision、cursor）→ PlaybackDirectivePage|
|＋ selection create|POST `/selections` → `createSelection`（command）|✓/✓/✓|library.read＋用途のwrite/control|SelectionCreate（purpose、itemKind）→ Selection|
|＋ selection write|PUT `/selections/{id}/pages/{pageIndex}` → `writeSelectionPage`（command）|✓/✓/✓|作成scope＋owner|SelectionPageWrite → Selection|
|＋ selection inspect|GET `/selections/{id}` → `getSelection`（query）|✓/✓/✓|作成scope＋owner|SelectionIdRequest → Selection|
|＋ selection pages|GET `/selections/{id}/pages` → `listSelectionPages`（query）|✓/✓/✓|作成scope＋owner|SelectionPageQuery → SelectionItemPage|
|＋ selection commit|POST `/selections/{id}/commit` → `commitSelection`（command）|✓/✓/✓|作成scope＋owner|SelectionCommit → SelectionRef|
|＋ selection delete|DELETE `/selections/{id}` → `deleteSelection`（command）|✓/✓/✓|作成scope＋owner|SelectionDelete → MutationReceipt（参照中はresource_busy）|
|＋ playlist paging|GET `/playlists/{id}/entries` → `listPlaylistEntries`（query）|✓/✓/✓|library.read|PlaylistEntryQuery → PlaylistEntryPage|
|＋ album paging|GET `/albums/{id}/tracks` → `listAlbumTracks`（query）|✓/✓/✓|library.read|AlbumTrackQuery → AlbumTrackPage|
|＋ job item paging|GET `/jobs/{id}/items` → `listJobItems`（query）|✓/✓/✓|元操作scope＋owner|JobItemQuery → JobItemPage（operation別named item/result）|
|＋ offline plan inspect|GET `/offline-playback-plans/{id}` → `getOfflinePlaybackPlan`（query）|✓/✓/✓|playback.read＋対象又は作成者|OfflinePlanQuery（planRevision）→ OfflinePlaybackPlan|
|＋ offline manifest|GET `/offline-playback-plans/{id}/manifest` → `listOfflinePlanEntries`（query）|✓/✓/✓|media.read＋対象又は作成者|OfflinePlanPageQuery → OfflineManifestPage|
|＋ offline transitions|GET `/offline-playback-plans/{id}/transitions` → `listOfflinePlanTransitions`（query）|✓/✓/✓|playback.read＋対象又は作成者|OfflinePlanPageQuery → OfflineTransitionPage|
|＋ offline receipt|POST `/offline-playback-plans/{id}/acks` → `ackOfflinePlaybackPlan`（command）|✓/✓/✓|receiver.report＋本人target又は検証済み中継|OfflinePlanAck（executionEpoch、manifestHash、assetReceipts）→ OfflinePlanTransferState|
|＋ offline activation|POST `/offline-playback-plans/{id}/activations` → `activateOfflinePlaybackPlan`（command）|✓/✓/✓|playback.control|OfflinePlanActivate（expectedRevision、targetDeviceId）→ CommandReceipt（activation directive）|
|＋ offline retirement|DELETE `/offline-playback-plans/{id}` → `retireOfflinePlaybackPlan`（command）|✓/✓/✓|playback.control＋対象又は作成者|OfflinePlanRetire → OfflinePlanState（retiring/retired、offline実行中の停止は未確認表示）|
|＋ sync owner proposal|POST `/sync/mutation-proposals` → `proposeSyncMutation`（job）|✓/—/—|sync.write＋owner許可＋該当library.write/playback.control|SyncMutationProposal → Job（OwnerMutationResult）|
|＋ sync peer authorisation|PUT `/local/sync-peers/{id}/authorisation` → `setSyncPeerAuthorisation`（command）|—/✓/✓|local＋devices.manage|PeerAuthorisationSet（expectedRevision、allowlists、mayRelay）→ PeerAuthorisation|
|＋ legacy device preferences|POST `/device-preference-imports` → `importLegacyDevicePreferences`（command）|✓/✓/✓|playback.control＋本人target|LegacyDevicePreferenceImport → MutationReceipt（migration一回、移行window終了後capability_unavailable）|
|＋ local instance status|GET `/local/instance-status` → `getLocalInstanceStatus`（query）|—/✓/✓|local|Empty → LocalInstanceStatus|

### 4.1 原案からの変更の読み取り方

C01–C03でsession/command/report/event/queue/offlineの意味を置換し、engine lifecycle・directive回復・receiver grant・plan受領/activation操作を追加した。C04で招待の承認/拒否/照会を追加、redeemは未承認ならpending型へ変更、既定全scopeと365日rotationを適用した。C05でSync入力へowner/origin署名とrelay許可を追加しowner提案Job・管理操作を追加した。C08でSelection、queue/playlist/album/Job/planのpage操作、queue build Jobを追加した。C09でresolveMediaにrenewを追加しreadMediaのRange/ETag規則を固定した。OpenAPIのoperationId一意性のためHEADを追加のinspectMediaへ分け、GETのreadMediaを保持した。C10でYouTube解決・CD検索・MTP計画・discoveryをJobとし、dialogをuserInteractionへ変更した。C12でdevice管理/discovery/sidecar書込みをlocalへ移し、outputsをcompanion read modelにした。C13でappearanceをUI-local、cacheをlocal Settings所有へ改訂した。metadata inspectorはlibrary.readで公開し、private pathは分離した。MTP closeのDELETEにはsession IDを追加した。cacheのpathはlocal namespaceへ揃えた。これ以外の＝行もscope縮小・owner・capabilityチェックを迂回できない。

`Selection.purpose` は queueBuild/offlinePlan→playback.control、playlistEdit/albumOrder/metadataUpdate→library.write、localIngestion→local。所有者は作成principalに固定し、別purposeへ流用しない。Jobの照会は元scopeとowner、local管理者のみ全Jobを読める。各複数operation行のscopeはGET/readと変更/writeに正確に割り当てる（playlistsではlist/get=library.read、create/update/delete=library.write、relayではlist=playback.read、create/stop=playback.control、sessionではlist/get=playback.read、create=playback.control）。

collection/Selectionから参照されたrevisionをGoが固定し、read→buildの間に変わればprecondition_failed。Album/Artist/Playlist DTOはtracksの全内包をしない。Artistはalbum/track query用参照を返す。原案のinline trackIds列は最大200、より大きい操作はSelection/CollectionRefを使う。LANのlibrary.writeでのdeleteTracksはmembershipのみ、trashLocalFileと任意filesystem grantはlocal専用。writeTagsは登録済みTrackのGo-owned locatorに限りlibrary.writeで許可し、任意path指定を拒否する。書戻せない場合はlibraryOnlyとして結果に残す。

TV receiverが実装するregistry subsetはidentity/capabilities、session snapshot/queue read/command/reportのforwarding、control grant検証、local executorである。ホストのlibrary/Sync/SettingsをSwiftで複製実装しない。TVのpairing UIはhostのinvitation操作へ接続し、TV固有の無承認token発行は設けない。offline時のcapabilitiesはplan内actionだけavailableにし、plan snapshotとcached queue pageのみ読む。

## 5. 改訂後の Phase 1 の作業単位

以下は次工程のファイル所有予約であり、今回これらのファイルを作成・変更したという意味ではない。新package/テスト名を含む受入commandは実装後に実行する。Phase 0の生成器fixtureを通した後、P1-01でschemaとportを固定し、P1-02/03を土台に分岐する。Phase 1では全機能の実装完了を要求せず、未実装operationもregistryに登録してcapability_unavailableを同形で返す。再生縦切りはPhase 2、機能実装はPhase 3、旧公開APIの完全削除はPhase 5で行う。新契約の公開cutoverまで旧APIを製品として二重提供しない。

**所有規則:** `api/**` と全生成物はP1-01担当だけが編集する。新生成物は `api/generated/go/**`, `api/generated/swift/**`, `api/generated/ts/**`, `api/generated/c/**`, `api/generated/registry/**` に集約し、他担当はimportするだけ。既存のgenerated client/wailsjsはこの段階で手修正しない。各下表directoryは再帰的に単一担当。repository rootだけは表に列挙した直下ファイルをP1-10が独占し、各subdirectoryは個別所有とする。server/は全体をP1-10の一人に留保し、他unitはserver/*.goを一切編集しない。依存先の変更は所有担当へ要求し、自分で越境しない。単独作業でも同じ順序を守る。

|単位|所有ファイル・directory（新規も含む）|実装内容と依存|受入command・成立条件|
|---|---|---|---|
|P1-01 契約・生成|`api/**`、`tools/apigen/**`（`main.go`, `registry_test.go`, `exposure_test.go`）。生成設定/fixtureはapi/配下|Phase 0のnullable/action oneOf選択を反映。全operation、x-transports/scopes/capabilities/call-class、error、named result、50 event対応、59field fixture。生成再現性と未定義参照を検査|`go test ./tools/apigen -run 'TestContractCompleteness\|TestGeneratedReproducibility\|TestExposure'`。生成物変更はこの担当だけ。fixture上の省略/null/set、未知kind、2^53超を往復|
|P1-02 共通実行境界|`internal/apicore/**`（`registry.go`, `principal.go`, `request.go`, `errors.go`, `capabilities.go`, `context.go`, 各test）|P1-01後。明示registry、principal、transport許可、request deadline/cancel、capability、型付きerror。local管理scopeをdeviceに付与しない|`go test ./internal/apicore -run 'TestRegistry\|TestPrincipal\|TestCallClass\|TestCapability\|TestError'`。scope/default grant/対象engine制約と全transport同一code|
|P1-03 repository seamと保存方式|`internal/repository/**`（`repository.go`, `snapshot.go`, `commit.go`, `recovery.go`, `commit_test.go`, `benchmark_test.go`）、`internal/store/**`（既存 `store.go`, `store_test.go`）|P1-01/02後。ReadSnapshot/Commit interface、immutable read、generation/checksum、atomic transaction、secret参照、実装選択の測定。既存storeを新repositoryへのadapterにする|`go test ./internal/repository ./internal/store -run 'TestAtomicCommit\|TestCrashRecovery\|TestImmutableRead\|TestStoreAdapter'`。別途 `go test ./internal/repository -run '^$' -bench 'BenchmarkCommit\|BenchmarkSnapshot' -benchmem`。entity/log/receipt/outboxの全旧又は全新|
|P1-04 一回移行|`internal/migration/**`（`legacy.go`, `identities.go`, `history.go`, `settings.go`, `migration_test.go`）|P1-03後。legacy入力を新DTO/repositoryへ変換。F01–59、A04a–g、A05/A06、backup/issue/marker。実データは複製で検証|`go test ./internal/migration -run 'TestMigrationAllFields\|TestCodeOnlySettingsMigration\|TestMigrationRootsAtomicity\|TestMigrationIdempotency'`。baseと未解決履歴保持、同じ入力の再実行不変|
|P1-05 application facade|`internal/application/**`（`facade.go`, `ports.go`, `projections.go`, `operations.go`, `facade_test.go`）|P1-01/02/03後。registry handler→Go service port→共通projection一箇所。既存App呼出しはP1-10がport実装。legacy mapをtransportへ返さない|`go test ./internal/application -run 'TestFacadeProjection\|TestRequestEffects\|TestCapabilityUnavailable'`。fakeサービスでTrack/Settings/Job/errorが共通DTOになる|
|P1-06 Job基礎|`internal/jobs/**`（`service.go`, `runner.go`, `results.go`, `service_test.go`）|P1-02/03後。durable受理、元scope＋owner、cancelling/partial/interrupted、item page、runner adapter port。個別CD/MTP/normalise改修はPhase 3|`go test ./internal/jobs -run 'TestJobLifecycle\|TestJobCancellation\|TestTypedResults\|TestJobRestart'`。request取消とJob取消を分離、artworkWarning/libraryOnly保持|
|P1-07 event/outbox基礎|`internal/events/**`（`envelope.go`, `broker.go`, `outbox.go`, `cursor.go`, `broker_test.go`）|P1-02/03後。三lane、権限付きsubscription、bounded buffer、closeによるresync、pending directive snapshot、ack保存port|`go test ./internal/events -run 'TestLaneIsolation\|TestOverflowRecovery\|TestDirectiveOutbox\|TestCursorBindingsAndDecimals'`。通知喪失でもdurable directiveを失わない|
|P1-08 HTTP/local IPC|`internal/apihttp/**`（`router.go`, `auth.go`, `sse.go`, `router_test.go`）、`internal/localipc/**`（`server.go`, OS別ACL実装、`server_test.go`）|P1-02/05/06/07後。生成registryから許可routeのみ構成、TLS spikeの決定を注入、JSON error、SSE、byte adapter port、local IPC。pairingの業務実装はPhase 3|`go test ./internal/apihttp ./internal/localipc -run 'TestHTTPExposure\|TestLocalIsolation\|TestFailureEnvelope\|TestSSEDisconnect\|TestLocalACL'`。LANにlocal/device管理routeなし。ACL試験は実行OSで追加|
|P1-09 native/Wails wrappers|`internal/nativebridge/**`（既存dispatcher/envelope/dialogsと新tests）、`internal/wailsapi/**`（新 `facade.go`, `facade_test.go`）、`cmd/uxcore/**`（既存 `main.go`, 手書き `uxcore.h` は生成headerをincludeする薄いwrapper）|P1-02/05/06/07後。reflection廃止、Invoke/Subscribe/Unsubscribe/CancelRequest、callback lifetime、ABI wrapper。公開DTOはapi/generatedのみ|`go test ./internal/nativebridge ./internal/wailsapi -run 'TestRegistryDispatch\|TestCancellation\|TestDialogClose\|TestCallbackBarrier'`。Go部分をfake platformで検証。C/Swift layoutはPhase 0の実験commandをP1-01担当が固定|
|P1-10 既存Go接続・bootstrap統合|`server/**` 全体、root直下 `main.go`, `asset_handler.go`, `go.mod`, `go.sum`, `main_licence_list_test.go`、`src/renderer/index.html` のdirectory所有（このPhaseで他ファイルは変更しない）|P1-03のport形確定時に依存module更新を先行、その後P1-04–09を統合。既存Appにfacade port、storeの単一repository注入、bootstrap/GUI/headless/capability接続。serverの物理分割はしない。ライセンス既知別件も解消|`go test ./server -run 'TestRepositoryBoundary\|TestFacadeWiring\|TestNoLegacyWritesOutsideCommit'`、`go test . -run TestLicenceListContainsAllLinkedModules`、`go build ./...`。新API経路で途中保存と任意App公開が無い|
|P1-11 三transport parity|`internal/contracttest/**`（`parity_test.go`, `fault_test.go`, `exposure_test.go`）。fixtureはapi/をread-only参照|P1-08/09/10後。同じfake repository/clock/engineへ同じrequestを流し、result/effect/event/errorを比較。schema/生成物への修正はP1-01だけ|`go test ./internal/contracttest -run 'TestTransportParity\|TestExposureParity\|TestCrashCommitParity'`。x-transports射影一致、local漏出ゼロ、restart後receipt一貫|

P1-10が変更する既存保存接続ファイルは、少なくとも `server/app_apierror.go`, `app_library.go`, `app_remote_lyrics_playlists.go`, `app_youtube_playlist.go`, `app_song_metadata.go`, `app_scanner.go`, `app_sync_reachability.go`, `app_playlist.go`, `app_queue.go`, `app_remote.go`, `app_queue_sync.go`, `app_artwork.go`, `app_remote_play_event.go`, `native_ui_api.go`, `app_audio.go`, `app_cdrip.go`, `app_embed_native.go`, `app_sync_assets.go`, `app_sync_unified.go`, `app_settings.go`, `app.go`, `app_sync_auto.go`, `app_perf.go`, `app_serve.go`, `app_sidecar.go`, `app_collection_shuffle.go`, `app_normalize.go`, `app_youtube.go`, `app_sync.go`（この列の省略名はすべてserver/配下）である。現在のstore参照を持つ集合をソース検索で固定した。追加の `server/api_facade.go`, `server/api_repository.go`, `server/api_boundary_test.go` も同じP1-10所有。pairing/handoff/remote bootstrapに必要な他serverファイルもこの担当のみが編集できるため、同じserver/*.goへ二unitが書くことはない。新API経路ではlegacy serviceによる複数Saveを明示的request-scoped unit-of-workへ収集し、一回commitする。グローバルな「現在transaction」やgoroutine-local推定は使わず、legacy adapterにtransaction handleを渡す。旧呼出しが同時に別repositoryへ書く構成は禁止する。

依存順は P1-01 → P1-02/03 → P1-04/05/06/07 → P1-08/09 → P1-10統合 → P1-11。P1-03の方式選択でmodule変更が必要ならP1-10担当がgo.mod/go.sumだけを先に更新する。P1-11担当はproduct directoryを直さず、失敗fixtureと修正依頼を返す。契約変更が発生した場合はP1-01→影響unitの順で再生成し、各言語で手直ししない。

## 6. 未解決として残すもの

意味・所有者・権限・履歴受理・失効を未決には戻さない。次表は実装方式又は実機上の成立性だけを決める実験である。`api_redesign_research/codegen/` と `api_redesign_research/tls/` は並行作業の所有範囲なので、この文書作成では触れていない。

|実験|判定条件と採用する分岐|残す証拠|
|Go/TS codegen三状態patch＋Swift確認|省略/null/value、空配列、false/0、named union、errorが全言語でlosslessならoptional nullable。いずれかが潰れるならSet/Clear action oneOf。後者も生成できなければaction別named objectに分けたfield操作listを使い、意味を変えず小fixtureで再検証。APIをuntyped mapにしない|spikeのtool version、schema、golden往復fixture、4 OS compile結果。採択後api/openapi.yamlへ一方式だけ転記|
|TLS server spike|自己署名pin＋TLS＋SSE＋Rangeが標準Go listenerで成立すれば採用。証明書更新/listener設定だけの問題ならそのadapterを修正。OS直結media経路でpinが成立しなくてもTLSを弱めず、pinned URLSession download-firstを採用。TV listenerのpin/identityが成立しなければTV receiver公開能力はunavailableにし実装を修正してからcutover|正/誤pin、再発行同key、鍵変更、secret送信前失敗、SSEとRangeの接続試験。証明書検証全disableは不採用|
|JSON commit document対SQLite|1万/10万Track、100万history、200件batch、10万queueで同じfixtureを各方式へ適用。JSONのp95 durable commit≤100ms、p99≤500ms、read p95≤20ms、recovery≤5秒、peak追加memory≤256MiBを全て満たし、crash injectionで部分commitゼロならJSON可。一つでも満たさない又はjournal最適化が独自DBに広がるなら限定SQLite。両方式失敗なら内部設計を修正し公開contractは維持|同じ実行機・データ・disk条件、fsyncを含む計時、crash-before/after結果。閾値はこの工程の採否基準であって未測定の性能保証ではない|
|Watch download-firstとWC|実機でhash検証後local再生、background転送、容量不足、期限更新/Range再開、bundle順不同、airplane modeを検証。収まる場合は通常capabilityを広告、容量/実行時間に制約があればmaxQueueEntries/maxOfflineBytesをtarget capabilityで下げて明示失敗。黙って最初の200曲だけを採らない|Watch実機ログ、manifest/receipt、再接続後history/position比較。custom loaderは後回し|
|TV pinned receiverとrelay|実機でcontroller grant、host転送、断線plan-only、host復帰、遅いADTS consumerを確認。成立すればsingle-primary relay、厳密multiroomには拡張しない。公式embed音声tapが使えなければ当該relay source capability_unavailable|TV/phone/hostの共通requestId/epoch trace、frame境界と切断後復旧|
|C ABIと取消寿命|C/Swiftのsizeof/align/offsetof、callback thread、取消→late completion、shutdown drain、capacity境界を最小fixtureで検証。layout不一致なら固定幅手書きABI＋生成DTO wrapperへ縮小し、任意C生成器を追加しない|生成header fingerprint、layout golden、メモリ検査結果、全対象architectureのcompile|
|全scope既定とoffline失効の限界|既定全scopeは変更しない。盗難/侵害された一台からlibrary編集・playlist削除/追加・YouTube追加・履歴汚染・再生妨害まで可能な点をリスクとして記録する。hostの端末別scope縮小、即時revoke、audit、atomic commit/backupで復旧可能性を確保する。defaultを狭める提案は採用しない|既定grant fixtureにlibrary.writeが存在し、local/devices.manage/syncが存在しないこと。scope縮小後の各mutation拒否、revocation後stream閉鎖、変更者を追跡できるaudit|

ネットワークから切り離された端末に、PCでのrevokeを即時伝えることはできない。**即時失効はhost/接続中receiverの認証・lease・commandに適用し、既に取得済みmediaとoffline planの実行を遠隔で即時消去したとは約束しない。** offline planは30日/credential期限の短い方、外部controller grantは5分で自然失効する。これはtoken365日＋即時revokeを緩めるserver側猶予ではない。cutover試験では失効した端末の再接続を即拒否し、outboxを勝手に受理しないことを確認する。真正履歴が未送信のまま残る場合は再ペア後にlocal管理者がorigin継続を承認してから輸入し、偽originを通さない。

全scope既定は「ライブラリの変更権限を通常端末に与える」という製品決定に従う。一方、OSの任意ファイルアクセス・設定・MTP・終了・他端末の権限管理は引き続きlocal専用である。長期offline時に古いplanと別targetが同時に鳴る可能性は、ネットワーク分断中の停止確認不能としてUIに表示し、strict multiroom/世界全体のexactly-once発音を約束しない。同一target上の二重sessionはC11のslot/fencingで拒否する。

### 6.1 最終照合表

「処置済み」はこの文書で契約上の行先と意味を決めた件数であり、実装・テスト済み件数ではない。§1.2/§1.3は旧名を一行ずつ照合する。§1.4は6親項目に加え設定7キーをA04a–gへ展開したが、306件へ水増ししない。原案の既対応236件は既存対応を継承し、変更されたoperationは§4で上書きする。

|source list|sol-reviewの件数|本書で処置済み|行先|
|---|---:|---:|---|
|§1.1 LAN登録path|25|25|§3.2で原案§4.4を継承、§4の新operationへ改訂|
|§1.1 tvOS method/path|3|3|C01/C02/C12と§4のTV subset。identity/state/commandを同一契約へ|
|§1.1 App exported method|155|155|§3.2で原案§4.5全対応を継承、§4 registryへのみ公開|
|§1.1 C ABI|14|14|§3.2のbootstrap4＋invoke/completion3＋event1＋dialog2＋高速2＋catalogue1＋free1|
|§1.2 Go-emitted events|44|44|E01–E44|
|§1.2 renderer-only listeners|6|6|E45–E50|
|§1.2 イベント合計|50|50|§1 個別行（50/50）|
|§1.3 保存field（既対応39＋未対応20）|59|59|F01–F59（59/59）、C06|
|§1.1 母集合合計（イベント小計を二重計上しない）|306|306|25＋3＋155＋14＋44＋6＋59|
|§1.1 未対応だった項目|70|70|E01–E50＋C06列挙の20field|
|§1.4 追加欠落|6|6|A01–A06。A04の7キーも7/7個別処置|
|§4.2 P0|2|2|C01–C02|
|§4.2 P1|7|7|C03–C09|
|§4.2 P2|4|4|C10–C13|
|§4.2 全行|13|13|13/13、各DTO・遷移・code・受入試験を指定|
- 2026-11-11 追記: `SyncPlaylistPayload` に `entries`（`PlaylistEntry` の配列、position 順、maxItems 5000、`value.entryCount` と一致）を追加。playlist の entries を同期 payload で運ぶための契約変更（p4-s1 DESIGN.md「二台での検証で見つかったこと」）。

# P3-00 旧機能カバレッジ台帳の報告

2026-11-03。調査 HEAD：`b4f74ddeb4d656edc7ea147e0af8c618945fdbda`、branch：`feature/native-mac-bridge`。作業前 `git status --short` は空。今回の変更は `internal/contracttest/ledger_test.go` と本ディレクトリだけで、製品動作・API・依存 module は変更していない。

## 結果と測定上の差異

旧項目 369 行を対応付けた。通常モードの台帳テストと `go vet ./internal/contracttest` は成功。GAP は 7 種類・15 行、削除は 26 行。reverse coverage は旧項目が対応する 95 operation と、明示した新規 48 operation で全 143 operation を覆う。

依頼文は 148 operation としているが、実際の paths と生成 registry はともに **143**。単純な `rg '^\s*operationId:'` の 148 行には schema の **field 定義 5 行**も混ざる（OpenAPI の 11286、15460、17733、22973、23922 行）。値を持つ path operation のみを数えると 143 であり、未対応の 5 operation を捏造していない。README §1.1 の簡素化を優先した現状として P1-01 が確認すること。

facade には 91 handler、transport 専用の `readMedia`/`subscribeEvents` が 2 handler ある。registry にだけある残り 50 operation は handler 自体がまだない。加えて Library/Playlist/Pairing/Platform/Sync port は未配線、Device は identity だけ、Media の download/evict は unavailable。`getCollectionPreferences`/`setCollectionPreferences` も facade 未登録であり、Playback 全般が配線済みという説明だけでは扱いが漏れる。`CollectionResolver` は `server/apiruntime_playback.go:238` の Options に設定されていない。これらを units.md に割り当てた。

`done` は Phase 1–2 が対応する型・境界・core を既に持つという意味。ホスト音声 executor は製品で nil のままであり、Swift/TS の実接続と旧 API 削除は Phase 4/5。**このテストは参照先と網羅性を検証し、全機能 fixture の実装成功を代用しない**。P3-16 は各 unit の型付き fixture を旧名に照合し、最後に strict を有効化する。

## source ごとの処置

以下は `python3 progress/api-redesign/p3-00/audit.py` の集計。LAN には 25 path と loopback `/embed` を含める。`/file` と `/file/` は同一 handler でも別行である。

|source|operation|event|schema|transportInternal|deleted|合計|
|---|---:|---:|---:|---:|---:|---:|
|lanRoute|25|0|0|0|1|26|
|tvosRoute|0|0|0|0|3|3|
|appMethod|132|0|0|16|7|155|
|cAbi|0|0|0|11|3|14|
|event|1|33|0|5|5|44|
|rendererListener|0|0|0|4|2|6|
|dto|7|0|71|2|2|82|
|musicApi|31|3|0|2|3|39|

DTO の不足を隠さないため、型名は存在していても旧情報の行先が不足する DTO 行は `operation`＋`GAP:` にした。event の `lyrics-added-notification` は E13 の指示どおり `importLyrics` の Job 結果へ移した。`transportInternal` は削除と区別し、すべて理由を残した。

## 全 GAP 行と契約案

GAP は削除の代わりに不足を記録する仮 ID である。P1-01 が既存 result schema の拡張で解決する場合は、新 operation を増やさず当該 GAP を既存 target に置換できる。以下の request/result は提案であり api/** は変更していない。Job の即時応答は共通 `Job`、最終結果と item は閉じた named union に加える。すべて成功時は既存の OperationResponse envelope を使う。

|source|legacyName|legacyRef|GAP（下表の契約案）|unit|
|---|---|---|---|---|
|lanRoute|`/v1/remote/youtube/resolve`|`server/app_remote_youtube.go:17`|`GAP:resolveYouTubeMetadata`|P3-12|
|appMethod|`AudioLiveLoudnessCorrectionGain`|`server/app_live_loudness.go:50`|`GAP:getPlaybackGainDiagnostics`|P3-04|
|appMethod|`GetPerformanceSnapshot`|`server/app_perf.go:24`|`GAP:getPerformanceDiagnostics`|P3-11|
|appMethod|`GetSongMetadata`|`server/app_song_metadata.go:189`|`GAP:inspectTrackTagComparison`|P3-03|
|appMethod|`GetYouTubeEmbedLoudness`|`server/app_youtube.go:313`|`GAP:getYouTubeLoudnessDiagnostics`|P3-12|
|appMethod|`GetYouTubeInfo`|`server/app_youtube.go:23`|`GAP:resolveYouTubeMetadata`|P3-12|
|appMethod|`MTPFetchDeviceInfo`|`server/app_mtp.go:23`|`GAP:getMtpDeviceInformation`|P3-09|
|dto|`server.PerformanceSnapshot`|`server/app_perf.go:13`|`GAP:getPerformanceDiagnostics`|P3-11|
|dto|`server.SongMetadataFileInfo`|`server/app_song_metadata.go:51`|`GAP:inspectTrackTagComparison`|P3-03|
|dto|`server.SongMetadataSnapshot`|`server/app_song_metadata.go:71`|`GAP:inspectTrackTagComparison`|P3-03|
|dto|`server.SongMetadataSongSnapshot`|`server/app_song_metadata.go:60`|`GAP:inspectTrackTagComparison`|P3-03|
|dto|`server.YouTubeEmbedLoudness`|`server/app_youtube.go:305`|`GAP:getYouTubeLoudnessDiagnostics`|P3-12|
|dto|`youtube.CaptionTrackInfo`|`internal/youtube/youtube.go:59`|`GAP:listYouTubeCaptionTracks`|P3-12|
|dto|`youtube.YouTubeVideoInfo`|`internal/youtube/youtube.go:22`|`GAP:resolveYouTubeMetadata`|P3-12|
|musicApi|`getPerformanceSnapshot`|`src/renderer/js/core/bridge.ts:166`|`GAP:getPerformanceDiagnostics`|P3-11|

### GAP:getPlaybackGainDiagnostics（P3-04）

- request schema 案：`GetPlaybackGainDiagnosticsRequest{sessionId:SessionId}`。
- result schema 案：PlaybackGainDiagnostics{sessionId,available:boolean,correctionGainLinear?:number,normalisationGainDb?:number,unavailableReason?:string}。有限値のみ、Go が決めた適用値を読む。
- scope：`local`、x-transports：`bridge|wails`、call class：`query`。
- 根拠・閉じ方：PlaybackProcessing は設定 policy だけで適用中 gain を返さない。旧値は diagnostic probe（server/app_live_loudness.go:50）。

### GAP:getPerformanceDiagnostics（P3-11）

- request schema 案：`GetPerformanceDiagnosticsRequest{}`。
- result schema 案：PerformanceDiagnostics{sampledAt:date-time,rssBytes:ByteSize,cpuPercent:number,goHeapAllocBytes:ByteSize,goSysBytes:ByteSize,goroutineCount:integer,libraryTrackCount:integer,sourceStatus:available/unavailable,unavailableReason?:string}。
- scope：`local`、x-transports：`bridge|wails`、call class：`query`。
- 根拠・閉じ方：DiagnosticSnapshot は CPU/RSS/RMS のみ。Go heap/GoSys/goroutine/曲数/取得成否を失わない。getDiagnostics 結果への追補も可。

### GAP:inspectTrackTagComparison（P3-03）

- request schema 案：`InspectTrackTagComparisonRequest{trackIds:TrackId[1..200]}`。
- result schema 案：TrackTagComparisonPage{revision,items:[TrackTagComparison{trackId,libraryMetadata:TrackMetadata,fileMetadata?:TrackMetadata,mismatches:MetadataField[],mixedFields:MetadataField[],writableFields:MetadataField[],tagWritable:boolean,unwritableReason?:string,fileHasArtwork:boolean,technical:OriginalTechnicalMetadata,bitrateBitsPerSecond?:integer,durationSeconds?:number}],nextCursor?}。raw path は local grant の私有 adapter に留める。
- scope：`library.read`、x-transports：`bridge|lan|wails`、call class：`query`。
- 根拠・閉じ方：TrackMetadataItem には library/file の二系統・mismatch・書込不可理由・bitrate がない。getTrackMetadata 結果への追補が第一候補。

### GAP:getYouTubeLoudnessDiagnostics（P3-12）

- request schema 案：`GetYouTubeLoudnessDiagnosticsRequest{videoId:string}`。
- result schema 案：Job → YouTubeLoudnessDiagnosticsResult{kind:youTubeLoudnessDiagnosticsResult,videoId,status:available/unavailable,effectiveLoudnessLufs?:number,unavailableReason?:string}。公式に提供されない値は unavailable。
- scope：`library.read`、x-transports：`bridge|lan|wails`、call class：`job`。
- 根拠・閉じ方：既存 getYouTubeEmbedLoudness は外部取得を最大 15 秒待つ。公式提供経路の確認を前提とし、非公式 scrape の維持を要求しない。

### GAP:listYouTubeCaptionTracks（P3-12）

- request schema 案：`ListYouTubeCaptionTracksRequest{videoId:string,preferredLanguageCodes?:string[]}`。
- result schema 案：Job → YouTubeCaptionTrackListResult{kind:youTubeCaptionTrackListResult,videoId,status:available/unavailable,tracks:[YouTubeCaptionTrack{captionId,languageCode,label,kind:manual/automatic,isAuto:boolean,priority:integer}],unavailableReason?:string}。内部 index/vssId は opaque captionId に置換。
- scope：`library.read`、x-transports：`bridge|lan|wails`、call class：`job`。
- 根拠・閉じ方：YouTubeResolutionResult.captions:string[] は旧 CaptionTrackInfo の言語・label・manual/auto・選好を表せない。resolveYouTube への typed caption 追補でも解決可。

### GAP:resolveYouTubeMetadata（P3-12）

- request schema 案：`ResolveYouTubeMetadataRequest{url:uri,captionPreference?:string[]}`。
- result schema 案：Job → YouTubeOfficialMetadataResult{kind:youTubeOfficialMetadataResult,videoId,canonicalUrl,title,author?:string,durationSeconds?:number,artwork?:ArtworkDescriptor,description?:string,captions:YouTubeCaptionTrack[],unavailableFields:YouTubeMetadataField[]}。非公式 hubUrl と Format は含めない。
- scope：`library.read`、x-transports：`bridge|lan|wails`、call class：`job`。
- 根拠・閉じ方：現在の YouTubeResolutionResult は videoId/title/canonicalUrl/captions のみ。author/duration/thumbnail/description の公式情報の行先を確定する。resolveYouTube の結果拡張を優先。

### GAP:getMtpDeviceInformation（P3-09）

- request schema 案：`GetMtpDeviceInformationRequest{sessionId:SessionId}`。
- result schema 案：MtpDeviceInformation{deviceId,manufacturer:string,model:string,deviceVersion:string,serialNumber:string,product:string}。hardware identifier を LAN に出さない。
- scope：`local`、x-transports：`bridge|wails`、call class：`query`。
- 根拠・閉じ方：MtpDevice は deviceId/displayName/connected のみ。pkg/mtp/manager.go:59 が返す詳細を listMtpDevices の displayName 一個に潰さない。

## 全削除行と SSoT の根拠

SSoT の README §1/§1.1/§2.1 を優先し、README が採用する contract-decisions のイベント台帳 E01–E50・補助入口 A01・ABI 方針を根拠とする。astra-proposal §4.5 は contract-decisions §3.2 が明示的に継承する旧名対応としてのみ使用した。YouTube の公式 resolve/register/playlist import は削除せず、非公式 direct stream だけを削除にした。

|source|legacyName|legacyRef|削除理由・SSoT|
|---|---|---|---|
|lanRoute|`/embed`|`server/embed_host.go:129`|contract-decisions §3.1 A01：旧 loopback HTML 入口を削除し beginEmbedSession の localDocumentHandle へ統一|
|tvosRoute|`/v1/identity`|`UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:102`|README §1.1：TV は executor 専用で制御は常にホスト経由。独立 receiver HTTP と control token を廃止|
|tvosRoute|`/v1/remote/command`|`UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:134`|README §1.1：TV は executor 専用で制御は常にホスト経由。独立 receiver HTTP と control token を廃止|
|tvosRoute|`/v1/remote/state`|`UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:107`|README §1.1：TV は executor 専用で制御は常にホスト経由。独立 receiver HTTP と control token を廃止|
|appMethod|`ConsumePendingIntent`|`server/app_park.go:259`|README §2.2・contract-decisions §3.2・astra-proposal §4.5：park の文字列 intent replay を廃止し Go session snapshot から復帰|
|appMethod|`GetArtworkAsDataURL`|`server/app_settings.go:55`|README §2.1・contract-decisions §3.1 A01・§3.2・astra-proposal §4.5：artwork の directory/path/base64 公開を廃止し Asset/Rendition と lease の byte adapter へ統一|
|appMethod|`GetArtworkFilePath`|`server/native_ui_api.go:40`|README §2.1・contract-decisions §3.1 A01・§3.2・astra-proposal §4.5：artwork の directory/path/base64 公開を廃止し Asset/Rendition と lease の byte adapter へ統一|
|appMethod|`GetArtworksDir`|`server/app_settings.go:49`|README §2.1・contract-decisions §3.1 A01・§3.2・astra-proposal §4.5：artwork の directory/path/base64 公開を廃止し Asset/Rendition と lease の byte adapter へ統一|
|appMethod|`LoadLibrary`|`server/app_playlist.go:21`|contract-decisions §1 E11・§3.2：全件 emit 専用 API を廃止し listTracks と snapshotCursor で初期読込|
|appMethod|`RequestInitialLibrary`|`server/app_playlist.go:71`|contract-decisions §1 E11・§3.2：全件 emit 専用 API を廃止し listTracks と snapshotCursor で初期読込|
|appMethod|`ResolveYouTubeStreamURL`|`server/app_youtube.go:290`|README §1：YouTube は公式再生のみ。非公式 direct stream URL の抽出を廃止|
|cAbi|`uxm_call`|`cmd/uxcore/uxcore.h:14`|README §2.1・contract-decisions §3.2：reflection method 名呼出し／catalogue を廃止し明示 registry の非同期 invoke・capabilities へ統合|
|cAbi|`uxm_call_async`|`cmd/uxcore/uxcore.h:15`|README §2.1・contract-decisions §3.2：reflection method 名呼出し／catalogue を廃止し明示 registry の非同期 invoke・capabilities へ統合|
|cAbi|`uxm_catalogue`|`cmd/uxcore/uxcore.h:22`|README §2.1・contract-decisions §3.2：reflection method 名呼出し／catalogue を廃止し明示 registry の非同期 invoke・capabilities へ統合|
|event|`load-library`|`server/app_playlist.go:30`|contract-decisions §1 E11：初期読込は listTracks と snapshotCursor、二重の全件 payload を廃止|
|event|`remote-command`|`server/app_remote.go:604`|contract-decisions §1 E30：commandPlayback が Go で裁定し UI 委譲を廃止|
|event|`remote-play-song`|`server/app_remote.go:639`|contract-decisions §1 E32：replaceQueue と commandPlayback の typed command へ移設|
|event|`show-notification`|`server/app_cdrip.go:163`|contract-decisions §1 E36：ApiError・typed Job result・CommandReceipt から UI が通知文を生成|
|event|`youtube-link-processed`|`server/app_youtube.go:169`|contract-decisions §1 E43：registerYouTube の Track 結果と library.tracksChanged に統合|
|rendererListener|`app-info-response`|`src/renderer/js/core/bridge.ts:287`|contract-decisions §1 E45：Go emit のない旧 listener を削除し getIdentity/getDependencies へ置換|
|rendererListener|`force-reload-playlist`|`src/renderer/js/core/bridge.ts:293`|contract-decisions §1 E46：旧 listener を削除し library.playlistChanged で失効|
|dto|`nativebridge.catalogueEntry`|`internal/nativebridge/dispatcher.go:19`|README §2.1・contract-decisions §3.2：reflection catalogue を廃止し registry/capabilities へ統合|
|dto|`youtube.Format`|`internal/youtube/youtube.go:35`|README §1：YouTube は公式再生のみ。抽出用 itag/音声動画 format DTO を廃止|
|musicApi|`getArtworksDir`|`src/renderer/js/core/bridge.ts:138`|README §2.1・contract-decisions §3.1 A01・§3.2・astra-proposal §4.5：artwork の directory/path/base64 公開を廃止し Asset/Rendition と lease の byte adapter へ統一|
|musicApi|`loadLibrary`|`src/renderer/js/core/bridge.ts:57`|contract-decisions §1 E11・§3.2：全件 emit 専用 API を廃止し listTracks と snapshotCursor で初期読込|
|musicApi|`onForceReloadPlaylist`|`src/renderer/js/core/bridge.ts:291`|contract-decisions §1 E46：旧 listener を削除し library.playlistChanged で失効|

`/wear`、`wearAuthToken`、`syncAuthTokens` は inventory の今回の 369 個の**項目名**には存在しない。旧保存キー等として見つかっても復活させない。件数維持のために架空の source 行を追加していない。テストはこれらを含む target を拒否し、legacyName に現れた場合は deleted 以外を拒否する。

## 実装単位の要約

詳細な operation・旧コード・新 package・collection・依存・契約前提・fixture は [units.md](units.md)。各 service は専有 package だけを編集し、Library/Platform の composite adapter と facade/runtime 接続は P3-16 が独占する。保存配置が未定のものは P1-01/orchestrator の変更待ちとし、独自 schema/store を増やさない。

|unit|担当|既存 operation 数|
|---|---|---:|
|P3-01|ライブラリ読取・順序・CollectionResolver|13|
|P3-02|scan/import/delete Job|3|
|P3-03|metadata/tags/artwork|4|
|P3-04|loudness/normalise|2|
|P3-05|lyrics|4|
|P3-06|playlists/recommendation|10|
|P3-07|pairing/TLS/credentials|10|
|P3-08|Sync runner/owner proposal/policy|5|
|P3-09|MTP|10|
|P3-10|CD|5|
|P3-11|file selection/diagnostics/shutdown|6|
|P3-12|YouTube 公式|6|
|P3-13|download/prefetch/evict/cache|5|
|P3-14|relay|4|
|P3-15|upload|4|
|P3-16|application 合成・移行・全 fixture 照合|1|
|P3-17|device/discovery/network/sidecar|7|
|P3-18|Sync snapshot/delta/import/ack|5|

合計 104 operation。残る 39 operation は Phase 1–2 の既存責任範囲で、再実装しない。GAP 解消後に追加される契約はこの数にまだ含めない。pairing と device、Sync wire と runner、media download と upload/relay を分け、一回の作業で独立 package を扱える大きさにした。

## 新規 operation の根拠

`new-operations.txt` は未対応操作の逃げ道ではなく、同等の旧**公開**照会・命令がない契約を明示する allowlist である。旧内部の処理を再利用するものも、公開 lifecycle 自体が新設ならここへ分類した。例えば旧 multipart import の後継である create/write/commitUpload は ledger の sync import 行へ対応付け、allowlist に入れていない。cancelUpload は新しい再開可能 upload の取消として新規である。

|担当|新規 operation|旧公開操作がない理由|
|---|---|---|
|done|`ackOfflinePlaybackPlan`、`activateOfflinePlaybackPlan`、`attachPlaybackEngine`、`claimPlaybackTarget`、`closePlaybackSession`、`createOfflinePlaybackPlan`、`detachPlaybackEngine`、`editQueue`、`getCapabilities`、`getJob`、`getOfflinePlaybackPlan`、`listJobItems`、`listJobs`、`listOfflinePlanEntries`、`listOfflinePlanTransitions`、`listPlaybackDirectives`、`listPlaybackSessions`、`readEventBatch`、`retireOfflinePlaybackPlan`、`subscribeEvents`|明示 session/engine/offline の lifecycle、recovery paging、Job/event/capability 照会は新契約。旧 event の名前だけの listener は同等 operation ではない|
|P3-01|`getAlbum`、`getArtist`、`getLibraryRoots`、`getTrack`、`listAlbumTracks`|旧全件 library/collection 表示にはない resource 単体照会・album track paging・roots 照会|
|P3-05|`exportLyrics`|旧 put/import と別の text asset export|
|P3-06|`removePlaylistEntry`|旧公開操作に単一 entry の削除はない|
|P3-07|`cancelPairingInvitation`、`getPairingInvitation`、`getPairingSession`、`listPairingInvitations`、`revokeDevice`、`rotateCredential`|招待照会/一覧/取消と credential rotation/revoke を新たに明示|
|P3-08|`getSyncPolicy`、`proposeSyncMutation`、`setSyncPeerAuthorisation`、`setSyncPolicy`|owner proposal・peer 許可・sync policy の独立操作は新設|
|P3-11|`getLocalInstanceStatus`|旧 C bootstrap の instance lock 情報と別の typed local instance 状態照会|
|P3-13|`evictCache`、`getCache`、`setCachePolicy`|旧 auto sync 内部処理から独立した cache 照会/設定/明示 eviction|
|P3-14|`createRelay`、`listRelays`、`stopRelay`|旧 readRelay に対する source の create/list/stop の明示 lifecycle は新設|
|P3-15|`cancelUpload`|旧 multipart import に存在しない resumable upload の明示 cancel|
|P3-16|`importLegacyDevicePreferences`|端末固有 preference の一回 migration を新公開|
|P3-17|`updateDevice`|旧公開 method にない個別 device の管理更新|
|P3-18|`listSyncChanges`|旧全件 snapshot と別の継続 delta 照会|

## 抽出・再現コマンド

件数と一覧は手で数えず、以下を repository root で実行した。build_ledger.py は標準ライブラリだけで inventory の表から全項目名と file:line を抽出し、明示対応表に欠落/余剰があれば失敗する。audit.py は読取り専用で reverse coverage、unit の一意所有、units.md の operation 集合も照合する。さらに現在の旧実装から LAN path/handler・App method・C ABI・tvOS route・event emit・renderer-only listener・musicApi の集合を抽出し、全 DTO の宣言を照合する（Phase 5 で旧実装を削除した後は Go の台帳テストを使う）。台帳テストは生成スクリプトに依存せず、独立に inventory の全項目名と counts を検証する。

```sh
python3 progress/api-redesign/p3-00/build_ledger.py
python3 progress/api-redesign/p3-00/audit.py
rg -n 'mux\.HandleFunc\(' server/app_pairing.go server/app_remote.go server/app_sync.go server/app_local.go | wc -l
rg -n '^func \([^)]*\*?App\) [A-Z]' server -g '*.go' -g '!**/*_test.go' | wc -l
rg -n 'uxm_[a-z_]+\(' cmd/uxcore/uxcore.h | wc -l
rg -n '^  \w+: ' src/renderer/js/core/bridge.ts | wc -l
rg -n '^      operationId: ' api/openapi.yaml | wc -l
rg -n '^\s*operationId:' api/openapi.yaml | wc -l
```

```text
LAN 登録 25 / App method 155 / C ABI 14 / musicApi 39
値付き path operationId 143 / schema field 定義を含む単純 grep 148
旧実装の集合差分: 全 source で空（DTO は全 82 宣言の存在を照合）
source	operation	event	schema	transportInternal	deleted	total
lanRoute	25	0	0	0	1	26
tvosRoute	0	0	0	0	3	3
appMethod	132	0	0	16	7	155
cAbi	0	0	0	11	3	14
event	1	33	0	5	5	44
rendererListener	0	0	0	4	2	6
dto	7	0	71	2	2	82
musicApi	31	3	0	2	3	39
旧項目=369; registry=143; OpenAPI=143; 旧 operation 対応=95; 新規=48
facade route=91; transport 専用=2; facade 未登録=52; handler 未実装=50
GAP 行=15; GAP 種類=7; 削除=26
```

tvOS/event/rendererListener/DTO は inventory の §2/§5/§5.1/§6.1 の行をコードで抽出した。全 25 path と unique handler 24 は inventory §8.1 と現在の登録を照合し、loopback を別途一行足した。generator の明示対応表を変更する場合は ledger.tsv と units.md も同時に更新する。legacyRef は inventory の記載値を保存しており、現在のコードが動いても勝手に行番号を付け替えない。

## TDD の証拠とコミット案

git commit は今回の環境・依頼に従い行っていない。version のあるファイル、progress/INDEX.md は許可された files 外なので変更していない。下記は orchestrator 向けのコミット案。

### Red

変更：`internal/contracttest/ledger_test.go` のみ。台帳を作る前に実行。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/contracttest -run TestLegacyCoverageLedger -count=1 -v
```

```text
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
=== RUN   TestLegacyCoverageLedger
    ledger_test.go:24: open ../../progress/api-redesign/p3-00/ledger.tsv: no such file or directory
--- FAIL: TestLegacyCoverageLedger (0.00s)
FAIL
FAIL ux-music-sidecar/internal/contracttest 0.543s
FAIL
```

コミット案：`test: 旧機能カバレッジ台帳の契約検証を先に追加`

### Green

変更：`ledger.tsv`、`new-operations.txt`、`build_ledger.py`。上と同じ通常モードのコマンドで成功。実出力：

```text
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
=== RUN   TestLegacyCoverageLedger
    ledger_test.go:111: GAP lanRoute:/v1/remote/youtube/resolve -> GAP:resolveYouTubeMetadata (unit P3-12, server/app_remote_youtube.go:17)
    ledger_test.go:111: GAP appMethod:AudioLiveLoudnessCorrectionGain -> GAP:getPlaybackGainDiagnostics (unit P3-04, server/app_live_loudness.go:50)
    ledger_test.go:111: GAP appMethod:GetPerformanceSnapshot -> GAP:getPerformanceDiagnostics (unit P3-11, server/app_perf.go:24)
    ledger_test.go:111: GAP appMethod:GetSongMetadata -> GAP:inspectTrackTagComparison (unit P3-03, server/app_song_metadata.go:189)
    ledger_test.go:111: GAP appMethod:GetYouTubeEmbedLoudness -> GAP:getYouTubeLoudnessDiagnostics (unit P3-12, server/app_youtube.go:313)
    ledger_test.go:111: GAP appMethod:GetYouTubeInfo -> GAP:resolveYouTubeMetadata (unit P3-12, server/app_youtube.go:23)
    ledger_test.go:111: GAP appMethod:MTPFetchDeviceInfo -> GAP:getMtpDeviceInformation (unit P3-09, server/app_mtp.go:23)
    ledger_test.go:111: GAP dto:server.PerformanceSnapshot -> GAP:getPerformanceDiagnostics (unit P3-11, server/app_perf.go:13)
    ledger_test.go:111: GAP dto:server.SongMetadataFileInfo -> GAP:inspectTrackTagComparison (unit P3-03, server/app_song_metadata.go:51)
    ledger_test.go:111: GAP dto:server.SongMetadataSnapshot -> GAP:inspectTrackTagComparison (unit P3-03, server/app_song_metadata.go:71)
    ledger_test.go:111: GAP dto:server.SongMetadataSongSnapshot -> GAP:inspectTrackTagComparison (unit P3-03, server/app_song_metadata.go:60)
    ledger_test.go:111: GAP dto:server.YouTubeEmbedLoudness -> GAP:getYouTubeLoudnessDiagnostics (unit P3-12, server/app_youtube.go:305)
    ledger_test.go:111: GAP dto:youtube.CaptionTrackInfo -> GAP:listYouTubeCaptionTracks (unit P3-12, internal/youtube/youtube.go:59)
    ledger_test.go:111: GAP dto:youtube.YouTubeVideoInfo -> GAP:resolveYouTubeMetadata (unit P3-12, internal/youtube/youtube.go:22)
    ledger_test.go:111: GAP musicApi:getPerformanceSnapshot -> GAP:getPerformanceDiagnostics (unit P3-11, src/renderer/js/core/bridge.ts:166)
    ledger_test.go:168: legacy rows: map[appMethod:155 cAbi:14 dto:82 event:44 lanRoute:26 musicApi:39 rendererListener:6 tvosRoute:3]; operations: 143; new operations: 48; GAP targets: 15
--- PASS: TestLegacyCoverageLedger (0.10s)
PASS
ok  ux-music-sidecar/internal/contracttest 0.487s
```

コミット案：`docs: 旧機能369項目を契約へ対応付けて不足を明示`

### Refactor と最終検証

変更：`ledger_test.go` に inventory の項目名照合と新規 operation の禁止名検査を追加。`audit.py`、`units.md`、`REPORT.md` で再現コマンド・所有者・不足の根拠を整理。最終実行の実出力：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/contracttest -run TestLegacyCoverageLedger -count=1 -v
```

```text
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
=== RUN   TestLegacyCoverageLedger
    ledger_test.go:120: GAP lanRoute:/v1/remote/youtube/resolve -> GAP:resolveYouTubeMetadata (unit P3-12, server/app_remote_youtube.go:17)
    ledger_test.go:120: GAP appMethod:AudioLiveLoudnessCorrectionGain -> GAP:getPlaybackGainDiagnostics (unit P3-04, server/app_live_loudness.go:50)
    ledger_test.go:120: GAP appMethod:GetPerformanceSnapshot -> GAP:getPerformanceDiagnostics (unit P3-11, server/app_perf.go:24)
    ledger_test.go:120: GAP appMethod:GetSongMetadata -> GAP:inspectTrackTagComparison (unit P3-03, server/app_song_metadata.go:189)
    ledger_test.go:120: GAP appMethod:GetYouTubeEmbedLoudness -> GAP:getYouTubeLoudnessDiagnostics (unit P3-12, server/app_youtube.go:313)
    ledger_test.go:120: GAP appMethod:GetYouTubeInfo -> GAP:resolveYouTubeMetadata (unit P3-12, server/app_youtube.go:23)
    ledger_test.go:120: GAP appMethod:MTPFetchDeviceInfo -> GAP:getMtpDeviceInformation (unit P3-09, server/app_mtp.go:23)
    ledger_test.go:120: GAP dto:server.PerformanceSnapshot -> GAP:getPerformanceDiagnostics (unit P3-11, server/app_perf.go:13)
    ledger_test.go:120: GAP dto:server.SongMetadataFileInfo -> GAP:inspectTrackTagComparison (unit P3-03, server/app_song_metadata.go:51)
    ledger_test.go:120: GAP dto:server.SongMetadataSnapshot -> GAP:inspectTrackTagComparison (unit P3-03, server/app_song_metadata.go:71)
    ledger_test.go:120: GAP dto:server.SongMetadataSongSnapshot -> GAP:inspectTrackTagComparison (unit P3-03, server/app_song_metadata.go:60)
    ledger_test.go:120: GAP dto:server.YouTubeEmbedLoudness -> GAP:getYouTubeLoudnessDiagnostics (unit P3-12, server/app_youtube.go:305)
    ledger_test.go:120: GAP dto:youtube.CaptionTrackInfo -> GAP:listYouTubeCaptionTracks (unit P3-12, internal/youtube/youtube.go:59)
    ledger_test.go:120: GAP dto:youtube.YouTubeVideoInfo -> GAP:resolveYouTubeMetadata (unit P3-12, internal/youtube/youtube.go:22)
    ledger_test.go:120: GAP musicApi:getPerformanceSnapshot -> GAP:getPerformanceDiagnostics (unit P3-11, src/renderer/js/core/bridge.ts:166)
    ledger_test.go:182: legacy rows: map[appMethod:155 cAbi:14 dto:82 event:44 lanRoute:26 musicApi:39 rendererListener:6 tvosRoute:3]; operations: 143; new operations: 48; GAP targets: 15
--- PASS: TestLegacyCoverageLedger (0.09s)
PASS
ok  	ux-music-sidecar/internal/contracttest	0.448s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/contracttest
```

実出力は空、exit 0。linker の重複 `-lobjc` warning は go test の既存 link 時だけで、検証は成功。

strict と項目名の負例も検証した：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod UXM_LEDGER_STRICT=1 go test ./internal/contracttest -run TestLegacyCoverageLedger -count=1 -v
```

```text
    ledger_test.go:180: strict ledger has 15 unresolved GAP targets
--- FAIL: TestLegacyCoverageLedger (0.09s)
FAIL ux-music-sidecar/internal/contracttest 0.416s
```

strict は意図どおり exit 1。さらに ledger の `AudioListDevices` 一項目だけを一時的に `InventedLegacyMethod` へ置換し、同じ件数のままでも次の失敗を確認した。実行後は finally で ledger を元の bytes に復元。

```text
    ledger_test.go:75: line 43: legacy item "appMethod:InventedLegacyMethod" is absent from the inventory
--- FAIL: TestLegacyCoverageLedger (0.09s)
FAIL ux-music-sidecar/internal/contracttest 0.417s
```

コミット案：`test: 台帳の項目名と逆方向の網羅性を固定して実装単位を記録`

## ホスト確認・追加判断・残るリスク

ホストでは同じ通常モードの test/vet と audit.py を再実行し、diff が許可された files 内だけであることを確認する。P1-01 の契約追補後、全 GAP を既存/追加 target へ置換して strict の合格を確認する。Phase 3 全体の完了前には units.md の各 fixture と fake provider の証拠を合わせてレビューする。

実機確認は TLS pin/rotation/revoke、OS file dialog と ACL、MTP、CD、official embed/tap/relay、GUI/headless drain、Apple/TS 生成 DTO の compile・各 transport 受信を各 owner とホストに依頼する。本 unit は API の動作を変更していないので、実機試験の成功は主張しない。

追加で判断したこと：旧名は signature 全体でなく method/symbol/property の識別子を採用し、DTO は inventory の package-qualified 名を保持した。bootstrap/dialog/clock/FFT は ABI 内部として扱い、旧 reflection call/call_async/catalogue は削除とした。`SongFinished`/`QueueAdvanceFinished` は ended report へ移し、UI に next の裁定を残さない。typed operation の存在だけで field の欠落を隠さず、metadata/performance/YouTube/MTP/gain の GAP を明示した。GAP 以外でも schema の細部（lyrics translation format、CD failed item 等）は各 unit の fixture で P1-01 と確定する。

リスク：legacyRef は調査時点の行番号なので将来ずれる。inventory の書式を変えた場合は項目抽出テストも明示的に見直す必要がある。`new-operations.txt` の追加は本来の legacy predecessor がないことを人がレビューする。台帳は型名・操作・kind の存在を保証するが、意味の完全一致・fixture の実行結果・製品配線は各 unit の試験が必要。公式 YouTube の metadata/caption/loudness が利用できない場合は型付き unavailable とするか SSoT の明示削除判断が必要で、非公式実装へ戻さない。

P1-01 への依頼：上の 7 GAP の契約裁定、secret/TLS・peer authorisation/Sync checkpoint/ack・sidecar・cache pin/index・upload の x-internal record と collection 配置、必要時の relay event 追補。README §1.1 に反する signature/approval/TV offline/Selection は再導入しない。api/** と生成物は P1-01 が変更する。module の追加・go.mod/go.sum の変更は今回不要であり、必要になった場合は orchestrator に依頼する。

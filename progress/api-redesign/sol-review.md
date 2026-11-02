# API 全面再設計案への反証レビュー

2026-11-02。対象は作業ツリーをそのまま読んだ結果。P = progress/api-redesign/astra-proposal.md、I = progress/api-redesign/inventory.md。以下の P:行番号 / I:行番号はこの二文書への参照である。重大度 P0 は契約凍結を止める設計上の欠落、P1 は切替前に直す事項、P2 は実装前に明文化する事項を示す。実行時の障害発生や攻撃成功を断定する分類ではない。

**結論：共通契約、明示 registry、Go による再生判断、全クライアントの一括切替には賛成する。SQLite、既存 ID の全面再発行、server/ 全廃、全 Job の永続再開までを API 完成の前提にする案には反対する。まず receiver の権威、オフライン状態の再統合、データ項目とイベントの対応を閉じるべきである。** 根拠は P §2、§4、§5、§9 と、本書 §1〜§5。

ソース名を短縮する箇所では、app_*.go は server/ 配下、UXCore.swift は UX-Music-Mac/Sources/Bridge/UXCore.swift、MusicPlayerService.swift / RemoteAPIClient.swift / WatchTransferBridge.swift / TVRelayStreamPlayer.swift は UX-Music-Mobile/UX-Music-Mobile/Services/ 配下、TVRemoteControlServer.swift / TVControlTokenStore.swift は UX-Music-Mobile/UX-Music-TV/ 配下、WatchConnectivityReceiver.swift は UX-Music-Mobile/UX-Music-Watch/WatchConnectivityReceiver.swift を指す。

本レビューは読取りとこの一文書の作成だけを行った。ネットワーク、ビルド、テスト、Xcode、GUI は使わず、ソース・設定・既存文書を変更していない。development スキルを参照したが、今回の明示指示に従い commit、テスト追加、INDEX 更新、分冊、sub-agent 利用は行わない。

## 1. 網羅性の欠落

### 1.1 照合方法と件数

Python の標準ライブラリだけで Markdown の表・ソース宣言を抽出した。LAN は I §1.1〜1.7 の path 列と四つの登録関数の HandleFunc を集合比較した。tvOS は I §2 と respond(to:) の method/path 組を比較。App は非 test の server/*.go にある App receiver の exported 宣言と I §3.1、さらに P §4.5 の旧名を比較した。C ABI は uxcore.h の uxm_* 関数宣言と I §4.2 を比較した。イベントは I §5 と §5.1 の表の第1列を別々に抽出した。

「対応済み」は旧項目から新しい操作・DTO・内部責務又は明示削除へ、提案の記述だけで辿れる場合とした。単なる同名検索にはしていない。例えば route の省略表記を展開し、ABI の call/call_async、completion callback、dialog handler/result の説明も対応として認めた。一方「events を統一する」「settings を型付きにする」だけでは個別項目の disposition を認めない。イベントの旧名は50件とも提案に現れず、旧 event と新 kind/操作の対応が指定されていない。以下のイベント表は**本レビューが補う案**であり、提案に既にある対応として加点していない（P:306、317〜341）。

保存キーは任意 map のため全実データの有限な集合を確定できない（I:1029）。そこで I §3.3、§6.1〜6.2、§7.2〜7.3 が具体名を示す次の59 field pathを固定母集合にした。Song の32キー、artwork の子2キー、設定5キー、analysed 2キー、playcounts 2キー、永続 PlayEvent の10キー、syncArtwork の子4キー、syncPlayCount の子2キーである。root の store 名や DTO の全一時 field を「保存キー」として水増ししない。catalog に残り得る投影キーも母集合に含める。I に無い実装上の設定は §1.4 で別途指摘する。この限定は I の欠落を提案のカバーと取り違えないためである。

|対象|I の項目数|提案の対応確認|未対応・未確定|照合根拠|
|---|---:|---:|---:|---|
|LAN 登録 path|25|25|0|I:19〜73、869。P §4.4。/file と /file/ は登録を別に数える|
|tvOS receiver method/path|3|3|0|I:123〜125。P:219、258|
|App exported method|155|155|0|I:143〜297。P:266〜304。全155宣言の名前と引用位置も一致|
|native C ABI 関数|14|14|0|I:391〜404。P:306。下記の対応を意味として認めた|
|Go emit event 名|44|0|44|I:535〜578。P §5 は topic 方針に留まる|
|renderer だけの listener 名|6|0|6|I:586〜591。削除・UI 内部化の明示が無い|
|具体的な設定・保存 field path|59|39|20|§1.3 の全数台帳。汎用「metadata/settings」を個別型の定義とは数えない|
|**計**|**306**|**236**|**70**|境界別の延べ件数。同じ path の desktop/TV は別契約|

元コードとの機械照合の実出力：

~~~text
LAN source=25 inventory=25 symmetric_difference=[]
App source=155 inventory=155 proposal=155 missing=[]
App declaration citations=155 mismatches=[]
C ABI declarations=14 unique=14
TV routes=3
Go event names=44 renderer-only names=6
Old event name occurrences in proposal=0
~~~

再現の核は次の抽出である。P §4.4 の shorthand 展開、C ABI の意味対応、保存 field の型への割当ては、人手で本文を読んだ判定であり、自動判定と偽らない。

~~~python
methods = re.findall(r'^func \([^)]*\*?App\) ([A-Z]\w*)\(', source, re.M)
inventory_methods = re.findall(r'^\|\x60([A-Z]\w*)\(', section_3_1, re.M)
proposal_methods = set(re.findall(r'\x60([A-Z]\w*)\x60', proposal_section_4_5))
abi = re.findall(r'\b(uxm_\w+)\s*\(', header)
events = re.findall(r'^\|\x60([^\x60]+)\x60\|', inventory_section_5, re.M)
~~~

LAN の25件には移設漏れが無いが、**path の移設と全機能の保存は別**である。例えば file variant は P:245、Sync assets の file/artwork subpath は P:255 に対応する。C ABI も start_gui/run_headless/instance_lock_holder/shutdown の4件は bootstrap、call/call_async/set_async_handler の3件は非同期 invoke と completion、set_event_handler は共通 event、set_dialog_handler/dialog_result は FileSelection の2件、audio_snapshot/audio_fft の2件は高速 ABI、catalogue は registry、free は解放規約へ対応する。14件の機能対応を認めても、新 ABI の署名、shutdown barrier、callback の取消後寿命が完成したことにはならない（cmd/uxcore/uxcore.h:9〜23、P:306）。

### 1.2 全イベントの未対応台帳

以下の新 kind 名はレビュー側の具体案である。Go 内部通知への吸収、明示削除も disposition として記録すればよく、旧名を新 API に残す必要はない。根拠の payload/consumer は I の各行にある。P §5.1 に一律吸収すると、domain event、engine directive、platform action、単なる toast を混同する。

|項目|inventory 位置|なぜ必要か|提案する disposition|
|---|---|---|---|
|album-order-saved|I:535|保存した曲順の確定通知|library.albumChanged＋Album revision|
|app-visibility-changed|I:536|park/復帰を制御|platform 内部通知として明示的に公開契約から除外|
|artwork-changed|I:537|画像キャッシュの更新|library.albumChanged、ArtworkId/rendition の更新|
|audio-default-device-changed|I:538|OS 既定出力の変化|devices.outputsChanged、既定値を含む snapshot|
|audio-devices-changed|I:539|抜去時の UI/再生判断|devices.outputsChanged＋Go の再選択結果|
|audio-playback-finished|I:540|自然終了と next の重複防止|engine report 入力へ内部化し Go の playback transition だけを公開|
|cd-rip-complete|I:541|ライブラリ追加と rip 終了が別|library.changed に統合。Job result と役割を分離|
|cd-rip-finished|I:542|部分失敗、取消、更新 ID|jobs.completed、typed DiscRipResult|
|embed-command|I:543|mute/play/seek の実行指示|engine.directive。一般 UI event と別の ack 必須 lane|
|lan-server-status|I:544|port hopping/到達不能の通知|local.networkChanged。P:325 の topic 一覧に network が無い|
|load-library|I:545|初期全件ロードの置換|明示削除。listTracks と snapshot/watermark を使う|
|loudness-analysis-result|I:546|単一解析の成功/失敗|typed Job item result。legacy analysis event は削除|
|lyrics-added-notification|I:547|import 件数を提示|importLyrics Job result。UI が結果から通知文を作る|
|mtp-device-connected|I:548|device/storages が変わる|devices.mtpChanged。MTP session と storages snapshot を返す|
|mtp-device-disconnected|I:549|進行中 transfer の確定|devices.mtpChanged＋該当 Job failure。二つを因果付ける|
|mtp-download-preprocess|I:550|件数確定前の待機表示|jobs.progress、stage=preparing|
|mtp-download-progress|I:551|byte/item 進捗|jobs.progress、stage=transferring、direction=download|
|mtp-upload-preprocess|I:552|上と同様|jobs.progress、stage=preparing|
|mtp-upload-progress|I:553|上と同様|jobs.progress、direction=upload|
|native-tray-quit|I:554|プロセス終了までの順序|platform action。shutdownLocalInstance の完了と別に定義|
|native-tray-show|I:555|window を表示する必要|platform action。playback topic へ混ぜない|
|normalize-job-finished|I:556|rejected/取消/終了の区別|受理拒否は command error、受理後は jobs.completed|
|normalize-worker-result|I:557|ファイル別の解析/加工結果|Job item result、operation ごとの named union|
|os-media-command|I:558|OS/tray の next 等|Go commandPlayback への内部入力。公開 UI 宛 intent は削除|
|play-counts-updated|I:559|履歴統合後の投影更新|library.statisticsChanged。Track.statistics revision と関連付ける|
|playlists-updated|I:560|一覧再取得の契機|library.playlistChanged/deleted。初期一覧 emit は削除|
|queue-advanced|I:561|前曲の finished/user 判定|playback.transitioned。履歴計上は内部で一度だけ|
|queue-play-embed|I:562|実行主体に再生を依頼|engine.directive、target/sequence を含む|
|queue-state-changed|I:563|全キューと index の反映|queue.changed。大きい queue は revision＋page ref|
|remote-command|I:564|Go inactive 時の UI 委譲|明示削除。常に Go commandPlayback を実行|
|remote-embed-command|I:565|WebView の transport 制御|engine.directive に統一|
|remote-play-song|I:566|Mac の固有 listener が無い|明示削除。TrackId→Go queue/session の command|
|rip-progress|I:567|sector/track の進捗|jobs.progress、typed rip stage|
|scan-complete|I:568|追加と全件ロードが混在|Job terminal＋library.changed、同一 commit revision|
|settings-loaded|I:569|初期状態と変更の区別|初期 emit を削除。getSettings＋settings.changed|
|show-notification|I:570|文字列 toast が業務結果を隠す|汎用公開 event を削除。error/Job/result から UI が表示|
|song-metadata-changed|I:571|tag 更新後の再読取|library.tracksChanged、affected IDs と revision|
|song-metadata-progress|I:572|長時間の tag 操作|jobs.progress|
|songs-deleted|I:573|現在 path payload|library.tracksDeleted、TrackId/tombstone。path は渡さない|
|sync-track-download|I:574|source ID と local ID の関係|jobs.progress/terminal＋availability.changed|
|ux-sync-auto-result|I:575|空き容量不足等で paused|runSync Job result。pauseReason と再開可否を保存|
|ux-sync-transfer-progress|I:576|送受両方向の byte 進捗|jobs.progress、peer/transfer/representation を識別|
|youtube-link-processed|I:577|register の戻り値と重複|公開 event を削除し registerYouTube result と library.changed に統合|
|youtube-playlist-import-progress|I:578|skip 理由を持つ import|importYouTubePlaylist Job progress/result|
|app-info-response|I:586|Go emit の無い死んだ listener|削除を明記。必要な表示は getIdentity/getDependencies|
|force-reload-playlist|I:587|同上|listener 削除。library event による失効処理|
|navigate-back|I:588|domain と関係しない UI action|UI 内部に移設|
|request-mtp-transfer|I:589|UI modal 開始の action|UI 内部へ移設し transferMtpFiles を呼ぶ|
|request-new-playlist-with-songs|I:590|初期選択を伴う dialog|UI 内部へ移設し createPlaylist/addPlaylistEntries|
|show-edit-metadata-modal|I:591|inspector UI の開始|UI 内部へ移設し getTrackMetadata|

### 1.3 設定・保存 field の全数台帳

次表は全59件を重複無しで記載する。「未」は上の未対応20件を示す。対応済み39件も wire の完全 schema が存在するという評価ではない。I の投影キーには未保存の場合もあるため、移行時には永続値か再計算値かを確定する（I:702〜724）。

|項目|inventory 位置|判定・提案中の対応|なぜ必要か・具体的な修正|
|---|---|---|---|
|song.id|I:707|済：P §4.1 TrackId|既存 UUID を保持。全件再発行しない|
|song.path|I:708|済：P:142、311|public から除去。private file locator は保持|
|song.title|I:709|済：P:140|Track.title|
|song.artist|I:709|済：P:140 artists|単独文字列の原文と複数 artist 分解規則を明記|
|song.album|I:709|済：P:140 albumId、163|Album.title へ関連付け|
|song.albumartist|I:709|**未**|track artist と album artist は別。Album.artists を定義し元文字列を保存|
|song.year|I:710|**未**|metadata filter/表示用。year/date の精度と未知値を定義|
|song.trackTotal|I:710|**未**|タグ書戻しで失わない。TrackMetadata.trackTotal|
|song.discTotal|I:710|**未**|同上。discTotal|
|song.trackNumber|I:710|**未**|album 内順序と表示に必須。trackNumber と custom order を区別|
|song.discNumber|I:710|**未**|multi-disc 順序。discNumber|
|song.duration|I:711|済：P:140 durationSeconds|未知/null と有限値を区別|
|song.genre|I:712|**未**|検索/編集の保存項目。TrackMetadata.genres と原文規則|
|song.composer|I:712|**未**|artists へ潰さず composer 欄を定義|
|song.fileType|I:712|**未**|原本の format と選択 rendition の format を分ける|
|song.fileSize|I:713|**未**|原本サイズと転送サイズを分け、decimal byteSize として対応を明記|
|song.sampleRate|I:714|**未**|原本 technical metadata と rendition profile を分ける|
|song.bitDepth|I:714|**未**|PCM 原本の値。不可適用/null を定義|
|song.artwork|I:715|済：P:142、173|asset association へ移す|
|song.artworkId|I:716|済：P:140、142|既存 stem を持つ画像は内容検証後に再関連付け|
|song.hasLocalAudio|I:717|済：P:140 availability|単なる type 判定を file existence/representation 能力へ置換|
|song.type|I:718|済：P:140 TrackSource|file/youtube discriminator|
|song.sourceURL|I:718|済：P:140 canonicalUrl|既に保存した通常 file の provenance URL は private にも保持|
|song.hasVideo|I:718|**未**|公式 embed の video/audio 表示選択を失う。表示 hint か明示削除か決める|
|song.hubUrl|I:718|**未**|現存 field を黙って落とさない。非公式 provider 用なら明示廃止し通常音源を残す|
|song.customOrder|I:719|済：P:164、269|Album track-order として移す|
|song.syncAvailability|I:720|済：P:140|availability projection へ|
|song.syncSourceDeviceId|I:721|済：P:138|originDeviceId/private replica provenance へ|
|song.syncSourcePeerName|I:721|**未**|既知 peer 名と offline 表示名。Device.displayName と参照・削除後の扱いを定義|
|song.syncSourceTrackId|I:721|済：P:138|canonical TrackId に結合する一回移行。原本と独立登録を自動統合しない|
|song.syncArtwork|I:722|済：P:255|Media/Artwork descriptor へ|
|song.syncPlayCount|I:723|済：P:274、335|statistics/history へ。累積 base を別に保持する必要は §5|
|settings.cdRipMode|I:355|済：P:231、233|paranoia/burst の実装語彙と wire mode の対応を定義|
|settings.isShuffled|I:372|**未**|session shuffle と保存済み既定値は別。Settings.playback.defaultShuffle を追加|
|settings.youtubeDownloadQuality|I:373|済：P:233|明示廃止|
|settings.deviceAuthTokens|I:788|済：P:415|key を維持し private record にする|
|settings.syncDeviceId|I:804|済：P:138、415|Device identity への移行はあるが既存値を再発行しない案を推す|
|analysed.score|I:364|済：P:65、227|Go skip score policy へ。選択に使う private statistic を保存|
|analysed.lastSkipped|I:365|**未**|score だけにすると時刻情報を失う。private statistic として移すか非利用を確認して廃止|
|playcounts.count|I:559、684|済：P:274|Track.statistics の累積値|
|playcounts.history|I:559、684|済：P:186、274|履歴の時刻精度・保持数を定義|
|song.artwork.full|I:715|済：P:142、246|元画像 asset/rendition|
|song.artwork.thumbnail|I:715|済：P:142、349|thumbnail rendition。元画像への逆参照を保存|
|PlayEvent.eventId|I:683|済：P:227、335|observationId/origin change ID、dedup 対応表|
|PlayEvent.trackId|I:683|済：P:227|canonical TrackId|
|PlayEvent.matchKey|I:683|**未**|既存履歴を ID へ一回解決する規則が無い。移行時だけ使用し未解決を隔離保存|
|PlayEvent.deviceId|I:683|済：P:227、335|認証 subject と origin を分け、転送 peer が origin を偽造できない規則|
|PlayEvent.playbackSessionId|I:683|済：P:227|session 参照|
|PlayEvent.deviceSequence|I:683|済：P:227|端末単位の dedup sequence|
|PlayEvent.playedAt|I:683|**未**|elapsed だけでは履歴日時を復元できない。occurredAt を observation 入力へ追加|
|PlayEvent.countedAt|I:683|**未**|受理時刻と実再生日時を混ぜない。server appliedAt と移行値を定義|
|PlayEvent.durationPlayedMs|I:683|済：P:227|elapsedSeconds/Milliseconds に単位を固定。elapsed の裸名を避ける|
|PlayEvent.completed|I:683|済：P:227|finishReason へ。自然終了と skip の区別を保存|
|song.syncArtwork.available|I:722|済：P:140、190|availability/MediaResolution|
|song.syncArtwork.endpoint|I:722|済：P:191、255|旧 endpoint を廃止し asset descriptor|
|song.syncArtwork.full|I:722|済：P:142、255|元画像 rendition|
|song.syncArtwork.thumbnail|I:722|済：P:142、255|thumbnail rendition|
|song.syncPlayCount.count|I:723|済：P:274、335|base と event の二重計上を避ける|
|song.syncPlayCount.history|I:723|済：P:186、274|履歴 merge policy を固定|

### 1.4 数表だけでは隠れる追加欠落

|項目|inventory 位置・実装根拠|なぜ必要か|提案する disposition|
|---|---|---|---|
|補助 /embed、safe-artwork、safe-media|I §1.10、§7.6、855〜859。asset_handler.go:18、28、server/embed_host.go:129|LAN25件の外だが Wails/native の表示・再生を支える|P §6.3 の byte adapter と official embed descriptor に対応する旧入口の削除台帳を追加。pprof は diagnostics の管理専用と明記|
|WatchConnectivity の音源・画像・playlist metadata|I:844〜846、WatchConnectivityReceiver.swift:81、93、104|新 DTO が HTTP に載っても Watch transfer metadata/永続 JSON は変わらない|OfflinePlaybackPlan と asset manifest を同じ版で transfer。受領 ack と asset 検証後の plan activation を定義|
|CLI と GUI/headless handoff|I:847、server/app_sync_cli.go:20、43、server/app_handoff.go:65、110、143|identity を TLS に替え local HTTP shutdown を消すと起動時引継ぎも変わる|同一バイナリの authenticated local IPC に status/招待作成/shutdown を実装。--serve を維持し不要 alias は一括削除。別 daemon は作らない|
|inventory に名前が無い設定群|I:1029、P:233。server/app_sync.go:25〜29、app_sidecar.go:17、app_scanner.go:100、app_audio.go:246|syncKnownPeers、syncMinFreeSpaceGB、syncCachePolicy、syncPreferredFormat、remoteDeviceNames、libraryPath、volume は typed Settings/peer store の設計に影響|この7キーを追加台帳へ。同期 credential は private、quota は cache policy、libraryPath は private roots。全キーを settings-keys.ts の9件から推定しない|
|端末固有保存設定|I:442 の保存 consumer。MusicPlayerService.swift:42〜43、TVControlTokenStore.swift:17|repeat/shuffle の UserDefaults と tv_control_token は Go settings 外|初期切替で再ペアを行い TV control token を廃止。playback default の所有者を Go に移し UI の永続 copy は投影とする|
|保存 root と一回 migration marker|I §7.4、app_sync.go:21〜24、app_collection_shuffle.go:9、app_sync_auto.go:586|playcounts-base、playcounts-base-migration、sync-play-events、sync-remote-catalog、collection-shuffle を generic Settings に押込めない|private repository の変換入力として明記。公開 API の互換 lookup として残さない|

上の code-only キーや補助入口は306件に後足ししていない。inventory 自体が完全な設定台帳ではない点を明示し、提案の「全件対応」と「全保存情報保存」を分ける（I:1029、P:262、442）。

## 2. 事実誤認

### 2.1 P §1 の引用63箇所を全件確認

file:line の存在だけでなく、引用範囲の文と実装分岐を読んだ。「一致」は現状の観測の支持であり、そこから SQLite/TLS/UUID が必要という結論の証明ではない。「限定」は範囲又は実行経路を補うべきもの。「誤記」は実際の処理と異なるものを示す。P §1 は全般に正確だが、特に P:16 は Wails で既に Go へ移した部分と non-Wails 分岐を分離しないと移行規模を誤る。

|#|提案位置|確認した引用箇所|結果・修正|
|---|---|---|---|
|D001|P:13|server/app_remote.go:173-198|一致。手書き route / reflection 公開を支持する。registry への変更は妥当な設計判断。|
|D002|P:13|internal/nativebridge/dispatcher.go:27-48|一致。手書き route / reflection 公開を支持する。registry への変更は妥当な設計判断。|
|D003|P:13|cmd/uxcore/main.go:228|一致。手書き route / reflection 公開を支持する。registry への変更は妥当な設計判断。|
|D004|P:13|server/app_native_adapter.go:8|一致。手書き route / reflection 公開を支持する。registry への変更は妥当な設計判断。|
|D005|P:14|server/app_remote.go:256-290|一致。LAN/Sync の投影差は実在。ただし native_ui_api は remoteLibrarySongs を再利用するので「三つの完全な独立実装」とは言わない。|
|D006|P:14|server/native_ui_api.go:11-32|一致。LAN/Sync の投影差は実在。ただし native_ui_api は remoteLibrarySongs を再利用するので「三つの完全な独立実装」とは言わない。|
|D007|P:14|server/app_sync_assets.go:136-154|一致。LAN/Sync の投影差は実在。ただし native_ui_api は remoteLibrarySongs を再利用するので「三つの完全な独立実装」とは言わない。|
|D008|P:15|server/app_queue.go:141-170|一致。active/available、path、CodingKeys の違いを支持。|
|D009|P:15|server/app_remote_queue.go:10-46|一致。active/available、path、CodingKeys の違いを支持。|
|D010|P:15|UX-Music-Mobile/UX-Music-Mobile/Models/Song.swift:12-46|一致。active/available、path、CodingKeys の違いを支持。|
|D011|P:16|server/app_remote.go:547-605|限定。Wails は playback-manager.ts:304〜312、555〜560、593〜595 で既に Go queue へ委譲する。shuffle の手書き本体・解析待ちの多くは non-Wails 分岐。現行 Wails の残件は 460〜477 の availability/download/shuffle preference 等として書き直す。|
|D012|P:16|server/app_remote.go:612-639|限定。Wails は playback-manager.ts:304〜312、555〜560、593〜595 で既に Go queue へ委譲する。shuffle の手書き本体・解析待ちの多くは non-Wails 分岐。現行 Wails の残件は 460〜477 の availability/download/shuffle preference 等として書き直す。|
|D013|P:16|src/renderer/js/features/playback-manager.ts:295-398|限定。Wails は playback-manager.ts:304〜312、555〜560、593〜595 で既に Go queue へ委譲する。shuffle の手書き本体・解析待ちの多くは non-Wails 分岐。現行 Wails の残件は 460〜477 の availability/download/shuffle preference 等として書き直す。|
|D014|P:16|src/renderer/js/features/playback-manager.ts:446-479|限定。Wails は playback-manager.ts:304〜312、555〜560、593〜595 で既に Go queue へ委譲する。shuffle の手書き本体・解析待ちの多くは non-Wails 分岐。現行 Wails の残件は 460〜477 の availability/download/shuffle preference 等として書き直す。|
|D015|P:16|src/renderer/js/features/playback-manager.ts:554-655|限定。Wails は playback-manager.ts:304〜312、555〜560、593〜595 で既に Go queue へ委譲する。shuffle の手書き本体・解析待ちの多くは non-Wails 分岐。現行 Wails の残件は 460〜477 の availability/download/shuffle preference 等として書き直す。|
|D016|P:17|server/app_queue.go:193-215|一致。policy の重複はある。ただし Go の gain 本体は app_queue.go:231〜237 まで追記し、223〜229 の設定読取だけを計算の証拠にしない。|
|D017|P:17|server/app_queue.go:223-229|一致。policy の重複はある。ただし Go の gain 本体は app_queue.go:231〜237 まで追記し、223〜229 の設定読取だけを計算の証拠にしない。|
|D018|P:17|src/renderer/js/features/playback-gain.ts:39-85|一致。policy の重複はある。ただし Go の gain 本体は app_queue.go:231〜237 まで追記し、223〜229 の設定読取だけを計算の証拠にしない。|
|D019|P:17|UX-Music-Mobile/UX-Music-TV/TVPrefetchPlanner.swift:11-14|一致。policy の重複はある。ただし Go の gain 本体は app_queue.go:231〜237 まで追記し、223〜229 の設定読取だけを計算の証拠にしない。|
|D020|P:17|UX-Music-Mobile/UX-Music-TV/TVPlaylistQueueBuilder.swift:16-23|一致。policy の重複はある。ただし Go の gain 本体は app_queue.go:231〜237 まで追記し、223〜229 の設定読取だけを計算の証拠にしない。|
|D021|P:17|UX-Music-Mobile/UX-Music-Mobile/Models/Song.swift:96-108|一致。policy の重複はある。ただし Go の gain 本体は app_queue.go:231〜237 まで追記し、223〜229 の設定読取だけを計算の証拠にしない。|
|D022|P:18|server/app_apierror.go:37-92|一致。JSON/plain text/200+ok:false/method_error の混在を支持。|
|D023|P:18|server/app_sync_assets.go:113-121|一致。JSON/plain text/200+ok:false/method_error の混在を支持。|
|D024|P:18|server/app_sync_assets.go:247-263|一致。JSON/plain text/200+ok:false/method_error の混在を支持。|
|D025|P:18|server/app_remote.go:645-649|一致。JSON/plain text/200+ok:false/method_error の混在を支持。|
|D026|P:18|internal/nativebridge/envelope.go:5-21|一致。JSON/plain text/200+ok:false/method_error の混在を支持。|
|D027|P:18|internal/nativebridge/dispatcher.go:90-103|一致。JSON/plain text/200+ok:false/method_error の混在を支持。|
|D028|P:19|server/app_remote.go:247-253|一致。読取失敗と空、曲無しと歌詞無しが同形になり得る。|
|D029|P:19|server/app_remote_lyrics_playlists.go:53-65|一致。読取失敗と空、曲無しと歌詞無しが同形になり得る。|
|D030|P:19|server/song_lyrics.go:55-63|一致。読取失敗と空、曲無しと歌詞無しが同形になり得る。|
|D031|P:20|server/app_apierror.go:97-146|一致。token 一致と query fallback はあるが scope 判定はこの middleware に無い。例外の local shutdown は 119〜123。|
|D032|P:20|server/app_apierror.go:159-178|一致。token 一致と query fallback はあるが scope 判定はこの middleware に無い。例外の local shutdown は 119〜123。|
|D033|P:21|server/app_pairing.go:92-130|一致。この start/confirm 経路に別の host approval 待ちは無い。QR redeem まで同じ欠陥と一般化しない。|
|D034|P:21|server/app_pairing.go:148-191|一致。この start/confirm 経路に別の host approval 待ちは無い。QR redeem まで同じ欠陥と一般化しない。|
|D035|P:21|server/app_apierror.go:119-123|一致。この start/confirm 経路に別の host approval 待ちは無い。QR redeem まで同じ欠陥と一般化しない。|
|D036|P:22|UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:34-53|一致。NWParameters.tcp と TXT の token を確認。|
|D037|P:23|server/app_remote.go:135-150|一致。平文 listener の Serve と Bearer 読取を確認。TLS 必須かどうかは追加の製品・脅威モデル判断。|
|D038|P:23|server/app_apierror.go:137-146|一致。平文 listener の Serve と Bearer 読取を確認。TLS 必須かどうかは追加の製品・脅威モデル判断。|
|D039|P:24|internal/store/store.go:23-55|一致。mutex 内の I/O と cache map 返却を確認。SQLite でしか解決しないことは示さない。|
|D040|P:24|internal/store/store.go:77-109|一致。mutex 内の I/O と cache map 返却を確認。SQLite でしか解決しないことは示さない。|
|D041|P:24|server/app_settings.go:19-43|一致。mutex 内の I/O と cache map 返却を確認。SQLite でしか解決しないことは示さない。|
|D042|P:24|server/app_apierror.go:164-175|一致。mutex 内の I/O と cache map 返却を確認。SQLite でしか解決しないことは示さない。|
|D043|P:25|pkg/audio/player.go:1492-1536|一致。atomic 読取と LAN の複数 state 読取を確認。ただし audio snapshot 自体も全 field の単一 generation を再検査しておらず、単一 struct atomic publish と同義ではない。|
|D044|P:25|cmd/uxcore/main.go:416-447|一致。atomic 読取と LAN の複数 state 読取を確認。ただし audio snapshot 自体も全 field の単一 generation を再検査しておらず、単一 struct atomic publish と同義ではない。|
|D045|P:25|server/app_remote.go:458-503|一致。atomic 読取と LAN の複数 state 読取を確認。ただし audio snapshot 自体も全 field の単一 generation を再検査しておらず、単一 struct atomic publish と同義ではない。|
|D046|P:26|server/app_remote_relay.go:213-239|一致。4096 byte buffer は最大 read 単位で、毎回4096 byteではない。default 分岐が無通知 drop。|
|D047|P:27|UX-Music-Mac/Sources/Bridge/UXCore.swift:90-120|一致。Swift の取消は pending continuation の削除。Go は呼出しごとに goroutine 起動。|
|D048|P:27|cmd/uxcore/main.go:332-362|一致。Swift の取消は pending continuation の削除。Go は呼出しごとに goroutine 起動。|
|D049|P:28|server/app_sync.go:31-38|一致。events は POST PlayEvents、snapshot に整合 checkpoint は無い。|
|D050|P:28|server/app_sync.go:494-532|一致。events は POST PlayEvents、snapshot に整合 checkpoint は無い。|
|D051|P:28|server/app_sync_assets.go:46-51|一致。events は POST PlayEvents、snapshot に整合 checkpoint は無い。|
|D052|P:28|server/app_sync_assets.go:113-154|一致。events は POST PlayEvents、snapshot に整合 checkpoint は無い。|
|D053|P:29|server/app_remote.go:368-391|限定。m4a fallback と live ADTS は支持されるが、original 分岐の直接根拠は app_remote.go:352〜365。368〜391 だけでは original option の存在を証明しない。|
|D054|P:29|server/app_remote_stream.go:26-42|限定。m4a fallback と live ADTS は支持されるが、original 分岐の直接根拠は app_remote.go:352〜365。368〜391 だけでは original option の存在を証明しない。|
|D055|P:30|server/app_youtube.go:107-136|一致。download と unofficial direct stream の実装を支持。|
|D056|P:30|server/app_youtube.go:288-300|一致。download と unofficial direct stream の実装を支持。|
|D057|P:30|server/app_queue.go:208-215|一致。download と unofficial direct stream の実装を支持。|
|D058|P:31|server/app_normalize.go:143-183|一致。NormalizeStartJob は void/background、CDStartRip は RipContext 完了待ちと別 event。|
|D059|P:31|server/app_cdrip.go:68-110|一致。NormalizeStartJob は void/background、CDStartRip は RipContext 完了待ちと別 event。|
|D060|P:31|server/app_cdrip.go:172-185|一致。NormalizeStartJob は void/background、CDStartRip は RipContext 完了待ちと別 event。|
|D061|P:32|pkg/normalize/normalizer.go:124-165|一致。volumedetect の mean/max と gated integrated loudness は別。単位の是正は維持すべき。|
|D062|P:32|pkg/normalize/types.go:3-7|一致。volumedetect の mean/max と gated integrated loudness は別。単位の是正は維持すべき。|
|D063|P:32|pkg/audio/loudness_meter.go:102-132|一致。volumedetect の mean/max と gated integrated loudness は別。単位の是正は維持すべき。|

### 2.2 P §4.5 の宣言155箇所と C header 1箇所を全件確認

以下は一つの引用位置ごとに結果を列挙した。宣言155件は全て実名・行番号が一致し、メソッド名の誤記・欠落は無い。引用箇所の一致と、移設先 DTO が全入力/結果を保存することは区別する。後者の残件を §1.3 と次の意味監査で指摘する（P:262〜306）。

|#|提案位置|確認箇所|現行宣言|結果|
|---|---|---|---|---|
|F001|P:266|server/app.go:129|Startup|一致（宣言）|
|F002|P:266|server/app.go:197|Ping|一致（宣言）|
|F003|P:266|server/app_shutdown.go:12|Shutdown|一致（宣言）|
|F004|P:266|server/app_window_close.go:20|BeforeClose|一致（宣言）|
|F005|P:267|server/native_ui_api.go:11|GetLibrarySongs|一致（宣言）|
|F006|P:267|server/native_ui_api.go:36|GetPlaylistSummaries|一致（宣言）|
|F007|P:267|server/native_ui_api.go:40|GetArtworkFilePath|一致（宣言）|
|F008|P:267|server/native_ui_api.go:86|QueuePlaySongIDs|一致（宣言）|
|F009|P:268|server/app_playlist.go:21|LoadLibrary|一致（宣言）|
|F010|P:268|server/app_playlist.go:33|GetUnifiedLibrary|一致（宣言）|
|F011|P:268|server/app_playlist.go:71|RequestInitialLibrary|一致（宣言）|
|F012|P:269|server/library_collections.go:30|GetLibraryCollections|一致（宣言）|
|F013|P:269|server/app_library.go:13|DeleteSongs|一致（宣言）|
|F014|P:269|server/app_library.go:87|SaveAlbumSongOrder|一致（宣言）|
|F015|P:270|server/app_song_metadata.go:189|GetSongMetadata|一致（宣言）|
|F016|P:270|server/app_song_metadata.go:277|UpdateSongMetadata|一致（宣言）|
|F017|P:270|server/app_song_metadata.go:280|ReloadSongTagsFromFile|一致（宣言）|
|F018|P:271|server/app_scanner.go:19|ScanLibrary|一致（宣言）|
|F019|P:271|server/app_scanner.go:108|SetLibraryPath|一致（宣言）|
|F020|P:272|server/app_lyrics.go:8|GetLyrics|一致（宣言）|
|F021|P:272|server/app_lyrics.go:13|SaveLrcFile|一致（宣言）|
|F022|P:272|server/app_lyrics.go:18|HandleLyricsDrop|一致（宣言）|
|F023|P:272|server/song_lyrics.go:55|GetSongLyrics|一致（宣言）|
|F024|P:273|server/app_artwork.go:17|SelectAndChangeAlbumArtwork|一致（宣言）|
|F025|P:274|server/app_playlist.go:76|LoadPlayCounts|一致（宣言）|
|F026|P:274|server/app_playlist.go:83|IncrementPlayCount|一致（宣言）|
|F027|P:274|server/app_playlist.go:163|SongFinished|一致（宣言）|
|F028|P:274|server/app_playlist.go:185|SongSkipped|一致（宣言）|
|F029|P:275|server/app_playlist.go:225|RequestPlaylistsWithArtwork|一致（宣言）|
|F030|P:275|server/app_playlist.go:266|GetPlaylistDetails|一致（宣言）|
|F031|P:275|server/app_playlist.go:292|GetSituationPlaylists|一致（宣言）|
|F032|P:275|server/app_playlist.go:313|CreatePlaylist|一致（宣言）|
|F033|P:275|server/app_playlist.go:322|GetAllPlaylists|一致（宣言）|
|F034|P:275|server/app_playlist.go:327|DeletePlaylist|一致（宣言）|
|F035|P:275|server/app_playlist.go:339|RenamePlaylist|一致（宣言）|
|F036|P:275|server/app_playlist.go:353|AddSongsToPlaylist|一致（宣言）|
|F037|P:275|server/app_playlist.go:374|AddAlbumToPlaylist|一致（宣言）|
|F038|P:275|server/app_playlist.go:405|UpdatePlaylistSongOrder|一致（宣言）|
|F039|P:276|server/app_collection_shuffle.go:31|GetCollectionShufflePreferences|一致（宣言）|
|F040|P:276|server/app_collection_shuffle.go:48|SetCollectionShufflePreference|一致（宣言）|
|F041|P:277|server/app_queue.go:363|QueueSet|一致（宣言）|
|F042|P:277|server/app_queue.go:378|QueueSetWithShuffle|一致（宣言）|
|F043|P:277|server/app_queue.go:392|QueueStartCollection|一致（宣言）|
|F044|P:278|server/app_queue.go:417|QueueNext|一致（宣言）|
|F045|P:278|server/app_queue.go:436|QueuePrev|一致（宣言）|
|F046|P:278|server/app_queue.go:454|QueueJump|一致（宣言）|
|F047|P:278|server/app_queue.go:471|QueueSetShuffle|一致（宣言）|
|F048|P:278|server/app_queue.go:480|QueueSetLoopMode|一致（宣言）|
|F049|P:278|server/app_queue.go:490|QueueGetState|一致（宣言）|
|F050|P:278|server/app_queue.go:503|QueueAdvanceFinished|一致（宣言）|
|F051|P:279|server/app_audio.go:90|AudioPlay|一致（宣言）|
|F052|P:279|server/app_audio.go:109|AudioPause|一致（宣言）|
|F053|P:279|server/app_audio.go:125|AudioResume|一致（宣言）|
|F054|P:279|server/app_audio.go:141|AudioStop|一致（宣言）|
|F055|P:279|server/app_audio.go:208|AudioSeek|一致（宣言）|
|F056|P:279|server/app_audio.go:219|AudioSetVolume|一致（宣言）|
|F057|P:280|server/app_audio.go:289|AudioGetPosition|一致（宣言）|
|F058|P:280|server/app_audio.go:300|AudioGetDuration|一致（宣言）|
|F059|P:280|server/app_audio.go:311|AudioIsPlaying|一致（宣言）|
|F060|P:280|server/app_audio.go:322|AudioIsPaused|一致（宣言）|
|F061|P:280|server/app_audio.go:342|AudioGetStatus|一致（宣言）|
|F062|P:280|server/app_audio.go:82|AudioIsLocalMuted|一致（宣言）|
|F063|P:281|server/app_audio.go:37|AudioListDevices|一致（宣言）|
|F064|P:281|server/app_audio.go:45|AudioSetDevice|一致（宣言）|
|F065|P:281|server/app_audio.go:53|AudioGetCurrentDevice|一致（宣言）|
|F066|P:281|server/app_audio.go:416|StartDeviceWatcher|一致（宣言）|
|F067|P:281|server/app_audio.go:484|StopDeviceWatcher|一致（宣言）|
|F068|P:282|server/app_audio.go:273|AudioSetNormalisationGain|一致（宣言）|
|F069|P:282|server/app_audio.go:281|AudioSetEqualizer|一致（宣言）|
|F070|P:282|server/app_audio.go:365|AudioSetNowPlayingMetadata|一致（宣言）|
|F071|P:282|server/app_audio.go:67|MarkNextPlaybackRemoteInitiated|一致（宣言）|
|F072|P:283|server/app_audio.go:333|AudioGetFrequencyData|一致（宣言）|
|F073|P:283|server/app_audio.go:265|AudioDebugOutputRMS|一致（宣言）|
|F074|P:284|server/app_live_loudness.go:33|AudioStartLiveLoudnessCorrection|一致（宣言）|
|F075|P:284|server/app_live_loudness.go:41|AudioStopLiveLoudnessCorrection|一致（宣言）|
|F076|P:284|server/app_live_loudness.go:50|AudioLiveLoudnessCorrectionGain|一致（宣言）|
|F077|P:285|server/app_audio.go:169|AudioStartWebViewTap|一致（宣言）|
|F078|P:285|server/app_audio.go:200|AudioStopWebViewTap|一致（宣言）|
|F079|P:286|server/app_youtube.go:23|GetYouTubeInfo|一致（宣言）|
|F080|P:286|server/app_youtube.go:94|AddYouTubeLink|一致（宣言）|
|F081|P:286|server/app_youtube.go:290|ResolveYouTubeStreamURL|一致（宣言）|
|F082|P:286|server/app_youtube.go:313|GetYouTubeEmbedLoudness|一致（宣言）|
|F083|P:287|server/app_youtube_playlist.go:99|ImportYouTubePlaylist|一致（宣言）|
|F084|P:287|server/embed_host.go:172|GetYouTubeEmbedURL|一致（宣言）|
|F085|P:288|server/app_embed_native.go:164|EmbedSessionBegin|一致（宣言）|
|F086|P:288|server/app_embed_native.go:226|EmbedStartAudioTap|一致（宣言）|
|F087|P:288|server/app_embed_native.go:399|EmbedSessionEnd|一致（宣言）|
|F088|P:288|server/app_embed_native.go:409|EmbedReportEnded|一致（宣言）|
|F089|P:288|server/app_embed_native.go:430|EmbedReportError|一致（宣言）|
|F090|P:289|server/app_remote_embed_state.go:65|ReportEmbedPlaybackState|一致（宣言）|
|F091|P:289|server/app_remote_relay_notify.go:43|NotifyYouTubePlaybackState|一致（宣言）|
|F092|P:290|server/app_youtube_embed.go:16|EmbedDebugLog|一致（宣言）|
|F093|P:290|server/app_youtube_embed.go:23|GetE2EEmbedVideoID|一致（宣言）|
|F094|P:291|server/app_normalize.go:18|NormalizeAnalyze|一致（宣言）|
|F095|P:291|server/app_normalize.go:26|NormalizeApply|一致（宣言）|
|F096|P:291|server/app_normalize.go:137|NormalizeGetFFmpegStatus|一致（宣言）|
|F097|P:291|server/app_normalize.go:143|NormalizeCancelJob|一致（宣言）|
|F098|P:291|server/app_normalize.go:149|NormalizeStartJob|一致（宣言）|
|F099|P:292|server/app_normalize.go:306|GetLoudnessValue|一致（宣言）|
|F100|P:292|server/app_normalize.go:322|GetAllLoudnessData|一致（宣言）|
|F101|P:292|server/app_normalize.go:326|GetLibraryForNormalize|一致（宣言）|
|F102|P:292|server/app_normalize.go:331|SelectFilesForNormalize|一致（宣言）|
|F103|P:292|server/app_normalize.go:344|SelectNormalizeOutputFolder|一致（宣言）|
|F104|P:292|server/app_normalize.go:354|SelectFolderForNormalize|一致（宣言）|
|F105|P:293|server/app_mtp.go:19|MTPInitialize|一致（宣言）|
|F106|P:293|server/app_mtp.go:23|MTPFetchDeviceInfo|一致（宣言）|
|F107|P:293|server/app_mtp.go:27|MTPFetchStorages|一致（宣言）|
|F108|P:293|server/app_mtp.go:31|MTPWalk|一致（宣言）|
|F109|P:293|server/app_mtp.go:368|GetMTPDevices|一致（宣言）|
|F110|P:294|server/app_mtp.go:55|MTPUploadFiles|一致（宣言）|
|F111|P:294|server/app_mtp.go:70|MTPDownloadFiles|一致（宣言）|
|F112|P:294|server/app_mtp.go:128|MTPUploadFilesWithStructure|一致（宣言）|
|F113|P:294|server/app_mtp.go:265|MTPGetUntransferredSongs|一致（宣言）|
|F114|P:295|server/app_mtp.go:215|MTPDeleteFile|一致（宣言）|
|F115|P:295|server/app_mtp.go:225|MTPMakeDirectory|一致（宣言）|
|F116|P:295|server/app_mtp.go:235|MTPDispose|一致（宣言）|
|F117|P:295|server/app_mtp.go:239|MTPEject|一致（宣言）|
|F118|P:295|server/app_mtp.go:219|SelectMTPDownloadFolder|一致（宣言）|
|F119|P:295|server/app_mtp.go:229|MTPSelectDownloadFolder|一致（宣言）|
|F120|P:296|server/app_cdrip.go:13|CDScan|一致（宣言）|
|F121|P:296|server/app_cdrip.go:17|CDSearchTOC|一致（宣言）|
|F122|P:296|server/app_cdrip.go:21|CDSearchText|一致（宣言）|
|F123|P:296|server/app_cdrip.go:25|CDApplyMetadata|一致（宣言）|
|F124|P:296|server/app_cdrip.go:36|CDSearchVocaDB|一致（宣言）|
|F125|P:296|server/app_cdrip.go:40|CDApplyVocaDBMetadata|一致（宣言）|
|F126|P:296|server/app_cdrip.go:51|CDStartRip|一致（宣言）|
|F127|P:296|server/app_cdrip.go:197|CDCancelRip|一致（宣言）|
|F128|P:296|server/app_cdrip.go:200|CDEject|一致（宣言）|
|F129|P:297|server/app_sync.go:111|DiscoverSyncDevices|一致（宣言）|
|F130|P:297|server/app_sync.go:123|StartSyncPairing|一致（宣言）|
|F131|P:297|server/app_sync.go:159|ConfirmSyncPairing|一致（宣言）|
|F132|P:297|server/app_sync.go:206|ListSyncDevices|一致（宣言）|
|F133|P:298|server/app_sync_assets.go:301|PullSyncLibraryAssets|一致（宣言）|
|F134|P:298|server/app_sync_assets.go:372|PushSyncLibraryAssets|一致（宣言）|
|F135|P:298|server/app_sync_assets.go:376|PushSyncLibraryAssetsWithOptions|一致（宣言）|
|F136|P:299|server/app_sync_auto.go:37|AutoSyncPairedDevices|一致（宣言）|
|F137|P:299|server/app_sync_unified.go:15|RefreshSyncRemoteCatalog|一致（宣言）|
|F138|P:299|server/app_sync_unified.go:26|DownloadSyncTrack|一致（宣言）|
|F139|P:299|server/app_sync_unified.go:83|PrefetchSyncTracks|一致（宣言）|
|F140|P:300|server/app_remote.go:1043|GetLANAddress|一致（宣言）|
|F141|P:300|server/app_remote.go:1048|GetLANServerStatus|一致（宣言）|
|F142|P:300|server/app_remote.go:1053|GetPairingURL|一致（宣言）|
|F143|P:300|server/app_remote.go:1058|GetPairingQRDataURL|一致（宣言）|
|F144|P:301|server/app_sidecar.go:142|ListPairedRemoteDevices|一致（宣言）|
|F145|P:301|server/app_sidecar.go:167|SetSidecarTargetDevice|一致（宣言）|
|F146|P:301|server/app_sidecar.go:186|GetSidecarTargetDevice|一致（宣言）|
|F147|P:302|server/app_settings.go:14|GetSettings|一致（宣言）|
|F148|P:302|server/app_settings.go:19|SaveSettings|一致（宣言）|
|F149|P:302|server/app_settings.go:49|GetArtworksDir|一致（宣言）|
|F150|P:302|server/app_settings.go:55|GetArtworkAsDataURL|一致（宣言）|
|F151|P:303|server/app_park.go:108|RecordParkUIState|一致（宣言）|
|F152|P:303|server/app_park.go:119|ConsumeParkedUIState|一致（宣言）|
|F153|P:303|server/app_park.go:137|WindowSetParked|一致（宣言）|
|F154|P:303|server/app_park.go:259|ConsumePendingIntent|一致（宣言）|
|F155|P:304|server/app_perf.go:24|GetPerformanceSnapshot|一致（宣言）|
|F156|P:306|cmd/uxcore/uxcore.h:4〜23|callback typedef 3、snapshot struct、関数14|一致。型/関数の存在を確認。新 invoke/cancel の署名はまだ設計されていない。|

### 2.3 引用の正しさでは解決しない意味の誤差

|提案の主張|判定と具体的変更|根拠|
|---|---|---|
|「TS にシャッフル、解析待ちが残る」|経路の限定が必要。non-Wails legacy の塊を Windows Wails の必須再実装と数えない。Go queue の既存実装を流用し、Wails の残る gain/embed/download policy を列挙する|P:16。src/renderer/js/features/playback-manager.ts:304、446、554、614、pkg/playqueue/queue.go:1|
|三面で map を構築している|投影の相違は正しいが native は LAN 関数の利用者でもある。共通化の起点に remoteLibrarySongs の抽出を使える|P:14。server/native_ui_api.go:12、server/app_remote.go:256|
|ID を UUID v4 へ移すことが必要|新しい設計選択であり現状が整数 ID という事実は無い。local 曲は既に UUID を発行し、既存 sync replica ID も保存する。opaque string と stable identity を採用することと全面再発行を分ける|P:138。server/app_scanner.go:187、server/app_playlist.go:47、server/app_sync_assets.go:1153、1166、I §7.3|
|MTPFetchDeviceInfo を listMtpDevices へ対応させれば済む|宣言対応はあるが connected device の詳細 map を新 MtpDevice が保持するか未定。探索結果一覧と active session の device info を別 DTO で確定する|P:293。server/app_mtp.go:23、368、396、I:358|
|Normalise/CD を Job にまとめれば機能が保存される|P:231 は良い補足。ただし CD artworkWarning、metadata 更新の libraryOnly/failed、MTP preprocessing の item error は共通 progress だけでは復元できない。operation 別 Job result schema を定義する|P:229〜231、296。server/app_cdrip.go:172、182、server/app_song_metadata.go:42、I:751|
|Go 所有にすれば receiver も同じ session を提供できる|実装経路の説明が足りない。TV は Swift で next/previous を実行し、Go の TV receiver consumer は現存しない。新しい連携プログラムであり既存 adapter の名称変更ではない|P:86、219、258。TVRemoteControlServer.swift:154〜165、I:129、MusicPlayerService.swift:892、1625|
|audio snapshot は atomic 読取なので整合性問題は LAN 集成だけ|P は LAN 非整合を正しく指摘するが既存 snapshot の限界も付記する。generation を最初に読むだけで read 後に再検査せず、複数 atomic の一貫した point-in-time snapshot とは限らない|P:25、78。pkg/audio/player.go:1503、1513、1519〜1536|

最後の指摘は現行不具合の発生証明ではない。新契約で generation が「seek/track timeline」なのか「毎更新 revision」なのかを固定し、制御 snapshot は immutable な一括 publish、音声 position は別 clock anchor に分けるべき、という要件である（P:78、121、325、I:412）。

## 3. 過剰設計と分割提案

### 3.1 規模見積りの基準

S=境界一つの局所変更、M=複数 package の adapter 化、L=複数 consumer を横断する状態モデル変更、XL=永続データ/複数プラットフォーム/故障回復を同時に変える変更とする。人日換算や全行を書換える予測ではない。非 test の .go/.swift/.ts を数え、Tests/tests ディレクトリ、*_test.go、*.test.ts、*.spec.ts、node_modules、dist、生成 wailsjs を除外した。server は81ファイル16,830行、internal/uxsync は7ファイル893行、pkg/playqueue は1ファイル416行、pkg/audio は21ファイル5,494行。Mobile ツリーは140 Swift/Go/TS ファイル28,659行、Mac Sources は138ファイル20,550行、renderer は88ファイル20,401行だった。足し合わせは重複を含み得る影響範囲であり変更行数ではない。個別の主な対象は app_sync_assets.go:1〜1644、app_sync_auto.go:1〜732、app_queue.go:1〜595、app_song_metadata.go:1〜751、MusicPlayerService.swift:1〜2037、WatchTransferBridge.swift:1〜865 である。

|programme|相対規模と根拠|他工程への依存|同じ契約のまま延期できる範囲|延期が「二度目の破壊」になる条件|
|---|---|---|---|---|
|contract / codegen|L。155 method、25 route、14 ABI、82 named DTO、Swift/TS 両系統（I §8.1）|domain の意味・platform spike が先。大規模層分割には依存しない|OpenAPI/共通 DTO/registry と生成 fixture は先行必須。全 server stub、全 wrapper の自動生成高度化は M の follow-up|最初だけ自由 map/位置配列、後で typed payload にする延期は不可。nullable/union/error/byte ABI を後で変えるのも不可|
|Go layering refactor|XL。server 81ファイルと各 adapter。pkg/audio 等は既存利用可能（P:58）|registry と共通変換境界。DB/UUID/TLS に依存しない|server を service 実装として残し、facade の明示 registry から呼ぶ。domain の細分化と server 全廃は後日|Swift/TS の next/gain/選曲判断を後から Go に移す前提で切替するのは既決事項違反。業務判断の所有権は初回で完了|
|SQLite persistence migration|L〜XL。Store 自体112行だが library/history/settings/playlist ファイルを横断（store.go:23、92、app_sync_auto.go:558）|atomic な entity＋change＋dedup receipt の保存意味が必要。SQLite という製品には非依存|repository の裏側だけの変更は延期可。初期は単一 commit document の JSON＋journal でもよい。性能を測ってから選ぶ|現行別々 JSON Save のまま差分・ack を成功扱いして公開し、後で durable ack の意味を変える延期は不可|
|全 ID の UUID 移行|XL。I §7.3、path 基準 M3U/履歴、sync replica、Watch filename を横断|stable identity 方針と一回データ移行。DB の種類には非依存|既存 opaque string/UUID/DeviceId を保持。Album/Playlist/QueueEntry にだけ新しい永続 ID を追加。後で wire 形式を変える理由を作らない|旧 ID を初回に公開して後で canonical ID を再発行する延期は不可。format:uuid を全 ID に約束して dev_ ID を返すのも不可|
|LAN TLS＋pinning|L。desktop Serve、TV NWListener、peer HTTP、Mobile download/relay、QR、handoff（app_remote.go:135、TVRemoteControlServer.swift:34、app_handoff.go:39）|trust bootstrap、address/identity、media loading の実験。SQLite/全層分割は不要|開発ブランチ内で後段に実装可。URLSession download-first を標準にして特殊 AVPlayer loader を延期可|HTTP で完成 API を出し、後で HTTPS 必須・QR fingerprint 必須にするのは接続契約の破壊。TLS 必須を採る本推奨では初回 cutover 前に完了させる|
|Playback session/directive|XL。app_queue 595行＋playqueue 416行、Swift player 2037行、TV/Watch/TS の制御（P §1、I §5）|共通 identity、queue entry、report/authority/epoch、offline plan。DB 全移行には非依存|multiroom、一般的 ownership transfer、特殊な新 engine は延期可。session/directive/report/offline reconcile の契約と既存機能は先に実装|初回は Swift queue、後で host session を権威にする延期は不可。planId/実行 epoch を後で必須追加するのも不可|
|Sync journal|L〜XL。snapshot/import 1644行、auto sync732行、イベント merge141行（app_sync_assets.go、app_sync_auto.go、internal/uxsync/events.go）|stable IDs、owner/trust、atomic repository commit、snapshot checkpoint|schema と正しい snapshot/delta/ack、tombstone は初回。賢い scheduler、quota 調整、転送並列化、compaction 最適化は後日|全件 generatedAt を cursor に見立てて出し後で checkpoint に変える、後で owner/tombstone/ack 意味を足す延期は不可|
|Job unification|L。normalise520行、MTP700行、CD200行、scan、sync。下位実装は既存利用（P §4.5）|JobId、typed result、resource 排他、principal、取消区別。SQLite 不要|既存 runner を common Job facade に包む。高度な再起動 resume、共通 scheduler、履歴圧縮は後日|初回は void＋固有 event、後で Job receipt に変える延期は不可。cancelled を request cancellation と混同した初版も不可|

JSON 延期案は**現行 Store をそのまま残す案ではない**。writer を直列化し、entity 更新・revision・change records・idempotency receipt を同一の immutable commit document にまとめ、同じディレクトリの staging file を検証して fsync/rename し、起動時に世代を選ぶ。read は copy/immutable projection とし音声 callback から切り離す。journal を別ファイルへ非 atomic に二重書込する案は却下する。書込コスト・容量が許容できなければ、その時点で限定した SQLite repository を採る。独自 WAL/DB engine を作ることは推奨しない（現状の問題: internal/store/store.go:23、92、105、P:76、78）。この実装方式の可否も spike の判断事項であり、クラッシュ耐性を未実験で保証しない。

### 3.2 最小コアと follow-up の境界

**一緒に確定・実装して初回切替する最小コア**は、(1)全 field/event disposition を閉じた一つの DTO/operation/error/capability 契約、(2)LAN/native/Wails の明示 registry と共通 Go service、(3)stable identity＋QueueEntryId＋revision/precondition/idempotency、(4)Go が権威を持つ session/directive/report と offline plan/reconcile、(5)deviceAuthTokens/Bearer、host-approved pairing/redeem、採用した TLS/pin の end-to-end 経路、(6)media descriptor/Range/lease renewal、(7)Job receipt/取消/typed terminal result、(8)atomic 保存と Sync checkpoint/delta/dedup/tombstone、(9)全 UI と tvOS receiver/Watch transfer/CLI の一括移行である。これらは P §3〜§7 の公開意味又はユーザーの既決事項に直結する。

「最小」は現在の機能を何個か落としてよいという意味ではない。MTP/CD/lyrics/metadata/settings/YouTube link import も同じ契約に載せる。ただし既存 service を adapter で使い、全 package の場所を移すこと、全 DB row の設計、全 asset の初回 hash 一括計算、全 Job の自動再開を切替条件から外す（P:58、231、262〜304、349、451）。

AssetId を content hash にするなら、初回 resolve/import 時に計算して ready にする。既に公開した AssetId の意味を後から hash に取り替えるのは延期案に含めない。全ライブラリを起動時に hash し終える必要とは分ける（P:142、349、355）。

同じ契約の下で後からできるものは、server/ の物理分割・全廃、SQLite への内部移行、事前 rendition 生成、Sync scheduler/compaction の高度化、再開可能 Job の拡大、キャッシュ最適化、AVPlayer の特殊 resource loader、multiroom である。ただし新しい動作を既存必須 enum の意味変更で加えず、既知 capability と追加 operation/optional result の設計に従う。**TLS 必須化、ID の再発行、nullable/union の修正、receiver authority、offline reconcile、durable ack を「後日考える」ことは無破壊延期に含まれない**（P:407、411、I §7.3〜§7.5）。

## 4. 技術的リスクの検証

### 4.1 オフラインで確かめたことと未確認を分ける

生成器は go.mod/go.sum と二つの Xcode project に採用記録を見つけず、確認した Go module cache と SwiftPM repository cache にも該当ソースが無かった。従って以下では proposal の候補版を実証済みと扱わない（P:98〜105、go.mod:1〜66、I:1031）。外部ネットワークで最新版や support matrix を補っていない。

SDK-AV = /Applications/Xcode.app/Contents/Developer/Platforms/MacOSX.platform/Developer/SDKs/MacOSX.sdk/System/Library/Frameworks/AVFoundation.framework/Versions/A/Headers/AVAssetResourceLoader.h。
SDK-Watch = /Applications/Xcode.app/Contents/Developer/Platforms/WatchOS.platform/Developer/SDKs/WatchOS26.5.sdk/System/Library/Frameworks/Foundation.framework/Modules/Foundation.swiftmodule/arm64e-apple-watchos.swiftinterface。
この二つは今回読めたローカル SDK であり、deployment target での実行保証ではない。

|技術的主張|オフライン判定・確信度|契約凍結前の実験 / 変更|
|---|---|---|
|oapi-codegen の OpenAPI 3.0 と3.1|3.0.3 を保守的 subset とする判断は妥当。**v2.4.1 の実ソースが無いため、3.1 非対応又は完全対応という断定は要検証、確信度は低**。P:96〜105 自体も検証候補と留保している|exact tag の parser/spec loader と release/docs を取得できる実装環境で読む。3.0 nullable と3.1 type:[string,null] を区別し、load 成功、生成、validation の三段階を試す。「3.1 YAML が読める＝strict server が3.1全機能対応」としない|
|swift-openapi-generator の watchOS/tvOS support|**要検証、低**。generator executable が動く OS と生成 DTO/runtime/URLSession transport の deployable OS は別。P:101、119 は後者まで証明していない|1.7.0/1.7.0/1.0.0 の各 Package.swift、条件付き import、minimum Swift/OS を確認。Mac/iOS/watchOS/tvOS の DTO-only と HTTP-client target を別々に compile。生成 Types が OpenAPIRuntime に依存するかも確認|
|Swift の oneOf/discriminator|**要検証、低**。kind があるだけで Swift enum が意図どおり生成されること、未知 kind が安全に読めることは未証明（P:110）|named ref＋明示 mapping＋各 branch の単一 kind enum。正しい branch、重複 match、unknown kind、missing kind、余分 field を fixture で decode。raw-discriminator adapter の破棄/再取得先を operation ごとに固定|
|nullable/omitted の三状態|**要検証、低**。Go pointer/Swift Optional は設計上の三状態を当然には保存しない。P:111 の nullable wrapper は generator の option と生成実体の確認が必要|omitted/null/value を Go→Swift→TS→Go で往復。nil が省略になる encode では clear が消える。default 値と required+nullable も試す。不成立なら schema の patch を named Set/Clear action union に初回で替える|
|AVPlayer＋self-signed pinning|URLSession に pin delegate を付けても AVPlayer の全 HTTPS request がその session を使うとは言えない。**SDK 確認は高、実再生/全 challenge interception は要検証**。SDK-AV:32、98、138 は resource loader と auth challenge delegate を宣言するが watchOS unavailable|iPhone/TV の self-signed、SPKI mismatch、Range seek、redirect、renewal を実機で確認。custom scheme/resource loader 又は URLSession 完全 download→local file を使う。Watch は resource loader を前提にしない。P:421、477 を OS 別に修正|
|watchOS SSE over URLSession|「watchOS で streaming API 自体が無い」は誤り。SDK-Watch:18208〜18238 に watchOS 8.0 以降の AsyncBytes/bytes(for:) がある。**API 宣言の確認は高、LAN接続・background 継続は要検証**|foreground の接続、Bearer/TLS delegate、行分割/UTF-8 chunk 境界、取消、radio 切替、時計画面復帰を試す。現行 Watch は iPhone 転送経路なので直結を必須にせず event batch/snapshot と WatchConnectivity を標準にする（I:13、844、P:323）|
|c-archive は全 Apple OS に使えるか|**使えるという前提を置かない、確信度高**。scripts/build-uxcore.sh:8〜11 は darwin/arm64/macOS14.2 専用。ローカル Go の /usr/local/go/src/internal/platform/supported.go:146〜168 は darwin/ios 等を列挙するが tvOS/watchOS を独立 target として列挙しない|Mac だけを現行実証範囲とする。iOS 対応の語だけで TV/Watch runtime の利用可としない。必要なら C/ObjC依存、全 import、署名、simulator architecture、app lifecycle を別 spike。P:88 の非仮定は維持|
|c-archive の型/メモリ/lifecycle|**現行制約は高**。一つの main＋//export が ABI（/usr/local/go/src/cmd/go/alldocs.go:2221〜2225）。C heap の文字列は callback 後 free、Swift は即 copy（cmd/uxcore/main.go:83〜127、UXCore.swift:6〜14）。全 package import が archive に入る|request UUID↔uint64 handle、callback の thread、in-flight count、shutdown 時の drain、取消後 late completion、dialog close、buffer capacity を定義。sizeof/align/offsetof を schema golden と比較。symbol 名集合だけでは ABI 安全の証明にならない（scripts/build-uxcore.sh:13〜32）|

P:127 の「3.1 初手は横断検証が増える」は設計判断として受理する。一方3.0.3 を選んでも oneOf、nullable、SSE、local 専用 path フィルタ、C layout extension を自動生成器が一括保証するわけではない。まず最小 schema でこの六項目を通し、tools/apigen が schema compiler に膨張するなら、registry と bridge wrapper だけに責務を縮める（P:94、103、115、121）。

### 4.2 切替前に契約を補う必要がある箇所

|重大度|欠落・リスク|具体的な変更|根拠|
|---|---|---|---|
|P0|**Go authority と TV receiver の実行主体が未接続**。TV が同じ commandPlayback を提供する一方で Go は host にしか無い。host 不在時の TV コマンドを誰が裁定するか不明|session に authorityDeviceId/targetDeviceId、engineInstanceId、authorityEpoch を定義。online の TV endpoint は host Go へ転送し、offline は Go 作成 plan の executor command のみ処理。無い plan/未知 command は capability_unavailable。通常 Swift domain engine を残さない|P:86、88、219、258。TVRemoteControlServer.swift:154、I:129、scripts/build-uxcore.sh:8|
|P0|**offline→online の reconcile と directive 確実配送が無い**。Go が切断中の next を知らないまま新 generation を出せる|planId/planRevision/executionEpoch/deviceSequence と durable report batch を初回 schema に追加。reportPlaybackEngine の offline variant で reconcile 結果と新 directive watermark を返す。再接続時は receipt→権威確定→新 directive の順。stale position report の破棄と履歴の受理を分ける|P:86、88、182、211、227、327。I:844〜846、MusicPlayerService.swift:892、1625|
|P1|event の未知 kind を捨てて再取得しても、engine の未実行 directive は復元しない|UI の失効通知と engine.directive を別 lane にし、未 ack 指示を session snapshot/reconcile で取得可能にする。retention overflow 時の通知自体が queue に入らなくても、切断で resync が分かる規則を定める|P:110、321、327〜331、I §5、本書 §1.2|
|P1|pairing の host approval を入力する操作が無い。public start/confirm がどの invitation と照合するかも未定|createPairingInvitation に mode、candidate subject、requested/granted scopes、approval state を定義し local approve/reject 操作を追加。code session は承認済み invitationId に binding。headless の local IPC/CLI で同じ遷移を実行|P:155〜157、413、425。server/app_pairing.go:92、170、server/app_sync_cli.go:20|
|P1|owner 単一書込み、replication、history origin の認可が未定。sync.write だけで他 owner の upsert/tombstone を受けられると権威が崩れる|import を source peer、entity owner、original origin の三者で検証。owner への変更は owner revision 付き提案 command、非 owner 中継は provenance と許可済み replica を検証。ack は durable 適用/拒否範囲を区別。owner 不在 intent の取消/状態照会も Job/typed result に対応させる|P:207、225、335〜341、419。server/app_sync.go:506〜520、I:1012|
|P1|Track/metadata/履歴の保存項目が20件未確定。旧累積 playcount の base が新 observation だけから復元できる保証が無い|§1.3 の20項目を schema 又は明示削除へ。migration は既存 count minus counted events の base と未解決履歴を保存。全てを架空の completed observation に置換しない|P:140、227、451、I:683、server/app_sync_auto.go:586〜618|
|P1|cursor を decimal string とする規則が opaque cursor と矛盾|Revision/Sequence/ByteSize は decimal string、Cursor は opaque string と schema を分ける。page filter/sort の変更、期限切れ、scope change の cursor binding を固定|P:112、148、327、337|
|P1|batch200 / body1MiB と任意長 queue/offline plan の整合が無い。queue GET は Page でない|既存 album/playlist の長い queue を collectionRef＋Go build で作る。任意多数選択は paged selection resource→commit、queue GET/plan manifest は page。capability.maxQueueEntries と event の再取得規則を明記。UI に最初の200曲へ切詰めさせない|P:117、148、180〜181、211、331。pkg/playqueue/queue.go:1、I:817|
|P1|MediaLease の5分後の Range seek/再接続と TLS loader の renew が曖昧|resolveMedia の renewal semantics を固定し、同一 asset/rendition を新 lease で Range 再開可能にする。実行済み transfer の取消/再発行、revocation、redirect の credential 移送禁止を adapter 契約にする。Download-first なら file URL 化までの完了を Go plan が指示|P:349、351、417、421。RemoteAPIClient.swift:598〜629、SDK-AV:98、138|
|P2|query/command の一律5秒が file selection や provider search と矛盾|selectLocalFiles は userInteraction class 又は Job にして操作期限を明示。dialog cancellation を panel close に伝播。searchDiscMetadata/resolveYouTube も5秒で完了を保証せず最初から Job 型の受理を採る|P:117、187、203、216。internal/nativebridge/dialogs.go:30〜58、UXCore.swift:122|
|P2|session の close/target 切替/engine 登録・切断/boot epoch が定義不足。stop と resource close を区別していない|closePlaybackSession、engine attach/detach と target claim を追加又は既存 command/report の named variant に初回で定義。単一 device の競合 session が同時に鳴らない条件をテスト|P:178〜184、361、225。server/app_embed_native.go:399、cmd/uxcore/main.go:291|
|P2|discovery/listDevices が devices.manage 専用で通常 companion の出力選択に必要な表示まで閉じ得る|paired device 管理情報と利用可能 target の read model を分け、listOutputs を companion が得る receiver 一覧と定義。public Identity の「role/roles」の形も固定|P:82、158〜159、183、419。I:127、804、811|
|P2|新 typed Settings に machine-local/UI-local/domain default の配置が無い|見た目の UI-local 保存は可。shuffle/repeat、gain、選曲 preference、cache policy は Go の所有に固定し、復元時に Swift/TS が勝手に既定値を決めない。private path/credential は public DTO と分離|P:72、233、415。MusicPlayerService.swift:42〜88、server/app_collection_shuffle.go:28|

## 5. 代替案

|争点|採用したい代替|理由・守る条件・代償|根拠|
|---|---|---|---|
|全 ID を UUID v4 に揃える|ID の wire 型は opaque string、既存 local UUID と dev_ DeviceId を保持。Album/Artist/Playlist/QueueEntry に stable ID を追加。sync replica の由来は private mapping に保存|metadata/path から identity を切り離せば目的を満たす。既存整数 ID に戻す案ではない。独立登録の同音源を hash で統合しない。初回データ変換後に公開 alias lookup は残さない|P:138〜142、I §7.3、server/app_scanner.go:187、app_sync_assets.go:1153〜1168|
|SQLite 全移行を Phase 1 必須にする|共通 repository interface と atomic commit semantics を先に設計。初期の単一 JSON commit document＋journal が測定で許容できれば採用し、SQLite は内部 follow-up|可用性/性能のための採否と wire 契約を分離。現行 os.WriteFile のままにせず copy/rename/recovery が必要。独自高性能 DB の開発になり始めたら SQLite に絞る|P:76、451、internal/store/store.go:23〜109、本書 §3.1|
|server/ を一度に domain/application/adapters へ分解|新 transport は explicit registry→Go application facade→既存 Go 実装を呼ぶ。Track 等の変換は共通 boundary 一箇所に置く|同じ DTO と Go 所有を満たすために、81ファイルの移動は必要ない。exported App method がソースに残っても bind/reflection しなければ公開 API ではない。後で package を切っても client 不変|P:38〜58、main.go:115、cmd/uxcore/main.go:228、I:873〜875|
|OpenAPI 拡張を何でも自作 generator へ入れる|3.0.3 の狭い schema、既存 Go/Swift/TS 型生成、手薄な registry/bridge wrapper 生成だけにする|local path フィルタ、call class、scope までを declarative metadata に限定。C snapshot 6 field は小さい明示 ABI と layout test でもよく、汎用 C schema compiler は不要。共有意味/DTO の SSoT は維持|P:94〜121、cmd/uxcore/uxcore.h:7、scripts/build-uxcore.sh:16〜32|
|TLS を後日 mandatory にする|TLS 必須という最終方針は今回採用し、媒体は pinned URLSession download→local decode を標準にする。AVPlayer custom loader の高度化だけを延期|TLS を後から必須にすれば接続先 scheme/QR/trust が変わるため「無破壊延期」とは呼ばない。開発 branch 内の実装順は後段でもよい。cert rotation も再ペア規則を今回決める|P:411〜423、RemoteAPIClient.swift:598、TVRelayStreamPlayer.swift:47、SDK-AV:32|
|全長時間処理を一つの実行 engine へ書換える|共通 Job envelope/lifecycle＋操作別 input/result。既存 normalize/CD/MTP runner を adapter で包む|Job という名で機能を削らず、取消・部分失敗・artworkWarning・libraryOnly を保存。resource 排他は Go で管理。restart は当初 interrupted を返し、自動 resume は対応 Job だけに追加可能|P:229〜231、app_cdrip.go:68、107、182、app_normalize.go:149、app_song_metadata.go:42|
|端末ごとに queue を再実装する|online は host Go の session。offline は Go が作った有限 queue/transition plan を汎用 Swift executor が実行し、再接続時に reconcile|watchOS に Go runtime を当然とは置かない。repeat/shuffle/previous のルールは Go の表から実行する。任意 offline queue 編集は P §10 の範囲外として固定。任意 plan 言語・汎用 VM は作らない|P:86〜88、490、MusicPlayerService.swift:46、66、892、1625、I:844|
|同じ EventEnvelope で全 event を同じ配送保証にする|DTO envelope は共通、UI invalidation/progress と実行 directive の lane/ack を明確に区別する|position coalescing と next/play の確実実行を同じ drop policy にしない。directive は Go state から再構築できる。プラットフォーム window/tray 操作はローカル action|P:321〜331、I §5、本書 §1.2、§4.2|
|single-owner Sync を文章だけで決める|owner/revision/provenance、tombstone、snapshot checkpoint、連続 ack の意味を schema と state transition にする。競合は単純な owner policy で開始|CRDT/自動曲名 matching は不要。ただし owner 不在 pending の status/cancel、origin を中継する際の認可が必要。最適化を延期しても変更意味は固定|P:335〜341、server/app_sync.go:506、516、internal/uxsync/events.go:36|

JSON を選んだ場合も server-side decision の Go 所有、UI は描画と OS 実行 adapter という境界は変えない。MTP/CD/OS media controls/official embed＋tap は GUI capability に限定し、headless では409 capability_unavailable を返す。単一バイナリ GUI / --serve、deviceAuthTokens/Bearer、uxmusic://pair?...&secret= → POST /v1/pairing/redeem、公式 YouTube のみという既決事項を維持する。旧 API の shim、二重公開、段階的 deprecation は一切追加しない（P:5、84、146、411、427、446）。

## 6. 最終推奨

### 6.1 優先順位を付けた上位10件

|順位|重大度|指摘|修正の完了条件|
|---|---|---|---|
|1|P0|TV receiver の Go authority が未設計|host 不在/同時操作/再接続を含む authority/target/epoch と実行経路が一つに決まる（§4.2、P:219、I:129）|
|2|P0|offline plan の reconcile と未 ack directive の回収が無い|plan 実行後に Go session が二重 advance/二重発音せず復旧できる（§4.2、P:88、327）|
|3|P1|イベント50件の個別 disposition が無い|44 emit＋6 listener 全てを新 kind/操作/内部化/削除へ対応（§1.2、I §5）|
|4|P1|保存 field 20件と履歴累積 base の変換が未定|59件の台帳を閉じ、旧 count/時刻/未解決参照を失わない（§1.3、app_sync_auto.go:586）|
|5|P1|host approval pairing の入力操作が無い|local approve/reject と headless CLI、invitationId/subject/scope の遷移が試験可能（§4.2、P:155、413）|
|6|P1|Sync owner/provenance/転送 peer の権限が未定|非 owner 更新・偽造 origin・sequence hole・tombstone を deterministic に処理（§4.2、P:335〜341）|
|7|P1|TLS 媒体経路と5分 lease の更新が不足|Watch に resource loader を要求せず、download/Range再開/失効が OS 別に成立（§4.1〜4.2、SDK-AV:32、P:421）|
|8|P1|opaque cursor と decimal cursor、batch200 と大 queue の不整合|cursor 型を分離し queue/plan の page/commit を定義（§4.2、P:112、117、180、327）|
|9|P1|API 完成を全 DB/ID/層移設と束ねている|公開意味の freeze と内部改修を分離し、既存 ID/runner/Go 実装を再利用（§3、P:451）|
|10|P2|生成器の OS/union/null と一律5秒・ABI寿命が未実証|小 schema の全 OS fixture/compile と user-interaction/取消/shutdown barrier を先に確認（§4.1〜4.2、P:101、111、117、306）|

この順位は実装工数順ではなく、契約のやり直しを防ぐ順序である。219箇所の引用確認では宣言の誤記は見つからず、主な問題は「現状を誤読した大量の route 欠落」より、**操作名だけの網羅性から実行・永続・再接続の意味まで完成したと見なすこと**にある（本書 §1〜§2、P:442）。

### 6.2 実際に実行する phase plan

開発 branch 内で実装を順次統合し、ユーザーへ渡す新 API は一度の cutover とする。担当境界は将来の実装分担であり、今回 sub-agent を動かした記録ではない。単独開発なら同じ順序を維持し、並列可能な作業も同一人物が順に行えばよい（P:446〜470）。

|順序|作業|exit criteria|並列化できる所有境界|
|---|---|---|---|
|0：契約の穴を閉じる＋危険箇所の spike|本書の event50・field59 の disposition、authority/offline reconcile、owner/trust、patch/cursor/Job result、UI interaction、TLS policy を決める。生成器と媒体経路を小 fixture で検証|306項目の disposition が全件閉じる。Go/Swift/TS の omitted/null/union/error fixture 往復、対象4 OS の型 compile、Watch の download-first、TV pin＋relay、C layout/取消の実験証拠。未検証を「対応済み」にしない|contract 担当が schema/fixtures を所有。platform spike は Mac ABI と Mobile/Watch/TV に分けられる。生成物の編集権は contract だけ|
|1：共通境界と保存 seam|OpenAPI/共通 DTO、operation registry、Go facade、principal/error/capability、request context、Job/event 基本形を実装。既存 Go services を利用。repository を immutable projection/atomic commit に変更|LAN/bridge/Wails の operation/exposure/scope 集合一致。local operation が LAN に出ない。read が map を共有しない。entity＋journal＋dedup receipt の crash-before/after commit が一貫。JSON か限定 SQLite の実装を測定により選ぶ|Go application/repository と transport/bootstrap を別ファイル所有にする。先に interface/fixture を freeze。server/*.go の同時編集を避ける|
|2：再生の縦切りを完成|listTracks→session→queue→Go next/gain→directive→engine report→media→UI event。Mac local/official embed、TV/phone target、Go offline plan と再接続も同じ slice で通す|同曲重複、repeat/shuffle、stale report、二重 next、target 切断、host restart、Watch 単体既存 queue、offline→online の履歴/状態一致。headless が GUI engine を起動しない。発音の exactly-once は約束せず epoch で fencing|Go Playback/Media、Mac engine、Mobile/TV/Watch executor、TS renderer を fixture で並列化。再生 policy の変更権は Go 担当だけ|
|3：機能を同じ契約に全面化|lyrics/playlist/album/metadata/settings、scan/normalise/MTP/CD Job、pairing/TLS/credentials、Sync snapshot/delta/import/download を完成|旧機能の全 input/result が typed fixture 又は明示削除に対応。Job partial/cancel/interrupted、履歴 base、tombstone、gap ack、owner offline、disk full、lease expiry/renewal、ADTS slow receiver が通る。GUI必須機能は headless で409|Library/Lyrics/Playlist、Jobs＋MTP/CD、Identity/TLS/localIPC、Sync/Media を書込ファイル単位で分離。common schema の変更は contract 担当へ集約|
|4：全クライアントと補助境界を移行|Mac、iOS、Watch、TV、Windows Wails、desktop peer、tvOS receiver、WatchConnectivity、CLI/handoff を新 SDK/DTO に統一|全 client が同じ contract fixture を decode。Swift/TS の選曲/next/gain/prefetch 判断が残らず、描画/補間/OS 実行のみ。receiver の host 不在制限を UI に表示。GUI↔--serve 引継ぎ、QR redeem、再ペア、token rotation が成立|Swift Mac、Swift Mobile/Watch/TV、TS Windows、Go peer/CLI の所有を分離。shared Swift package/C header/生成 TS は read-only。phase2/3 と fixture ベースで先行可能|
|5：一回 cutover＋削除|複製データで migration リハーサル後、旧 router/reflection/App binding/固有 DTO/events/非公式 YouTube audio 経路を削除。新契約だけで起動|旧 route/method/event 使用ゼロ。禁止旧名称が新 router/schema/client/保存設定にゼロ。Track/playlist/lyrics/artwork/history/設定を比較、再実行耐性と backup 復元を確認。4 OS＋Windows、GUI/headless、revocation、pin mismatch を確認。変更前バックアップを rollback 単位とし互換 API は作らない|integration 担当が生成・migration・起動構成・削除集合を所有。各 client 担当は実機検証と検索証跡を返す|
|6：同じ契約の内部改善|server 分割、必要時 SQLite、journal compaction、prefetch/cache/transcode 並列化、対応 Job の resume、特殊 media loader を改善|公開 schema/operation の破壊的 diff ゼロ、既存 contract fixture と parity が通る。性能改善は計測で示す。新しく対応する能力だけ capability で広告|repository、scheduler、platform optimisation を独立所有。identity/authority/error/ack の意味を変更しない|

Phase 0/2 の実機・生成実験は**次の実装工程の exit criteria**であり、本レビューで成功したという報告ではない。今回完了したのは、読み取り可能なコード・SDK・二文書の照合と、この反証レビューの作成である。

採用の条件は「API が増えないこと」ではなく、既存の意味と所有権を後から覆さず、新しい任意 operation/capability を追加できることに置く。OpenAPI 3.0.3、HTTP SSE＋command、共通 DTO、Go 所有を軸にし、公開意味を固定した後の DB・package 配置・scheduler は交換可能にする（P:38、94、321、407）。

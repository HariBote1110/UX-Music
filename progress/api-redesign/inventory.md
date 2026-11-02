# UX Music API 実装インベントリー

調査対象は作業ツリーの実装。設計提案は含めない。行番号は本調査時点。`main.go:115` の bound receiver は `server.App` だけであり、native は同じ App を dispatcher に渡す（`cmd/uxcore/main.go:228`）。既存仕様との違いも実装を優先した（仕様: `progress/lan-api-v1.md:19`、過去のメソッド調査: `progress/native-bridge-call-classes-and-dto.md:3`）。

## 1. LAN HTTP API

`NewLANHTTPHandler` は pairing/remote/sync/local の4登録関数を合成し、外側に CORS と device auth を適用する（`server/app_remote.go:173`）。ポートは8765固定ではなく **8765–8774** の順で `0.0.0.0` にbindする（`server/app_remote.go:28,52,96`）。

表の共通記号: **E** = `{error:{code:string,message:string}}` JSON（`server/app_apierror.go:37,49,63`）、**P** = `http.Error` / `http.NotFound` の平文（呼出し箇所を各行に記載）。Bearer の行は全て認証失敗401 E（`server/app_apierror.go:102`）。全ルートで OPTIONS は認証・handler より先に204/空body（`server/app_remote.go:1002`）。JSON は `writeJSON` で Content-Type application/json（`server/app_remote.go:993`）。同関数のencode失敗は500 Eを書こうとするが、既に送信済みのHTTP statusは変更できない場合がある（同:995）。

**「任意」**はhandlerがmethodを検査しないという意味。認証とOPTIONSは上記共通処理。通常JSONの行には streaming・long-poll・Range・pagination の実装がない（各handlerを根拠とする）。ServeFile委譲のstatusはRange/条件付きHTTPに伴う標準応答を含み、アプリ独自JSONへ整形しない（例 `server/app_remote.go:364,429`）。

消費箇所の「直接」はURL構築／HTTP発行箇所。「呼出し一覧」はそのSwift wrapperを呼ぶ製品コードの全静的呼出しを列挙する。テスト・fixture・コメント・生成済みWailsファイルは消費件数に含めない。共通 `RemoteAPIClient` はiOSとtvOSから利用される（例は各行の呼出し一覧）。WatchはこのHTTPクライアントを直接呼ばずiPhone転送を使うため、その境界は§7で別記する。

### 1.1 identity

|method|path（登録1件=1行）|handler / 登録位置|auth|request|response|status / error|stream・poll・Range|headless|全consumer（直接・wrapper呼出し）|
|---|---|---|---|---|---|---|---|---|---|
|任意（想定GET、制限なし）|`/v1/identity`|`identityHandler` `server/app_identity.go:25`<br>登録 `server/app_pairing.go:86`|なし|入力なし。交渉ヘッダーは §7|identityResponse（server/app_identity.go:12）／syncProtocolNegotiation（server/app_sync_protocol.go:33）|200 JSON。メソッド起因405なし|通常JSON|roles に headless、remote.relay.v1 を除外（server/app_identity.go:39,49）|直接: `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:256`, `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:269`, `server/app_sync.go:284`, `server/app_handoff.go:39`, `internal/uxsync/reachability.go:84`<br>呼出し一覧: `UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:529` (fetchIdentity)<br>`UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:552` (ping)<br>`UX-Music-Mobile/UX-Music-Mobile/Services/RemoteConnectionResolver.swift:243` (fetchIdentity)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/SettingsScreen.swift:397` (ping)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/SettingsScreen.swift:501` (ping)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/SettingsScreen.swift:562` (ping)<br>`UX-Music-Mobile/UX-Music-TV/TVRelayModel.swift:145` (fetchIdentityCapabilities)|

### 1.2 pairing

|method|path（登録1件=1行）|handler / 登録位置|auth|request|response|status / error|stream・poll・Range|headless|全consumer（直接・wrapper呼出し）|
|---|---|---|---|---|---|---|---|---|---|
|POST|`/v1/pairing/start`|`syncPairingStartHandler` `server/app_pairing.go:92`<br>登録 `server/app_pairing.go:87`|なし|syncPairingStartRequest（同:44）: deviceId:string 必須、displayName:string、initiatorBaseUrl?:string|syncPairingStartResponse（同:50）: sessionId/deviceId/code/expiresAt:string|200; 400 deviceIdなし; 405; JSON E|通常JSON。TTL 2分（同:14,107）|通常（mode検査なし）|直接: `server/app_sync.go:138`, `UX-Music-Mobile/UX-Music-TV/URLSessionTVPairingClient.swift:16`<br>上位: `UX-Music-Mobile/UX-Music-TV/TVAppModel.swift:132`|
|POST|`/v1/pairing/confirm`|`syncPairingConfirmHandler` `server/app_pairing.go:134`<br>登録 `server/app_pairing.go:88`|なし|syncPairingConfirmRequest（同:57）: sessionId/code:string、initiatorDeviceId?/initiatorDisplayName?/initiatorBaseUrl?:string|syncPairingConfirmResponse（同:65）: deviceId/token:string|200; 400 invalid JSON; 401 invalid pairing code; 405; E|通常JSON。成功でセッション削除（同:153）|通常（mode検査なし）|直接: `server/app_sync.go:177`, `UX-Music-Mobile/UX-Music-TV/URLSessionTVPairingClient.swift:37`<br>上位: `UX-Music-Mobile/UX-Music-TV/TVAppModel.swift:140`|
|POST|`/v1/pairing/redeem`|`pairingRedeemHandler` `server/app_pairing.go:195`<br>登録 `server/app_pairing.go:89`|なし|pairingRedeemRequest（同:74）: secret/deviceId:string 必須、displayName?:string|pairingRedeemResponse（同:80）: deviceId/token:string|200; 400 JSON/必須値; 401 secret不正/期限切れ; 405; E|通常JSON。secret TTL5分、消費（同:15,248）|通常（mode検査なし）|直接: `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:563`<br>呼出し一覧: `UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:519` (redeemPairingSecret)|

### 1.3 remote ライブラリ・状態・操作

|method|path（登録1件=1行）|handler / 登録位置|auth|request|response|status / error|stream・poll・Range|headless|全consumer（直接・wrapper呼出し）|
|---|---|---|---|---|---|---|---|---|---|
|任意（想定GET、制限なし）|`/v1/remote/songs`|`remoteSongsHandler` `server/app_remote.go:247`<br>登録 `server/app_remote.go:184`|Bearer|なし|[]map[string]interface{}。保存曲の全キーから artwork を除き artworkId:string、hasLocalAudio:bool を追加、dedup/track補完（server/app_remote.go:256; server/app_remote_songs_order.go:10）。§6参照|200（ロード失敗も []、同:249）。E共通|通常JSON、全件。ページなし|通常（mode検査なし）|直接: `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:314`<br>呼出し一覧: `UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:579` (fetchSongs)<br>`UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:827` (fetchSongs)<br>`UX-Music-Mobile/UX-Music-TV/TVBrowseModel.swift:36` (fetchSongs)<br>`UX-Music-Mobile/UX-Music-TV/UXMusicTVApp.swift:185` (fetchSongs)|
|GET|`/v1/remote/lyrics`|`remoteLyricsHandler` `server/app_remote_lyrics_playlists.go:15`<br>登録 `server/app_remote.go:185`|Bearer|query id:string 必須（同:20）|{found:bool,type?:string,content?:string,translationContent?:string,translationFormat?:string}（同:31）|200（曲・歌詞なしもfound:false）;400;405;E|通常JSON|通常（mode検査なし）|直接: `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:338`<br>呼出し一覧: `UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:779` (fetchLyrics)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/SidecarScreen.swift:298` (fetchLyrics)<br>`UX-Music-Mobile/UX-Music-TV/TVNowPlayingView.swift:150` (fetchLyrics)|
|GET|`/v1/remote/playlists`|`remotePlaylistsHandler` `server/app_remote_lyrics_playlists.go:48`<br>登録 `server/app_remote.go:186`|Bearer|なし|[{name:string,songIds:[]string,pathsNotInLibrary?:[]string}]（同:61,82）|200（失敗も[]）;405;E|通常JSON、全件|通常（mode検査なし）|直接: `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:358`<br>呼出し一覧: `UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:813` (fetchDesktopPlaylists)<br>`UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:826` (fetchDesktopPlaylists)<br>`UX-Music-Mobile/UX-Music-TV/TVBrowseModel.swift:37` (fetchDesktopPlaylists)|
|GET|`/v1/remote/situation-playlists`|`remoteSituationPlaylistsHandler` `server/app_remote_lyrics_playlists.go:99`<br>登録 `server/app_remote.go:187`|Bearer|なし|[{name:string,songIds:[]string}] 固定順、空bucket省略（同:111,126）|200（ロード失敗も[]）;405;E|通常JSON、全件・生成時点|通常（mode検査なし）|直接: `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:352`<br>呼出し一覧: `UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:802` (fetchSituationPlaylists)|
|任意（想定GET、制限なし）|`/v1/remote/loudness`|`LANServer.remoteLoudnessHandler` `server/app_remote.go:436`<br>登録 `server/app_remote.go:193`|Bearer|なし|map[songID]保存loudness値（number又は{loudness,truePeak:number}）、空は{}（同:437,447; server/app_normalize.go:403,513）|200;E共通|通常JSON、全件|通常（mode検査なし）|直接: `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:319`<br>呼出し一覧: `UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:582` (fetchLoudness)<br>`UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:597` (fetchLoudness)<br>`UX-Music-Mobile/UX-Music-TV/TVPlaybackController.swift:182` (fetchLoudness)<br>`UX-Music-Mobile/UX-Music-TV/TVPlaybackController.swift:221` (fetchLoudness)|
|任意（想定GET、制限なし）|`/v1/remote/state`|`LANServer.remoteStateHandler` `server/app_remote.go:458`<br>登録 `server/app_remote.go:194`|Bearer|なし。認証deviceIDでsidecarが変化（同:488）|{position,duration:number,playing,paused:bool,title,artist,album,songId,artworkId:string,localMuted:bool,relay:{active:bool,title,thumbnail:string},sidecar:{active:bool},queue:{available,shuffled:bool,loopMode:string,index,count:int}}（server/app_audio.go:342; server/app_remote.go:459; server/app_remote_queue.go:10）|200;E共通|通常JSON。long-pollなし。クライアントが定期poll（§1.9）|modeで拒否しない。audioPlayerなしは0/false（server/app_audio.go:346）|直接: `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:394`<br>呼出し一覧: `UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:192` (fetchState)<br>`UX-Music-Mobile/UX-Music-Mobile/Services/RemoteConnectionResolver.swift:190` (fetchState)<br>`UX-Music-Mobile/UX-Music-Mobile/Services/RemoteConnectionResolver.swift:292` (fetchState)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/RemoteControlScreen.swift:484` (fetchState)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/RemoteControlScreen.swift:486` (fetchState)<br>`UX-Music-Mobile/UX-Music-TV/TVAppModel.swift:96` (fetchState)<br>`UX-Music-Mobile/UX-Music-TV/TVRelayModel.swift:149` (fetchState)<br>`UX-Music-Mobile/UX-Music-TV/TVRemotePlaySongCoordinator.swift:76` (fetchState)|
|GET|`/v1/remote/queue`|`LANServer.remoteQueueHandler` `server/app_remote_queue.go:24`<br>登録 `server/app_remote.go:195`|Bearer|なし|{available,shuffled:bool,loopMode:string,index:int,items:[{id,type,title,artist,album,artworkId:string}]}（同:29）。state.queueのcountは削除|200;405;E|通常JSON、全件|mode検査なし。inactiveはavailable:false,index:-1,items:[]（同:10,33）|直接: `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:450`<br>呼出し一覧: `UX-Music-Mobile/UX-Music-Mobile/Views/RemoteControlScreen.swift:636` (fetchQueue)|
|POST|`/v1/remote/command`|`LANServer.remoteCommandHandler` `server/app_remote.go:523`<br>登録 `server/app_remote.go:197`|Bearer|最大1024 bytes; {action:string,value?:float64,songId?:string,mode?:string}。action全種は §1.8（同:529,536）|{ok:bool,error?:string}（同:645）。成功true、内部実行失敗は200+false|200（内部失敗含む）;400本文/action/値;404 play-song未知曲;405;409 E gui_required/queue_unavailable/queue_changed（同:616; server/app_remote_queue.go:51）|通常JSON。イベントへの委譲完了は実再生完了を保証しない（同:566,604,639）|play-songのみ409 gui_required。queue未起動は409 queue_unavailable。他transportはnil player経路等（server/app_audio.go:109,125,141,208）|直接: `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:427`, `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:439`, `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:469`<br>呼出し一覧: `UX-Music-Mobile/UX-Music-Mobile/Views/RemoteControlScreen.swift:390` (sendQueueCommand)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/RemoteControlScreen.swift:405` (sendQueueCommand)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/RemoteControlScreen.swift:453` (sendCommand)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/RemoteControlScreen.swift:455` (sendCommand)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/RemoteControlScreen.swift:647` (sendQueueCommand)<br>`UX-Music-Mobile/UX-Music-TV/TVBrowseView.swift:608` (sendCommand)<br>`UX-Music-Mobile/UX-Music-TV/TVBrowseView.swift:614` (sendCommand)<br>`UX-Music-Mobile/UX-Music-TV/TVRelayModel.swift:180` (sendCommand)<br>`UX-Music-Mobile/UX-Music-TV/TVRemotePlaySongCoordinator.swift:54` (sendPlaySongCommand)|
|POST|`/v1/remote/play-event`|`App.remotePlayEventHandler` `server/app_remote_play_event.go:38`<br>登録 `server/app_remote.go:198`|Bearer|remotePlayEventRequest（同:18）: {trackId,playedAt:string（RFC3339）,durationPlayedSec?:float64}|remotePlayEventResponse（同:26）: {trackId,matchKey:string,count:int}|200;400 JSON/ID/date;404未知曲;405;500 store/apply失敗;E|通常JSON、eventIDによる重複排除（同:117）|通常（mode検査なし）|直接: `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:411`<br>呼出し一覧: `UX-Music-Mobile/UX-Music-TV/TVPlayEventReporter.swift:27` (postPlayEvent)<br>`UX-Music-Mobile/UX-Music-TV/TVPlayEventReporter.swift:30` (postPlayEvent)|

### 1.4 メディア配信

|method|path（登録1件=1行）|handler / 登録位置|auth|request|response|status / error|stream・poll・Range|headless|全consumer（直接・wrapper呼出し）|
|---|---|---|---|---|---|---|---|---|---|
|任意（想定GET/HEAD、制限なし）|`/v1/remote/file`|`remoteFileHandler` `server/app_remote.go:309`<br>登録 `server/app_remote.go:190`|Bearer または query token|id:string（優先）; source=original; bitrate=128/192/256/320（既定128、無効値も128）; stream=aac（sourceより優先）（同:310,352,357,371,684）|音声バイナリ。original または AAC m4a。変換失敗は原本にfallback（同:376）。stream はADTS AAC 256kbps/44.1kHz/2ch（server/app_remote_stream.go:59）|200/206/304/416等 ServeFile系;bare /fileでid省略は404 P（/file自体がID候補になる、同:312）;/file/の空suffixは400 E;403相対path;404曲/ファイルなしはP、YouTubeはE no_local_audio;stream開始前500 E（server/app_remote.go:318; server/app_remote_stream.go:43）|ServeFile:Range/条件付GET。stream:aac はchunked、Range無視、切断でffmpeg停止（server/app_remote_stream.go:38,56,98）|通常（mode検査なし）|直接: `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:296`, `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:496`<br>呼出し一覧: `UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:631` (downloadFile)<br>`UX-Music-Mobile/UX-Music-TV/TVPlaybackController.swift:71` (downloadFile)<br>`UX-Music-Mobile/UX-Music-TV/TVSongStreamController.swift:60` (songStreamRequest)|
|任意（想定GET/HEAD、制限なし）|`/v1/remote/file/`|`remoteFileHandler` `server/app_remote.go:309`<br>登録 `server/app_remote.go:191`|Bearer または query token|suffix songID、PathUnescape。query id が優先。他のqueryは上と同じ（同:310）|上記 /file と同じ（同一handler）|上記 /file と同じ（同一handler）|上記 /file と同じ。prefix登録（server/app_remote.go:191）|通常（mode検査なし）|**未使用**（対象Swift/TS/GoのURL構築を検索）|
|任意（想定GET/HEAD、制限なし）|`/v1/remote/artwork/`|`remoteArtworkHandler` `server/app_remote.go:394`<br>登録 `server/app_remote.go:192`|Bearer または query token|suffix artworkID または query id（優先）; 安全文字stem（同:397,934）|画像バイナリ jpg/jpeg/png/webp（同:983）|200/206/304/416等 ServeFile系;400 IDなし;403不正/範囲外;404なしP（同:401,412,417）|ServeFile Range/条件付GET。prefix登録|通常（mode検査なし）|直接: `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:230`, `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:530`<br>呼出し一覧: `UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:349` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:495` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:728` (downloadArtwork)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/AlbumDetailView.swift:49` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/AlbumDetailView.swift:74` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/ArtistDetailView.swift:48` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/ArtistDetailView.swift:72` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/ArtistDetailView.swift:101` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/LocalLibraryScreen.swift:390` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/LocalLibraryScreen.swift:454` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/LocalLibraryScreen.swift:505` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/LocalLibraryScreen.swift:542` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/NowPlayingView.swift:220` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/NowPlayingView.swift:1311` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/PlaylistDetailView.swift:66` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/PlaylistDetailView.swift:189` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/RemoteControlScreen.swift:611` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/RemoteControlScreen.swift:735` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/RemoteLibraryScreen.swift:386` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/RemoteLibraryScreen.swift:440` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/RemoteLibraryScreen.swift:492` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/RemotePlaylistDetailView.swift:103` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/RemotePlaylistDetailView.swift:145` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/SidecarScreen.swift:159` (artworkURL)<br>`UX-Music-Mobile/UX-Music-Mobile/Views/SidecarScreen.swift:434` (artworkURL)<br>`UX-Music-Mobile/UX-Music-TV/TVBrowseView.swift:411` (artworkURL)|
|GET（headlessは全method404）|`/v1/remote/relay`|`remoteRelayHandler` `server/app_remote_relay.go:322`<br>登録 `server/app_remote.go:196`|Bearer のみ|なし|audio/aac: AAC-LC ADTS 256kbps 放送（同:24,345）|200;401 E共通;404 P headless;409 E code=error 非active;405 E;500 E flusherなし（同:323）|chunked/Flush、Rangeなし、終了/切断まで。遅いsubscriberはchunk破棄（同:229,349）|404 P（gui_requiredではない）（同:323）|直接: `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:281`<br>呼出し一覧: `UX-Music-Mobile/UX-Music-TV/TVRelayPlaybackController.swift:51` (relayRequest)|

### 1.5 YouTube

|method|path（登録1件=1行）|handler / 登録位置|auth|request|response|status / error|stream・poll・Range|headless|全consumer（直接・wrapper呼出し）|
|---|---|---|---|---|---|---|---|---|---|
|GET|`/v1/remote/youtube/resolve`|`remoteYouTubeResolveHandler` `server/app_remote_youtube.go:17`<br>登録 `server/app_remote.go:188`|Bearer|query url:string 必須|{videoId,title,author,thumbnail:string,duration:int}（同:77; internal/youtube/youtube.go の型は §6）|200;400 urlなし/解決失敗;405;E|通常JSON、外部情報解決待ち|通常（mode検査なし）|直接: `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:370`<br>呼出し一覧: `UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:356` (resolveYouTubeVideo)|
|POST|`/v1/remote/youtube/add`|`LANServer.remoteYouTubeAddHandler` `server/app_remote_youtube.go:46`<br>登録 `server/app_remote.go:189`|Bearer|remoteYouTubeAddRequest（同:36）: {url:string}|保存された song map（同:67; server/app_youtube.go:94）|200;400 JSON/url/追加失敗;405;500 appなし;E|通常JSON、AddYouTubeLink 完了待ち|modeによる拒否なし。設定に従う AddYouTubeLink を実行（同:67）|直接: `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:385`<br>呼出し一覧: `UX-Music-Mobile/UX-Music-Mobile/Views/AddYouTubeLinkSheet.swift:59` (addYouTubeLink)|

### 1.6 Sync

|method|path（登録1件=1行）|handler / 登録位置|auth|request|response|status / error|stream・poll・Range|headless|全consumer（直接・wrapper呼出し）|
|---|---|---|---|---|---|---|---|---|---|
|POST|`/v1/sync/library/import`|`syncLibraryImportHandler` `server/app_sync_assets.go:247`<br>登録 `server/app_sync.go:89`|Bearer|multipart/form-data: metadata=syncLibraryImportRequest JSON（同:101）, file必須（既import時は不要）, artwork任意。ParseMultipartForm 64MiBはメモリ閾値（同:256,272,280）|syncLibraryImportResponse（同:107）: imported/skipped:bool,path?:string|200;400 multipart/metadata/必須項目;405;500更新/import失敗;507空容量不足;P。401はE（同:248）|upload、レスポンス通常JSON。Rangeなし|通常（mode検査なし）|直接: `server/app_sync_assets.go:833`|
|GET|`/v1/sync/library/snapshot`|`syncLibrarySnapshotHandler` `server/app_sync_assets.go:113`<br>登録 `server/app_sync.go:90`|Bearer|なし|syncLibrarySnapshotResponse（同:46）: {deviceId,displayName,generatedAt:string,count:int,tracks:[]map}。artwork除去、syncArtwork/syncPlayCount付与（同:136,146）|200;405/500 P;401 E（同:114）|全件snapshot。差分/ページなし|通常（mode検査なし）|直接: `server/app_sync_assets.go:488`|
|POST|`/v1/sync/library/events`|`App.syncLibraryEventsHandler` `server/app_sync.go:494`<br>登録 `server/app_sync.go:91`|Bearer|syncLibraryEventsRequest（同:31）: {deviceId:string,playEvents:[]uxsync.PlayEvent}。event型はinternal/uxsync/events.go:12|syncLibraryEventsResponse（server/app_sync.go:36）: {accepted:int,ack:uxsync.EventAck}（internal/uxsync/events.go:30）|200;400 invalid JSON;405;500ロード/保存/apply;E（server/app_sync.go:495）|通常JSON。push、eventID dedup、ack maxDeviceSequence/ackedEventIds（同:526）|通常（mode検査なし）|直接: `server/app_sync_auto.go:408`|
|GET|`/v1/sync/assets/`|`syncAssetFileHandler` `server/app_sync_assets.go:171`<br>登録 `server/app_sync.go:92`|Bearer のみ|suffix {trackID}/file または {trackID}/artwork; encoding=mp3_320/original（同:176,202; parseSyncAssetPath 同:1315）|file原本又はaudio/mpeg 320kbps stream; artwork画像。変換時X-UX-Music-Sync-Transfer-Encoding / X-UX-Music-Sync-Audio-Bitrate（同:209）|200/206/304/416等ServeFile系;403 ID/path;404種別/ファイルなし;405;500 transcode;P。401 E（同:172,232）|原本/画像はRange、mp3 streamはio.Copy・Rangeなし（同:214,229,244）|通常（mode検査なし）|直接: `server/app_sync_assets.go:511`, `server/app_sync_assets.go:1224`|
|任意（想定GET、制限なし）|`/v1/sync/discover`|`syncDiscoverHandler` `server/app_sync.go:96`<br>登録 `server/app_sync.go:93`|Bearer|query timeoutMs:int。既定2000、<=0は2000、最大10000ms（同:255）|[]uxsync.MDNSPeer（internal/uxsync/mdns.go:46）|200;500 discover失敗 E（server/app_sync.go:103）|通常JSON。探索待機のみ、long-pollではない|通常（mode検査なし）|**未使用**（対象Swift/TS/GoのURL構築を検索）|

### 1.7 local

|method|path（登録1件=1行）|handler / 登録位置|auth|request|response|status / error|stream・poll・Range|headless|全consumer（直接・wrapper呼出し）|
|---|---|---|---|---|---|---|---|---|---|
|POSTのみ（他は404）|`/v1/local/shutdown`|`localShutdownHandler` `server/app_local.go:42`<br>登録 `server/app_local.go:39`|local-only（loopback RemoteAddr、token不要）|なし|空body（同:55）|200;GUI/非POST/非loopbackは404 P（同:43）|通常応答。shutdown trigger|headlessのみ200（同:43）|直接: `server/app_handoff.go:145`|

### 1.8 command の全アクションと実行経路

`action` は `toggle`, `play`, `pause`, `stop`, `seek`, `next`, `prev`, `play-song`, `set-shuffle`, `set-loop`, `queue-jump` の12種（`server/app_remote.go:556,576`）。`seek` のvalueは秒、`set-shuffle` はvalue!=0、`set-loop` のmodeはoff/all/one、`queue-jump` のvalueは整数indexで任意songIdによる一致検査を行う（`server/app_remote_queue.go:57`）。

native embed があれば `routeNativeEmbed`、Wails embed relay がactiveなら `remote-embed-command` イベントへ委譲（`server/app_remote.go:556,563`）。next/prev はGo queueがactiveなら直接操作、そうでなければ `remote-command`、play-song は `emitOrQueueIntent("remote-play-song", songID)`（同:591,639）。JSONのok:trueは委譲を受理した時点の応答である（同:559,570,649）。

### 1.9 全消費箇所の解釈・poll

ルート表のSwift wrapper呼出しには同名メソッドの静的候補も含む。`ping` は `fetchIdentity` を使う（`UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:248`）。`downloadFile` は生成したURLを `ProgressDownloadSession` に渡す（同:486,615）。画像文字列は `artworkURL`、ファイルstreamは `songStreamRequest` で生成される（同:227,292）。HTTPを発行する本体は表の直接欄に集約される。

`src/` と `UX-Music-Mac/` にはLAN v1のURL構築箇所を発見しなかった（検索: `rg -n 'v1/' src UX-Music-Mac -g '*.ts' -g '*.tsx' -g '*.js' -g '*.swift'`。§3/4のin-process経由）。GoのSync peerは表の snapshot/assets/import/events/pairing/identity の箇所を用いる。`/v1/sync/discover` は直接HTTP consumer未使用で、Wails/nativeでは `DiscoverSyncDevices` を呼ぶ（`server/app_sync.go:111`）。

LAN状態はpushされずクライアントpoll。iOSのRemote ControlとSidecarは2秒（`UX-Music-Mobile/UX-Music-Mobile/Views/RemoteControlScreen.swift:125`; `UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:164`）。tvOS relayは既定5秒（`UX-Music-Mobile/UX-Music-TV/TVRelayModel.swift:126`）、remote-play-song待機は0.5秒間隔・timeout10秒（`UX-Music-Mobile/UX-Music-TV/TVRemotePlaySongCoordinator.swift:24,76`）。いずれもHTTP handler自体のlong-pollではない（`server/app_remote.go:458`）。


### 1.10 LANとは別のHTTP入口（登録漏れ防止の補足）

以下は25件のLAN登録数に含めない。`rg`で見つかる非testのGo HandleFuncはLAN25件にloopback embed1件を足した26件（`server/embed_host.go:129`）。assetは独自HandlerFunc分岐、pprofは標準ライブラリのDefaultServeMux登録である（`asset_handler.go:14`; `internal/diagnostics/pprof.go:12`）。

|method|path / handler|auth・request|response / status / streaming|headless|consumer|
|---|---|---|---|---|---|
|任意（検査なし）|127.0.0.1:自動port `/embed` → anonymous handler `server/embed_host.go:129`|loopbackのみbind、tokenなし。query v=11文字YouTube ID（同:119,156）|HTML 200、invalid ID 400平文、unknown path404標準。no-store。Range/long-pollなし（同:130）|headless startupは起動しない。binding自体にmode gateなし（同:172; `server/app_serve.go:27`）|`GetYouTubeEmbedURL` の返却URL経由。TS: `src/renderer/js/features/youtube-embed-player.ts`（下記全参照索引）、native `EmbedSessionBegin` のURLとWKWebView（`server/app_embed_native.go:164`; `UX-Music-Mac/Sources/UI/Stores/YouTubeEmbedSession.swift:1`）|
|任意（検査なし）|Wails asset `/safe-artwork/` → `newAssetHandler` `asset_handler.go:14,18`|Wails assetserver内、Bearerなし。suffix filenameをResolveArtworkPathで検証|ServeFile画像、403平文、missing404等、Range委譲（同:20,25）|Wails未起動では入口なし（`main.go:92`）|renderer artwork URL生成。全literal参照は§7.6|
|任意（検査なし）|Wails asset `/safe-media/` → 同handler `asset_handler.go:28`|escaped suffixをdecode、library登録絶対pathと照合。Bearerなし（同:47,73）|ServeFile音声、403/404平文、Range委譲（同:30,40）|同上|renderer media URL生成。全literal参照は§7.6|
|標準pprofの登録に委譲|loopback任意port `/debug/pprof/*` → DefaultServeMux `internal/diagnostics/pprof.go:12,59`|UXMUSIC_PPROF opt-in、loopback addressのみ。device tokenなし（同:25）|標準net/http/pprof。個々のmethod/statusはrepo内定義なし＝不明（標準ライブラリ実装は本調査のAPI件数外）|GUI/headless共通start（`main.go:33`; `cmd/uxcore/main.go:60`）|repo内製品client未使用。開発者診断入口（同pprof:15）|


### 1.11 Go peer client の上位呼出し全索引

HTTP発行は§1の直接欄、ここではその関数/APIのGo製品コード上の全静的呼出しを列挙（定義・test・コメントを除外）。

|client function|route|全Go呼出し箇所|
|---|---|---|
|`fetchSyncIdentity`|`/v1/identity`|`server/app_sync.go:132`<br>`server/app_sync.go:168`<br>`server/app_sync_assets.go:317`<br>`server/app_sync_assets.go:389`<br>`server/app_sync_auto.go:76`<br>`server/app_sync_auto.go:236`|
|`StartSyncPairing`|`/v1/pairing/start`|`server/app_sync_cli.go:25`|
|`ConfirmSyncPairing`|`/v1/pairing/confirm`|`server/app_sync_cli.go:29`|
|`fetchSyncLibrarySnapshot`|`/v1/sync/library/snapshot`|`server/app_sync_assets.go:325`<br>`server/app_sync_auto.go:149`<br>`server/app_sync_unified.go:362`|
|`downloadSyncTrackAsset`|`/v1/sync/assets/{id}/file`|`server/app_sync_assets.go:360`<br>`server/app_sync_unified.go:66`|
|`downloadSyncArtworkAsset`|`/v1/sync/assets/{id}/artwork`|`server/app_sync_assets.go:577`<br>`server/app_sync_assets.go:1199`|
|`uploadSyncTrackAsset`|`/v1/sync/library/import`|`server/app_sync_assets.go:437`|
|`pushSyncPlayEvents`|`/v1/sync/library/events`|`server/app_sync_auto.go:89`<br>`server/app_sync_auto.go:248`|

## 2. tvOS receiver（8766）

`TVRemoteControlServer` はNWListener、既定8766、mDNS `_uxmusic-remote._tcp`、TXTに独立control tokenを公開する（`UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:16,34,50`）。Hostのdevice tokenとは別（同:42）。1 requestごとに接続close、Content-Length付きJSON（`UX-Music-Mobile/UX-Music-TV/TVRemoteHTTPMessage.swift:79`）。全ルートでstream/long-poll/Rangeなし、headlessというモードはない（receiver実装: `UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:100`）。

|method|path|handler|auth|request|response|status / error|stream / headless|全consumer|
|---|---|---|---|---|---|---|---|---|
|GET|`/v1/identity`|respond(to:) `UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:102`|なし|なし|{hostname:string,roles:["tv"]} `UX-Music-Mobile/UX-Music-TV/TVRemoteCommandHandler.swift:92`|200。未対応method/pathは404 {error:"not found"} `UX-Music-Mobile/UX-Music-TV/TVRemoteHTTPMessage.swift:65`|なし / 該当なし|専用consumer未使用。RemoteAPIClientで呼ぶこと自体は可能で、deviceIdはdefault空へdecode（`UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:120`）。下のTVターゲット呼出し索引|
|GET|`/v1/remote/state`|respond(to:) 同server:107|Bearer control token。大文字小文字を区別する `UX-Music-Mobile/UX-Music-TV/TVRemoteCommandHandler.swift:81`|なし|{title,artist,album:string,position,duration,volume:Double,playing,paused:Bool} 同handler:55|200;401 {error:"unauthorized"} `UX-Music-Mobile/UX-Music-TV/TVRemoteHTTPMessage.swift:61`|なし / 該当なし|§1 fetchStateの全箇所のうちTV target選択時。下のTVターゲット索引|
|POST|`/v1/remote/command`|handleCommand(body:) `UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:134`|Bearer control token|{action:string,value?:number}。toggle/play/pause/next/prev/previous/seek/volume。seek/volumeにvalue必須 `UX-Music-Mobile/UX-Music-TV/TVRemoteCommandHandler.swift:32`|{ok:true}。next/prev Task完了前に応答 同server:154|200;400 {ok:false,error:string};401 {error:string};未対応method/path404 {error:string} 同server:139;同HTTPMessage:61|なし / 該当なし|§1 sendCommandの全箇所のうちTV target選択時。下のTVターゲット索引|

TV向けの実呼出しは `UX-Music-Mobile/UX-Music-Mobile/Views/RemoteControlScreen.swift:169` でclientを作り、同:453（command）、同:484（state）。TV identity専用の呼出しは **未使用**（TVRemoteDiscoveryServiceとRemoteControlScreenにidentity HTTP発行なし、前者はTXTを解決: `UX-Music-Mobile/UX-Music-Mobile/Services/TVRemoteDiscoveryService.swift:26,95`）。

Go側tvOS receiverクライアントは **未使用／実装を発見できず**。`rg -n '8766|_uxmusic-remote|TVRemote|/v1/remote' server internal cmd pkg -g '*.go' -g '!**/*test.go'` で登録・handler・コメント以外のreceiver向けHTTP発行を発見しなかった。実在するclientはiOSの `TVRemoteDiscoveryService` と `RemoteAPIClient`（`UX-Music-Mobile/UX-Music-Mobile/Services/TVRemoteDiscoveryService.swift:34`; `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:435`）。

## 3. Wails bindings（App 公開メソッド全件）

公開メソッド **155件**。`main.go:115` のBindはAppだけ。他のbound structはない。生成済み `src/renderer/wailsjs/go/server/App.d.ts` は **152件**、ライフサイクル `Startup/Shutdown/BeforeClose` の3件を除く集合と一致（照合は§8）。

Wailsからの呼出しは全件Promise（`src/renderer/wailsjs/go/server/App.d.ts:1`以降）。「Go実行」は本体にgo文があるものを背景起動あり、それ以外を呼出し内処理とした静的分類。呼出し先の所要時間の保証ではない。C同期/非同期入口は同じdispatcher（`cmd/uxcore/main.go:317,332`）。Swiftの実際の同期／非同期選択は§4に全列挙。

renderer件数は生成・型宣言・テスト・node_modules・distを除く `.Method(...)` / `.Method?.(...)` の直接呼出し数／ファイル数。0は未使用。bridgeとshimを経由する上位箇所は§3.2。nativeの「はい」はSwift利用の有無ではなくdispatcher公開を表す（`internal/nativebridge/dispatcher.go:27`; `server/app_native_adapter.go:8`）。

### 3.1 全公開メソッド（native の name → Go handler 対応も同表）

|signature|Go定義|Wails / Go実行|renderer 呼出し数 / ファイル数・全箇所|native公開|
|---|---|---|---|---|
|`Startup(ctx context.Context)`|`server/app.go:129`|lifecycle hook（生成なし）|0 / 0<br>未使用|除外|
|`Ping() string`|`server/app.go:197`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/wails-check.ts:9`|はい（同名→左記Go定義）|
|`SelectAndChangeAlbumArtwork(albumKey string) error`|`server/app_artwork.go:17`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/ui/grid-renderer.ts:85`|はい（同名→左記Go定義）|
|`AudioListDevices() ([]audio.Device, error)`|`server/app_audio.go:37`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/ui/ui-manager.ts:337`|はい（同名→左記Go定義）|
|`AudioSetDevice(deviceID string) error`|`server/app_audio.go:45`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:188`|はい（同名→左記Go定義）|
|`AudioGetCurrentDevice() string`|`server/app_audio.go:53`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`MarkNextPlaybackRemoteInitiated()`|`server/app_audio.go:67`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/playback-manager.ts:182`|はい（同名→左記Go定義）|
|`AudioIsLocalMuted() bool`|`server/app_audio.go:82`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`AudioPlay(filePath string, gainLinear float64) error`|`server/app_audio.go:90`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:832`|はい（同名→左記Go定義）|
|`AudioPause() error`|`server/app_audio.go:109`|Promise; 呼出し内処理|2 / 1<br>`src/renderer/js/features/player.ts:147`<br>`src/renderer/js/features/player.ts:896`|はい（同名→左記Go定義）|
|`AudioResume() error`|`server/app_audio.go:125`|Promise; 呼出し内処理|2 / 1<br>`src/renderer/js/features/player.ts:131`<br>`src/renderer/js/features/player.ts:898`|はい（同名→左記Go定義）|
|`AudioStop() error`|`server/app_audio.go:141`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:802`|はい（同名→左記Go定義）|
|`AudioStartWebViewTap() error`|`server/app_audio.go:169`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/features/player.ts:701`<br>`src/renderer/js/features/youtube-embed-e2e.ts:88`|はい（同名→左記Go定義）|
|`AudioStopWebViewTap() error`|`server/app_audio.go:200`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:797`|はい（同名→左記Go定義）|
|`AudioSeek(seconds float64) error`|`server/app_audio.go:208`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:176`|はい（同名→左記Go定義）|
|`AudioSetVolume(volume float64)`|`server/app_audio.go:219`|Promise; 呼出し内処理|9 / 4<br>`src/renderer/js/features/player.ts:743`<br>`src/renderer/js/features/player.ts:836`<br>`src/renderer/js/features/youtube-embed-e2e.ts:42`<br>`src/renderer/js/features/youtube-embed-e2e.ts:46`<br>`src/renderer/js/features/youtube-embed-e2e.ts:50`<br>`src/renderer/js/ui/player-ui.ts:355`<br>`src/renderer/js/ui/player-ui.ts:369`<br>`src/renderer/js/utils/debug-commands.ts:24`<br>`src/renderer/js/utils/debug-commands.ts:45`|はい（同名→左記Go定義）|
|`AudioDebugOutputRMS() float64`|`server/app_audio.go:265`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/features/youtube-embed-e2e.ts:21`<br>`src/renderer/js/utils/debug-commands.ts:26`|はい（同名→左記Go定義）|
|`AudioSetNormalisationGain(gain float64)`|`server/app_audio.go:273`|Promise; 呼出し内処理|3 / 2<br>`src/renderer/js/features/player.ts:775`<br>`src/renderer/js/features/player.ts:800`<br>`src/renderer/js/features/youtube-embed-e2e.ts:92`|はい（同名→左記Go定義）|
|`AudioSetEqualizer(settings AudioEqualizerSettings)`|`server/app_audio.go:281`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/audio-graph.ts:403`|はい（同名→左記Go定義）|
|`AudioGetPosition() float64`|`server/app_audio.go:289`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:340`|はい（同名→左記Go定義）|
|`AudioGetDuration() float64`|`server/app_audio.go:300`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:341`|はい（同名→左記Go定義）|
|`AudioIsPlaying() bool`|`server/app_audio.go:311`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:342`|はい（同名→左記Go定義）|
|`AudioIsPaused() bool`|`server/app_audio.go:322`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:343`|はい（同名→左記Go定義）|
|`AudioGetFrequencyData() []uint8`|`server/app_audio.go:333`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/visualizer.ts:158`|はい（同名→左記Go定義）|
|`AudioGetStatus() map[string]interface{}`|`server/app_audio.go:342`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:328`|はい（同名→左記Go定義）|
|`AudioSetNowPlayingMetadata(metadata map[string]interface{}) error`|`server/app_audio.go:365`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:549`|はい（同名→左記Go定義）|
|`StartDeviceWatcher()`|`server/app_audio.go:416`|Promise; 背景起動あり|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`StopDeviceWatcher()`|`server/app_audio.go:484`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`CDScan() ([]cdrip.Track, error)`|`server/app_cdrip.go:13`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:271`|はい（同名→左記Go定義）|
|`CDSearchTOC(tracks []cdrip.Track) ([]cdrip.ReleaseInfo, error)`|`server/app_cdrip.go:17`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:282`|はい（同名→左記Go定義）|
|`CDSearchText(query string) ([]cdrip.ReleaseInfo, error)`|`server/app_cdrip.go:21`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:293`|はい（同名→左記Go定義）|
|`CDApplyMetadata(args map[string]interface{}) (*cdrip.ReleaseInfo, error)`|`server/app_cdrip.go:25`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:304`|はい（同名→左記Go定義）|
|`CDSearchVocaDB(query string) ([]cdrip.ReleaseInfo, error)`|`server/app_cdrip.go:36`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:322`|はい（同名→左記Go定義）|
|`CDApplyVocaDBMetadata(args map[string]interface{}) (*cdrip.ReleaseInfo, error)`|`server/app_cdrip.go:40`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:333`|はい（同名→左記Go定義）|
|`CDStartRip(args map[string]interface{}) (interface{}, error)`|`server/app_cdrip.go:51`|Promise; 背景起動あり|2 / 1<br>`src/renderer/js/core/env-setup.ts:55`<br>`src/renderer/js/core/env-setup.ts:350`|はい（同名→左記Go定義）|
|`CDCancelRip()`|`server/app_cdrip.go:197`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`CDEject() error`|`server/app_cdrip.go:200`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`GetCollectionShufflePreferences() (map[string]string, error)`|`server/app_collection_shuffle.go:31`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/collection-shuffle.ts:46`|はい（同名→左記Go定義）|
|`SetCollectionShufflePreference(kind string, key string, preference string) error`|`server/app_collection_shuffle.go:48`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/collection-shuffle.ts:66`|はい（同名→左記Go定義）|
|`EmbedSessionBegin(songID string) (EmbedSessionInfo, error)`|`server/app_embed_native.go:164`|Promise; 背景起動あり|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`EmbedStartAudioTap(songID string) (EmbedTapResult, error)`|`server/app_embed_native.go:226`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`EmbedSessionEnd(songID string) error`|`server/app_embed_native.go:399`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`EmbedReportEnded(songID string) error`|`server/app_embed_native.go:409`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`EmbedReportError(songID string, code int) error`|`server/app_embed_native.go:430`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`DeleteSongs(paths []string, deleteFiles bool) ([]string, error)`|`server/app_library.go:13`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/core/init-listeners.ts:159`<br>`src/renderer/js/ui/list-renderer.ts:169`|はい（同名→左記Go定義）|
|`SaveAlbumSongOrder(albumKey string, orderedSongIds []string) error`|`server/app_library.go:87`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/ui/album-order-editor.ts:141`|はい（同名→左記Go定義）|
|`AudioStartLiveLoudnessCorrection(targetLoudness float64)`|`server/app_live_loudness.go:33`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:778`|はい（同名→左記Go定義）|
|`AudioStopLiveLoudnessCorrection()`|`server/app_live_loudness.go:41`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:795`|はい（同名→左記Go定義）|
|`AudioLiveLoudnessCorrectionGain() float64`|`server/app_live_loudness.go:50`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`GetLyrics(fileName string) (interface{}, error)`|`server/app_lyrics.go:8`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/core/bridge.ts:155`<br>`src/renderer/js/core/env-setup.ts:227`|はい（同名→左記Go定義）|
|`SaveLrcFile(fileName string, content string) error`|`server/app_lyrics.go:13`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:244`|はい（同名→左記Go定義）|
|`HandleLyricsDrop(paths []string) error`|`server/app_lyrics.go:18`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/core/bridge.ts:83`<br>`src/renderer/js/core/env-setup.ts:20`|はい（同名→左記Go定義）|
|`MTPInitialize() error`|`server/app_mtp.go:19`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:356`|はい（同名→左記Go定義）|
|`MTPFetchDeviceInfo() (map[string]interface{}, error)`|`server/app_mtp.go:23`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:359`|はい（同名→左記Go定義）|
|`MTPFetchStorages() ([]mtp.Storage, error)`|`server/app_mtp.go:27`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:362`|はい（同名→左記Go定義）|
|`MTPWalk(opts mtp.WalkOptions) (interface{}, error)`|`server/app_mtp.go:31`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/core/api/mtp.ts:10`<br>`src/renderer/js/core/env-setup.ts:369`|はい（同名→左記Go定義）|
|`MTPUploadFiles(opts mtp.TransferOptions) error`|`server/app_mtp.go:55`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:372`|はい（同名→左記Go定義）|
|`MTPDownloadFiles(opts mtp.TransferOptions) error`|`server/app_mtp.go:70`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/core/api/mtp.ts:37`<br>`src/renderer/js/core/env-setup.ts:378`|はい（同名→左記Go定義）|
|`MTPUploadFilesWithStructure(data map[string]interface{}) (map[string]interface{}, error)`|`server/app_mtp.go:128`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:375`|はい（同名→左記Go定義）|
|`MTPDeleteFile(opts mtp.DeleteOptions) error`|`server/app_mtp.go:215`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/core/api/mtp.ts:52`<br>`src/renderer/js/core/env-setup.ts:391`|はい（同名→左記Go定義）|
|`SelectMTPDownloadFolder() (string, error)`|`server/app_mtp.go:219`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/core/api/mtp.ts:27`<br>`src/renderer/js/core/env-setup.ts:397`|はい（同名→左記Go定義）|
|`MTPMakeDirectory(opts mtp.MakeDirOptions) error`|`server/app_mtp.go:225`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:394`|はい（同名→左記Go定義）|
|`MTPSelectDownloadFolder() (string, error)`|`server/app_mtp.go:229`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`MTPDispose() error`|`server/app_mtp.go:235`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:400`|はい（同名→左記Go定義）|
|`MTPEject() error`|`server/app_mtp.go:239`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`MTPGetUntransferredSongs(librarySongs []interface{}) (map[string]interface{}, error)`|`server/app_mtp.go:265`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:383`|はい（同名→左記Go定義）|
|`GetMTPDevices() (interface{}, error)`|`server/app_mtp.go:368`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`NormalizeAnalyze(path string) normalize.AnalysisResult`|`server/app_normalize.go:18`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:66`|はい（同名→左記Go定義）|
|`NormalizeApply(job normalize.NormalizeJob) normalize.NormalizeResult`|`server/app_normalize.go:26`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`NormalizeGetFFmpegStatus() map[string]interface{}`|`server/app_normalize.go:137`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`NormalizeCancelJob()`|`server/app_normalize.go:143`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`NormalizeStartJob(jobType string, files []interface{}, options interface{})`|`server/app_normalize.go:149`|Promise; 背景起動あり|2 / 1<br>`src/renderer/js/core/env-setup.ts:58`<br>`src/renderer/js/core/env-setup.ts:408`|はい（同名→左記Go定義）|
|`GetLoudnessValue(path string) (interface{}, error)`|`server/app_normalize.go:306`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:173`|はい（同名→左記Go定義）|
|`GetAllLoudnessData() (map[string]interface{}, error)`|`server/app_normalize.go:322`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:178`|はい（同名→左記Go定義）|
|`GetLibraryForNormalize() ([]interface{}, error)`|`server/app_normalize.go:326`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:184`|はい（同名→左記Go定義）|
|`SelectFilesForNormalize() ([]string, error)`|`server/app_normalize.go:331`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:190`|はい（同名→左記Go定義）|
|`SelectNormalizeOutputFolder() (string, error)`|`server/app_normalize.go:344`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:202`|はい（同名→左記Go定義）|
|`SelectFolderForNormalize() ([]string, error)`|`server/app_normalize.go:354`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:196`|はい（同名→左記Go定義）|
|`RecordParkUIState(viewID string, scrollTop float64)`|`server/app_park.go:108`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:45`|はい（同名→左記Go定義）|
|`ConsumeParkedUIState() map[string]interface{}`|`server/app_park.go:119`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/park.ts:131`|はい（同名→左記Go定義）|
|`WindowSetParked(parked bool)`|`server/app_park.go:137`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/park.ts:129`|はい（同名→左記Go定義）|
|`ConsumePendingIntent() map[string]interface{}`|`server/app_park.go:259`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/park.ts:145`|はい（同名→左記Go定義）|
|`GetPerformanceSnapshot() (PerformanceSnapshot, error)`|`server/app_perf.go:24`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:169`|はい（同名→左記Go定義）|
|`LoadLibrary()`|`server/app_playlist.go:21`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/core/bridge.ts:60`<br>`src/renderer/js/ui/list-renderer.ts:188`|はい（同名→左記Go定義）|
|`GetUnifiedLibrary() (map[string]interface{}, error)`|`server/app_playlist.go:33`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`RequestInitialLibrary()`|`server/app_playlist.go:71`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:16`|はい（同名→左記Go定義）|
|`LoadPlayCounts()`|`server/app_playlist.go:76`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/core/bridge.ts:90`<br>`src/renderer/js/core/env-setup.ts:18`|はい（同名→左記Go定義）|
|`IncrementPlayCount(song map[string]interface{})`|`server/app_playlist.go:83`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:97`|はい（同名→左記Go定義）|
|`SongFinished(song map[string]interface{})`|`server/app_playlist.go:163`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:104`|はい（同名→左記Go定義）|
|`SongSkipped(data map[string]interface{})`|`server/app_playlist.go:185`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:111`|はい（同名→左記Go定義）|
|`RequestPlaylistsWithArtwork()`|`server/app_playlist.go:225`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:67`|はい（同名→左記Go定義）|
|`GetPlaylistDetails(name string) (interface{}, error)`|`server/app_playlist.go:266`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/core/bridge.ts:148`<br>`src/renderer/js/core/env-setup.ts:126`|はい（同名→左記Go定義）|
|`GetSituationPlaylists() (interface{}, error)`|`server/app_playlist.go:292`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/core/bridge.ts:162`<br>`src/renderer/js/core/env-setup.ts:132`|はい（同名→左記Go定義）|
|`CreatePlaylist(name string) error`|`server/app_playlist.go:313`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/core/bridge.ts:176`<br>`src/renderer/js/core/env-setup.ts:148`|はい（同名→左記Go定義）|
|`GetAllPlaylists() ([]string, error)`|`server/app_playlist.go:322`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:168`|はい（同名→左記Go定義）|
|`DeletePlaylist(name string) error`|`server/app_playlist.go:327`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/core/bridge.ts:194`<br>`src/renderer/js/core/env-setup.ts:143`|はい（同名→左記Go定義）|
|`RenamePlaylist(data map[string]interface{}) error`|`server/app_playlist.go:339`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/core/bridge.ts:183`<br>`src/renderer/js/core/env-setup.ts:138`|はい（同名→左記Go定義）|
|`AddSongsToPlaylist(data map[string]interface{}) (int, error)`|`server/app_playlist.go:353`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/core/bridge.ts:134`<br>`src/renderer/js/core/env-setup.ts:158`|はい（同名→左記Go定義）|
|`AddAlbumToPlaylist(data map[string]interface{}) (map[string]interface{}, error)`|`server/app_playlist.go:374`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:163`|はい（同名→左記Go定義）|
|`UpdatePlaylistSongOrder(data map[string]interface{}) error`|`server/app_playlist.go:405`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:153`|はい（同名→左記Go定義）|
|`QueueSet(items []map[string]interface{}, startIndex int) error`|`server/app_queue.go:363`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`QueueSetWithShuffle(items []map[string]interface{}, startIndex int, shuffled bool) error`|`server/app_queue.go:378`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/playback-manager.ts:477`|はい（同名→左記Go定義）|
|`QueueStartCollection(items []map[string]interface{}, startIndex int, kind string, key string) error`|`server/app_queue.go:392`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`QueueNext() error`|`server/app_queue.go:417`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/playback-manager.ts:559`|はい（同名→左記Go定義）|
|`QueuePrev() error`|`server/app_queue.go:436`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/playback-manager.ts:594`|はい（同名→左記Go定義）|
|`QueueJump(index int) error`|`server/app_queue.go:454`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/playback-manager.ts:479`|はい（同名→左記Go定義）|
|`QueueSetShuffle(shuffled bool)`|`server/app_queue.go:471`|Promise; 呼出し内処理|2 / 1<br>`src/renderer/js/features/playback-manager.ts:121`<br>`src/renderer/js/features/playback-manager.ts:622`|はい（同名→左記Go定義）|
|`QueueSetLoopMode(mode string)`|`server/app_queue.go:480`|Promise; 呼出し内処理|2 / 1<br>`src/renderer/js/features/playback-manager.ts:122`<br>`src/renderer/js/features/playback-manager.ts:671`|はい（同名→左記Go定義）|
|`QueueGetState() map[string]interface{}`|`server/app_queue.go:490`|Promise; 呼出し内処理|2 / 1<br>`src/renderer/js/features/playback-manager.ts:128`<br>`src/renderer/js/features/playback-manager.ts:746`|はい（同名→左記Go定義）|
|`QueueAdvanceFinished()`|`server/app_queue.go:503`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:727`|はい（同名→左記Go定義）|
|`GetLANAddress() string`|`server/app_remote.go:1043`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`GetLANServerStatus() LANServerStatus`|`server/app_remote.go:1048`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`GetPairingURL() string`|`server/app_remote.go:1053`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/utils/init-settings.ts:106`|はい（同名→左記Go定義）|
|`GetPairingQRDataURL() (string, error)`|`server/app_remote.go:1058`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/utils/init-settings.ts:102`|はい（同名→左記Go定義）|
|`ReportEmbedPlaybackState(position, duration float64, playing bool) error`|`server/app_remote_embed_state.go:65`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:121`|はい（同名→左記Go定義）|
|`NotifyYouTubePlaybackState(active bool, title string, thumbnailURL string) error`|`server/app_remote_relay_notify.go:43`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:637`|はい（同名→左記Go定義）|
|`ScanLibrary(paths []string) scanner.ScanResult`|`server/app_scanner.go:19`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:74`|はい（同名→左記Go定義）|
|`SetLibraryPath() (string, error)`|`server/app_scanner.go:108`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:49`|はい（同名→左記Go定義）|
|`GetSettings() (interface{}, error)`|`server/app_settings.go:14`|Promise; 呼出し内処理|3 / 2<br>`src/renderer/js/core/bridge.ts:120`<br>`src/renderer/js/core/env-setup.ts:22`<br>`src/renderer/js/core/env-setup.ts:114`|はい（同名→左記Go定義）|
|`SaveSettings(settings interface{}) error`|`server/app_settings.go:19`|Promise; 呼出し内処理|3 / 3<br>`src/renderer/js/core/bridge.ts:127`<br>`src/renderer/js/core/env-setup.ts:26`<br>`src/renderer/js/ui/player-ui.ts:376`|はい（同名→左記Go定義）|
|`GetArtworksDir() string`|`server/app_settings.go:49`|Promise; 呼出し内処理|2 / 2<br>`src/renderer/js/core/bridge.ts:141`<br>`src/renderer/js/core/env-setup.ts:120`|はい（同名→左記Go定義）|
|`GetArtworkAsDataURL(filename string) (string, error)`|`server/app_settings.go:55`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:255`|はい（同名→左記Go定義）|
|`Shutdown(ctx context.Context)`|`server/app_shutdown.go:12`|lifecycle hook（生成なし）|0 / 0<br>未使用|除外|
|`ListPairedRemoteDevices() []PairedRemoteDevice`|`server/app_sidecar.go:142`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:219`|はい（同名→左記Go定義）|
|`SetSidecarTargetDevice(deviceID string) error`|`server/app_sidecar.go:167`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:226`|はい（同名→左記Go定義）|
|`GetSidecarTargetDevice() string`|`server/app_sidecar.go:186`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:233`|はい（同名→左記Go定義）|
|`GetSongMetadata(songIDs []string) (snapshot SongMetadataSnapshot, err error)`|`server/app_song_metadata.go:189`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`UpdateSongMetadata(req SongMetadataUpdate) (SongMetadataResult, error)`|`server/app_song_metadata.go:277`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`ReloadSongTagsFromFile(songIDs []string) (SongMetadataResult, error)`|`server/app_song_metadata.go:280`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`DiscoverSyncDevices(timeoutMs int) ([]uxsync.MDNSPeer, error)`|`server/app_sync.go:111`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:205`|はい（同名→左記Go定義）|
|`StartSyncPairing(baseURL string) (SyncPairingStartResult, error)`|`server/app_sync.go:123`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:240`|はい（同名→左記Go定義）|
|`ConfirmSyncPairing(baseURL, sessionID, code, expectedRemoteDeviceID string) (SyncPairingConfirmResult, error)`|`server/app_sync.go:159`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:247`|はい（同名→左記Go定義）|
|`ListSyncDevices() ([]SyncDeviceRecord, error)`|`server/app_sync.go:206`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:212`|はい（同名→左記Go定義）|
|`PullSyncLibraryAssets(baseURL string, limit int) (SyncPullResult, error)`|`server/app_sync_assets.go:301`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:254`|はい（同名→左記Go定義）|
|`PushSyncLibraryAssets(baseURL string, limit int) (SyncPushResult, error)`|`server/app_sync_assets.go:372`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:280`|はい（同名→左記Go定義）|
|`PushSyncLibraryAssetsWithOptions(baseURL string, limit int, options SyncTransferOptions) (SyncPushResult, error)`|`server/app_sync_assets.go:376`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:277`|はい（同名→左記Go定義）|
|`AutoSyncPairedDevices() (result SyncAutoResult, err error)`|`server/app_sync_auto.go:37`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`RefreshSyncRemoteCatalog() error`|`server/app_sync_unified.go:15`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`DownloadSyncTrack(sourceDeviceID, sourceTrackID string) (SyncPullResult, error)`|`server/app_sync_unified.go:26`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:262`|はい（同名→左記Go定義）|
|`PrefetchSyncTracks(refs []SyncTrackRef) (SyncPullResult, error)`|`server/app_sync_unified.go:83`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/bridge.ts:270`|はい（同名→左記Go定義）|
|`BeforeClose(ctx context.Context) bool`|`server/app_window_close.go:20`|lifecycle hook（生成なし）|0 / 0<br>未使用|除外|
|`GetYouTubeInfo(url string) (interface{}, error)`|`server/app_youtube.go:23`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:262`|はい（同名→左記Go定義）|
|`AddYouTubeLink(payload interface{}) (map[string]interface{}, error)`|`server/app_youtube.go:94`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/core/env-setup.ts:40`|はい（同名→左記Go定義）|
|`ResolveYouTubeStreamURL(sourceURL string) (string, error)`|`server/app_youtube.go:290`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/player.ts:606`|はい（同名→左記Go定義）|
|`GetYouTubeEmbedLoudness(videoID string) YouTubeEmbedLoudness`|`server/app_youtube.go:313`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/youtube-embed-loudness.ts:12`|はい（同名→左記Go定義）|
|`EmbedDebugLog(message string)`|`server/app_youtube_embed.go:16`|Promise; 呼出し内処理|10 / 3<br>`src/renderer/js/features/player.ts:781`<br>`src/renderer/js/features/youtube-embed-e2e.ts:54`<br>`src/renderer/js/features/youtube-embed-e2e.ts:58`<br>`src/renderer/js/features/youtube-embed-e2e.ts:75`<br>`src/renderer/js/features/youtube-embed-e2e.ts:85`<br>`src/renderer/js/features/youtube-embed-e2e.ts:93`<br>`src/renderer/js/features/youtube-embed-e2e.ts:99`<br>`src/renderer/js/features/youtube-embed-e2e.ts:103`<br>`src/renderer/js/features/youtube-embed-e2e.ts:107`<br>`src/renderer/js/features/youtube-embed-player.ts:152`|はい（同名→左記Go定義）|
|`GetE2EEmbedVideoID() string`|`server/app_youtube_embed.go:23`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/youtube-embed-e2e.ts:69`|はい（同名→左記Go定義）|
|`ImportYouTubePlaylist(payload map[string]interface{}) (YouTubePlaylistImportResult, error)`|`server/app_youtube_playlist.go:99`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`GetYouTubeEmbedURL(videoID string) (string, error)`|`server/embed_host.go:172`|Promise; 呼出し内処理|1 / 1<br>`src/renderer/js/features/youtube-embed-player.ts:225`|はい（同名→左記Go定義）|
|`GetLibraryCollections() (LibraryCollections, error)`|`server/library_collections.go:30`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`GetLibrarySongs() ([]map[string]interface{}, error)`|`server/native_ui_api.go:11`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`GetPlaylistSummaries() ([]map[string]interface{}, error)`|`server/native_ui_api.go:36`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`GetArtworkFilePath(artworkID string) (string, error)`|`server/native_ui_api.go:40`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`QueuePlaySongIDs(songIDs []string, startIndex int, kind string, key string) error`|`server/native_ui_api.go:86`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|
|`GetSongLyrics(songID string) (SongLyrics, error)`|`server/song_lyrics.go:55`|Promise; 呼出し内処理|0 / 0<br>未使用|はい（同名→左記Go定義）|

### 3.2 renderer bridge の上位呼出し全索引

`getWailsApp()` は `window.go.server.App ?? window.go.main.App` を解決（`src/renderer/js/core/bridge.ts:21`）。同ファイルのmusicApiプロパティからGo呼出しを対応付け、上位の全呼出しを列挙。Goを呼ばない経路も記載。send/invoke shimは別入口（`src/renderer/js/core/env-setup.ts:8,106`）。

|musicApi wrapper / 定義|直接Goメソッド|上位全呼出し（件数 / ファイル数）|
|---|---|---|
|`requestAppInfo` `src/renderer/js/core/bridge.ts:50`|`Go呼出しなし`|1 / 1<br>`src/renderer/renderer.ts:258`|
|`appReady` `src/renderer/js/core/bridge.ts:56`|`Go呼出しなし`|0 / 0<br>未使用|
|`loadLibrary` `src/renderer/js/core/bridge.ts:57`|`LoadLibrary`|3 / 2<br>`src/renderer/js/utils/init-settings.ts:481`<br>`src/renderer/renderer.ts:212`<br>`src/renderer/renderer.ts:281`|
|`requestPlaylistsWithArtwork` `src/renderer/js/core/bridge.ts:64`|`RequestPlaylistsWithArtwork`|1 / 1<br>`src/renderer/renderer.ts:154`|
|`startScanPaths` `src/renderer/js/core/bridge.ts:71`|`ScanLibrary`|2 / 1<br>`src/renderer/js/core/init-listeners.ts:71`<br>`src/renderer/js/core/init-listeners.ts:190`|
|`handleLyricsDrop` `src/renderer/js/core/bridge.ts:80`|`HandleLyricsDrop`|1 / 1<br>`src/renderer/js/core/init-listeners.ts:193`|
|`requestInitialPlayCounts` `src/renderer/js/core/bridge.ts:87`|`LoadPlayCounts`|2 / 2<br>`src/renderer/js/core/ipc.ts:155`<br>`src/renderer/renderer.ts:259`|
|`playbackStarted` `src/renderer/js/core/bridge.ts:94`|`IncrementPlayCount`|1 / 1<br>`src/renderer/js/features/playback-manager.ts:434`|
|`songFinished` `src/renderer/js/core/bridge.ts:101`|`SongFinished`|3 / 1<br>`src/renderer/js/features/player.ts:212`<br>`src/renderer/js/features/player.ts:425`<br>`src/renderer/js/features/player.ts:733`|
|`songSkipped` `src/renderer/js/core/bridge.ts:108`|`SongSkipped`|1 / 1<br>`src/renderer/js/features/playback-manager.ts:60`|
|`getSettings` `src/renderer/js/core/bridge.ts:117`|`GetSettings`|4 / 2<br>`src/renderer/js/features/playback-manager.ts:69`<br>`src/renderer/js/features/playback-manager.ts:383`<br>`src/renderer/renderer.ts:262`<br>`src/renderer/renderer.ts:311`|
|`saveSettings` `src/renderer/js/core/bridge.ts:124`|`SaveSettings`|10 / 7<br>`src/renderer/js/features/audio-graph.ts:302`<br>`src/renderer/js/features/playback-manager.ts:621`<br>`src/renderer/js/features/playback-manager.ts:629`<br>`src/renderer/js/features/playback-manager.ts:670`<br>`src/renderer/js/features/playback-manager.ts:682`<br>`src/renderer/js/features/player.ts:189`<br>`src/renderer/js/ui/equalizer.ts:16`<br>`src/renderer/js/ui/grid-density.ts:53`<br>`src/renderer/js/ui/settings/settings-store.ts:25`<br>`src/renderer/js/utils/init-settings.ts:326`|
|`addSongsToPlaylist` `src/renderer/js/core/bridge.ts:131`|`AddSongsToPlaylist`|2 / 2<br>`src/renderer/js/ui/grid-renderer.ts:51`<br>`src/renderer/js/ui/list-renderer.ts:84`|
|`getArtworksDir` `src/renderer/js/core/bridge.ts:138`|`GetArtworksDir`|1 / 1<br>`src/renderer/renderer.ts:140`|
|`getPlaylistDetails` `src/renderer/js/core/bridge.ts:145`|`GetPlaylistDetails`|2 / 2<br>`src/renderer/js/core/navigation.ts:224`<br>`src/renderer/renderer.ts:192`|
|`getLyrics` `src/renderer/js/core/bridge.ts:152`|`GetLyrics`|0 / 0<br>未使用|
|`getSituationPlaylists` `src/renderer/js/core/bridge.ts:159`|`GetSituationPlaylists`|1 / 1<br>`src/renderer/js/ui/grid-renderer.ts:151`|
|`getPerformanceSnapshot` `src/renderer/js/core/bridge.ts:166`|`GetPerformanceSnapshot`|1 / 1<br>`src/renderer/js/utils/performance-monitor.ts:111`|
|`createPlaylist` `src/renderer/js/core/bridge.ts:173`|`CreatePlaylist`|1 / 1<br>`src/renderer/js/ui/grid-renderer.ts:273`|
|`renamePlaylist` `src/renderer/js/core/bridge.ts:180`|`RenamePlaylist`|1 / 1<br>`src/renderer/js/ui/grid-renderer.ts:241`|
|`deletePlaylist` `src/renderer/js/core/bridge.ts:191`|`DeletePlaylist`|1 / 1<br>`src/renderer/js/ui/grid-renderer.ts:256`|
|`discoverSyncDevices` `src/renderer/js/core/bridge.ts:202`|`DiscoverSyncDevices`|1 / 1<br>`src/renderer/js/utils/init-settings.ts:186`|
|`listSyncDevices` `src/renderer/js/core/bridge.ts:209`|`ListSyncDevices`|1 / 1<br>`src/renderer/js/utils/init-settings.ts:211`|
|`listPairedRemoteDevices` `src/renderer/js/core/bridge.ts:216`|`ListPairedRemoteDevices`|1 / 1<br>`src/renderer/js/ui/now-playing.ts:338`|
|`setSidecarTargetDevice` `src/renderer/js/core/bridge.ts:223`|`SetSidecarTargetDevice`|1 / 1<br>`src/renderer/js/ui/now-playing.ts:343`|
|`getSidecarTargetDevice` `src/renderer/js/core/bridge.ts:230`|`GetSidecarTargetDevice`|1 / 1<br>`src/renderer/js/ui/now-playing.ts:337`|
|`startSyncPairing` `src/renderer/js/core/bridge.ts:237`|`StartSyncPairing`|2 / 1<br>`src/renderer/js/utils/init-settings.ts:255`<br>`src/renderer/js/utils/init-settings.ts:596`|
|`confirmSyncPairing` `src/renderer/js/core/bridge.ts:244`|`ConfirmSyncPairing`|1 / 1<br>`src/renderer/js/utils/init-settings.ts:640`|
|`pullSyncLibraryAssets` `src/renderer/js/core/bridge.ts:251`|`PullSyncLibraryAssets`|1 / 1<br>`src/renderer/js/utils/init-settings.ts:470`|
|`downloadSyncTrack` `src/renderer/js/core/bridge.ts:258`|`DownloadSyncTrack`|0 / 0<br>未使用|
|`prefetchSyncTracks` `src/renderer/js/core/bridge.ts:266`|`PrefetchSyncTracks`|1 / 1<br>`src/renderer/js/features/playback-manager.ts:549`|
|`pushSyncLibraryAssets` `src/renderer/js/core/bridge.ts:274`|`PushSyncLibraryAssets`, `PushSyncLibraryAssetsWithOptions`|1 / 1<br>`src/renderer/js/utils/init-settings.ts:514`|
|`onAppInfoResponse` `src/renderer/js/core/bridge.ts:286`|`Go呼出しなし`|1 / 1<br>`src/renderer/renderer.ts:134`|
|`onLoadLibrary` `src/renderer/js/core/bridge.ts:288`|`Go呼出しなし`|1 / 1<br>`src/renderer/renderer.ts:139`|
|`onSettingsLoaded` `src/renderer/js/core/bridge.ts:289`|`Go呼出しなし`|0 / 0<br>未使用|
|`onPlaylistsUpdated` `src/renderer/js/core/bridge.ts:290`|`Go呼出しなし`|1 / 1<br>`src/renderer/renderer.ts:185`|
|`onForceReloadPlaylist` `src/renderer/js/core/bridge.ts:291`|`Go呼出しなし`|1 / 1<br>`src/renderer/renderer.ts:190`|
|`onPlayCountsUpdated` `src/renderer/js/core/bridge.ts:296`|`Go呼出しなし`|1 / 1<br>`src/renderer/renderer.ts:180`|
|`onNavigateBack` `src/renderer/js/core/bridge.ts:297`|`Go呼出しなし`|0 / 0<br>未使用|

### 3.3 可変 map / interface の直接キー索引

名前付きstructで制約されない入口について、各メソッド本体の文字列キーread/write・キー付きliteralを列挙。store設定名も含む。下位関数のパーサーは§6の補足も参照。出典を併記し、抽出結果をschemaが閉じている根拠にはしない。

|メソッド|キー操作・リテラル（file:line）|
|---|---|
|`AudioGetStatus`|`server/app_audio.go:344` return map[string]interface{}{"position": s.Position, "duration": s.Duration, "playing": s.Playing, "paused": s.Paused}<br>`server/app_audio.go:348` "position": 0.0,<br>`server/app_audio.go:349` "duration": 0.0,<br>`server/app_audio.go:350` "playing":  false,<br>`server/app_audio.go:351` "paused":   false,<br>`server/app_audio.go:357` "position": sanitizeFiniteFloat64(snapshot.Position),<br>`server/app_audio.go:358` "duration": sanitizeFiniteFloat64(snapshot.Duration),<br>`server/app_audio.go:359` "playing":  snapshot.Playing,<br>`server/app_audio.go:360` "paused":   snapshot.Paused,|
|`AudioSetNowPlayingMetadata`|`server/app_audio.go:370` title, _ := metadata["title"].(string)<br>`server/app_audio.go:371` artist, _ := metadata["artist"].(string)<br>`server/app_audio.go:372` album, _ := metadata["album"].(string)<br>`server/app_audio.go:373` artwork, _ := metadata["artwork"].(string)<br>`server/app_audio.go:377` songID, _ := metadata["songId"].(string)<br>`server/app_audio.go:378` artworkID, _ := metadata["artworkId"].(string)|
|`CDApplyMetadata`|`server/app_cdrip.go:27` if err := decodeCDPayload(args["tracks"], &tracks); err != nil {<br>`server/app_cdrip.go:31` releaseID, _ := args["releaseId"].(string)|
|`CDApplyVocaDBMetadata`|`server/app_cdrip.go:42` if err := decodeCDPayload(args["tracks"], &tracks); err != nil {<br>`server/app_cdrip.go:46` releaseID, _ := args["releaseId"].(string)|
|`CDStartRip`|`server/app_cdrip.go:55` if err := decodeCDPayload(args["tracksToRip"], &tracks); err != nil \|\| len(tracks) == 0 {<br>`server/app_cdrip.go:63` if raw, ok := args["options"]; ok && raw != nil {<br>`server/app_cdrip.go:77` if mode, _ := settings["cdRipMode"].(string); mode == "burst" {<br>`server/app_cdrip.go:122` if p, ok := m["path"].(string); ok && p != "" {<br>`server/app_cdrip.go:138` if id, ok := existingMap["id"].(string); ok {<br>`server/app_cdrip.go:173` "count":     len(outputPaths),<br>`server/app_cdrip.go:174` "outputDir": outputDir,<br>`server/app_cdrip.go:175` "failed":    result.Failed,<br>`server/app_cdrip.go:176` "cancelled": result.Cancelled,<br>`server/app_cdrip.go:179` "count": len(outputPaths), "outputDir": outputDir, "failed": result.Failed, "cancelled": result.Cancelled, "updatedSongIds": updatedSongIDs,<br>`server/app_cdrip.go:183` response["artworkWarning"] = result.ArtworkWarning|
|`MTPWalk`|`server/app_mtp.go:39` "data": res,|
|`MTPGetUntransferredSongs`|`server/app_mtp.go:275` "untransferredSongs": []interface{}{},<br>`server/app_mtp.go:276` "deviceFilesList":    []interface{}{},|
|`GetMTPDevices`|`server/app_mtp.go:376` "device":   nil,<br>`server/app_mtp.go:377` "storages": []interface{}{},<br>`server/app_mtp.go:387` "id":          s.ID,<br>`server/app_mtp.go:388` "free":        s.Info.FreeSpaceInBytes,<br>`server/app_mtp.go:389` "total":       s.Info.MaxCapability,<br>`server/app_mtp.go:390` "description": s.Info.StorageDescription,<br>`server/app_mtp.go:396` if mtpInfo, ok := deviceInfo["mtpDeviceInfo"].(map[string]interface{}); ok {<br>`server/app_mtp.go:397` if name, ok := mtpInfo["Model"].(string); ok && name != "" {<br>`server/app_mtp.go:404` "device": map[string]interface{}{<br>`server/app_mtp.go:405` "name": deviceName,<br>`server/app_mtp.go:407` "storages": storagesForUI,|
|`NormalizeGetFFmpegStatus`|`server/app_normalize.go:139` return map[string]interface{}{"available": err == nil, "path": path}|
|`NormalizeStartJob`|`server/app_normalize.go:158` "jobType": jobType, "scheduled": 0, "rejected": true, "error": "別の処理が実行中です",<br>`server/app_normalize.go:174` a.emit("normalize-job-finished", map[string]interface{}{"jobType": jobType, "scheduled": 0, "incomingFiles": len(files)})<br>`server/app_normalize.go:183` "type": normalizeResultEventType(jobType), "id": j.ID, "path": j.FilePath, "result": result,<br>`server/app_normalize.go:211` case "analyze":<br>`server/app_normalize.go:217` case "normalize":<br>`server/app_normalize.go:226` finished := map[string]interface{}{"jobType": jobType, "scheduled": len(jobs)}<br>`server/app_normalize.go:228` finished["cancelled"] = true|
|`ConsumePendingIntent`|`server/app_park.go:268` "event":   intent.event,<br>`server/app_park.go:269` "payload": intent.payload,|
|`GetUnifiedLibrary`|`server/app_playlist.go:47` id, _ := songMap["id"].(string)<br>`server/app_playlist.go:48` path, _ := songMap["path"].(string)<br>`server/app_playlist.go:50` songMap["id"] = uuid.NewString()<br>`server/app_playlist.go:54` localSong["syncAvailability"] = "local"<br>`server/app_playlist.go:65` "songs":  unified,<br>`server/app_playlist.go:66` "albums": make(map[string]interface{}),|
|`IncrementPlayCount`|`server/app_playlist.go:84` fmt.Printf("[Wails] IncrementPlayCount called for: %v\n", song["title"])<br>`server/app_playlist.go:85` path, ok := song["path"].(string)|
|`SongFinished`|`server/app_playlist.go:164` fmt.Printf("[Wails] SongFinished called for: %v\n", song["title"])<br>`server/app_playlist.go:165` id, ok := song["id"].(string)<br>`server/app_playlist.go:176` score := sMap["score"].(float64)<br>`server/app_playlist.go:178` sMap["score"] = score - 1|
|`SongSkipped`|`server/app_playlist.go:186` song := data["song"].(map[string]interface{})<br>`server/app_playlist.go:187` currentTime := data["currentTime"].(float64)<br>`server/app_playlist.go:189` id, ok := song["id"].(string)<br>`server/app_playlist.go:190` duration, okDur := song["duration"].(float64)<br>`server/app_playlist.go:213` currentData = map[string]interface{}{"score": 0.0}<br>`server/app_playlist.go:216` currentData["score"] = currentData["score"].(float64) + scoreIncrement<br>`server/app_playlist.go:217` currentData["lastSkipped"] = time.Now().Format(time.RFC3339)|
|`GetPlaylistDetails`|`server/app_playlist.go:278` if song["path"] == p {<br>`server/app_playlist.go:286` "name":  name,<br>`server/app_playlist.go:287` "songs": playlistSongs,|
|`GetSituationPlaylists`|`server/app_playlist.go:302` "name":        bucket.name,<br>`server/app_playlist.go:303` "description": bucket.description,<br>`server/app_playlist.go:304` "songs":       bucket.songs,<br>`server/app_playlist.go:305` "artworks":    bucket.artworks,|
|`RenamePlaylist`|`server/app_playlist.go:340` oldName := data["oldName"].(string)<br>`server/app_playlist.go:341` newName := data["newName"].(string)|
|`AddSongsToPlaylist`|`server/app_playlist.go:354` name := data["playlistName"].(string)<br>`server/app_playlist.go:355` songsData := data["songs"].([]interface{})<br>`server/app_playlist.go:360` Path:     sm["path"].(string),<br>`server/app_playlist.go:361` Duration: sm["duration"].(float64),<br>`server/app_playlist.go:362` Artist:   sm["artist"].(string),<br>`server/app_playlist.go:363` Title:    sm["title"].(string),|
|`AddAlbumToPlaylist`|`server/app_playlist.go:375` playlistName := data["playlistName"].(string)<br>`server/app_playlist.go:376` songPaths := data["songPaths"].([]interface{})<br>`server/app_playlist.go:385` if song["path"] == pathStr {<br>`server/app_playlist.go:387` Path:     song["path"].(string),<br>`server/app_playlist.go:388` Duration: song["duration"].(float64),<br>`server/app_playlist.go:389` Artist:   song["artist"].(string),<br>`server/app_playlist.go:390` Title:    song["title"].(string),<br>`server/app_playlist.go:401` return map[string]interface{}{"success": err == nil, "addedCount": count}, err|
|`UpdatePlaylistSongOrder`|`server/app_playlist.go:406` name := data["playlistName"].(string)<br>`server/app_playlist.go:407` pathsData := data["paths"].([]interface{})|
|`QueueStartCollection`|`server/app_queue.go:397` } else if saved, ok := settings["isShuffled"].(bool); ok {|
|`AddYouTubeLink`|`server/app_youtube.go:125` quality := normaliseSettingValue(settings["youtubeDownloadQuality"], "full")<br>`server/app_youtube.go:145` "id":        uuid.NewString(),<br>`server/app_youtube.go:146` "path":      result.Path,<br>`server/app_youtube.go:147` "title":     firstNonEmpty(result.Title, filepath.Base(result.Path)),<br>`server/app_youtube.go:148` "artist":    firstNonEmpty(result.Artist, "Unknown Artist"),<br>`server/app_youtube.go:149` "album":     firstNonEmpty(result.Artist, "YouTube"),<br>`server/app_youtube.go:150` "duration":  float64(result.Duration),<br>`server/app_youtube.go:151` "fileSize":  result.FileSize,<br>`server/app_youtube.go:152` "fileType":  strings.ToLower(filepath.Ext(result.Path)),<br>`server/app_youtube.go:153` "artwork":   result.Thumbnail,<br>`server/app_youtube.go:154` "type":      "local",<br>`server/app_youtube.go:155` "sourceURL": trimmedURL,<br>`server/app_youtube.go:156` "hasVideo":  !audioOnly,<br>`server/app_youtube.go:157` "hubUrl":    result.HubURL,|
|`ImportYouTubePlaylist`|`server/app_youtube_playlist.go:128` path, _ := song["path"].(string)<br>`server/app_youtube_playlist.go:142` a.emit("youtube-playlist-import-progress", map[string]interface{}{"current": i + 1, "total": result.Total, "title": entryTitle})<br>`server/app_youtube_playlist.go:150` song["album"] = firstNonEmpty(info.Author, "YouTube")<br>`server/app_youtube_playlist.go:157` if existingID, ok := existing["id"].(string); ok && strings.TrimSpace(existingID) != "" {<br>`server/app_youtube_playlist.go:158` merged["id"] = existingID<br>`server/app_youtube_playlist.go:171` songsToAdd = append(songsToAdd, playlist.SongToAdd{Path: path, Duration: song["duration"].(float64), Artist: song["artist"].(string), Title: song["title"].(string)})|
|`GetLibrarySongs`|`server/native_ui_api.go:22` song["syncAvailability"] = "local"<br>`server/native_ui_api.go:27` song["id"] = "sync:" + syncTrackString(song, "syncSourceDeviceId") + ":" + syncTrackString(song, "syncSourceTrackId")<br>`server/native_ui_api.go:29` song["hasLocalAudio"] = false<br>`server/native_ui_api.go:30` song["artworkId"] = ""|

## 4. Native bridge

### 4.1 envelope・dispatcher

requestはC引数の `method` 文字列と `args_json`（位置引数JSON配列）。空bytesは[]へ補完、配列でなければbad_arguments。引数数・JSON型をreflectで検査し、variadicは拒否する（`internal/nativebridge/dispatcher.go:54,64,75`）。成功 `{apiVersion:1,result:any}`（void/error=nilはresult:null）、失敗 `{apiVersion:1,error:{code:string,message:string}}`（`internal/nativebridge/envelope.go:5,14,24`）。unknown_method / bad_arguments / method_error / panic / not_started がGo側コード（同:7）。

dispatcherは `server.App` のexported methodをreflectで列挙し、Startup/Shutdown/BeforeCloseのみ除外。**152メソッドの名前→Go handler全対応は§3.1のnative「はい」の行**。独立した許可リストはない（`cmd/uxcore/main.go:228`; `server/app_native_adapter.go:8`; `internal/nativebridge/dispatcher.go:40`）。戻り値は0個・値1個・error1個・(値,error)の形を処理し、それ以外はunsupported return shape（`internal/nativebridge/dispatcher.go:86`）。catalogueはname/numIn/numOutの配列、名前順、envelope内（同:19,49）。

### 4.2 C ABI 全シンボル

戻りchar*は `uxm_free` で解放。callback中のchar*はGoがcallback直後にfreeするためSwiftは即時copy（`cmd/uxcore/main.go:95,127,481`; `UX-Music-Mac/Sources/Bridge/UXCore.swift:6,10,14`）。request_id/dialog_idはuint64（`cmd/uxcore/uxcore.h:5`）。

|C signature / header|Go実装|全Swift参照箇所|
|---|---|---|
|`int32_t uxm_start_gui(void);` `cmd/uxcore/uxcore.h:9`|`cmd/uxcore/main.go:191`|`UX-Music-Mac/Sources/Bridge/UXCore.swift:49`|
|`int32_t uxm_run_headless(void);` `cmd/uxcore/uxcore.h:10`|`cmd/uxcore/main.go:258`|`UX-Music-Mac/Sources/Bridge/UXCore.swift:71`|
|`char *uxm_instance_lock_holder(void);` `cmd/uxcore/uxcore.h:12`|`cmd/uxcore/main.go:133`|`UX-Music-Mac/Sources/Bridge/UXCore.swift:58`|
|`void uxm_shutdown(void);` `cmd/uxcore/uxcore.h:13`|`cmd/uxcore/main.go:291`|`UX-Music-Mac/Sources/Bridge/UXCore.swift:67`|
|`char *uxm_call(const char *method, const char *args_json);` `cmd/uxcore/uxcore.h:14`|`cmd/uxcore/main.go:318`|`UX-Music-Mac/Sources/Bridge/UXCore.swift:83`|
|`void uxm_call_async(uint64_t request_id, const char *method, const char *args_json);` `cmd/uxcore/uxcore.h:15`|`cmd/uxcore/main.go:333`|`UX-Music-Mac/Sources/Bridge/UXCore.swift:98`|
|`void uxm_set_async_handler(uxm_async_handler_t handler);` `cmd/uxcore/uxcore.h:16`|`cmd/uxcore/main.go:366`|`UX-Music-Mac/Sources/Bridge/UXCore.swift:47`|
|`void uxm_set_event_handler(uxm_event_handler_t handler);` `cmd/uxcore/uxcore.h:17`|`cmd/uxcore/main.go:378`|`UX-Music-Mac/Sources/Bridge/UXCore.swift:46`|
|`void uxm_set_dialog_handler(uxm_dialog_handler_t handler);` `cmd/uxcore/uxcore.h:18`|`cmd/uxcore/main.go:390`|`UX-Music-Mac/Sources/Bridge/UXCore.swift:48`|
|`void uxm_dialog_result(uint64_t dialog_id, const char *result_json);` `cmd/uxcore/uxcore.h:19`|`cmd/uxcore/main.go:402`|`UX-Music-Mac/Sources/Bridge/UXCore.swift:153`|
|`int32_t uxm_audio_snapshot(uxm_audio_snapshot_t *out);` `cmd/uxcore/uxcore.h:20`|`cmd/uxcore/main.go:417`|`UX-Music-Mac/Sources/Bridge/PlaybackClock.swift:17`|
|`int32_t uxm_audio_fft(uint8_t *out, int32_t capacity);` `cmd/uxcore/uxcore.h:21`|`cmd/uxcore/main.go:452`|`UX-Music-Mac/Sources/Bridge/PlaybackClock.swift:24`|
|`char *uxm_catalogue(void);` `cmd/uxcore/uxcore.h:22`|`cmd/uxcore/main.go:467`|未使用|
|`void uxm_free(char *p);` `cmd/uxcore/uxcore.h:23`|`cmd/uxcore/main.go:482`|`UX-Music-Mac/Sources/Bridge/UXCore.swift:59`<br>`UX-Music-Mac/Sources/Bridge/UXCore.swift:86`|

start_gui / run_headless の返却値は0=成功、1=一般失敗、2=instance lock競合（`cmd/uxcore/uxcore.h:8`; `cmd/uxcore/main.go:154`）。headlessはRunHeadlessServeをblocking実行しApp/dispatcherを公開しない（`cmd/uxcore/main.go:260`）。

### 4.3 snapshot / generation / FFT

`uxm_audio_snapshot_t` はposition/duration:double、playing/paused/live:int32_t、generation:uint64_t（`cmd/uxcore/uxcore.h:7`）。戻り0=成功、1=outなし／playerなし／panic等、初期outはゼロ化（`cmd/uxcore/main.go:417`）。`NativeAudioSnapshot` はnative embed snapshotを優先し、通常playerではembed generationを加算、position/durationをfiniteへ補正（`server/app_native_adapter.go:35`）。

Go `audio.PlaybackSnapshot` はatomicだけで読取る。publishPlaybackState / publishPositionがgenerationを増やし、Snapshotはgenerationを先に読み、各値を読む（`pkg/audio/player.go:1493,1503,1513,1519`）。世代が変わるまでseek前の位置を捨てるSwiftフィルターがある（`UX-Music-Mac/Sources/Core/Presentation/PlaybackPresentation.swift:67,87`）。LAN `/state` とWails AudioGetStatusにはgeneration/liveを返さない（`server/app_audio.go:342`; `server/app_remote.go:458`）。

FFTは呼出し側bufferへcopyして書込数を返し、null/capacity<=0/panicは0（`cmd/uxcore/main.go:452`）。Swiftは1024byteのbufferを持ち、未書込分をzeroにする（`UX-Music-Mac/Sources/Bridge/PlaybackClock.swift:14,22`）。JSONのAudioGetFrequencyDataは[]uint8返却で、Go JSONではbase64文字列になる入口も残る（`server/app_audio.go:333`; dispatcherのjson.Marshal `internal/nativebridge/envelope.go:24`）。

### 4.4 Swift の全 method call と上位消費箇所

`UXCore.call` は同期 `uxm_call`、`callAsync` はrequest IDとcontinuation、MainActorへのcallbackで完了する（`UX-Music-Mac/Sources/Bridge/UXCore.swift:80,90,115`）。Swift cancelは待機を破棄するだけでGo処理は続く（同:118）。下表の「上位」はCoreClient wrapperの全静的呼出しであり、protocol経由の同名呼出しも索引に含む。公開されても呼ばれない152件との差は§3.1と比較できる。

|dispatcher method|同期/非同期・直接呼出し（Swift）|CoreClient wrapper名|wrapperの全参照呼出し|
|---|---|---|---|
|`AudioDebugOutputRMS`|同期 `UX-Music-Mac/Sources/App/DebugInputScript.swift:234`|`directCall`|上位呼出し未使用|
|`Ping`|同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:101`|`ping`|上位呼出し未使用|
|`GetLibrarySongs`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:102`|`getLibrarySongs`|`UX-Music-Mac/Sources/App/DebugInputScript.swift:149`<br>`UX-Music-Mac/Sources/UI/Stores/LibraryStore.swift:22`|
|`GetLibraryCollections`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:103`|`getLibraryCollections`|`UX-Music-Mac/Sources/UI/Stores/LibraryStore.swift:23`|
|`GetPlaylistSummaries`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:104`|`getPlaylistSummaries`|`UX-Music-Mac/Sources/App/DebugInputScript.swift:150`<br>`UX-Music-Mac/Sources/UI/Stores/LibraryStore.swift:24`<br>`UX-Music-Mac/Sources/UI/Stores/LibraryStore.swift:38`|
|`GetArtworkFilePath`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:105`|`getArtworkFilePath`|`UX-Music-Mac/Sources/UI/Common/ArtworkView.swift:61`|
|`GetSongLyrics`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:106`|`getSongLyrics`|`UX-Music-Mac/Sources/App/DebugInputScript.swift:241`<br>`UX-Music-Mac/Sources/UI/Stores/LrcEditorStore.swift:61`<br>`UX-Music-Mac/Sources/UI/Stores/LyricsStore.swift:45`|
|`QueuePlaySongIDs`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:107`|`queuePlaySongIDs`|`UX-Music-Mac/Sources/UI/Stores/PlayerStore.swift:66`|
|`QueueNext`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:108`|`queueNext`|`UX-Music-Mac/Sources/UI/Stores/PlayerStore.swift:80`|
|`QueuePrev`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:109`|`queuePrev`|`UX-Music-Mac/Sources/UI/Stores/PlayerStore.swift:81`|
|`QueueJump`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:110`|`queueJump`|`UX-Music-Mac/Sources/UI/Stores/PlayerStore.swift:76`<br>`UX-Music-Mac/Sources/UI/Stores/PlayerStore.swift:82`|
|`QueueGetState`|同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:111`|`queueGetState`|`UX-Music-Mac/Sources/UI/Stores/PlayerStore.swift:32`|
|`QueueSetShuffle`|同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:112`|`queueSetShuffle`|`UX-Music-Mac/Sources/UI/Stores/PlayerStore.swift:83`|
|`QueueSetLoopMode`|同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:113`|`queueSetLoopMode`|`UX-Music-Mac/Sources/UI/Stores/PlayerStore.swift:84`|
|`AudioPause`|同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:114`|`audioPause`|`UX-Music-Mac/Sources/UI/Stores/PlayerStore.swift:71`|
|`AudioResume`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:115`|`audioResume`|`UX-Music-Mac/Sources/UI/Stores/PlayerStore.swift:73`|
|`AudioStop`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:116`|`audioStop`|上位呼出し未使用|
|`AudioSeek`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:117`|`audioSeek`|`UX-Music-Mac/Sources/UI/Stores/PlayerStore.swift:91`|
|`AudioSetVolume`|同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:118`|`audioSetVolume`|`UX-Music-Mac/Sources/UI/Stores/PlayerStore.swift:109`|
|`GetSettings`|同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:119`|`getSettings`|`UX-Music-Mac/Sources/App/DebugInputScript.swift:166`<br>`UX-Music-Mac/Sources/UI/Stores/CDRipStore.swift:41`<br>`UX-Music-Mac/Sources/UI/Stores/PlayerStore.swift:33`<br>`UX-Music-Mac/Sources/UI/Stores/SettingsStore.swift:15`|
|`SaveSettings`|同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:121`|`saveSettings`|`UX-Music-Mac/Sources/UI/Stores/CDRipStore.swift:44`<br>`UX-Music-Mac/Sources/UI/Stores/PlayerStore.swift:110`<br>`UX-Music-Mac/Sources/UI/Stores/SettingsStore.swift:22`<br>`UX-Music-Mac/Sources/UI/Stores/SyncStore.swift:284`|
|`ScanLibrary`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:122`|`scanLibrary`|`UX-Music-Mac/Sources/UI/Stores/LibraryStore.swift:62`|
|`SetLibraryPath`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:123`|`setLibraryPath`|`UX-Music-Mac/Sources/UI/Stores/LibraryStore.swift:47`|
|`LoadPlayCounts`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:125`|`loadPlayCounts`|`UX-Music-Mac/Sources/UI/Stores/LibraryStore.swift:27`|
|`CreatePlaylist`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:129`|`createPlaylist`|`UX-Music-Mac/Sources/UI/Stores/AppModel+LibraryOperations.swift:19`|
|`RenamePlaylist`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:131`|`renamePlaylist`|`UX-Music-Mac/Sources/UI/Stores/AppModel+LibraryOperations.swift:28`|
|`DeletePlaylist`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:133`|`deletePlaylist`|`UX-Music-Mac/Sources/UI/Stores/AppModel+LibraryOperations.swift:38`|
|`AddSongsToPlaylist`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:135`|`addSongsToPlaylist`|`UX-Music-Mac/Sources/UI/Stores/AppModel+LibraryOperations.swift:50`|
|`AddAlbumToPlaylist`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:137`|`addAlbumToPlaylist`|`UX-Music-Mac/Sources/UI/Stores/AppModel+LibraryOperations.swift:63`|
|`DeleteSongs`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:141`|`deleteSongs`|`UX-Music-Mac/Sources/UI/Stores/AppModel+LibraryOperations.swift:83`|
|`SaveAlbumSongOrder`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:144`|`saveAlbumSongOrder`|`UX-Music-Mac/Sources/UI/Stores/AppModel+LibraryOperations.swift:121`|
|`SelectAndChangeAlbumArtwork`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:148`|`selectAndChangeAlbumArtwork`|`UX-Music-Mac/Sources/UI/Stores/AppModel+LibraryOperations.swift:133`|
|`GetCollectionShufflePreferences`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:151`|`getCollectionShufflePreferences`|`UX-Music-Mac/Sources/App/DebugInputScript.swift:151`<br>`UX-Music-Mac/Sources/UI/Stores/ShuffleStore.swift:15`|
|`SetCollectionShufflePreference`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:154`|`setCollectionShufflePreference`|`UX-Music-Mac/Sources/UI/Stores/ShuffleStore.swift:20`|
|`AudioSetEqualizer`|同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:169`|`audioSetEqualizer`|`UX-Music-Mac/Sources/UI/Stores/EqualiserStore.swift:51`|
|`AudioListDevices`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:163`|`audioListDevices`|`UX-Music-Mac/Sources/App/DebugInputScript.swift:171`<br>`UX-Music-Mac/Sources/UI/Stores/DeviceStore.swift:16`|
|`AudioSetDevice`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:164`|`audioSetDevice`|`UX-Music-Mac/Sources/UI/Stores/DeviceStore.swift:26`|
|`AudioGetCurrentDevice`|同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:166`|`audioGetCurrentDevice`|`UX-Music-Mac/Sources/App/DebugInputScript.swift:172`<br>`UX-Music-Mac/Sources/UI/Stores/DeviceStore.swift:17`|
|`AudioGetFrequencyData`|同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:168`|`audioGetFrequencyData`|`UX-Music-Mac/Sources/App/DebugInputScript.swift:237`<br>`UX-Music-Mac/Sources/UI/Visualiser/VisualiserBars.swift:157`|
|`GetSituationPlaylists`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:170`|`getSituationPlaylists`|`UX-Music-Mac/Sources/App/DebugInputScript.swift:173`<br>`UX-Music-Mac/Sources/UI/Stores/SituationStore.swift:18`|
|`SaveLrcFile`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:180`|`saveLrcFile`|`UX-Music-Mac/Sources/UI/Stores/AppModel+Lyrics.swift:58`<br>`UX-Music-Mac/Sources/UI/Stores/LrcEditorStore.swift:193`|
|`HandleLyricsDrop`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:185`|`handleLyricsDrop`|`UX-Music-Mac/Sources/UI/Stores/AppModel+Lyrics.swift:75`|
|`GetYouTubeInfo`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:193`|`getYouTubeInfo`|`UX-Music-Mac/Sources/UI/Stores/AppModel+LibraryAdd.swift:52`|
|`AddYouTubeLink`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:197`|`addYouTubeLink`|`UX-Music-Mac/Sources/App/DebugInputScript.swift:188`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel+LibraryAdd.swift:70`|
|`ImportYouTubePlaylist`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:203`|`importYouTubePlaylist`|`UX-Music-Mac/Sources/App/DebugInputScript.swift:189`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel+LibraryAdd.swift:91`|
|`GetYouTubeEmbedURL`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:211`|`getYouTubeEmbedURL`|`UX-Music-Mac/Sources/UI/Stores/YouTubeEmbedSession.swift:211`|
|`EmbedSessionBegin`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:214`|`embedSessionBegin`|`UX-Music-Mac/Sources/UI/Stores/YouTubeEmbedSession.swift:89`|
|`EmbedStartAudioTap`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:218`|`embedStartAudioTap`|`UX-Music-Mac/Sources/UI/Stores/YouTubeEmbedSession.swift:105`|
|`EmbedReportEnded`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:220`|`embedReportEnded`|`UX-Music-Mac/Sources/UI/Stores/YouTubeEmbedSession.swift:118`|
|`EmbedReportError`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:222`|`embedReportError`|`UX-Music-Mac/Sources/UI/Stores/YouTubeEmbedSession.swift:121`|
|`EmbedSessionEnd`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:224`|`embedSessionEnd`|`UX-Music-Mac/Sources/UI/Stores/YouTubeEmbedSession.swift:124`|
|`ReportEmbedPlaybackState`|同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:227`|`reportEmbedPlaybackState`|`UX-Music-Mac/Sources/UI/Stores/YouTubeEmbedSession.swift:115`|
|`GetLANServerStatus`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:235`|`getLANServerStatus`|`UX-Music-Mac/Sources/UI/Stores/SyncStore.swift:106`|
|`GetPairingQRDataURL`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:238`|`getPairingQRDataURL`|`UX-Music-Mac/Sources/UI/Stores/SyncStore.swift:98`|
|`GetPairingURL`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:239`|`getPairingURL`|`UX-Music-Mac/Sources/UI/Stores/SyncStore.swift:101`|
|`DiscoverSyncDevices`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:243`|`discoverSyncDevices`|`UX-Music-Mac/Sources/UI/Stores/SyncStore.swift:143`|
|`ListSyncDevices`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:245`|`listSyncDevices`|`UX-Music-Mac/Sources/UI/Stores/SyncStore.swift:144`|
|`ListPairedRemoteDevices`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:247`|`listPairedRemoteDevices`|`UX-Music-Mac/Sources/UI/Stores/SidecarStore.swift:17`|
|`StartSyncPairing`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:251`|`startSyncPairing`|`UX-Music-Mac/Sources/UI/Stores/SyncStore.swift:158`<br>`UX-Music-Mac/Sources/UI/Stores/SyncStore.swift:179`|
|`ConfirmSyncPairing`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:254`|`confirmSyncPairing`|`UX-Music-Mac/Sources/UI/Stores/SyncStore.swift:211`|
|`PullSyncLibraryAssets`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:258`|`pullSyncLibraryAssets`|`UX-Music-Mac/Sources/UI/Stores/SyncStore.swift:237`|
|`PushSyncLibraryAssetsWithOptions`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:261`|`pushSyncLibraryAssets`|`UX-Music-Mac/Sources/UI/Stores/SyncStore.swift:253`|
|`GetSidecarTargetDevice`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:264`|`getSidecarTargetDevice`|`UX-Music-Mac/Sources/UI/Stores/SidecarStore.swift:18`|
|`SetSidecarTargetDevice`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:267`|`setSidecarTargetDevice`|`UX-Music-Mac/Sources/UI/Stores/SidecarStore.swift:25`|
|`GetMTPDevices`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:276`|`getMTPDevices`|`UX-Music-Mac/Sources/UI/Stores/MTPStore.swift:19`|
|`MTPWalk`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:281`|`mtpWalk`|`UX-Music-Mac/Sources/UI/Stores/MTPStore.swift:20`|
|`MTPGetUntransferredSongs`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:285`|`mtpGetUntransferredSongs`|`UX-Music-Mac/Sources/UI/Stores/MTPStore.swift:21`|
|`MTPUploadFilesWithStructure`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:288`|`mtpUploadFilesWithStructure`|`UX-Music-Mac/Sources/UI/Stores/MTPStore.swift:23`|
|`MTPDownloadFiles`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:293`|`mtpDownloadFiles`|`UX-Music-Mac/Sources/UI/Stores/MTPStore.swift:26`|
|`MTPDeleteFile`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:296`|`mtpDeleteFile`|`UX-Music-Mac/Sources/UI/Stores/MTPStore.swift:28`|
|`MTPEject`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:299`|`mtpEject`|`UX-Music-Mac/Sources/UI/Stores/MTPStore.swift:29`|
|`NormalizeGetFFmpegStatus`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:305`|`normalizeGetFFmpegStatus`|`UX-Music-Mac/Sources/UI/Stores/NormalizeStore.swift:22`|
|`SelectFilesForNormalize`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:307`|`selectFilesForNormalize`|`UX-Music-Mac/Sources/UI/Stores/NormalizeStore.swift:27`|
|`SelectFolderForNormalize`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:308`|`selectFolderForNormalize`|`UX-Music-Mac/Sources/UI/Stores/NormalizeStore.swift:28`|
|`SelectNormalizeOutputFolder`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:310`|`selectNormalizeOutputFolder`|`UX-Music-Mac/Sources/UI/Stores/NormalizeStore.swift:29`|
|`GetLibraryForNormalize`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:313`|`getLibraryForNormalize`|`UX-Music-Mac/Sources/UI/Stores/NormalizeStore.swift:30`|
|`GetAllLoudnessData`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:314`|`getAllLoudnessData`|`UX-Music-Mac/Sources/UI/Stores/NormalizeStore.swift:31`|
|`GetLoudnessValue`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:316`|`getLoudnessValue`|`UX-Music-Mac/Sources/UI/Stores/NormalizeStore.swift:32`|
|`NormalizeStartJob`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:319`|`normalizeStartJob`|`UX-Music-Mac/Sources/UI/Stores/NormalizeStore.swift:34`|
|`NormalizeCancelJob`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:321`|`normalizeCancelJob`|`UX-Music-Mac/Sources/UI/Stores/NormalizeStore.swift:36`|
|`CDScan`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:328`|`cdScan`|`UX-Music-Mac/Sources/UI/Stores/CDRipStore.swift:26`|
|`CDSearchTOC`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:329`|`cdSearchTOC`|`UX-Music-Mac/Sources/UI/Stores/CDRipStore.swift:27`|
|`CDSearchText`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:330`|`cdSearchText`|`UX-Music-Mac/Sources/UI/Stores/CDRipStore.swift:28`|
|`CDSearchVocaDB`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:331`|`cdSearchVocaDB`|`UX-Music-Mac/Sources/UI/Stores/CDRipStore.swift:29`|
|`CDApplyMetadata`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:333`|`cdApplyMetadata`|`UX-Music-Mac/Sources/UI/Stores/CDRipStore.swift:31`|
|`CDApplyVocaDBMetadata`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:336`|`cdApplyVocaDBMetadata`|`UX-Music-Mac/Sources/UI/Stores/CDRipStore.swift:34`|
|`CDStartRip`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:340`|`cdStartRip`|`UX-Music-Mac/Sources/UI/Stores/CDRipStore.swift:36`|
|`CDCancelRip`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:342`|`cdCancelRip`|`UX-Music-Mac/Sources/UI/Stores/CDRipStore.swift:37`|
|`CDEject`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:344`|`cdEject`|`UX-Music-Mac/Sources/UI/Stores/CDRipStore.swift:38`|
|`GetSongMetadata`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:364`|`getSongMetadata`|`UX-Music-Mac/Sources/UI/Stores/MetadataEditStore.swift:17`|
|`UpdateSongMetadata`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:368`|`updateSongMetadata`|`UX-Music-Mac/Sources/UI/Stores/MetadataEditStore.swift:18`|
|`ReloadSongTagsFromFile`|非同期 `UX-Music-Mac/Sources/Core/CoreClient.swift:372`|`reloadSongTagsFromFile`|`UX-Music-Mac/Sources/UI/Stores/MetadataEditStore.swift:19`|

### 4.5 event push / dialog / fixture pipeline

pushは `a.emit → eventsEmitFunc → cmd/uxcore.emit → C event callback(name,data_json) → CoreEvent → MainActor CoreEvents.emit → AsyncStream`（`server/app.go:116`; `server/app_native_adapter.go:15`; `cmd/uxcore/main.go:83`; `UX-Music-Mac/Sources/Bridge/UXCore.swift:10`; `UX-Music-Mac/Sources/Bridge/CoreEvents.swift:65,74`）。イベント名とpayloadは§5。最初のsubscriber前のみ最大200件を蓄積し、最初のstreamにreplay。以後はlistenerごとのAsyncStream（`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:60`）。eventにはapiVersion・sequence・request IDがない（`cmd/uxcore/uxcore.h:4`; `cmd/uxcore/main.go:83`）。

dialogは別callback `(dialog_id,kind,opts_json)`。kind=openFile/openMultipleFiles/openDirectory、Go DialogOptionsをJSON化しSwift NSOpenPanelが処理、結果 `{paths?:[string],cancelled?:bool,error?:string}` を `uxm_dialog_result` で戻す（`server/native_dialogs.go:14,24,31,34`; `internal/nativebridge/dialogs.go:15,30`; `UX-Music-Mac/Sources/Bridge/UXCore.swift:24,122,151`）。brokerはctx完了又はresponseまで待つ。明示timeoutなし、unknown/late IDを無視（`internal/nativebridge/dialogs.go:48,61`）。

fixture生成は `UX_WRITE_CATALOGUE=1` の `TestNativeUICatalogue` / `TestNativeUIFixtures`。core-catalogue.json、library-songs.json、library-collections.json、playlist-summaries.json、queue-state.json、song-lyrics.jsonをGo値から書出す（`server/native_ui_api_test.go:154,175,195,217`）。通常のcatalogueテストはbyte比較、Swift側はCoreClient.methodNamesのname/引数数をfixtureに対して検査し、代表DTOをdecode（`server/native_ui_api_test.go:166`; `UX-Music-Mac/Tests/CoreClientCatalogueTests.swift:11,19`）。

`CoreClient`・Swift DTOは手書きのファイル（`UX-Music-Mac/Sources/Core/CoreClient.swift:4`; `UX-Music-Mac/Sources/Core/Models/CoreModels.swift:3`）。全Swift DTOの自動生成pipelineは **不明／発見せず**（検索: `rg -n 'codegen|generate|UX_WRITE_CATALOGUE|core-catalogue' scripts cmd server UX-Music-Mac`）。存在するbuild pipelineはc-archiveを生成し、手書きheaderと生成headerのuxmシンボル集合およびsnapshot field文字列を比較する（`scripts/build-uxcore.sh:11,16,22`）。Wails生成型は別系統（`src/renderer/wailsjs/go/models.ts:1`; `src/renderer/wailsjs/go/server/App.d.ts:1`）。

## 5. Events

Go起点の名前は **44種**（うちnative-tray-show/quitの2種はnative adapter専用、共有42種）。TS EventsEmitにも同じ名前4種があり、集合に追加される名前はない（送信箇所は下表）。全て一方向で、応答IDやLANへのイベントpush転送はない（`server/app_wails_adapter.go:68`; `cmd/uxcore/main.go:83`）。

Wailsではnil payloadは引数なしemit、nativeではJSON nullになる（`server/app_wails_adapter.go:69`; `cmd/uxcore/main.go:90`）。park中に保留可能なintentは上書きされる単一pendingであり、通常イベントの再送ログではない（`server/app_park.go:259,306`）。

「native名前一致／decoder／利用」欄はイベント名を比較する箇所、decoder helper定義、helper呼出しを全列挙した静的索引。decoder定義だけでは画面が処理する保証はない。全イベントは汎用streamへ届き、AppModelが分岐する（`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:251,256`）。rendererは `.on` / `EventsOn` の直接登録とCHANNELS.ON解決結果を列挙。bridge上位呼出しは§3.2のon系wrapperも参照。

|event name|全Go emit箇所 / TS emit箇所|payload|renderer listener 全登録|native名前一致／decoder／利用|LAN push/poll対応|
|---|---|---|---|---|---|
|`album-order-saved`|`server/app_library.go:123`|{albumKey:string,orderedSongIds:[]string}（server/app_library.go:123）|`src/renderer/renderer.ts:218`|`UX-Music-Mac/Sources/UI/Stores/LibraryStore.swift:74`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`app-visibility-changed`|`server/app_media.go:47`|{hidden:bool}|`src/renderer/js/features/park.ts:108`|名前固有の消費未使用|専用LANイベントなし（各emit箇所と§1登録集合）|
|`artwork-changed`|`server/app_artwork.go:92`|{albumKey:string,artwork:map}（server/app_artwork.go:92）|`src/renderer/renderer.ts:228`|`UX-Music-Mac/Sources/UI/Stores/LibraryStore.swift:74`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`audio-default-device-changed`|`server/app_audio.go:480`|payloadなし（Go nil）|`src/renderer/renderer.ts:308`|`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:287`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`audio-devices-changed`|`server/app_audio.go:458`|payloadなし（Go nil）|`src/renderer/renderer.ts:302`|`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:287`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`audio-playback-finished`|`server/app_queue.go:533`|payloadなし（Go nil）|`src/renderer/js/features/player.ts:422`|名前固有の消費未使用|専用LANイベントなし（各emit箇所と§1登録集合）|
|`cd-rip-complete`|`server/app_cdrip.go:167`|[]scanner.Song（internal/scanner/scanner.go:15）|`src/renderer/renderer.ts:244`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:47`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:271`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`cd-rip-finished`|`server/app_cdrip.go:181`|{count:int,outputDir:string,failed:[]cdrip.RipFailure,cancelled:bool,updatedSongIds:[]string}（server/app_cdrip.go:178）|未使用（直接listenerなし）|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:47`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:271`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`embed-command`|`server/app_embed_native.go:111`<br>`server/app_embed_native.go:351`<br>`server/app_embed_native.go:379`|{action:string,value:float64,songId:string}。actionはmute/play/pause/stop/seek等（server/app_embed_native.go:351）|未使用（直接listenerなし）|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:27`<br>`UX-Music-Mac/Sources/UI/Stores/YouTubeEmbedSession.swift:53`|GET /state の再生状態（server/app_remote.go:458）|
|`lan-server-status`|`server/app.go:148`|LANServerStatus（server/app_remote.go:36）|`src/renderer/js/utils/init-settings.ts:163`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:28`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:402`|公開identity/mDNSで到達確認（server/app_identity.go:25; server/app_sync.go:600）|
|`load-library`|`server/app_playlist.go:30`|{songs:[]song map,albums:map}（server/app_playlist.go:23,64）|`src/renderer/js/core/bridge.ts:288`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:14`<br>`UX-Music-Mac/Sources/UI/Stores/LibraryStore.swift:74`|GET /songs 又はSync snapshotを全取得（同上）|
|`loudness-analysis-result`|`server/app_normalize.go:488`<br>TS `src/renderer/js/core/env-setup.ts:69`<br>TS `src/renderer/js/core/env-setup.ts:78`|{success:bool,loudness,truePeak:float64,error:string,filePath:string}（server/app_normalize.go:488）。TS失敗時はsuccess:false/error/filePathだけ（src/renderer/js/core/env-setup.ts:78）|`src/renderer/js/core/ipc.ts:27`|名前固有の消費未使用|専用LANイベントなし（各emit箇所と§1登録集合）|
|`lyrics-added-notification`|`server/app_lyrics.go:21`|int（コピー数）|`src/renderer/js/core/ipc.ts:61`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:19`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:282`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`mtp-device-connected`|`server/app_mtp.go:490`|{device:{name:string,mtpDeviceInfo:map},storages:[]map}（server/app_mtp.go:462）|`src/renderer/js/core/ipc.ts:108`<br>`src/renderer/js/ui/ui-manager.ts:204`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:32`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:297`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`mtp-device-disconnected`|`server/app_mtp.go:496`|payloadなし（Go nil）|`src/renderer/js/core/ipc.ts:114`<br>`src/renderer/js/ui/ui-manager.ts:210`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:33`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:299`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`mtp-download-preprocess`|`server/app_mtp.go:78`|{count:int}（pkg/mtp/manager.go:394）|未使用（直接listenerなし）|`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:308`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`mtp-download-progress`|`server/app_mtp.go:80`|mtp.TransferProgress（pkg/mtp/types.go:40）|未使用（直接listenerなし）|`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:306`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`mtp-upload-preprocess`|`server/app_mtp.go:63`<br>`server/app_mtp.go:190`|{count:int}（pkg/mtp/manager.go:310）|未使用（直接listenerなし）|`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:308`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`mtp-upload-progress`|`server/app_mtp.go:65`<br>`server/app_mtp.go:192`|mtp.TransferProgress（pkg/mtp/types.go:40）|未使用（直接listenerなし）|`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:306`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`native-tray-quit`|`server/app_native_adapter.go:29`|nil → JSON null（native専用）|未使用（直接listenerなし）|`UX-Music-Mac/Sources/App/DebugInputScript.swift:200`<br>`UX-Music-Mac/Sources/App/DebugInputScript.swift:357`<br>`UX-Music-Mac/Sources/App/DebugInputScript.swift:359`<br>`UX-Music-Mac/Sources/App/DebugInputScript.swift:371`<br>`UX-Music-Mac/Sources/App/DebugInputScript.swift:375`<br>`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:11`<br>`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:81`<br>`UX-Music-Mac/Sources/Bridge/UXCore.swift:12`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`native-tray-show`|`server/app_native_adapter.go:24`|nil → JSON null（native専用）|未使用（直接listenerなし）|`UX-Music-Mac/Sources/App/DebugInputScript.swift:200`<br>`UX-Music-Mac/Sources/App/DebugInputScript.swift:357`<br>`UX-Music-Mac/Sources/App/DebugInputScript.swift:359`<br>`UX-Music-Mac/Sources/App/DebugInputScript.swift:371`<br>`UX-Music-Mac/Sources/App/DebugInputScript.swift:375`<br>`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:10`<br>`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:78`<br>`UX-Music-Mac/Sources/Bridge/UXCore.swift:12`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`normalize-job-finished`|`server/app_normalize.go:157`<br>`server/app_normalize.go:174`<br>`server/app_normalize.go:231`|{jobType:string,scheduled:int,incomingFiles?:int,rejected?:bool,error?:string,cancelled?:bool}（server/app_normalize.go:157,174,226）|未使用（直接listenerなし）|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:43`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:355`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`normalize-worker-result`|`server/app_normalize.go:182`|{type:string,id:string,path:string,result:normalize.AnalysisResult または normalize.NormalizeResult}（server/app_normalize.go:181,198,211）|`src/renderer/js/features/normalize-view.ts:182`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:42`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:351`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`os-media-command`|`server/app_media.go:80`<br>`server/app_tray.go:24`<br>`server/app_tray.go:26`<br>`server/app_tray.go:28`|string（toggle/next/previous等、server/app_media.go:51）|`src/renderer/renderer.ts:109`|名前固有の消費未使用|専用LANイベントなし（各emit箇所と§1登録集合）|
|`play-counts-updated`|`server/app_playlist.go:79`<br>`server/app_playlist.go:102`<br>`server/app_sync.go:544`|map[path]{count:number,history:[]string,…}（server/app_playlist.go:76; internal/uxsync/events.go:25）|`src/renderer/js/core/bridge.ts:296`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:17`<br>`UX-Music-Mac/Sources/UI/Library/SongList.swift:30`<br>`UX-Music-Mac/Sources/UI/Stores/LibraryStore.swift:77`<br>`UX-Music-Mac/Sources/UI/Stores/LibraryStore.swift:78`|POST /play-event; Sync POST /library/events のack（server/app_remote_play_event.go:110; server/app_sync.go:526）|
|`playlists-updated`|`server/app_playlist.go:228`<br>`server/app_playlist.go:262`|[{name:string,artworks:[]artwork}]又は空[]/null（server/app_playlist.go:228,245,256）|`src/renderer/js/core/bridge.ts:290`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:16`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:288`<br>`UX-Music-Mac/Sources/UI/Stores/LibraryStore.swift:79`|GET /playlists 全取得（server/app_remote_lyrics_playlists.go:48）|
|`queue-advanced`|`server/app_queue.go:197`|{previousId:string,reason:"finished"または"user"}|`src/renderer/js/features/playback-manager.ts:107`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:13`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`queue-play-embed`|`server/app_queue.go:313`|queueItemPayload: {id,type,path,title,artist,album,artworkId:string,syncSourceDeviceId?,syncSourceTrackId?:string}（server/app_queue.go:141）|`src/renderer/js/features/playback-manager.ts:110`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:26`<br>`UX-Music-Mac/Sources/UI/Stores/YouTubeEmbedSession.swift:48`|GET /state relay/positionのみ（server/app_remote.go:473）|
|`queue-state-changed`|`server/app_queue.go:177`|{items:[]queueItemPayload,index:int,shuffled:bool,loopMode:string,active:bool}（server/app_queue.go:141,160）|`src/renderer/js/features/playback-manager.ts:104`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:12`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:257`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:258`|GET /state.queue、GET /queue（server/app_remote_queue.go:10,24）|
|`remote-command`|`server/app_remote.go:604`|string（next/prev）|`src/renderer/js/features/playback-manager.ts:208`|名前固有の消費未使用|POST /command → 本event（server/app_remote.go:604）|
|`remote-embed-command`|`server/app_remote.go:566`|{action:string,value:float64}|`src/renderer/js/features/playback-manager.ts:245`|名前固有の消費未使用|POST /command → 本event（server/app_remote.go:566）|
|`remote-play-song`|`server/app_remote.go:639`|string（songID）|`src/renderer/js/features/playback-manager.ts:160`|名前固有の消費未使用|POST /command → 本intent（server/app_remote.go:639）|
|`rip-progress`|`server/app_cdrip.go:103`|cdrip.RipProgress（pkg/cdrip/types.go:37）|`src/renderer/js/features/cd-ripper.ts:233`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:45`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:270`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`scan-complete`|`server/app_scanner.go:26`<br>`server/app_scanner.go:32`<br>`server/app_scanner.go:69`<br>`server/app_youtube.go:168`<br>`server/app_youtube.go:280`<br>`server/app_youtube_playlist.go:196`|[]scanner.Song 又は []song map（server/app_scanner.go:26,69; server/app_youtube.go:280）|`src/renderer/renderer.ts:199`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:15`<br>`UX-Music-Mac/Sources/UI/Stores/LibraryStore.swift:74`|GET /songs 又はSync snapshotを全取得（server/app_remote.go:247; server/app_sync_assets.go:113）|
|`settings-loaded`|`server/app_scanner.go:104`<br>`server/app_scanner.go:125`<br>TS `src/renderer/js/core/env-setup.ts:23`|任意settings map（server/app_scanner.go:104）|`src/renderer/js/core/bridge.ts:289`<br>`src/renderer/renderer.ts:159`|名前固有の消費未使用|専用LANイベントなし（各emit箇所と§1登録集合）|
|`show-notification`|`server/app_cdrip.go:163`<br>`server/app_embed_native.go:112`<br>`server/app_embed_native.go:241`<br>`server/app_embed_native.go:443`<br>`server/app_queue_sync.go:85`<br>`server/app_scanner.go:126`<br>`server/app_youtube.go:171`<br>`server/app_youtube.go:173`<br>`server/app_youtube.go:175`<br>`server/app_youtube.go:282`<br>`server/app_youtube.go:283`<br>`server/app_youtube_playlist.go:198`<br>TS `src/renderer/js/core/env-setup.ts:32`<br>TS `src/renderer/js/core/env-setup.ts:36`<br>TS `src/renderer/js/core/env-setup.ts:39`<br>TS `src/renderer/js/core/env-setup.ts:45`|string|`src/renderer/js/core/ipc.ts:65`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:21`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:277`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`song-metadata-changed`|`server/app_song_metadata.go:444`|{songIds:[]string}|未使用（直接listenerなし）|`UX-Music-Mac/Sources/UI/Stores/LibraryStore.swift:74`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`song-metadata-progress`|`server/app_song_metadata.go:357`|{current,total:int,title:string}|未使用（直接listenerなし）|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:44`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:269`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`songs-deleted`|`server/app_library.go:78`<br>TS `src/renderer/js/ui/list-renderer.ts:184`|[]string（削除path）|`src/renderer/js/core/ipc.ts:69`|`UX-Music-Mac/Sources/UI/Stores/LibraryStore.swift:74`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`sync-track-download`|`server/app_queue_sync.go:78`<br>`server/app_queue_sync.go:84`<br>`server/app_queue_sync.go:106`|{songId,title,state:string,error?:string,localSongId?:string}。state=started/failed/done（server/app_queue_sync.go:78,84,106）|未使用（直接listenerなし）|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:31`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:415`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`ux-sync-auto-result`|`server/app_sync_auto.go:282`|SyncAutoResult（server/app_sync_auto.go:22）|`src/renderer/js/utils/init-settings.ts:423`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:29`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:410`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`ux-sync-transfer-progress`|`server/app_sync_assets.go:994`|SyncTransferProgress（server/app_sync_assets.go:79）|`src/renderer/js/utils/init-settings.ts:399`|`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:30`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:406`|専用LANイベントなし（各emit箇所と§1登録集合）|
|`youtube-link-processed`|`server/app_youtube.go:169`<br>`server/app_youtube.go:281`|保存されたsong map（server/app_youtube.go:169,281）|未使用（直接listenerなし）|名前固有の消費未使用|POST /youtube/add のsong応答（server/app_remote_youtube.go:67）|
|`youtube-playlist-import-progress`|`server/app_youtube_playlist.go:142`|{current,total:int,title:string}|未使用（直接listenerなし）|`UX-Music-Mac/Sources/App/DebugInputScript.swift:200`<br>`UX-Music-Mac/Sources/Bridge/CoreEvents.swift:23`<br>`UX-Music-Mac/Sources/UI/Stores/AppModel.swift:273`|専用LANイベントなし（各emit箇所と§1登録集合）|

### 5.1 rendererにだけある受信名

下表はrendererのliteral/CHANNELS.ON listener名のうち、上のGo emit集合に存在しないもの。Goから送られる契約とは区別する（根拠:各listener箇所、§5の全emit抽出）。

|name|全listener登録|
|---|---|
|`app-info-response`|`src/renderer/js/core/bridge.ts:287`|
|`force-reload-playlist`|`src/renderer/js/core/bridge.ts:293`|
|`navigate-back`|`src/renderer/js/core/bridge.ts:297`|
|`request-mtp-transfer`|`src/renderer/js/core/ipc.ts:123`|
|`request-new-playlist-with-songs`|`src/renderer/js/core/ipc.ts:80`|
|`show-edit-metadata-modal`|`src/renderer/js/core/ipc.ts:92`|

### 5.2 HTTPとの対応の限界

LANにはSSE/WebSocket/event-streamの登録がない。音声のrelay/fileだけがstreamで、状態はsnapshot GET、Sync再生履歴はPOST push+ackである（§1の25登録全件; `server/app_remote_relay.go:322`; `server/app_sync.go:494`）。library/metadata/playlist更新eventをLANへpushする経路は登録集合に無い（`server/app_remote.go:183`; `server/app_sync.go:88`）。

## 6. 共有型・表現差

### 6.1 名前付きGo DTO 全カタログ

以下はAPI境界に出る名前付きstructを列挙したもの。Wails/nativeは同じAppを公開するため、この2面を横断するDTOを最初にまとめる（`main.go:115`; `cmd/uxcore/main.go:228`）。LANと同じconceptでもmapへ組立て直す場合は同じGo structを共有しているとは数えない。名前付き型の数とmap shapeの数は分ける。field列はGo宣言の転記であり、json tagのomitempty/大文字小文字も保存する。各型の定義位置が全fieldの根拠。

#### Wails / native 共通の名前付きDTO（入出力・eventのネストを含む） — 53型

|Go型|定義|全field（Go宣言）|
|---|---|---|
|`server.AudioEqualizerSettings`|`server/app_audio.go:23`|<code>Active bool      `json:&quot;active&quot;`</code><br><code>Preamp float64   `json:&quot;preamp&quot;`</code><br><code>Bands  []float64 `json:&quot;bands&quot;`</code>|
|`server.PerformanceSnapshot`|`server/app_perf.go:13`|<code>TimestampUTC        string  `json:&quot;timestampUtc&quot;`</code><br><code>ProcessRSSMB        float64 `json:&quot;processRssMb&quot;`</code><br><code>ProcessCPUPercent   float64 `json:&quot;processCpuPercent&quot;`</code><br><code>GoHeapAllocMB       float64 `json:&quot;goHeapAllocMb&quot;`</code><br><code>GoSysMB             float64 `json:&quot;goSysMb&quot;`</code><br><code>GoNumGoroutine      int     `json:&quot;goNumGoroutine&quot;`</code><br><code>LibrarySongCount    int     `json:&quot;librarySongCount&quot;`</code><br><code>PerformanceSourceOK bool    `json:&quot;performanceSourceOk&quot;`</code>|
|`server.LANServerStatus`|`server/app_remote.go:36`|<code>Listening     bool   `json:&quot;listening&quot;`</code><br><code>Port          int    `json:&quot;port&quot;`</code><br><code>PreferredPort int    `json:&quot;preferredPort&quot;`</code><br><code>Hopped        bool   `json:&quot;hopped&quot;`</code><br><code>Error         string `json:&quot;error&quot;`</code><br><code>Address       string `json:&quot;address&quot;`</code>|
|`server.PairedRemoteDevice`|`server/app_sidecar.go:131`|<code>DeviceID    string `json:&quot;deviceId&quot;`</code><br><code>DisplayName string `json:&quot;displayName&quot;`</code><br><code>LastSeenAt  string `json:&quot;lastSeenAt&quot;`</code><br><code>Online      bool   `json:&quot;online&quot;`</code>|
|`server.EmbedSessionInfo`|`server/app_embed_native.go:15`|<code>SongID     string `json:&quot;songId&quot;`</code><br><code>VideoID    string `json:&quot;videoId&quot;`</code><br><code>URL        string `json:&quot;url&quot;`</code><br><code>HasVideo   bool   `json:&quot;hasVideo&quot;`</code><br><code>Title      string `json:&quot;title&quot;`</code><br><code>Artist     string `json:&quot;artist&quot;`</code><br><code>Generation uint64 `json:&quot;generation&quot;`</code>|
|`server.EmbedTapResult`|`server/app_embed_native.go:25`|<code>Established bool   `json:&quot;established&quot;`</code><br><code>Reason      string `json:&quot;reason,omitempty&quot;`</code>|
|`server.YouTubeEmbedLoudness`|`server/app_youtube.go:305`|<code>Available             bool    `json:&quot;available&quot;`</code><br><code>EffectiveLoudnessLufs float64 `json:&quot;effectiveLoudnessLufs&quot;`</code>|
|`server.YouTubePlaylistImportResult`|`server/app_youtube_playlist.go:18`|<code>PlaylistName string                      `json:&quot;playlistName&quot;`</code><br><code>Total        int                         `json:&quot;total&quot;`</code><br><code>Added        int                         `json:&quot;added&quot;`</code><br><code>Updated      int                         `json:&quot;updated&quot;`</code><br><code>Skipped      []YouTubePlaylistImportSkip `json:&quot;skipped&quot;`</code>|
|`server.YouTubePlaylistImportSkip`|`server/app_youtube_playlist.go:26`|<code>Title  string `json:&quot;title&quot;`</code><br><code>Reason string `json:&quot;reason&quot;`</code>|
|`server.SongMetadataUpdate`|`server/app_song_metadata.go:28`|<code>SongIDs []string           `json:&quot;songIds&quot;`</code><br><code>Fields  map[string]*string `json:&quot;fields&quot;`</code><br><code>Artwork *ArtworkChange     `json:&quot;artwork&quot;`</code>|
|`server.ArtworkChange`|`server/app_song_metadata.go:33`|<code>Mode string `json:&quot;mode&quot;`</code><br><code>Path string `json:&quot;path,omitempty&quot;`</code>|
|`server.SongMetadataFailure`|`server/app_song_metadata.go:37`|<code>SongID string `json:&quot;songId&quot;`</code><br><code>Title  string `json:&quot;title&quot;`</code><br><code>Error  string `json:&quot;error&quot;`</code>|
|`server.SongMetadataResult`|`server/app_song_metadata.go:42`|<code>Updated     []string              `json:&quot;updated&quot;`</code><br><code>LibraryOnly []string              `json:&quot;libraryOnly&quot;`</code><br><code>Failed      []SongMetadataFailure `json:&quot;failed&quot;`</code>|
|`server.SongMetadataMergedField`|`server/app_song_metadata.go:47`|<code>Value string `json:&quot;value&quot;`</code><br><code>Mixed bool   `json:&quot;mixed&quot;`</code>|
|`server.SongMetadataFileInfo`|`server/app_song_metadata.go:51`|<code>Format     string  `json:&quot;format&quot;`</code><br><code>Bitrate    uint    `json:&quot;bitrate&quot;`</code><br><code>SampleRate uint    `json:&quot;sampleRate&quot;`</code><br><code>BitDepth   uint    `json:&quot;bitDepth&quot;`</code><br><code>Duration   float64 `json:&quot;duration&quot;`</code><br><code>Path       string  `json:&quot;path&quot;`</code><br><code>FileSize   int64   `json:&quot;fileSize&quot;`</code>|
|`server.SongMetadataSongSnapshot`|`server/app_song_metadata.go:60`|<code>SongID         string               `json:&quot;songId&quot;`</code><br><code>Library        map[string]string    `json:&quot;library&quot;`</code><br><code>FileTags       map[string]string    `json:&quot;fileTags&quot;`</code><br><code>Artwork        interface{}          `json:&quot;artwork&quot;`</code><br><code>FileHasArtwork bool                 `json:&quot;fileHasArtwork&quot;`</code><br><code>TagWritable    bool                 `json:&quot;tagWritable&quot;`</code><br><code>Reason         string               `json:&quot;reason&quot;`</code><br><code>Mismatch       map[string]bool      `json:&quot;mismatch&quot;`</code><br><code>FileInfo       SongMetadataFileInfo `json:&quot;fileInfo&quot;`</code>|
|`server.SongMetadataSnapshot`|`server/app_song_metadata.go:71`|<code>Songs  []SongMetadataSongSnapshot         `json:&quot;songs&quot;`</code><br><code>Merged map[string]SongMetadataMergedField `json:&quot;merged&quot;`</code>|
|`server.SyncPairingStartResult`|`server/app_sync.go:55`|<code>BaseURL           string `json:&quot;baseUrl&quot;`</code><br><code>SessionID         string `json:&quot;sessionId&quot;`</code><br><code>LocalDeviceID     string `json:&quot;localDeviceId&quot;`</code><br><code>RemoteDeviceID    string `json:&quot;remoteDeviceId&quot;`</code><br><code>RemoteDisplayName string `json:&quot;remoteDisplayName&quot;`</code><br><code>Code              string `json:&quot;code&quot;`</code><br><code>ExpiresAt         string `json:&quot;expiresAt&quot;`</code>|
|`server.SyncPairingConfirmResult`|`server/app_sync.go:65`|<code>RemoteDeviceID    string `json:&quot;remoteDeviceId&quot;`</code><br><code>RemoteDisplayName string `json:&quot;remoteDisplayName&quot;`</code><br><code>TokenSaved        bool   `json:&quot;tokenSaved&quot;`</code>|
|`server.SyncDeviceRecord`|`server/app_sync.go:71`|<code>DeviceID    string   `json:&quot;deviceId&quot;`</code><br><code>DisplayName string   `json:&quot;displayName&quot;`</code><br><code>BaseURL     string   `json:&quot;baseUrl,omitempty&quot;`</code><br><code>Roles       []string `json:&quot;roles,omitempty&quot;`</code><br><code>Paired      bool     `json:&quot;paired&quot;`</code><br><code>LastSeenAt  string   `json:&quot;lastSeenAt,omitempty&quot;`</code>|
|`server.SyncPullResult`|`server/app_sync_assets.go:54`|<code>RemoteDeviceID    string   `json:&quot;remoteDeviceId&quot;`</code><br><code>RemoteDisplayName string   `json:&quot;remoteDisplayName&quot;`</code><br><code>Downloaded        int      `json:&quot;downloaded&quot;`</code><br><code>Skipped           int      `json:&quot;skipped&quot;`</code><br><code>Failed            int      `json:&quot;failed&quot;`</code><br><code>ImportedPaths     []string `json:&quot;importedPaths&quot;`</code><br><code>Errors            []string `json:&quot;errors,omitempty&quot;`</code>|
|`server.SyncPushResult`|`server/app_sync_assets.go:64`|<code>RemoteDeviceID    string   `json:&quot;remoteDeviceId&quot;`</code><br><code>RemoteDisplayName string   `json:&quot;remoteDisplayName&quot;`</code><br><code>Transferred       int      `json:&quot;transferred&quot;`</code><br><code>Skipped           int      `json:&quot;skipped&quot;`</code><br><code>Failed            int      `json:&quot;failed&quot;`</code><br><code>EncodingMode      string   `json:&quot;encodingMode&quot;`</code><br><code>ImportedPaths     []string `json:&quot;importedPaths&quot;`</code><br><code>Errors            []string `json:&quot;errors,omitempty&quot;`</code>|
|`server.SyncTransferOptions`|`server/app_sync_assets.go:75`|<code>EncodingMode string `json:&quot;encodingMode&quot;`</code>|
|`server.SyncTransferProgress`|`server/app_sync_assets.go:79`|<code>Direction      string  `json:&quot;direction&quot;`</code><br><code>Stage          string  `json:&quot;stage&quot;`</code><br><code>TrackID        string  `json:&quot;trackId,omitempty&quot;`</code><br><code>Title          string  `json:&quot;title,omitempty&quot;`</code><br><code>FileName       string  `json:&quot;fileName,omitempty&quot;`</code><br><code>Current        int     `json:&quot;current&quot;`</code><br><code>Total          int     `json:&quot;total&quot;`</code><br><code>BytesDone      int64   `json:&quot;bytesDone&quot;`</code><br><code>BytesTotal     int64   `json:&quot;bytesTotal&quot;`</code><br><code>BytesPerSecond float64 `json:&quot;bytesPerSecond&quot;`</code><br><code>EncodingMode   string  `json:&quot;encodingMode&quot;`</code><br><code>UpdatedAt      string  `json:&quot;updatedAt&quot;`</code>|
|`server.SyncTrackRef`|`server/app_sync_unified.go:78`|<code>SourceDeviceID string `json:&quot;sourceDeviceId&quot;`</code><br><code>SourceTrackID  string `json:&quot;sourceTrackId&quot;`</code>|
|`server.SyncAutoResult`|`server/app_sync_auto.go:22`|<code>CheckedDevices    int      `json:&quot;checkedDevices&quot;`</code><br><code>SyncedDevices     int      `json:&quot;syncedDevices&quot;`</code><br><code>FailedDevices     int      `json:&quot;failedDevices&quot;`</code><br><code>PushedPlayEvents  int      `json:&quot;pushedPlayEvents&quot;`</code><br><code>SyncedArtwork     int      `json:&quot;syncedArtwork&quot;`</code><br><code>PulledTracks      int      `json:&quot;pulledTracks&quot;`</code><br><code>SkippedTracks     int      `json:&quot;skippedTracks&quot;`</code><br><code>Paused            bool     `json:&quot;paused&quot;`</code><br><code>PauseReason       string   `json:&quot;pauseReason,omitempty&quot;`</code><br><code>FreeSpaceBytes    uint64   `json:&quot;freeSpaceBytes,omitempty&quot;`</code><br><code>MinFreeSpaceBytes uint64   `json:&quot;minFreeSpaceBytes,omitempty&quot;`</code><br><code>Errors            []string `json:&quot;errors,omitempty&quot;`</code>|
|`server.LibraryAlbum`|`server/library_collections.go:10`|<code>Key       string   `json:&quot;key&quot;`</code><br><code>Title     string   `json:&quot;title&quot;`</code><br><code>Artist    string   `json:&quot;artist&quot;`</code><br><code>ArtworkID string   `json:&quot;artworkId&quot;`</code><br><code>SongIDs   []string `json:&quot;songIds&quot;`</code>|
|`server.LibraryArtist`|`server/library_collections.go:18`|<code>Name      string   `json:&quot;name&quot;`</code><br><code>ArtworkID string   `json:&quot;artworkId&quot;`</code><br><code>SongIDs   []string `json:&quot;songIds&quot;`</code><br><code>AlbumKeys []string `json:&quot;albumKeys&quot;`</code>|
|`server.LibraryCollections`|`server/library_collections.go:25`|<code>Albums  []LibraryAlbum  `json:&quot;albums&quot;`</code><br><code>Artists []LibraryArtist `json:&quot;artists&quot;`</code>|
|`server.SongLyrics`|`server/song_lyrics.go:45`|<code>Found              bool   `json:&quot;found&quot;`</code><br><code>Type               string `json:&quot;type,omitempty&quot;`</code><br><code>Content            string `json:&quot;content,omitempty&quot;`</code><br><code>TranslationContent string `json:&quot;translationContent,omitempty&quot;`</code><br><code>TranslationFormat  string `json:&quot;translationFormat,omitempty&quot;`</code><br><code>LyricsFileBase     string `json:&quot;lyricsFileBase,omitempty&quot;`</code>|
|`scanner.Song`|`internal/scanner/scanner.go:15`|<code>ID          string      `json:&quot;id&quot;`</code><br><code>Path        string      `json:&quot;path&quot;`</code><br><code>Title       string      `json:&quot;title&quot;`</code><br><code>Artist      string      `json:&quot;artist&quot;`</code><br><code>Album       string      `json:&quot;album&quot;`</code><br><code>AlbumArtist string      `json:&quot;albumartist&quot;`</code><br><code>Year        int         `json:&quot;year&quot;`</code><br><code>Genre       string      `json:&quot;genre&quot;`</code><br><code>Duration    float64     `json:&quot;duration&quot;`</code><br><code>Composer    string      `json:&quot;composer&quot;`</code><br><code>TrackTotal  int         `json:&quot;trackTotal&quot;`</code><br><code>DiscTotal   int         `json:&quot;discTotal&quot;`</code><br><code>TrackNumber int         `json:&quot;trackNumber&quot;`</code><br><code>DiscNumber  int         `json:&quot;discNumber&quot;`</code><br><code>FileSize    int64       `json:&quot;fileSize&quot;`</code><br><code>FileType    string      `json:&quot;fileType&quot;`</code><br><code>SampleRate  int         `json:&quot;sampleRate,omitempty&quot;`</code><br><code>BitDepth    int         `json:&quot;bitDepth,omitempty&quot;`</code><br><code>Artwork     interface{} `json:&quot;artwork,omitempty&quot;`</code>|
|`scanner.ScanResult`|`internal/scanner/scanner.go:48`|<code>Songs []Song `json:&quot;songs&quot;`</code><br><code>Count int    `json:&quot;count&quot;`</code><br><code>Time  int64  `json:&quot;timeMs&quot;`</code>|
|`audio.Device`|`pkg/audio/player.go:28`|<code>ID          string `json:&quot;id&quot;`</code><br><code>Name        string `json:&quot;name&quot;`</code><br><code>IsDefault   bool   `json:&quot;isDefault&quot;`</code><br><code>MaxChannels int    `json:&quot;maxChannels&quot;`</code>|
|`mtp.Storage`|`pkg/mtp/types.go:4`|<code>ID   uint32 `json:&quot;Sid&quot;`</code><br><code>Info struct {</code><br><code>StorageDescription string `json:&quot;StorageDescription&quot;`</code><br><code>MaxCapability      int64  `json:&quot;MaxCapability&quot;`</code><br><code>FreeSpaceInBytes   int64  `json:&quot;FreeSpaceInBytes&quot;`</code><br><code>} `json:&quot;Info&quot;`</code>|
|`mtp.FileInfo`|`pkg/mtp/types.go:14`|<code>Name     string `json:&quot;name&quot;`</code><br><code>Path     string `json:&quot;path&quot;`</code><br><code>Size     int64  `json:&quot;size&quot;`</code><br><code>IsFolder bool   `json:&quot;isFolder&quot;`</code><br><code>Date     string `json:&quot;date&quot;`</code>|
|`mtp.WalkOptions`|`pkg/mtp/types.go:23`|<code>StorageID           uint32 `json:&quot;storageId&quot;`</code><br><code>FullPath            string `json:&quot;fullPath&quot;`</code><br><code>Recursive           bool   `json:&quot;recursive&quot;`</code><br><code>SkipDisallowedFiles bool   `json:&quot;skipDisallowedFiles&quot;`</code><br><code>SkipHiddenFiles     bool   `json:&quot;skipHiddenFiles&quot;`</code>|
|`mtp.TransferOptions`|`pkg/mtp/types.go:32`|<code>StorageID       uint32   `json:&quot;storageId&quot;`</code><br><code>Sources         []string `json:&quot;sources&quot;`</code><br><code>Destination     string   `json:&quot;destination&quot;`</code><br><code>PreprocessFiles bool     `json:&quot;preprocessFiles&quot;`</code>|
|`mtp.TransferProgress`|`pkg/mtp/types.go:40`|<code>Name             string `json:&quot;name&quot;`</code><br><code>FullPath         string `json:&quot;fullPath&quot;`</code><br><code>BytesTransferred int64  `json:&quot;bytesTransferred&quot;`</code><br><code>TotalBytes       int64  `json:&quot;totalBytes&quot;`</code>|
|`mtp.DeleteOptions`|`pkg/mtp/types.go:48`|<code>StorageID uint32   `json:&quot;storageId&quot;`</code><br><code>Files     []string `json:&quot;files&quot;`</code>|
|`mtp.MakeDirOptions`|`pkg/mtp/types.go:54`|<code>StorageID uint32 `json:&quot;storageId&quot;`</code><br><code>FullPath  string `json:&quot;fullPath&quot;`</code>|
|`normalize.AnalysisResult`|`pkg/normalize/types.go:4`|<code>Success  bool    `json:&quot;success&quot;`</code><br><code>Loudness float64 `json:&quot;loudness&quot;`</code><br><code>TruePeak float64 `json:&quot;truePeak&quot;`</code><br><code>Error    string  `json:&quot;error,omitempty&quot;`</code>|
|`normalize.OutputSettings`|`pkg/normalize/types.go:12`|<code>Mode string `json:&quot;mode&quot;`</code><br><code>Path string `json:&quot;path&quot;`</code>|
|`normalize.NormalizeJob`|`pkg/normalize/types.go:18`|<code>ID       string         `json:&quot;id&quot;`</code><br><code>FilePath string         `json:&quot;filePath&quot;`</code><br><code>Gain     float64        `json:&quot;gain&quot;`</code><br><code>Backup   bool           `json:&quot;backup&quot;`</code><br><code>Output   OutputSettings `json:&quot;output&quot;`</code><br><code>BasePath string         `json:&quot;basePath&quot;`</code>|
|`normalize.NormalizeResult`|`pkg/normalize/types.go:28`|<code>Success    bool   `json:&quot;success&quot;`</code><br><code>OutputPath string `json:&quot;outputPath&quot;`</code><br><code>Error      string `json:&quot;error,omitempty&quot;`</code>|
|`cdrip.Track`|`pkg/cdrip/types.go:4`|<code>Year        int    `json:&quot;year,omitempty&quot;`</code><br><code>AlbumArtist string `json:&quot;albumArtist,omitempty&quot;`</code><br><code>Number      int    `json:&quot;number&quot;`</code><br><code>Title       string `json:&quot;title&quot;`</code><br><code>Artist      string `json:&quot;artist&quot;`</code><br><code>Album       string `json:&quot;album&quot;`</code><br><code>Sectors     int    `json:&quot;sectors&quot;`</code><br><code>Length      string `json:&quot;length,omitempty&quot;`</code>|
|`cdrip.ReleaseInfo`|`pkg/cdrip/types.go:16`|<code>Date    string  `json:&quot;date&quot;`</code><br><code>Year    int     `json:&quot;year&quot;`</code><br><code>ID      string  `json:&quot;id&quot;`</code><br><code>Title   string  `json:&quot;title&quot;`</code><br><code>Artist  string  `json:&quot;artist&quot;`</code><br><code>Tracks  []Track `json:&quot;tracks&quot;`</code><br><code>Artwork string  `json:&quot;artwork,omitempty&quot;`</code>|
|`cdrip.RipOptions`|`pkg/cdrip/types.go:27`|<code>ArtworkPath string `json:&quot;artworkPath,omitempty&quot;`</code><br><code>Format      string `json:&quot;format&quot;`</code><br><code>Bitrate     string `json:&quot;bitrate&quot;`</code><br><code>ArtworkURL  string `json:&quot;artworkUrl&quot;`</code><br><code>ArtworkData string `json:&quot;artworkData&quot;`</code><br><code>Mode        string `json:&quot;mode&quot;`</code>|
|`cdrip.RipProgress`|`pkg/cdrip/types.go:37`|<code>TrackNumber int     `json:&quot;trackNumber&quot;`</code><br><code>Status      string  `json:&quot;status&quot;`</code><br><code>Percent     float64 `json:&quot;percent&quot;`</code><br><code>Error       string  `json:&quot;error,omitempty&quot;`</code>|
|`cdrip.RipFailure`|`pkg/cdrip/types.go:45`|<code>TrackNumber int    `json:&quot;trackNumber&quot;`</code><br><code>Title       string `json:&quot;title&quot;`</code><br><code>Error       string `json:&quot;error&quot;`</code>|
|`youtube.YouTubeVideoInfo`|`internal/youtube/youtube.go:22`|<code>ID            string             `json:&quot;id&quot;`</code><br><code>Title         string             `json:&quot;title&quot;`</code><br><code>Author        string             `json:&quot;author&quot;`</code><br><code>Duration      int                `json:&quot;duration&quot;`</code><br><code>Thumbnail     string             `json:&quot;thumbnail&quot;`</code><br><code>Description   string             `json:&quot;description&quot;`</code><br><code>HubURL        string             `json:&quot;hubUrl,omitempty&quot;`</code><br><code>Formats       []Format           `json:&quot;formats&quot;`</code><br><code>CaptionTracks []CaptionTrackInfo `json:&quot;captionTracks,omitempty&quot;`</code>|
|`youtube.Format`|`internal/youtube/youtube.go:35`|<code>ItagNo       int    `json:&quot;itag&quot;`</code><br><code>Quality      string `json:&quot;quality&quot;`</code><br><code>MimeType     string `json:&quot;mimeType&quot;`</code><br><code>AudioQuality string `json:&quot;audioQuality,omitempty&quot;`</code><br><code>HasVideo     bool   `json:&quot;hasVideo&quot;`</code><br><code>HasAudio     bool   `json:&quot;hasAudio&quot;`</code><br><code>Bitrate      int    `json:&quot;bitrate&quot;`</code>|
|`youtube.CaptionTrackInfo`|`internal/youtube/youtube.go:59`|<code>Index        int    `json:&quot;index&quot;`</code><br><code>VssID        string `json:&quot;vssId,omitempty&quot;`</code><br><code>LanguageCode string `json:&quot;languageCode&quot;`</code><br><code>Label        string `json:&quot;label&quot;`</code><br><code>Kind         string `json:&quot;kind,omitempty&quot;`</code><br><code>IsAuto       bool   `json:&quot;isAuto&quot;`</code><br><code>Priority     int    `json:&quot;priority&quot;`</code>|
|`uxsync.MDNSPeer`|`internal/uxsync/mdns.go:46`|<code>DeviceID         string   `json:&quot;deviceId&quot;`</code><br><code>DisplayName      string   `json:&quot;displayName&quot;`</code><br><code>Host             string   `json:&quot;host&quot;`</code><br><code>Hosts            []string `json:&quot;hosts&quot;`</code><br><code>Port             int      `json:&quot;port&quot;`</code><br><code>HostName         string   `json:&quot;hostName&quot;`</code><br><code>ProtocolVersion  string   `json:&quot;protocolVersion&quot;`</code><br><code>SchemaVersion    string   `json:&quot;schemaVersion,omitempty&quot;`</code><br><code>Capabilities     []string `json:&quot;capabilities,omitempty&quot;`</code><br><code>Roles            []string `json:&quot;roles&quot;`</code><br><code>ReachableBaseURL string   `json:&quot;reachableBaseUrl,omitempty&quot;`</code>|
#### LAN / Sync 通信の名前付きDTO（上表との重複は除く） — 22型

|Go型|定義|全field（Go宣言）|
|---|---|---|
|`server.apiErrorDetail`|`server/app_apierror.go:37`|<code>Code    string `json:&quot;code&quot;`</code><br><code>Message string `json:&quot;message&quot;`</code>|
|`server.apiErrorBody`|`server/app_apierror.go:42`|<code>Error apiErrorDetail `json:&quot;error&quot;`</code>|
|`server.identityResponse`|`server/app_identity.go:12`|<code>DeviceID                     string                  `json:&quot;deviceId&quot;`</code><br><code>DisplayName                  string                  `json:&quot;displayName&quot;`</code><br><code>Hostname                     string                  `json:&quot;hostname&quot;`</code><br><code>ProtocolVersion              string                  `json:&quot;protocolVersion&quot;`</code><br><code>MinCompatibleProtocolVersion string                  `json:&quot;minCompatibleProtocolVersion,omitempty&quot;`</code><br><code>SchemaVersion                string                  `json:&quot;schemaVersion,omitempty&quot;`</code><br><code>Capabilities                 []string                `json:&quot;capabilities,omitempty&quot;`</code><br><code>Roles                        []string                `json:&quot;roles&quot;`</code><br><code>Negotiation                  syncProtocolNegotiation `json:&quot;negotiation,omitempty&quot;`</code><br><code>Extensions                   map[string]interface{}  `json:&quot;extensions,omitempty&quot;`</code>|
|`server.syncIdentityResponse`|`server/app_sync.go:41`|<code>Role                         string                  `json:&quot;role,omitempty&quot;`</code><br><code>DeviceID                     string                  `json:&quot;deviceId&quot;`</code><br><code>DisplayName                  string                  `json:&quot;displayName&quot;`</code><br><code>Hostname                     string                  `json:&quot;hostname&quot;`</code><br><code>ProtocolVersion              string                  `json:&quot;protocolVersion&quot;`</code><br><code>MinCompatibleProtocolVersion string                  `json:&quot;minCompatibleProtocolVersion,omitempty&quot;`</code><br><code>SchemaVersion                string                  `json:&quot;schemaVersion,omitempty&quot;`</code><br><code>Capabilities                 []string                `json:&quot;capabilities,omitempty&quot;`</code><br><code>Roles                        []string                `json:&quot;roles&quot;`</code><br><code>Negotiation                  syncProtocolNegotiation `json:&quot;negotiation,omitempty&quot;`</code><br><code>Extensions                   map[string]interface{}  `json:&quot;extensions,omitempty&quot;`</code>|
|`server.syncProtocolNegotiation`|`server/app_sync_protocol.go:33`|<code>RequestedProtocolVersion string   `json:&quot;requestedProtocolVersion,omitempty&quot;`</code><br><code>RequestedSchemaVersion   string   `json:&quot;requestedSchemaVersion,omitempty&quot;`</code><br><code>RequestedCapabilities    []string `json:&quot;requestedCapabilities,omitempty&quot;`</code><br><code>SelectedProtocolVersion  string   `json:&quot;selectedProtocolVersion&quot;`</code><br><code>SelectedSchemaVersion    string   `json:&quot;selectedSchemaVersion&quot;`</code><br><code>AcceptedCapabilities     []string `json:&quot;acceptedCapabilities&quot;`</code><br><code>Compatible               bool     `json:&quot;compatible&quot;`</code><br><code>Warnings                 []string `json:&quot;warnings,omitempty&quot;`</code>|
|`server.syncPairingStartRequest`|`server/app_pairing.go:44`|<code>DeviceID         string `json:&quot;deviceId&quot;`</code><br><code>DisplayName      string `json:&quot;displayName&quot;`</code><br><code>InitiatorBaseURL string `json:&quot;initiatorBaseUrl,omitempty&quot;`</code>|
|`server.syncPairingStartResponse`|`server/app_pairing.go:50`|<code>SessionID string `json:&quot;sessionId&quot;`</code><br><code>DeviceID  string `json:&quot;deviceId&quot;`</code><br><code>Code      string `json:&quot;code&quot;`</code><br><code>ExpiresAt string `json:&quot;expiresAt&quot;`</code>|
|`server.syncPairingConfirmRequest`|`server/app_pairing.go:57`|<code>SessionID            string `json:&quot;sessionId&quot;`</code><br><code>Code                 string `json:&quot;code&quot;`</code><br><code>InitiatorDeviceID    string `json:&quot;initiatorDeviceId,omitempty&quot;`</code><br><code>InitiatorDisplayName string `json:&quot;initiatorDisplayName,omitempty&quot;`</code><br><code>InitiatorBaseURL     string `json:&quot;initiatorBaseUrl,omitempty&quot;`</code>|
|`server.syncPairingConfirmResponse`|`server/app_pairing.go:65`|<code>DeviceID string `json:&quot;deviceId&quot;`</code><br><code>Token    string `json:&quot;token&quot;`</code>|
|`server.pairingRedeemRequest`|`server/app_pairing.go:74`|<code>Secret      string `json:&quot;secret&quot;`</code><br><code>DeviceID    string `json:&quot;deviceId&quot;`</code><br><code>DisplayName string `json:&quot;displayName,omitempty&quot;`</code>|
|`server.pairingRedeemResponse`|`server/app_pairing.go:80`|<code>DeviceID string `json:&quot;deviceId&quot;`</code><br><code>Token    string `json:&quot;token&quot;`</code>|
|`server.remotePlayEventRequest`|`server/app_remote_play_event.go:18`|<code>TrackID           string  `json:&quot;trackId&quot;`</code><br><code>PlayedAt          string  `json:&quot;playedAt&quot;`</code><br><code>DurationPlayedSec float64 `json:&quot;durationPlayedSec,omitempty&quot;`</code>|
|`server.remotePlayEventResponse`|`server/app_remote_play_event.go:26`|<code>TrackID  string `json:&quot;trackId&quot;`</code><br><code>MatchKey string `json:&quot;matchKey&quot;`</code><br><code>Count    int    `json:&quot;count&quot;`</code>|
|`server.remoteYouTubeAddRequest`|`server/app_remote_youtube.go:36`|<code>URL string `json:&quot;url&quot;`</code>|
|`server.syncLibrarySnapshotResponse`|`server/app_sync_assets.go:46`|<code>DeviceID    string                   `json:&quot;deviceId&quot;`</code><br><code>DisplayName string                   `json:&quot;displayName&quot;`</code><br><code>Count       int                      `json:&quot;count&quot;`</code><br><code>Tracks      []map[string]interface{} `json:&quot;tracks&quot;`</code><br><code>GeneratedAt string                   `json:&quot;generatedAt&quot;`</code>|
|`server.syncLibraryImportRequest`|`server/app_sync_assets.go:101`|<code>SourceDeviceID    string                 `json:&quot;sourceDeviceId&quot;`</code><br><code>SourceDisplayName string                 `json:&quot;sourceDisplayName&quot;`</code><br><code>Track             map[string]interface{} `json:&quot;track&quot;`</code>|
|`server.syncLibraryImportResponse`|`server/app_sync_assets.go:107`|<code>Imported bool   `json:&quot;imported&quot;`</code><br><code>Skipped  bool   `json:&quot;skipped&quot;`</code><br><code>Path     string `json:&quot;path,omitempty&quot;`</code>|
|`server.syncLibraryEventsRequest`|`server/app_sync.go:31`|<code>DeviceID   string             `json:&quot;deviceId&quot;`</code><br><code>PlayEvents []uxsync.PlayEvent `json:&quot;playEvents&quot;`</code>|
|`server.syncLibraryEventsResponse`|`server/app_sync.go:36`|<code>Accepted int             `json:&quot;accepted&quot;`</code><br><code>Ack      uxsync.EventAck `json:&quot;ack&quot;`</code>|
|`uxsync.PlayEvent`|`internal/uxsync/events.go:12`|<code>EventID           string    `json:&quot;eventId&quot;`</code><br><code>TrackID           string    `json:&quot;trackId&quot;`</code><br><code>MatchKey          string    `json:&quot;matchKey,omitempty&quot;`</code><br><code>DeviceID          string    `json:&quot;deviceId&quot;`</code><br><code>PlaybackSessionID string    `json:&quot;playbackSessionId,omitempty&quot;`</code><br><code>DeviceSequence    int64     `json:&quot;deviceSequence&quot;`</code><br><code>PlayedAt          time.Time `json:&quot;playedAt&quot;`</code><br><code>CountedAt         time.Time `json:&quot;countedAt,omitempty&quot;`</code><br><code>DurationPlayedMs  int64     `json:&quot;durationPlayedMs&quot;`</code><br><code>Completed         bool      `json:&quot;completed&quot;`</code>|
|`uxsync.PlayCount`|`internal/uxsync/events.go:25`|<code>Count   int      `json:&quot;count&quot;`</code><br><code>History []string `json:&quot;history&quot;`</code>|
|`uxsync.EventAck`|`internal/uxsync/events.go:30`|<code>DeviceID          string   `json:&quot;deviceId&quot;`</code><br><code>MaxDeviceSequence int64    `json:&quot;maxDeviceSequence,omitempty&quot;`</code><br><code>AckedEventIDs     []string `json:&quot;ackedEventIds,omitempty&quot;`</code>|
#### bridge / dialog / snapshot で使う名前付き型（上表との重複は除く） — 7型

|Go型|定義|全field（Go宣言）|
|---|---|---|
|`nativebridge.envelope`|`internal/nativebridge/envelope.go:14`|<code>APIVersion int          `json:&quot;apiVersion&quot;`</code><br><code>Result     any          `json:&quot;result,omitempty&quot;`</code><br><code>Error      *bridgeError `json:&quot;error,omitempty&quot;`</code>|
|`nativebridge.bridgeError`|`internal/nativebridge/envelope.go:19`|<code>Code    string `json:&quot;code&quot;`</code><br><code>Message string `json:&quot;message&quot;`</code>|
|`nativebridge.catalogueEntry`|`internal/nativebridge/dispatcher.go:19`|<code>Name   string `json:&quot;name&quot;`</code><br><code>NumIn  int    `json:&quot;numIn&quot;`</code><br><code>NumOut int    `json:&quot;numOut&quot;`</code>|
|`nativebridge.dialogResult`|`internal/nativebridge/dialogs.go:15`|<code>Paths     []string `json:&quot;paths&quot;`</code><br><code>Cancelled bool     `json:&quot;cancelled&quot;`</code><br><code>Error     string   `json:&quot;error&quot;`</code>|
|`server.FileFilter`|`server/app_dialogs.go:16`|<code>DisplayName string</code><br><code>Pattern     string</code>|
|`server.DialogOptions`|`server/app_dialogs.go:23`|<code>Title            string</code><br><code>Filters          []FileFilter</code><br><code>DefaultDirectory string</code>|
|`audio.PlaybackSnapshot`|`pkg/audio/player.go:1493`|<code>Position, Duration    float64</code><br><code>Playing, Paused, Live bool</code><br><code>Generation            uint64</code>|

`playqueue.Item/State` は内部状態型をmapへ投影する元であり、上記のJSON DTO数には含めない（`pkg/playqueue/queue.go:40,54`; `server/app_queue.go:141,160`）。`SyncResetResult` はCLI向けでApp/HTTPの公開入口ではないため別記（`server/app_sync_assets.go:94`; `server/app_sync_cli.go:9`）。`youtube.TranscriptPreference` はpayloadをparseして作る内部選択型（`internal/youtube/youtube.go:69`; `server/app_youtube.go:49`）。

### 6.2 Song のsurface別全field比較

表の「保存値」は保存mapの同名キーを無変換copyするため型／存在保証は閉じていない、という意味。scanner.Songの標準値に加え、YouTube・Sync・手動編集の追加キーが混在する（`internal/scanner/scanner.go:15`; `server/app_remote.go:272`; `server/app_youtube.go:216`; `server/app_sync_unified.go:446`）。

|field / concept|保存 / Wails GetUnifiedLibrary / load-library|LAN /v1/remote/songs|native GetLibrarySongs|Sync library snapshot|
|---|---|---|---|---|
|トップレベル|{songs:[],albums:{}} `server/app_playlist.go:64`|[]song `server/app_remote.go:253`|[]song `server/native_ui_api.go:11`|{deviceId,displayName,count,tracks,generatedAt} `server/app_sync_assets.go:46`|
|id|scanner段階path、新規登録時UUID、既存id維持。Wails読取時にid空ならUUIDを保存 `internal/scanner/scanner.go:137`; `server/app_scanner.go:171`; `server/app_playlist.go:47`|保存値 `server/app_remote.go:273`|同値。remote id空の場合 sync:{device}:{track} `server/native_ui_api.go:26`|保存値 `server/app_sync_assets.go:136`|
|path|保存値。remote catalog曲は削除 `server/app_sync_unified.go:451`|保存値（全local libraryのみ） `server/app_remote.go:258,273`|localは保存値、remote catalogは無し `server/native_ui_api.go:24`; `server/app_sync_unified.go:451`|保存値（提供側の絶対path又は動画URL） `server/app_sync_assets.go:136`|
|title,artist,album,albumartist|scannerはstring。以後map保持 `internal/scanner/scanner.go:18`; `server/app_playlist.go:53`|保存値 `server/app_remote.go:273`|保存値 `server/native_ui_api.go:12,24`|保存値 `server/app_sync_assets.go:136`|
|year,trackTotal,discTotal,trackNumber,discNumber|scannerはint `internal/scanner/scanner.go:22,26`|保存値。track/disc欠損を補完 `server/app_remote_songs_order.go:9`|同補完あり（remoteLibrarySongs経由） `server/native_ui_api.go:12`|保存値（同補完なし） `server/app_sync_assets.go:136`|
|duration|scanner float64秒、YouTube float64秒 `internal/scanner/scanner.go:24`; `server/app_youtube.go:223`|保存値 `server/app_remote.go:273`|保存値 `server/native_ui_api.go:12`|保存値 `server/app_sync_assets.go:136`|
|genre,composer,fileType|scanner string `internal/scanner/scanner.go:23,25,31`|保存値 `server/app_remote.go:273`|保存値 `server/native_ui_api.go:12`|保存値 `server/app_sync_assets.go:136`|
|fileSize|scanner int64 `internal/scanner/scanner.go:30`|保存値|保存値|保存値（copy位置は上の行）|
|sampleRate,bitDepth|scanner int、omitempty `internal/scanner/scanner.go:32`|保存値|保存値|保存値（copy位置は上の行）|
|artwork|interface{}、{full,thumbnail}又はYouTube thumbnail string `internal/scanner/scanner.go:34`; `server/app_youtube.go:224`; `internal/scanner/artwork.go:26`|除去 `server/app_remote.go:274`|除去（remoteLibrarySongs経由） `server/native_ui_api.go:12`|除去 `server/app_sync_assets.go:138`|
|artworkId|保存に必須でない `internal/scanner/scanner.go:15`|算出string（empty可） `server/app_remote.go:282,880`|local算出、remote catalogは空string `server/native_ui_api.go:30`|専用追加なし（保存済みならcopy） `server/app_sync_assets.go:136`|
|hasLocalAudio|標準scanner型に無し `internal/scanner/scanner.go:15`|type!="youtube"のみでbool判定、file存在を確認しない `server/app_remote.go:289,304`|local同左、remote catalogはfalse `server/native_ui_api.go:29`|専用追加なし（保存済みならcopy） `server/app_sync_assets.go:136`|
|type,sourceURL,hasVideo,hubUrl|YouTube追加キー: string/string/bool/string `server/app_youtube.go:225`|保存値|保存値|保存値（各copy位置は上の行）|
|customOrder|アルバム順保存の数値 `server/app_library.go:87`|保存値 `server/app_remote.go:273`|保存値 `server/native_ui_api.go:12`|保存値 `server/app_sync_assets.go:136`|
|syncAvailability|local / remoteを追加 `server/app_playlist.go:54`; `server/app_sync_unified.go:447`|専用追加なし（保存曲だけ） `server/app_remote.go:258`|local / remoteを追加 `server/native_ui_api.go:21,24`|専用追加なし `server/app_sync_assets.go:136`|
|syncSourceDeviceId,syncSourcePeerName,syncSourceTrackId|remote catalogに追加 `server/app_sync_unified.go:448`|保存済みならcopy|remote catalogに追加 `server/native_ui_api.go:24`|保存済みならcopy|
|syncArtwork|専用追加なし|専用追加なし|remote catalogに残り得る `server/app_sync_unified.go:446`|{available:bool,endpoint:string,full?,thumbnail?:string}を追加 `server/app_sync_assets.go:143,1366`|
|syncPlayCount|catalog側に残り得る `server/app_sync_unified.go:446`|保存済みならcopy|catalog側に残り得る `server/native_ui_api.go:24`|{count:number,history?:[]string}を追加（count<=0は省略） `server/app_sync_assets.go:1477,1496`|
|他の保存キー|全copy `server/app_playlist.go:53`|artwork以外全copy `server/app_remote.go:273`|同左+catalog `server/native_ui_api.go:12,24`|artwork以外全copy `server/app_sync_assets.go:136`|

Swift/TSの受取り側も別型。Mobile Songはid/pathを必須decodeし他項目をdefault補完、Mac Songはid必須・pathや多数のtagがOptional、renderer Songはid/path/tagも任意で任意キー許容（`UX-Music-Mobile/UX-Music-Mobile/Models/Song.swift:134`; `UX-Music-Mac/Sources/Core/Models/CoreModels.swift:3`; `src/renderer/types/domain.ts:5`）。MobileにcustomOrder/syncAvailability/syncSource*のCodingKeysがなく、Macにcomposer/trackTotal/discTotalのCodingKeysがない（同Mobile:40、同Mac:41）。TSのAlbumArtist表記はalbumArtist、Go保存JSONはalbumartist（同domain:10; `internal/scanner/scanner.go:21`）。

### 6.3 その他のconcept比較

|concept|LAN|Wails|native|差の根拠|
|---|---|---|---|---|
|Playlist|[{name,songIds,pathsNotInLibrary?}]|event [{name,artworks}]、詳細{name,songs}、変更はpath/song map|GetPlaylistSummariesはLAN型、変更はWailsと同じmap|`server/app_remote_lyrics_playlists.go:61`; `server/app_playlist.go:256,285,353`; `server/native_ui_api.go:36`|
|SituationPlaylist|固定順[{name,songIds}]・空省略|bucket keyのmap: {name,description,songs,artworks}|GetSituationPlaylistsはWailsと同じmap|`server/app_remote_lyrics_playlists.go:111`; `server/app_playlist.go:292`; `UX-Music-Mac/Sources/Core/CoreClient.swift:169`|
|Lyrics|found/type/content/translation*、file baseは返さない|GetLyrics(fileName)はmapまたはnull、foundキーなし|GetSongLyrics(songID)はSongLyrics、lyricsFileBaseあり|`server/app_remote_lyrics_playlists.go:31`; `server/app_lyrics.go:8`; `internal/lyrics/lyrics.go:28`; `server/song_lyrics.go:45`|
|Queue|available/index/shuffled/loopMode/items（pathなし）|active/index/shuffled/loopMode/items（pathあり）|Wailsと同じGetState/event|`server/app_remote_queue.go:24`; `server/app_queue.go:141,160`|
|Playback state|position/duration/playing/paused+metadata/relay/sidecar/queue/localMuted|AudioGetStatusは4field|C snapshotは6field（live,generation追加）、metadataはqueue別取得|`server/app_remote.go:458`; `server/app_audio.go:342`; `cmd/uxcore/uxcore.h:7`|
|Loudness|songID→number又は{loudness,truePeak}の保存値|GetAllLoudnessDataはpathキー、GetLoudnessValueは保存値/null等|同Wails、Swift側parseあり|`server/app_remote.go:447`; `server/app_normalize.go:306,322,503`; `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:318`|
|YouTube info|videoId,title,author,duration,thumbnail|YouTubeVideoInfoはid,title,author,duration,thumbnail,description,hubUrl,formats,captionTracks|GetYouTubeInfoは同Wails|`server/app_remote_youtube.go:77`; `internal/youtube/youtube.go:22`; `server/app_youtube.go:23`|
|Identity|desktop:deviceId/displayName/hostname/protocol/schema/capabilities/roles/negotiation/extensions|Sync client用syncIdentityResponseは余分にrole optional|tvOSはhostname/rolesだけ|`server/app_identity.go:12`; `server/app_sync.go:41`; `UX-Music-Mobile/UX-Music-TV/TVRemoteCommandHandler.swift:92`|
|Artwork|IDから画像bytes|artwork.full/thumbnail、data URL、safe-artwork URL|IDからローカルfile path|`server/app_remote.go:394`; `server/app_settings.go:55`; `asset_handler.go:18`; `server/native_ui_api.go:40`|
|再生完了報告|trackId/playedAt/durationPlayedSec → count/matchKey|IncrementPlayCount(song map)/SongFinished(song map)|Go queue内部もIncrementPlayCount。Swiftはqueue呼出し|`server/app_remote_play_event.go:18`; `server/app_playlist.go:83,163`; `server/app_queue.go:335`|

### 6.4 map parser の追加契約

|入口|実装で読む形|根拠|
|---|---|---|
|AddSongsToPlaylist|{playlistName:string,songs:[{path:string,duration:float64,artist:string,title:string}]}。songIdsではない|`server/app_playlist.go:353`。TS型はsongIds?と宣言 `src/renderer/types/domain.ts:70`|
|AddAlbumToPlaylist|{playlistName:string,songPaths:[]string} → {success:bool,addedCount:int}|`server/app_playlist.go:374,401`|
|UpdatePlaylistSongOrder|{playlistName:string,paths:[]string}|`server/app_playlist.go:405`|
|CDApplyMetadata/CDApplyVocaDBMetadata|{tracks:[]cdrip.Track,releaseId:string}|`server/app_cdrip.go:25,40`|
|MTPUploadFilesWithStructure|{storageId:number,transferList:[{source:string,destination:string}]} → {successCount,errorCount:int,errors:[]string}（errors最大20件）|`server/app_mtp.go:132,146,208`|
|MTPGetUntransferredSongs|{untransferredSongs:[]song map（_reason/_normalizedName追加）,deviceFilesList:[{name,normalizedName,path:string,size:int64}]}|`server/app_mtp.go:288,317,348,355`|
|NormalizeStartJob.options|{mode?,path?,output?:{mode?,path?},backup?:bool,basePath?:string}。output優先|`server/app_normalize.go:36`|
|NormalizeStartJob.files[]|mapからpath（又はfilePath）/id/gain/backup/basePathをcoerceしNormalizeJob生成|`server/normalize_wire.go:108`|
|AddYouTubeLink|文字列URL又はmap。url/videoUrl/sourceUrl、captionMode/mode、captionLanguageCode/captionLanguage/languageCode/language、captionVssId/captionVssID/vssId/vssID、caption:{mode,languageCode/language,vssId/vssID}、registrationMode=embed|`server/app_youtube.go:49,109`|

これらmap APIの不正型は安全なdecode errorに統一されず、unchecked type assertionもある。nativeはdispatcher recoverによりpanic envelopeになる（`server/app_playlist.go:340,355`; `internal/nativebridge/dispatcher.go:55`）。

## 7. Error / auth / ID / pagination / version

### 7.1 実在するerror model 全系統

|面・入口|エラー表現|発生・decode箇所|
|---|---|---|
|LAN共通|HTTP status + {error:{code,message}}。status対応code:400 bad_request /401 unauthorized /403 forbidden /404 not_found /405 method_not_allowed /507 insufficient_storage /500 internal_error、他はerror|`server/app_apierror.go:37,74`|
|LAN独自code|gui_required（command play-song 409）、no_local_audio（file 404）、queue_unavailable/queue_changed（command 409）|`server/app_remote.go:325,617`; `server/app_remote_queue.go:54,73`|
|LAN未統一の平文|http.Error / http.NotFound。Sync snapshot/assets/import、relay headless、local不許可、file/artwork不存在|`server/app_sync_assets.go:115,173,249`; `server/app_remote_relay.go:324`; `server/app_local.go:44`; `server/app_remote.go:331,419`|
|LAN command内部失敗|HTTP200 + {ok:false,error:string}。成功は{ok:true}|`server/app_remote.go:645`|
|LAN「失敗を空応答にする」経路|songs/playlists/situationはロード失敗でも200 []、lyricsは未知ID/歌詞なし200 {found:false}、loudness空は{}|`server/app_remote.go:247,436`; `server/app_remote_lyrics_playlists.go:25,53,104`|
|tvOS receiver|401/404 {error:string}、400 {ok:false,error:string}。LANのnested errorと異なる|`UX-Music-Mobile/UX-Music-TV/TVRemoteHTTPMessage.swift:61`; `UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:134`|
|Wails Go error|Promise rejectへ伝えるerror戻り値。domain code型なし。void APIもあり結果はevent|`src/renderer/wailsjs/go/server/App.d.ts:1`; `src/renderer/wailsjs/go/server/App.js:1`; `server/app_normalize.go:149`|
|Wails shim独自の結果|SaveLrcFileのcatchを{success:false,message:string}へ変換、成功は{success:true}|`src/renderer/js/core/env-setup.ts:235`|
|App domain結果内の失敗|AnalysisResult/NormalizeResult success/error、metadata failed配列、CD failed配列/cancelled/artworkWarning、Sync result failed/errors/paused、YouTube playlist skipped、MTP successCount/errorCount/errors|§6全型; `server/app_mtp.go:208`; `server/app_cdrip.go:172`; `server/app_youtube_playlist.go:18`|
|native dispatcher|apiVersion付きenvelope error code unknown_method/bad_arguments/method_error/panic/not_started。domain errorはmethod_errorのmessageへ|`internal/nativebridge/envelope.go:5`; `internal/nativebridge/dispatcher.go:54,86`; `cmd/uxcore/main.go:325`|
|native ABI起動/音声/FFT|起動int32=0/1/2、snapshot=0/1、FFT書込数又は0。JSON errorではない|`cmd/uxcore/uxcore.h:8`; `cmd/uxcore/main.go:417,452`|
|native dialog|{paths,cancelled,error:string}。cancelはnil,nil、invalid JSONはエラー文字列|`internal/nativebridge/dialogs.go:15,51,61`|
|Swift native decode|CoreError bad_version/malformed/start_failed、DecodingError、CancellationError。GoのmessageをlocalizedDescriptionにする|`UX-Music-Mac/Sources/Core/Models/CoreModels.swift:76,104`; `UX-Music-Mac/Sources/Bridge/UXCore.swift:51,65,95`|
|Swift LAN decode|RemoteAPIError.httpStatus又は.server(code,message)。queue2種はRemoteQueueErrorへmap。sendCommandはHTTP statusを検査せずok boolだけ返す|`UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:49,75,435,584`|
|Swift pairing|TVPairingError.invalidResponse/networkへ縮約（server error codeを保存しない）|`UX-Music-Mobile/UX-Music-TV/URLSessionTVPairingClient.swift:24,45,56`; `UX-Music-Mobile/UX-Music-TV/TVPairing.swift:1`|
|Go Sync client|HTTP非2xxをstatus文字列にするfmt.Errorf。error bodyをparseしない|`server/app_sync.go:283,316`; `server/app_sync_auto.go:418`; `server/app_sync_assets.go:488`|
|CLI|stderrのError文字列+exit1、成功時stdout JSON又は常駐ログ|`main.go:61`; `server/app_sync_cli.go:86`|

### 7.2 認証とpairingフロー

1. QR生成: BuildPairingURLが新規24byte random hex secretをmemoryへ保存し5分期限。uxmusic://pair?host=…&hosts=…&port=…&secret=…を返し、QR PNGへ変換（`server/app_remote.go:1024,1058`; `server/app_pairing.go:232`）。モバイルが到達hostを選びredeem、deviceIdとdisplayNameを送ってtoken取得（`UX-Music-Mobile/UX-Music-Mobile/App/AppModel.swift:545`; `UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:552`）。
2. code pairing: 公開startが呼出し元のdeviceIdを採用し、sessionId=randomHex(16)、secret32byteからcode生成、TTL2分。**codeをstart応答へ直接返す**。confirmはsessionId/codeを比較し成功時に削除、tokenを返す。別の承認UI待機はない（`server/app_pairing.go:92,105,126,147,189`; `internal/uxsync/pairing.go:11`）。Go StartSyncPairing/ConfirmSyncPairing、tvOS URLSessionTVPairingClientがconsumer（§1）。
3. QR redeem: decode→secret/deviceId必須→consume secret→ensureDeviceAuthToken(deviceId)→device name保存→{deviceId,token}。deviceIdは呼出し側IDであり、host IDではない（`server/app_pairing.go:195,220,224`）。secretはexpiredでも削除される（同:258）。
4. token: `settings.deviceAuthTokens` のmap[deviceID]string。既存token再利用、なければ32byte乱数の64hex。保存失敗はlogだけで値を返す（`server/app_apierror.go:183,194,237`）。Bearer値を全tokenとconstant-time比較、認証deviceIDをcontextへ挿入、last seenとX-Device-Name更新（同:102,159）。LAN全ルートに共通の権限でありscope/role別の許可判定は無い（同:102; §1全handler）。
5. media query token: file prefix / artwork prefixは?token=も受け付ける。**実装はGET限定検査をしない**。Bearerが空の場合だけqueryへfallback、無効な非空Bearerと有効queryの組合せはBearer優先（`server/app_apierror.go:129,135`）。relayとSync assetsにはquery tokenを認めない（同:129）。
6. local shutdown: token認証をbypassしheadless+POST+loopbackで判定。X-Forwarded-Forは参照せずRemoteAddr（`server/app_apierror.go:119`; `server/app_local.go:42,61`）。
7. tvOS control: TVControlTokenStoreの独立tokenをTXTで配布し、TVRemoteTargetが取得。host tokenとは別・端末別mapでもない（`UX-Music-Mobile/UX-Music-TV/TVControlTokenStore.swift:1`; `UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:42,50`; `UX-Music-Mobile/UX-Music-Mobile/Services/TVRemoteDiscoveryService.swift:26`）。
8. Wails/native呼出しはin-processでBearer不要。引数method公開をrole制限する処理はなく、nativeだけlifecycleを除外（`main.go:115`; `internal/nativebridge/dispatcher.go:27`; `server/app_native_adapter.go:8`）。公開token失効HTTP routeは登録集合にない。settingsを変更できるApp.SaveSettingsは存在（`server/app_settings.go:19`）。

CORSはOrigin=*、methods GET/POST/OPTIONS、headers Authorization/Content-Type/X-Device-Nameのみ。Syncの交渉用X-UX-Music-Sync-*はallow-headerに含まれない（`server/app_remote.go:1002`; `server/app_sync_protocol.go:13`）。

### 7.3 ID scheme

|ID/concept|生成・意味・照合|根拠|
|---|---|---|
|local song ID|scanner parse段階ではpath、App importでuuid.NewString、既存曲のid保持あり。GetUnifiedLibraryはid空かつpathありならUUIDを保存|`internal/scanner/scanner.go:122`; `server/app_scanner.go:186`; `server/app_playlist.go:47`|
|remote lookup|UUIDとpath両方を受け、先頭/補完も試す。Sync assetはID中の/\を拒否する|`server/app_remote.go:844`; `server/app_remote_lyrics_playlists.go:157`; `server/app_sync_assets.go:185`|
|Sync track reference|track idはid優先→trackId。import時新UUID、syncSourceDeviceId/syncSourceTrackIdを保持。native remote id空はsync:{device}:{track}|`server/app_sync_assets.go:1153,1444`; `server/native_ui_api.go:26`; `server/app_sync_unified.go:448`|
|Sync matchKey|NFKC+lowercase+space正規化のartist/album/titleと四捨五入duration秒をjoinしSHA1。全tag空ならbasename|`server/app_sync_auto.go:530`|
|device ID|desktopはdev_ + randomHex(16)、settings.syncDeviceId。pairingのclient deviceIdは外部から任意string。iOSはDeviceIdentity|`server/app_sync.go:627`; `server/app_pairing.go:99,206`; `UX-Music-Mobile/UX-Music-Mobile/Core/DeviceIdentity.swift:1`|
|artwork ID|保存artwork.full filenameの安全stemを優先、なければSHA256(albumartist/artist fallback + "---" + album)。a-z/A-Z/0-9/._-、先頭.禁止。custom_/dev_等も許可|`server/app_remote.go:880,907,934,954,976`|
|playlist ID|desktopはname（M3U8 filename）。LAN返却に独立idなし。Mobile/Watch内のplaylist model IDとは別|`internal/playlist/playlist.go:113,125`; `server/app_remote_lyrics_playlists.go:82`; `UX-Music-Mobile/UX-Music-Mobile/Models/Playlist.swift:1`|
|album key|albumartist/artistとalbumの結合キー。rendererとGo collectionがそれぞれ処理する|`server/library_collections.go:45`; `src/renderer/js/core/library-model.ts:127`; `server/app_library.go:87`|
|YouTube ID|11文字 [a-zA-Z0-9_-] の動画ID（embed page検証）。libraryのsong UUIDとは別。LAN resolveはvideoId、GetYouTubeInfoはid|`server/embed_host.go:23,119`; `server/app_youtube.go:218`; `server/app_remote_youtube.go:77`; `internal/youtube/youtube.go:22`|
|local PlayEvent ID|evt_{sanitisedDeviceID}_{sequence}。deviceSequenceは既存eventから次値|`server/app_sync_auto.go:382,388`|
|remote PlayEvent ID|evt_remote_ + SHA1(host deviceID + trackID + playedAt.UTC RFC3339)。caller deviceIDを含めない。秒精度文字列へ正規化|`server/app_remote_play_event.go:75,122`|
|TV target ID|host:port。stable deviceIdを用いない|`UX-Music-Mobile/UX-Music-Mobile/Services/TVRemoteDiscoveryService.swift:15`|
|C request/dialog ID|requestはSwift単調UInt64、dialogはGo atomic.Uint64。eventにはIDなし|`UX-Music-Mac/Sources/Bridge/UXCore.swift:40,92`; `internal/nativebridge/dialogs.go:13,43`; `cmd/uxcore/uxcore.h:4`|
|Watch storage ID|songIDをalphanumeric以外underscoreへ変換しstemへ、audioはstem.fileType、artworkはstem.jpg|`UX-Music-Mobile/UX-Music-Mobile/Core/WatchTransfer.swift:114`|

### 7.4 pagination / delta / concurrency markers

HTTP songs/playlists/situation/queue/snapshot/loudnessは全件取得。cursor/offset/limit queryの処理は無い（各handler §1）。in-process Pull/Pushのlimitは転送対象数制限で、HTTP snapshotのpaginationではない（`server/app_sync_assets.go:301,376`）。

Sync eventsはmerge(eventID、欠落時のfallback identity)とackでdelta送信・outbox刈り込み。acceptedは新規に受理されたunique数ではなく入力len、ack.maxDeviceSequenceもそのrequestのeventsで計算（`internal/uxsync/events.go:36,94`; `server/app_sync.go:526,574`）。snapshot.generatedAtは生成日時で、revision cursorではない（`server/app_sync_assets.go:154`）。queue-jumpはindex+任意songId一致を検査するがqueue revisionは返さない（`server/app_remote_queue.go:66`）。

C audio generationは再生timelineの変化検出に使う。LAN state、Wails AudioGetStatus、queue-state-changed、Sync snapshotには同じgenerationを付与しない（`pkg/audio/player.go:1503`; `server/app_audio.go:342`; `server/app_queue.go:160`; `server/app_sync_assets.go:46`）。

### 7.5 version markers

|marker|現在値 / 用途|根拠|
|---|---|---|
|URL|/v1|`server/app_pairing.go:85`; `server/app_remote.go:183`; `server/app_sync.go:88`|
|Sync protocolName/version/min|ux-music-sync / 1.0 / 1.0|`server/app_sync_protocol.go:9`|
|Sync schemaVersion|2026-06-09|`server/app_sync_protocol.go:12`|
|negotiation headers|X-UX-Music-Sync-Protocol-Version、X-UX-Music-Sync-Schema-Version、X-UX-Music-Sync-Capabilities。identityにrequested/selected/accepted/compatible/warnings|`server/app_sync_protocol.go:13,33`|
|compatibility判定|protocol majorのみ比較。schema差分でrejectしない。identityはcompatible=falseでも200返す、Go fetchSyncIdentityはmajor非互換をerrorへ|`server/app_sync_protocol.go:44,74`; `server/app_identity.go:31`; `server/app_sync.go:310`|
|capabilities|identity/discovery/pairing/events/snapshot/asset/artwork/import/storage/transfer/transcode/auto-syncの*.v1。GUI identityだけremote.relay.v1追加。mDNSはsyncCapabilitiesのみ|`server/app_sync_protocol.go:17`; `server/app_identity.go:49`; `server/app_sync.go:616`|
|native envelope|apiVersion:int=1、Swiftは一致必須|`internal/nativebridge/envelope.go:5`; `UX-Music-Mac/Sources/Core/Models/CoreModels.swift:108`|
|Wails DTO / event|独自apiVersionなし、生成コードの関数/型で契約|`src/renderer/wailsjs/go/server/App.d.ts:1`; `server/app_wails_adapter.go:68`|
|tvOS identity / event|identityにprotocol/schema/apiVersionなし。hostname,rolesのみ|`UX-Music-Mobile/UX-Music-TV/TVRemoteCommandHandler.swift:92`|

### 7.6 補助のプロセス間API

|境界|request/eventとresponse|実装とconsumer|
|---|---|---|
|Go embed HTML ↔ renderer postMessage|source=ux-embed、type=ready/state/error/time（timeはcurrentTime/duration/state）、source=ux-embed-cmd、cmd=play/pause/seek/unmute、seekはseconds。時刻reportをReportEmbedPlaybackStateへ送る|`server/embed_host.go:20`; `src/renderer/js/features/youtube-embed-player.ts:1`; `src/renderer/js/features/youtube-embed-bridge.ts:1`。下の全literal/bridge参照索引|
|native WKWebView ↔ Swift message handler|EmbedMessageParser / EmbedSessionMachine、Go embed-commandをJSへ。Goへの状態report/ended/error/tapはCoreClient経由|`UX-Music-Mac/Sources/Core/YouTube/EmbedMessageParser.swift:1`; `UX-Music-Mac/Sources/UI/Stores/YouTubeEmbedSession.swift:1`; §4.4|
|iOS loopback /embed|127.0.0.1自動port、query動画ID、HTML200、bad request/invalid id400、unknown path404、plain error。LAN tokenなし|`UX-Music-Mobile/UX-Music-Mobile/Services/YouTubeEmbedLoopbackServer.swift:1,123,134,148`|
|iPhone → WatchConnectivity audio|transferFile(audioURL, metadata:{id,title,artist,album,duration,fileType,artworkFileName?,trackNumber?,discNumber?})|`UX-Music-Mobile/UX-Music-Mobile/Core/WatchTransfer.swift:9,55`; `UX-Music-Mobile/UX-Music-Mobile/Services/WatchTransferBridge.swift:585`; `UX-Music-Mobile/UX-Music-Watch/WatchConnectivityReceiver.swift:104`|
|iPhone → Watch artwork|transferFile(image, metadata:{id,kind:"artwork"})|同WatchTransfer:76; 同WatchTransferBridge:593; 同receiver:81|
|iPhone → Watch playlists|JSON [WatchPlaylistMeta(id,name,songIds)]、file metadata:{id:"playlists",kind:"playlists"}|`UX-Music-Mobile/UX-Music-Mobile/Services/WatchTransferBridge.swift:303,622`; `UX-Music-Mobile/UX-Music-Watch/WatchConnectivityReceiver.swift:93`|
|CLI|--serve / --sync-serve / --sync-pair URL / --sync-auto-once / --sync-pull URL / --sync-pull-one URL / --sync-reset-test-data / --install-agent / --uninstall-agent。Go APIsを直接呼ぶ|`server/app_sync_cli.go:9`。Mac --serveはC run_headless（`UX-Music-Mac/Sources/Bridge/UXCore.swift:69`）|

外部サービスへのoutbound API（YouTube、MusicBrainz、VocaDBなど）はUX Music自身が提供するAPIの件数には含めない。CD/YouTube入口は§3に全列挙、外部client実装の例は `pkg/cdrip/metadata.go:97`、`pkg/cdrip/vocadb.go:85`、`internal/youtube/youtube.go:501`。

#### 補助HTTP・embed consumer の全literal参照索引

|literal / API|製品コードの全参照（コメント・型宣言・test除外）|
|---|---|
|`safe-artwork`|`src/renderer/js/features/player.ts:490`<br>`src/renderer/js/features/player.ts:491`<br>`src/renderer/js/features/player.ts:513`<br>`src/renderer/js/features/player.ts:514`<br>`src/renderer/js/features/player.ts:515`<br>`src/renderer/js/features/player.ts:516`<br>`src/renderer/js/ui/utils.ts:34`<br>`src/renderer/js/ui/utils.ts:35`<br>`src/renderer/js/ui/utils.ts:41`<br>`src/renderer/js/ui/utils.ts:42`<br>`src/renderer/vite.config.ts:21`|
|`safe-media`|`src/renderer/js/ui/media-url.ts:10`<br>`src/renderer/vite.config.ts:21`|
|`GetYouTubeEmbedURL`|`src/renderer/js/features/youtube-embed-player.ts:225`<br>`UX-Music-Mac/Sources/Core/CoreClient.swift:51`<br>`UX-Music-Mac/Sources/Core/CoreClient.swift:211`|
|`ux-embed`|`src/renderer/js/features/youtube-embed-bridge.ts:19`<br>`src/renderer/js/features/youtube-embed-bridge.ts:20`<br>`src/renderer/js/features/youtube-embed-bridge.ts:33`<br>`src/renderer/js/features/youtube-embed-bridge.ts:63`<br>`src/renderer/js/features/youtube-embed-bridge.ts:65`<br>`UX-Music-Mac/Sources/Core/YouTube/EmbedMessageParser.swift:7`<br>`UX-Music-Mac/Sources/Core/YouTube/EmbedMessageParser.swift:35`<br>`UX-Music-Mac/Sources/UI/Stores/YouTubeEmbedSession.swift:229`<br>`UX-Music-Mobile/UX-Music-Mobile/Services/YouTubeEmbedPlayer.swift:311`<br>`UX-Music-Mobile/UX-Music-Mobile/Services/YouTubePlaybackHost.swift:96`|
|`YouTubeEmbedLoopbackServer`|`UX-Music-Mobile/UX-Music-Mobile/Services/YouTubeEmbedLoopbackServer.swift:18`<br>`UX-Music-Mobile/UX-Music-Mobile/Services/YouTubeEmbedLoopbackServer.swift:23`<br>`UX-Music-Mobile/UX-Music-Mobile/Services/YouTubePlaybackHost.swift:191`<br>`UX-Music-Mobile/UX-Music-Mobile/Views/YouTubeEmbedPlayerView.swift:46`|

## 8. 件数・照合結果・観測された不整合

### 8.1 対象と件数

読取時のbranchはfeature/native-mac-bridge、HEADは0b23daf286489a107f41161e7f95e8dae35d6fba（`git branch --show-current`; `git rev-parse HEAD` の出力）。ソース・test・config・既存文書は変更せず、本ファイルだけを作成した。動作テスト／ネットワークprobeではなく、登録コード・利用側・fixtureの静的照合である。

|対象|件数|算出範囲・根拠|
|---|---:|---|
|LAN登録path|25|pairing/identity 4 + remote 15 + sync 5 + local 1（`server/app_pairing.go:85`; `server/app_remote.go:183`; `server/app_sync.go:88`; `server/app_local.go:38`）|
|LAN unique handler|24|/file と /file/ は同handler、他は別（同登録集合）|
|非test Go HandleFunc 全件|26|LAN25 + loopback /embed1（`server/embed_host.go:129`）。全て§1に記載|
|tvOS receiver route|3|GET identity / GET state / POST command（`UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:100`）|
|App exported method|155|serverの非testファイルの全func receiver App（§3.1全155行）|
|Wails生成binding|152|App exportedからStartup/Shutdown/BeforeCloseを除いた集合と一致（`src/renderer/wailsjs/go/server/App.d.ts:1`）|
|native dispatcher method|152|同じ集合、fixture core-catalogueとも一致（`cmd/uxcore/main.go:228`; `UX-Music-Mac/Tests/Fixtures/core-catalogue.json:1`）|
|native C ABI symbol|14|`cmd/uxcore/uxcore.h:9`以降のuxm_*関数宣言|
|Swiftで使うdispatcher名|92|CoreClientの91種 + DebugInputScriptのAudioDebugOutputRMS 1種（`UX-Music-Mac/Sources/Core/CoreClient.swift:6`; `UX-Music-Mac/Sources/App/DebugInputScript.swift:234`）|
|event emit名|44|共有42 + native tray2。Go emit/emitOrQueueIntentと定数emitの和集合。TSは既存4名のみ（§5全行）|
|Go emitが無いrenderer listener名|6|§5.1全行（各listener位置を記載）|
|名前付きDTO|82|§6.1: 共通53 + LAN/Sync22 + bridge/dialog/snapshot7。map投影／CLI専用型は別記|
|musicApi wrapper property|39|`src/renderer/js/core/bridge.ts:48`以降の2space indent property、§3.2全行|

### 8.2 acceptance 照合コマンドと実出力

ルートのgrep（登録の原本）:

```sh
rg -n 'mux\.HandleFunc\(' server/app_pairing.go server/app_remote.go server/app_sync.go server/app_local.go
rg -n 'mux\.HandleFunc\(' server/app_pairing.go server/app_remote.go server/app_sync.go server/app_local.go | wc -l
```

```text
server/app_pairing.go:86-89    4件
server/app_remote.go:184-198  15件
server/app_sync.go:89-93      5件
server/app_local.go:39       1件（localShutdownPath）
25
```

上の行番号範囲はgrep出力25行の要約。登録path自体と対応handlerは§1の各行に全て転記。localShutdownPathの値は `/v1/local/shutdown`（`server/app_local.go:15`）。同grepをserver/internal/cmdの非testへ広げると `/embed` が1件追加され26件となる:

```sh
rg -n '\b(?:mux\.)?HandleFunc\(' server internal cmd -g '*.go' -g '!**/*_test.go' | wc -l
```

```text
26
```

公開メソッドのgrep（テスト定義は除外）:

```sh
rg -n '^func \([^)]*\*?App\) [A-Z]' server -g '*.go' -g '!**/*_test.go' | wc -l
rg -n '^export function ' src/renderer/wailsjs/go/server/App.d.ts | wc -l
```

```text
155
152
```

表の行数だけでなく、集合差分も検査。登録表は§1.1〜1.7（§1.8の直前まで）に限定し、補助表と上位client索引の重複pathを数えない。以下はファイルを変更しない再現用コード:

```python
from pathlib import Path
import json
import re

text = Path('progress/api-redesign/inventory.md').read_text()
registered = []
for name in ['app_pairing.go', 'app_remote.go', 'app_sync.go', 'app_local.go']:
    for line in Path('server', name).read_text().splitlines():
        if 'mux.HandleFunc(' in line:
            match = re.search(r'"(/v1/[^"]+)"', line)
            registered.append(match[1] if match else '/v1/local/shutdown')
section_one = text.split('### 1.8 ')[0]
routes_in_document = re.findall(r'^\|[^|]+\|`(/v1/[^`]+)`\|', section_one, re.M)
print('LAN registered=', len(registered), 'document=', len(routes_in_document),
      'missing=', sorted(set(registered) - set(routes_in_document)),
      'extra=', sorted(set(routes_in_document) - set(registered)))
methods = []
for source in Path('server').glob('*.go'):
    if not source.name.endswith('_test.go'):
        methods += re.findall(r'^func \([^)]*\*?App\) ([A-Z]\w*)\(', source.read_text(), re.M)
section_three = text.split('### 3.1 ')[1].split('### 3.2 ')[0]
methods_in_document = re.findall(r'^\|`([A-Z]\w*)\(', section_three, re.M)
print('App source=', len(methods), 'document=', len(methods_in_document),
      'missing=', sorted(set(methods) - set(methods_in_document)),
      'extra=', sorted(set(methods_in_document) - set(methods)))
native = set(methods) - {'Startup', 'Shutdown', 'BeforeClose'}
declarations = re.findall(r'^export function (\w+)\(',
    Path('src/renderer/wailsjs/go/server/App.d.ts').read_text(), re.M)
fixture = json.loads(Path('UX-Music-Mac/Tests/Fixtures/core-catalogue.json').read_text())['result']
fixture_names = {entry['name'] for entry in fixture}
print('Wails source-non-lifecycle=', len(native), 'd.ts=', len(declarations),
      'symmetric difference=', sorted(native ^ set(declarations)))
print('native source=', len(native), 'fixture=', len(fixture_names),
      'symmetric difference=', sorted(native ^ fixture_names))
```

実出力:

```text
LAN registered= 25 document= 25 missing= [] extra= []
App source= 155 document= 155 missing= [] extra= []
Wails source-non-lifecycle= 152 d.ts= 152 symmetric difference= []
native source= 152 fixture= 152 symmetric difference= []
```

全file:line参照のpath存在・行番号範囲、全Markdown表の列数も機械検査した（コード宣言等の引用先が実在することの確認であり、全主張の意味的正しさは各実装の読取りに基づく）。

追加照合の実出力（§5のemit名全行、§6.1の型名全行）:

```text
EVENTS source= 44 TS emit names= 4 additional TS names= []
EVENTS document= 44 missing= []
DTO rows= 82
CITATION_ERRORS []
TABLE_WIDTH_ERRORS []
```

### 8.3 主要な不整合・経路差 15件

番号は報告用であり優先順位の設計提案ではない。

|#|観測事実|実装根拠|
|---|---|---|
|1|LAN SSoTは全errorをnested JSONとするが、Sync snapshot/assets/importと一部404は平文|`progress/lan-api-v1.md:19`; `server/app_sync_assets.go:115,173,249`; `server/app_remote.go:331`|
|2|commandの実行失敗はHTTP200+ok:false。他のhandlerは4xx/5xxでerror object|`server/app_remote.go:645`; `server/app_apierror.go:49`|
|3|SwiftのsendCommandはHTTP statusを捨てok bool化、sendQueueCommand/sendPlaySongCommandはstatusだけ検査し200のok:falseを検査しない|`UX-Music-Mobile/UX-Music-Mobile/Services/RemoteAPIClient.swift:425,435,464`|
|4|headlessのplay-songは409 gui_required、relayは404平文、pause/resume/stop/seekはnil playerならnil errorで200成功|`server/app_remote.go:616`; `server/app_remote_relay.go:323`; `server/app_audio.go:109,125,141,208`|
|5|songs/state/loudness/identity/discoverはmethod guardなし、lyrics/queue/YouTube/Syncはmethod guardあり。共通CORS表記はGET/POSTだけ|`server/app_remote.go:247,436,458,1002`; `server/app_identity.go:25`; `server/app_sync.go:96`; `server/app_remote_queue.go:25`|
|6|公開pairing/startがcodeを応答し、同じcallerがconfirmできる。QR redeemだけはout-of-band secretを消費|`server/app_pairing.go:126,134,195`; `UX-Music-Mobile/UX-Music-TV/TVAppModel.swift:132,140`|
|7|Songが保存map／LAN変換map／native catalog合成／scanner struct／別々のSwift/TS型で異なる。LANには未downloadのpeer catalogが無く、nativeにはある|`server/app_remote.go:256`; `server/native_ui_api.go:11`; `server/app_sync_unified.go:446`; `src/renderer/types/domain.ts:5`; `UX-Music-Mac/Sources/Core/Models/CoreModels.swift:3`|
|8|song IDにはUUID・path・sync合成IDがあり、remoteはpathを受ける一方Sync assetはslashを拒否|`server/app_scanner.go:187`; `server/app_remote.go:844`; `server/native_ui_api.go:27`; `server/app_sync_assets.go:185`|
|9|Playlist取得はsongIdsとsongs/artworksで分岐。TS AddSongsToPlaylistPayloadはsongIdsを宣言するがGoはsongs配列をunchecked assertする|`server/app_remote_lyrics_playlists.go:82`; `server/app_playlist.go:256,285,353`; `src/renderer/types/domain.ts:70`|
|10|SituationPlaylistはLANの順序配列に対してWails/nativeはbucket keyのmap。LANはdescription/artworks/song本体を落とす|`server/app_remote_lyrics_playlists.go:111`; `server/app_playlist.go:292`|
|11|LyricsはLAN/nativeがsongID、WailsはfileName。found/lyricsFileBaseの返却有無も異なる|`server/app_remote_lyrics_playlists.go:15,31`; `server/app_lyrics.go:8`; `server/song_lyrics.go:45,55`|
|12|QueueはLAN available、in-process active。LAN itemはpath/syncSource*を返さず、index検査にはrevisionが無い|`server/app_remote_queue.go:10,24,66`; `server/app_queue.go:141,160`|
|13|再生snapshotのgeneration/liveはC ABIにだけあり、LAN state/Wails AudioGetStatusにはない|`cmd/uxcore/uxcore.h:7`; `server/app_audio.go:342`; `server/app_remote.go:458`|
|14|native modeでもplay-songはremote-play-songへemitするが、Mac Sourcesにこの名前のhandlerを発見しない。OS play/pause/toggle/stopもos-media-commandへemitし、Mac側に名前固有のhandlerがない（静的検索結果）|`server/app_remote.go:639`; `server/app_media.go:70,80`; `UX-Music-Mac/Sources/UI/Stores/AppModel.swift:256`; `UX-Music-Mac/Sources/UI/Stores/YouTubeEmbedSession.swift:47`。検索: `rg -n 'remote-play-song\|os-media-command' UX-Music-Mac/Sources` は0件|
|15|artwork IDのGo検証はcustom_/dev_等の安全stemを許可するが、rendererのNow Playing導出は64文字lowercase hexしか認めない|`server/app_remote.go:907,934`; `src/renderer/js/features/now-playing-metadata.ts:8,13,25`|

### 8.4 その他の観測事項

|事実|根拠|
|---|---|
|tvOS identityはhostname/rolesだけで、desktopのdeviceId/protocol/schema/capabilitiesが無い。authも独立control token+TXT配布|`UX-Music-Mobile/UX-Music-TV/TVRemoteCommandHandler.swift:92`; `UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:42`|
|GoのmDNSはheadlessでもPlaybackTargetをadvertiseする一方、identityにheadless roleを追加する。relay capabilityもidentity限定|`server/app_sync.go:616`; `server/app_identity.go:39,49`|
|非空の無効Bearerがあると有効query tokenにfallbackしない。media query許可もmethod制限なし|`server/app_apierror.go:129,135`|
|ensureDeviceAuthTokenは保存失敗後もtokenを返す|`server/app_apierror.go:194`|
|Sync eventsのpayload.deviceId/各event.deviceIdとauth context deviceIdの一致をhandlerは照合しない|`server/app_sync.go:506,563`; `server/app_apierror.go:115`|
|nativeはSwiftの91メソッドcatalogueを許可リストには用いず、App非lifecycle全152件を公開。DebugInputScriptはcatalogue外のAudioDebugOutputRMSも呼ぶ|`cmd/uxcore/main.go:228`; `UX-Music-Mac/Sources/Core/CoreClient.swift:6`; `UX-Music-Mac/Sources/App/DebugInputScript.swift:234`|
|C APIのAudioGetFrequencyData JSONは[]uint8のbase64、生成Wails宣言はArray<number>。Swiftにはbuffer copyの別ABIもある|`server/app_audio.go:333`; `internal/nativebridge/envelope.go:24`; `src/renderer/wailsjs/go/server/App.d.ts:23`; `cmd/uxcore/main.go:452`|
|SaveSettingsはobjectならshallow merge、object以外はstore全体を書換える|`server/app_settings.go:19,35`|
|GetUnifiedLibraryはread風APIだがid空の曲へUUIDを保存する|`server/app_playlist.go:47,57`|
|LAN artworkの範囲判定は文字列prefix、native GetArtworkFilePathはEvalSymlinks+Relで確認|`server/app_remote.go:423`; `server/native_ui_api.go:48,69,76`|
|YouTubeは公式embedのほかstream/download処理、ResolveYouTubeStreamURL/GetYouTubeEmbedLoudnessも現存する。将来方針とは別に実装を一覧へ含めた|`server/app_youtube.go:107,118,241,290,313`; `internal/youtube/youtube.go:554,736`|
|hasLocalAudioはfile存在ではなくtypeだけの判定|`server/app_remote.go:304`|
|同じfile APIでもstream=aacはRange不可／bitrate指定不可、通常transcodeはRange可・128/192/256/320、originalは原本|`server/app_remote.go:352,357,371`; `server/app_remote_stream.go:38`|
|過去調査docの134件と現在155件は時点差、同docのlock前提に対して現在Snapshotはatomicのみ|`progress/native-bridge-call-classes-and-dto.md:1,3,80`; `pkg/audio/player.go:1518`|
|同期headerはCORS allow-headerに未列挙、schemaVersionの交渉にrejectは無い|`server/app_remote.go:1006`; `server/app_sync_protocol.go:44`|
|HTTP /file と /file/ のID欠落結果が異なる。bare pathがそのままID候補になる|`server/app_remote.go:310,312,318`|

### 8.5 不明・検索で確定できなかったこと

|項目|確認できた範囲／検索|
|---|---|
|任意mapの閉じた完全schema|不明。Song/settings等はstoreから任意キーをcopy、interface{}を受理するため、コードだけから保存済み全キーの有限集合は確定できない。標準struct・追加キー・全copy箇所を§3/6に記載（`server/app_remote.go:272`; `server/app_settings.go:19`）|
|Go製tvOS receiver consumer|不明／該当実装を発見しない。`rg -n '8766\|_uxmusic-remote\|TVRemote\|/v1/remote' server internal cmd pkg -g '*.go' -g '!**/*test.go'`。実在するconsumerはiOS RemoteControlScreen（§2）|
|Swift DTO全面のcodegen|不明／自動生成器を発見しない。`rg -n 'codegen\|generate\|UX_WRITE_CATALOGUE\|core-catalogue' scripts cmd server UX-Music-Mac`。fixture出力とABI検査pipelineは確認（§4.5）|
|標準pprofの全route/method/status|repoにはimportによる登録しかなく、製品APIの25件とは別。正確な標準実装別の列挙は不明（`internal/diagnostics/pprof.go:12`）。診断入口そのものは§1.10へ記載|
|動的に組まれる未知のconsumer／repo外client|不明。対象Swift/TS/GoのURL literal、App method call、wrapper caller、event listenerを静的検索した。repo外・runtime動的反射の実際の使用数は確定しない|
|実機での再生成功・tap権限・実際のlatency・OS依存挙動|不明。handler分岐とデータ形状は実装読取り、UI・simulator・ネットワーク・xcodebuild・Go test/buildは本調査で実行していない。これを登録／メソッド照合の未達としては扱わない|

検索対象の製品コードはserver/internal/pkg/cmd、src（node_modules/dist/wailsjs生成呼出しはconsumer数から除外）、UX-Music-Mobile/内のiOS/watchOS/tvOS、UX-Music-Mac/Sources。テスト／fixtureは契約検証の根拠として参照し、製品consumer数には入れない（§8.2の照合コード、§1/3/4/5の抽出条件）。

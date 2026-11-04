# P4-00 現状調査（2026-11-04、feature/native-mac-bridge 830b64d3）

4 本の読み取り調査（Mac・iOS/Watch/TV・Wails・desktop peer/CLI）の要約。行番号は調査時点のもので、作業単位の着手時に確かめ直す。

## 共通

- 新しい契約（143 operation）を呼ぶクライアントは一つもない。`api/generated/swift` も `api/generated/ts` も、どのプロジェクトからも参照されていない。
- 製品で配信しているのは旧経路だけ。
  - LAN：旧 mux の 25 route（`server/app_remote.go:173-181`。pairing 4・remote 15・sync 5・local 1）。新しい `APIRuntime.LANHandler()`（`server/apiruntime.go:261`）と `ServeLocalIPC()`（:262）には、テスト以外の呼出し元がない。
  - Wails：`main.go:115-117` で旧 `server.App` だけを Bind している。`internal/wailsapi` の facade（`APIRuntime.Wails()`）は未接続。
  - native：Mac は旧ヘッダ `cmd/uxcore/uxcore.h` と名前 dispatch の `uxm_call`（`internal/nativebridge/dispatcher.go:37`、reflection）を使う。新 ABI の `uxm_invoke`（`cmd/uxcore/abi_v2.go:160`）は `-tags uxm_abi_v2` のときだけ入り、`scripts/build-uxcore.sh` はこの tag を付けない。
- `HostPlayer` は製品で nil（README §2.2a）。Go の playback core が出す directive を実際の音声に変える executor がない。

## クライアントごとの規模と旧呼出し

| クライアント | 規模（Swift/TS、テスト除く） | 旧呼出し |
|---|---|---|
| Mac（`UX-Music-Mac/Sources`） | 138 file・20,550 行 | `CoreClient.swift` の 91 wrapper（97 method 名）、外部の呼出し約 116 行。旧 event 約 28 種、200 ms ごとの `uxm_audio_snapshot` |
| iOS（`UX-Music-Mobile/UX-Music-Mobile`） | 95 file・20,672 行 | `Services/RemoteAPIClient.swift` から `/v1/remote/*` 15 種、`/v1/identity`、`/v1/pairing/redeem` |
| TV（`UX-Music-Mobile/UX-Music-TV`） | 60 file・11,047 行（共有分を含む） | `RemoteAPIClient` を共有。`URLSessionTVPairingClient` が旧 `/v1/pairing/start`・`confirm`。TV 自身も旧形式の control server（`TVRemoteControlServer.swift`：`/v1/identity`・`/v1/remote/state`・`/v1/remote/command`）を持つ |
| Watch（`UX-Music-Mobile/UX-Music-Watch`） | 26 file・4,815 行 | HTTP なし。iPhone から WatchConnectivity で受け取る |
| Wails（`src/renderer`） | 89 file・20,433 行（vanilla TS、Vite） | 旧 App の 119 method（参照約 277 行）＋ `env-setup.ts` の shim 73 箇所。旧 event 約 30 種 |
| desktop peer | — | `server/app_sync*.go` の旧 peer client（mDNS・pairing・`/v1/sync/library/*`）。`startSyncAutoLoop`（`server/app.go:195`、`server/app_serve.go:48`）で製品稼働中。新しい `syncrunner` も 15 分ごとに動くが、相手側に新 route がないため届かない |
| CLI | — | `server/app_sync_cli.go`（`--sync-pair`・`--sync-auto-once`・`--sync-pull`・`--sync-pull-one`・`--serve`・別名 `--sync-serve`）。handoff は `server/app_handoff.go`（`/v1/identity`・`/v1/local/shutdown`）。approve/reject の CLI はない（README :64 が求める） |

## クライアントに残る再生判断（Phase 4 で消す対象）

| 場所 | 判断 | 内容 |
|---|---|---|
| Mac `Core/Presentation/TrackListPresentation.swift:6-30` | 並び順・選曲 | album・custom order・disc/track の並べ替えを再実装し、その結果を queue にしている |
| Mac `Core/Normalize/NormalizeLogic.swift:5-6,12,25-29,53-59`、`NormalizeModels.swift:224-228` | gain | `target - current`・clip 回避の gain を Swift で計算して送る。契約は targetMetric/targetValue/explicitGainDb |
| Mac `Core/Equaliser/EqualiserMaths.swift:93-107,140` | gain（EQ） | 旧 3 band を 10 band に畳む移行計算 |
| Mac `UI/Stores/PlayerStore.swift:69-84`、`Core/Presentation/PlaybackPresentation.swift:40-50` | repeat・shuffle・選曲 | repeat の循環、shuffle の反転、停止中の index 選択 |
| Mac `UI/Stores/YouTubeEmbedSession.swift:64`、`Core/YouTube/EmbedSessionMachine.swift:96-99` | embed の方針 | tap の開始と ended の報告時期 |
| iOS `Services/MusicPlayerService.swift:8-12,1731-1738` | gain | LUFS から dB の線形 gain |
| iOS `MusicPlayerService.swift:47,57-72,129,140,840,892,907,1625`、`Core/WatchPlaybackLogic.swift`、`Core/PlaybackQueueEditing.swift:8`、`Core/PlaybackCollectionShuffleLogic.swift:4` | next・previous・repeat・shuffle・queue 編集 | index 計算、`Array.shuffled()`、末尾での自動進行 |
| iOS `App/AppModel.swift:618,692`、`Core/DownloadAudioQuality.swift:174`、`Models/Song.swift:105-109`、`Views/RemoteLibraryScreen.swift:542-548`、`Services/WatchTransferBridge.swift:247,436-453`、`Core/SituationPlaylistResolver.swift:18` | download-first・offline queue・選曲 | 端末側で download 計画と offline queue を組む |
| Watch `WatchAudioPlayerService.swift:220,252,258,269,276-282`、`WatchPlaylistModel.swift:46` | shuffle・next・previous・repeat・選曲 | 端末内で queue を組んで進める |
| TV `TVPlaybackController.swift:134,264,280` | next・gain | queue の進行と LUFS gain |
| TV `TVPrefetchPlanner.swift:11`、`TVPlaybackCache.swift:19`、`TVSongStreamPlaybackReducer.swift:64`、`TVPlaylistQueueBuilder.swift:16` | prefetch・cache 排除・stream 判定・選曲 | 現在＋次 2 曲の prefetch、LRU、cache 命中で stream するか |
| Wails `js/core/collection-shuffle.ts:33-42`、`playback-manager.ts:446-552,614-623,668-671`、`queue-bridge.ts:68-72` | shuffle・repeat・queue 置換・download 待ち・prefetch | 実効 shuffle、loop 循環、remote 曲の download 判定、次 3 曲の prefetch |
| Wails `js/core/playback-gain.ts:39-86`、`player.ts:571-583,760-800`、`youtube-embed-e2e.ts:91` | gain | embed の normalisation gain、local の基準 gain、固定 -18 |
| Wails `playback-manager.ts:336-345,563-604,636-644` | next・shuffle（Wails では無効の fallback） | index 計算・Fisher-Yates。Wails でない経路ごと消す |

next と previous は、Mac・Wails・iOS の remote 画面では Go に任せてある（判断なし）。

## 安全上の問題（移行で同時に直す）

- iOS/TV の pairing token を UserDefaults（`server_config`）に平文で保存している。Keychain は使っていない。
- TV の control token を mDNS の TXT record で広告している（`TVRemoteControlServer.swift:53`）。LAN 上の誰でも読める。

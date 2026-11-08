# Phase 4 全クライアント移行 — 作業単位（2026-11-04）

SSoT は [README.md](README.md)。完了条件（README §3）は「選曲・next・gain・prefetch の判断が Swift/TS に残っていない」。現状は [p4-00/survey.md](p4-00/survey.md)。

## 現状の要点

- 新しい契約を使うクライアントはまだ一つもない。新しい LAN router・local IPC・Wails facade・C ABI v2 も、製品では配信されていない。
- そのため Phase 4 は「新経路を製品で配信する」ことから始める。旧経路は Phase 5 で消すまで並べて残す。
- 再生の判断は、Mac・iOS・Watch・TV・Wails のすべてに残っている（survey の表）。

## 設計判断

- **新旧の並走**：LAN では、契約にある path は新 router が受け、それ以外（`/v1/remote/*`・`/v1/sync/library/*`・`/v1/pairing/start|confirm`）だけを旧 mux に回す。`/v1/identity` と `/v1/pairing/redeem` は新しい形の応答に変わる。旧形式に頼るクライアントは、その単位の中で移す。後方互換は取らない（README §1）。
- **native**：`libuxcore` を ABI v2 込みで作る。移行中は旧 `uxm_call` と新 `uxm_invoke` を同じ library から出し、Phase 5 で旧を消す。
- **Wails**：旧 `server.App` と並べて `wailsapi` facade を Bind し、renderer は generated TS（`api/generated/ts`）経由で呼ぶ。
- **クライアントは executor だけ**：再生する端末は `claimPlaybackTarget` で target になる。`listPlaybackDirectives` の指示を実行し、report を返す。queue の進行・shuffle・repeat・gain は directive に含まれる値を使う。prefetch は `planPrefetch` の結果に従う。download-first の端末（iPhone・Watch）は offline plan（`createOfflinePlaybackPlan` 以下）で動く。並び順は Go が返す順のまま使う。
- **ホストの音声**：Go 側の音声 engine を `HostPlayer` として playback core につなぐ。旧 renderer の `SetOnFinished` に当たる終了通知は report にする（README §2.2a）。
- **TV の control server は廃止する**：TV は target として directive を受け取るので、旧形式の `/v1/remote/state`・`command` を TV 自身が配信する必要はなくなる。token を TXT record で広告している問題も一緒に消える。
- **token の保存**：iOS/TV の device token は Keychain に移す。
- **生成物**：Swift は `api/generated/swift` を local SwiftPM package として参照し、手書きの JSON 解析をやめる。生成物の変更は契約担当だけ（README §3）。
- **契約の追補は原則しない**：調査では契約の穴は見つからなかった（artwork は `resolveMedia` の `ArtworkRef`、TV・Watch は target と offline plan で表せる）。移行中に穴が見つかったら、その単位は止めて契約追補の単位にまとめる。

## 判断の台帳と受入

- P4-A0 で、survey の「クライアントに残る再生判断」を `p4-00/decisions.tsv` にする。一行が一つの判断で、場所（file と symbol）・種類・解消方法（削除／どの operation に任せるか）を持つ。
- `internal/contracttest` に台帳の検査を足す。各行の symbol が source から消えていること、または「Go に任せる」印付きの呼出しに置き換わっていることを確かめる。`UXM_DECISIONS_STRICT=1` で未解消を失敗にする（Phase 3 の ledger と同じ形）。
- symbol が残っていても、対象ファイル内にコメント `P4-DELEGATED(<台帳の正確な id>)` があれば解消済みとし、status との不一致検査は維持する。
- 生成物の fixture を Swift（`api/generated/swift` の FixtureTests）と TS（vitest）の両方で decode する。

## ラウンド

| ラウンド | 単位 | 担当 | 前提 |
|---|---|---|---|
| A | P4-A0 判断の台帳と検査（`p4-00/decisions.tsv`、contracttest の検査） | Codex | なし |
| A | P4-A1 新経路の製品配信：LAN の振り分け、local IPC の起動（GUI と `--serve`）、Wails への facade の Bind、`libuxcore` の ABI v2 化（`server/app*.go`・`main.go`・`cmd/uxcore`・`scripts/build-uxcore.sh`） | Codex | なし |
| A | P4-A2 ホスト音声の executor（`HostPlayer` の実装と `server/apiruntime*.go` への接続） | Codex | なし |
| A | P4-A3 Swift package の参照：`UX-Music-Mac/project.yml` と `UX-Music-Mobile.xcodeproj`（iOS・TV・Watch）に `api/generated/swift` を加え、FixtureTests をビルドする | Haiku | なし |
| B | P4-B1 Mac：bridge を `uxm_invoke` と event stream に替え、`CoreClient` を generated client に置き換える。store と UI の判断を消す | Sonnet | A1・A3 |
| B | P4-B2 iOS/TV 共有部：`RemoteAPIClient` を generated client に替える。pairing を `startPairingSession`・`confirmPairingSession`・`redeemPairingInvitation` に移し、token を Keychain へ移す | Sonnet | A1・A3 |
| B | P4-B3 Wails：facade と generated TS に移し、shim と判断を消す | Sonnet | A1 |
| B | P4-B4 desktop peer と CLI：旧 `startSyncAutoLoop` を外して syncrunner に任せる。CLI を新しい service に載せ替え、approve/reject を足す | Codex | A1 |
| C | P4-C1 iOS の再生：`MusicPlayerService` を target の executor と offline plan にする（`Core/` の判断ロジックを消す） | Sonnet | B2 |
| C | P4-C2 TV の再生：target の executor・`planPrefetch`。control server を消す | Sonnet | B2 |
| C | P4-C3 Watch：WatchConnectivity で offline plan を受け取り、それに従って再生する | Sonnet | B2（C1 と並行。`Core/` は C1 だけが編集する） |
| D | P4-D 受入：`UXM_DECISIONS_STRICT=1`、Swift/TS の fixture decode、全スキームのビルド、実機の確認項目 | 親（ビルド）・ユーザー（実機） | A〜C |

**A3 の結果（2026-11-04）**：Mac・iOS・TV は `api/generated/swift` を参照する（60368960・21060166・292939b8）。Watch はつないでいない。iOS アプリは Watch を埋め込んでおり、両方の target で swift-openapi-generator の build plugin が同じ出力先に書いて "Multiple commands produce" になるためである。Watch に生成型が要るなら、C3 の前に生成器が Swift のソースを直接書き出す方式（build plugin をやめる）に変える。

Codex の同時実行は 4 本まで。Xcode のビルドとシミュレータは親がホストで直列に回す（同時に一つ）。pbxproj を触るのは A3 と、その後の各単位の中で一つだけ。

## 移行中に見つかった契約の不足（契約追補 P4-K にまとめる）

| 見つけた単位 | 不足 | いまの扱い |
|---|---|---|
| B2 | 操作する側（iPhone の Remote・Sidecar 画面、TV の relay 表示）が、ホストの現在の曲・位置・sidecar を一度に読む操作がない | `GET /v1/remote/state` を `LEGACY(P4-B2)` として残す（`LegacyRemoteHTTP.swift`） |
| B2 | おすすめプレイリストの曲を読む操作がない（`listPlaylistRecommendations` は一覧だけ） | `GET /v1/remote/situation-playlists` を残す |
| B2 | media の profile が `original` だけで、TV の stream 再生に要る AAC の rendition がない（Phase 3 から送った transcoding と同じ件） | `GET /v1/remote/file?stream=aac` を残す（C2 で扱う） |

| B1a・B3a | `getPlaybackSession`・`getQueue` に現在の entry と音量がない。再読込のあとは次の `playback.transitioned` まで現在の曲が分からない | event 待ち |
| B3a | shuffle 中の `getQueue` が元の順で返り、再生順を表示できない | 元の順で表示 |
| B1a・B3a | `replaceQueue` に track id を直接渡しているため、アルバム・プレイリストごとの shuffle 既定値が効かない（CollectionRef で渡す形が要る） | 既定値なしで再生 |
| B1a・B3a | 再生位置・長さ・再生中かを読む手段：native は `uxm_read_clock`/`uxm_read_fft` を Go が更新しておらず sequence 0 のまま。Wails は旧 `AudioGetStatus` のポーリング | 旧 snapshot・旧 FFT に fallback |
| B1a | `uxm_v2_start_gui` が instance lock の衝突を `UXM_FAILED` にまとめ、`uxm_v2_instance_lock_holder` は常に null を返す | 旧 `uxm_instance_lock_holder` で判定 |
| B1a | v2 の `selectLocalFiles` の dialog が「取消」を返すだけの仮実装 | — |
| B3a | repeat を一つ先へ進める操作がなく、off → all → one の循環が renderer に残る（D071）。Mac は Menu で明示選択に変えた | Wails は B3b で Mac と同じ Menu にする |
| B4 | headless のホストで、保留中の pairing session を一覧・承認・拒否する操作がない | `--pairing-approve` は「契約不足」で失敗させる |
| 台帳 | 関数名を残したまま Go に任せる形にした判断を、検査が「解消」と数えられない | 消した symbol だけ resolved にしている |

K1（8fee0156）で、上の表のうち現在の entry・音量・位置アンカー・再生順・CollectionRef・推薦曲・headless の pairing 承認・委譲マーカーを埋めた。B1b・B3b がこれを使っている。B1b・B3b で新たに見つかった不足（詳細は [p4-b1/REPORT-b.md](p4-b1/REPORT-b.md)・[p4-b3/REPORT-b.md](p4-b3/REPORT-b.md)）：

| 見つけた単位 | 不足 | いまの扱い |
|---|---|---|
| B1b・B3b | `Equaliser` に preamp がない | Mac は `setPlaybackProcessing` に移したため preamp が送られない（後退）。Wails は旧 `AudioSetEqualizer` を残した |
| B1b・B3b | library の曲・アルバム・プレイリストに、クライアントが持つ鍵（ローカルパス・album key・playlist 名）と契約 id の対応がない | title 一致で Go の一覧から探し、なければ inline の trackIds |
| B1b | `normaliseAudio` が library の trackIds しか受けない。出力先 grant の発行手段がない。上書き時の profile の意味が決まっていない。音割れの事前判定がない（D003〜D007） | 旧 `NormalizeStartJob` のまま |
| B1b・B3b | `beginEmbedSession` の応答に `engineInstanceId`・`authorityEpoch` がない。WebView の URL を得る操作・音声 tap・unmute の操作がない（D013・D014） | Mac の embed は v2 経路で起動しない。Wails は tap 系を旧経路で残し、embed の directive 実行は旧 event のまま |
| B1b | `Settings` に置き場のない鍵（`visualizerMode`・`gridDensity`・`youtubePlaybackMode` ほか）、`Track` にパス・customOrder・同期情報がない | 旧経路のまま |
| B3b | `PlaybackSession` に現在の outputId がない。anchor に duration がない。他クライアントの pause/seek が event にならない | 保存済み設定・library の duration・5 tick ごとの再読込 |
| C1 | offline plan の transition と状態に entryId がない | K3 で解決（entryId 必須。iOS は状態 ID を解析しない） |
| C1 | 端末の album・playlist の鍵が契約 id でなく、CollectionRef を送れない（B1b・B3b と同じ件） | 端末の shuffle 設定を明示指定で送る |
| C1 | offline plan を端末で編集する操作がない | K3・T1 で解決。iPhone のキュー編集・前曲の 3 秒規則（`restart`）・ダウンロード品質（`aac_*`）を戻した（[p4-c1/REPORT-k3.md](p4-c1/REPORT-k3.md)） |

C1 の詳細は [p4-c1/REPORT.md](p4-c1/REPORT.md)。D019（`play`）は TV 用の旧経路として残っており、C2 で消す。D023〜D028 は Watch と TV がまだ使っているので、C2・C3 で消す。D042 は C1 では見送った。

`POST /v1/remote/command` は TV 自身の control server に向けたもので、C2 で control server ごと消す。iOS の全テストで落ちる 3 クラス（LocalizationCatalogCompleteness・ReleaseBundleIdentity・WatchBackgroundAudioInfoPlist）は B2 より前からの失敗で、main にもある。

## 担当の分け方

- ディレクトリごとに書き手は一人。Mac は `UX-Music-Mac/`、iOS/TV 共有部は `UX-Music-Mobile/UX-Music-Mobile/Services` ほか、TV は `UX-Music-TV/`、Watch は `UX-Music-Watch/`、Wails は `src/renderer/`。
- Go 側は A1 が `server/app*.go`・`main.go`・`cmd/uxcore`、A2 が `server/apiruntime*.go` と新しい executor の package。B4 は A1 の後に `server/app_sync*.go` を持つ。

## Phase 3 から引き継ぐもの

- [phase3-plan.md](phase3-plan.md) の「Phase 4 に送るもの」（push 前の transcoding、playlist entry の転送、upload の再作成、relay の registry・Receipt の保持上限）と、Round G の契約・基盤への依頼。クライアント移行で必要になった順に、Round B 以降で契約追補の単位にまとめる。
- 旧 App の `TestMetadataLibrarySaveFailureRestoresFiles` は、旧 App と一緒に Phase 5 で消す。

K2（e891f2de）で preamp・embed descriptor・outputId・anchor の duration・pause/seek の通知を埋め、Mac（2d1dd774〜56f63747）・Wails（b465d0d1〜8ca4c854）・iOS の fixture（bd7f0b28）が移った。そのあと見つかった不足（詳細は [p4-b1/REPORT-k2.md](p4-b1/REPORT-k2.md)・[p4-b3/REPORT-k2.md](p4-b3/REPORT-k2.md)）：

| 見つけた単位 | 不足 | いまの扱い |
|---|---|---|
| Mac・Wails | embed の音声 tap・unmute の操作がない。tap を始める時期の判断が Swift に残る（D013・D014） | 旧 tap を `LEGACY(P4-D013/D014)`・`LEGACY(P4-B3-embed-tap)` で残す。旧 tap は旧キューのセッション前提なので、契約経路の embed では音が出ない恐れがある |
| Wails | normalisation gain・live loudness・LAN 中継の操作がない | 旧経路のまま |
| Mac・Wails | 既定の出力先が変わったことを知らせる event がない | Wails は旧 `audio-default-device-changed` のまま |
| Mac | ホストが返す file grant の id を Swift が採番しており、Go の grant 表に登録されない | — |
| Mac | 旧 `equalizer` キーに保存済みの EQ を契約 Settings へ移す処理がない | 旧キーは読まない（既定値から始まる） |
| Mac・Wails | `playback.transitioned` の reason に列挙がない。stop の directive の ack の期限が契約から読めない | 再生中の遷移で同じ曲を再 begin する |
| iOS | `fetchQueue` の現在位置が旧 `/v1/remote/state` 由来 | 解決（`PlaybackSession.currentEntryId` から取る） |

K4（Go：7daff9d0〜740d8ade、Mac：3fe10afe〜f38296d7）で、上の表のうち次の 4 件を埋めた。詳細は [p4-k4/](p4-k4/) の各 REPORT と [p4-b1/REPORT-k4.md](p4-b1/REPORT-k4.md)。

- file grant：ホストは選ばれたパスだけを返し、Go が grant を発行・登録する（K4-1）。Mac の `FileGrantRegistry` は削除した。
- 旧 `equalizer` キーの EQ：初回の移行と、起動時に一度だけ動く移行で契約 Settings へ移す。3 バンドはクライアントと同じ重みで 10 バンドに畳む（K4-2）。
- `playback.transitioned` の reason：16 値の列挙にした（K4-3）。ack の期限は Go が強制していないので、`ackDeadlineMs` は足していない。
- 既定の出力先の変化：機器の一覧か既定の出力先が変わったときに `outputs.changed` を出す（K4-4）。Mac は旧 event を待たなくなった。

全体検証（740d8ade の clean worktree）は、既知の 2 件以外すべて通った。既知の 2 件は、旧 App の `TestMetadataLibrarySaveFailureRestoresFiles` と、負荷下の `TestQueueReplaceLarge`（単体では 1 秒弱で通る）。

K4 のあとに残る不足：

| 見つけた単位 | 不足 | いまの扱い |
|---|---|---|
| K4-4 | 契約の出力先は抽象的な `hostAudio` と receiver だけで、物理的なオーディオ機器を一覧・選択する操作がない | 旧経路のまま |
| K4-1 | Wails には dialog の presenter がなく、`selectLocalFiles` が使えない | 旧 dialog のまま（B3 で扱う） |
| Mac | event の購読が切れて再接続（`.resync`）しても、出力先の一覧を読み直さない | 次の `outputs.changed` まで古いまま |
| K4-4 | 観測の記録はメモリにしか持たないので、再起動のあとに `outputs.changed` が一度余分に出る | 害はないので受け入れる |
| Wails | 旧 `audio-default-device-changed` を待っている | Wails の移行で `outputs.changed` に移す |

K5（2026-11-08）で normalise（D003〜D007）を契約に移し、Mac と Wails の画面を契約経路に載せ替えた。設計は [p4-k5/DESIGN.md](p4-k5/DESIGN.md)、結果は [p4-k5/REPORT.md](p4-k5/REPORT.md)・[p4-b1/REPORT-k5.md](p4-b1/REPORT-k5.md)・[p4-b3/REPORT-k5.md](p4-b3/REPORT-k5.md)。

- ライブラリ外のファイルも扱う（ユーザーの決定）。`grantDroppedFiles` でドロップしたパスにも grant を出す。
- `normaliseAudio` は trackIds と grantIds を一緒に受ける。profile を省くと元の形式のまま書き出す。`preventClipping` を足した。
- `previewNormalisation` が項目ごとに gain・音割れ・不可逆の再エンコードを返し、画面はそれを表示するだけになった。測定値はファイル内容のハッシュで再利用する。
- Wails にも dialog の presenter を入れ、`selectLocalFiles` が使えるようになった（上の表の「Wails には dialog の presenter がない」は解決）。

K5 のあとに残るもの：

| 見つけた単位 | 不足 | いまの扱い |
|---|---|---|
| K5（Mac・Wails） | 解析ボタン・行の選択がなくなり、フォルダから来た行は grant ごとにしか外せない | 仕様として受け入れる。実機で使い勝手を見る |
| K5（Mac） | grant は絶対パスを返さないので、保存先はフォルダ名だけを表示する | 受け入れる |
| K5（Go） | `jobs.progress` に normalise 用の payload がなく、進捗は項目の event で数える | 受け入れる |
| K5（Go） | 旧 `server/app_normalize.go` が `loudness-analysis-result` などの旧 event を出し続けている | 旧 App と一緒に Phase 5 で消す |
| K5（Mac・Wails） | ライブラリへのドロップ取り込みはまだ旧 scan のまま（`grantDroppedFiles` ＋ `importLocalFiles` に移せる） | 次の単位で扱う |

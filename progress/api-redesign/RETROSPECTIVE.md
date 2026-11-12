# API 再編の振り返り

作成日: 2026-11-12。対象ブランチ: `feature/native-mac-bridge`。
出典は各節の括弧に示す。記録に無いことは「記録なし」と書く。

## 1. 一言で

UX Music の API を、LAN（別の端末からの接続）、Mac アプリ内の橋渡し（native bridge）、Windows 版（Wails）の三つの入口ごとに別々に作っていた状態から、**`api/openapi.yaml` という一つの契約**から作り直した。契約を唯一の正とし、Go がその処理を持つ形に変えた。再生の判断（次の曲・シャッフル・音量補正）も、Swift や TypeScript の画面側から Go へ移す計画である。

現在の位置は次のとおり。Phase 0〜3（契約の土台・再生の縦切り・全機能の契約化）は完了した。Phase 4（全クライアントの移行）は途中である。Mac・iPhone・Windows の画面と、同期・ペアリング・再生記録は移し終えた。TV・Watch の再生と受入が残る。Phase 5（旧経路の削除）は、同期・ペアリング・再生記録の旧経路だけ先に消した。Phase 6（内部改善）には着手していない。（README §2.2a・§3、phase4-plan.md）

## 2. 範囲

### 対象にしたもの

- **通信路**: LAN の HTTP（TLS 必須）、Mac アプリ内の橋渡し（C ABI の `uxm_invoke`）、Windows 版の Wails、アプリ内のローカル IPC（ソケット）、tvOS の受信役（旧 8766 番）。（README §1・§2.1、inventory.md）
- **クライアント**: Mac アプリ、iPhone、Apple Watch、Apple TV、Windows 版、同期の相手（desktop peer）、CLI。（README §3、phase4-plan.md）
- **機能の範囲**: 曲・アルバム・アーティスト・プレイリスト、再生セッションとキュー、オフライン再生計画、歌詞、メタデータ、設定、ジョブ（スキャン・音量補正・MTP・CD 取込）、ペアリング、同期、メディア配信。（p3-00/REPORT.md、README §3）

### 対象にしなかった・後回しにしたもの（README §2.3）

- `server/` パッケージの分割や全廃。契約を変えずに後からできる。
- 内部の保存方式の追加移行。
- メディアの事前変換（rendition の先行作成）、同期の高度な調整、再開可能なジョブの拡大。
- AVPlayer への独自の読込み（custom loader）。
- 複数部屋の同時再生（multiroom）。契約では約束していない。

### 決定で縮めたもの（README §1.1）

最初の契約案は網羅的すぎたため、次の四点を簡素化した。

- 署名をやめ、TLS の固定（pin）と端末トークンで信頼する。
- TV は受信専用にし、操作はホストを経由する。
- ペアリングは、ホストが作った招待を端末が入力した時点で完了する。
- キューの作成は、曲の ID 配列か「アルバム・プレイリストなどの参照」で渡す。

## 3. 前と後の比較

| 項目 | 前（旧） | 後（新） |
|---|---|---|
| API の定義 | LAN 25 ルート、tvOS 3、Wails の公開メソッド 155、C ABI 14、イベント 44、名前付き DTO 82 が、入口ごとに個別に存在（inventory.md） | `api/openapi.yaml` が唯一の編集元。操作は `operationId` で一意に呼ぶ（155 行、§9） |
| 生成 | 記録なし（手書きの対応表が中心） | Go は oapi-codegen、Swift は swift-openapi-generator、TypeScript は openapi-typescript で生成（README §2.2a） |
| 通信路 | 入口ごとに別の経路。Wails は App の全公開メソッドを bind（README §2.1、inventory.md §3） | 同じ操作を LAN・IPC・橋渡し・Wails が同じ登録表（registry）から呼ぶ。Wails の bind は 4 つだけにする、と決定（README §2.1） |
| TLS | 記録なし（旧の TLS の状態は確認できず。新たに「必須」と決定） | 自己署名証明書を使い、QR で渡した SPKI の指紋で固定（README §1・§2.2a） |
| ペアリング | 旧は IP と 6 桁のコードで承認する方式（p4-s1/DESIGN.md） | ホストが招待を作り、端末が完了する方式。一回限り・期限付き・試行回数の上限あり（contract-decisions.md C04、README §1.1） |
| 認証 | Bearer トークン（deviceAuthTokens）。TV は TXT レコードでトークンを広告していた（phase4-plan.md） | 365 日有効、期限 30 日前から自動更新、失効は即時。TV の広告は廃止（README §1、phase4-plan.md） |
| エラー | JSON の `error` 形式と平文の混在。HTTP 200 で `ok:false` を返す箇所もあった（inventory.md、README §2.2） | すべて `FailureResponse` で返す。コードの表は astra-proposal.md §7.1 |
| 成功応答 | 操作ごとに形が違う | 共通の `<操作名>Response` 形式（apiMajor・requestId・result・snapshotCursor・eventWatermark）（README §2.2a） |
| 再生の判断 | Mac・iPhone・Watch・TV・Windows の各クライアントが、次の曲やゲインを自分で決めていた（phase4-plan.md） | Go が決める。クライアントは指示（PlaybackDirective）を実行し、結果（EngineReport）を返す（README §2.2） |
| オフライン再生 | iPhone・Watch が独自の判断（WatchPlaybackLogic 等）を持つ（decisions.tsv） | Go が再生計画（OfflinePlaybackPlan）を作り、manifestHash と遷移表で確かめる（README §2.2） |
| 同期 | 旧の自動同期ループと旧 event（phase4-plan.md） | 持ち主（owner）だけが書き込み、連続した範囲で確認応答（ack）する（README §2.2、contract-decisions.md C05） |
| 再生記録 | 旧経路が再生回数を直接書き、旧の同期ですぐ相手へ送っていた（P4-P1 の調査） | 一回の再生は `PlayObservation` 一件だけ。最後まで聴いたときだけ数える。相手へは `runSync` だけで届け、二重計上を防ぐ。Windows も同じ形で記録する（p4-p1/DESIGN.md） |
| 保存 | 個別のファイル書き込み（`os.WriteFile`）（README §2.2a） | 一括のコミット（実体・変更記録・受理記録を同時に確定）。保存は SQLite を採用（p1-03/BENCHMARK.md） |
| 媒体 | 記録なし | 期限付きの `MediaLease`（5 分、更新可）。長期トークンを URL に載せない。固定した URLSession でダウンロードしてから再生（README §2.2・§2.2a） |
| 検証 | 記録なし | 契約の単体・結合テスト、実プロセス検証ハーネス、台帳の検査（§7） |

## 4. 時系列

日付は各フォルダの最初と最後のコミット日（`git log`）、または README の完了日による。

| 段階 | 期間 | 目的 | 主な成果 | 代表コミット |
|---|---|---|---|---|
| 0 契約の穴埋めと実験 | 〜2026-11-02 | 契約の不足を洗い出し、生成器・TLS・媒体経路・C ABI を小さく試す | 生成器を三言語で確定。SPKI 指紋の TLS、Set/Clear 方式の patch を採用（README §2.2a） | 記録なし（調査は api_redesign_research 側） |
| 1 共通の土台と保存 | 11-02〜11-03 | 契約・登録表・envelope・保存を作る | 143 操作、17 種類のイベント、23 種類のエラーコード、220 件の型付き fixture（p1-01-report.md）。SQLite 採用（p1-03） | 77f625c5（P1-01）、3d79e193（P1-03）、f6d5e462（P1-10 統合） |
| 2 再生の縦切り | 11-03 | 一覧→セッション→キュー→指示→報告→媒体→イベントを三入口で通す | 再生の権威を `internal/playback` に集約。媒体・オフライン計画を分離。二重 next・古い報告・ホスト再起動などを試験（README §2.2a） | 78cf777f〜94448efa（P2-01〜05） |
| 3 全機能の契約化 | 11-03〜11-04 | 旧機能をすべて契約に対応させる | 旧機能の台帳 369 行に対し、型付き fixture か明示的な削除で対応。台帳の欠落 0 件（README §2.2a、p3-00/REPORT.md） | 0f159479〜923c0377（P3-00〜P3-18、P3-c2・c3・rf 系） |
| 4 全クライアント移行 | 11-04〜11-12（進行中） | 各クライアントを契約に載せ替える | 下表 | — |
| 5 一括切替と削除 | 未着手 | 旧ルーター・旧メソッド・旧 DTO を削除する | — | — |
| 6 内部改善 | 未着手 | 公開契約を変えずに内部を整える | — | — |

### Phase 4 の内訳

| 作業単位 | 日付（最初〜最後） | 内容 | 状態 |
|---|---|---|---|
| P4-00 | 11-04〜11-08（c95b56ea〜ce072b19） | 再生判断の調査と台帳（71 行） | 台帳は 45 解消・26 未解消 |
| P4-A0・A1・A2・A4 | 11-04（f94dc38c、13d03251） | 台帳の検査、新経路の製品配信、ホスト音声、橋渡しの組込み | 報告あり |
| P4-A3・B2 | 11-04（5dc3973f ほか） | Swift 生成物の参照、iPhone・TV 共通部の移行 | B2 は報告あり。Watch は未接続（phase4-plan.md） |
| P4-B1（Mac） | 11-04〜11-08（62b69315〜b9dcad89、17 コミット） | Mac の橋渡しと画面を契約へ。K 系の補正を含む | 報告が複数あり。残る不足は phase4-plan.md |
| P4-B3（Windows） | 11-04〜11-08（7d5555be〜2bcd60ca、5 コミット） | Wails の画面を契約へ | 報告あり |
| P4-B4（同期相手と CLI） | 11-05（d4bbbf19） | 同期の自動ループの撤去、CLI の載せ替え | 報告あり |
| P4-C1（iPhone 再生） | 11-05（c62201d4〜82d663cd） | iPhone の再生を契約の executor に | 報告あり |
| P4-K1〜K3 | 11-05（c9aa2713、e891f2de、0a7556c8〜044ecfb3） | 契約の追補（現在の項目・音量・再生位置の基準・再生順・ペアリングの承認など） | 報告あり |
| P4-K4 | 11-05（549113fd〜740d8ade、15 コミット） | ファイルの許可（grant）、旧イコライザーの移行、再生の遷移理由、出力先の変化 | 報告あり |
| P4-K5 | 11-08（8eb5e8e9〜0d1996ee、12 コミット） | 音量補正を契約へ（preview・apply） | 報告あり |
| P4-K6・K9 | 11-08（2b9de7e5〜b054e8a5、21 コミット） | 旧ライブラリの起動時の一回変換、一覧カーソルの修正、ソケットの残骸の修正 | 報告あり |
| P4-T1（LAN の TLS） | 11-10〜11-11 | LAN を TLS だけにする。handoff を IPC へ。QR v2（pin 付き）。iOS・TV の pin 照合。コード方式のペアリング（T6・T7：確認の語句と Mac での承認） | 完了。実機でのペアリングは残る（p4-t1/DESIGN.md） |
| P4-V1・検証 | 11-10〜11-11（d03cf3cc、8bbdd4ab〜4ba820f0） | 実プロセス検証ハーネスの設計と実行 | 実行結果は §7 |
| P4-S1（Mac 同期） | 11-11 | Mac の同期画面を契約へ（pairing URI・`runSync`・保存の設定）。二台の検証（シナリオ 85） | 完了。実機は残る（p4-s1/DESIGN.md） |
| P4-W1（Windows 同期） | 11-12（3b23fd27〜e49bb9f3） | Windows の同期画面と携帯とのペアリング欄を契約へ（QR v2・コード方式）。旧 sync・旧 QR・旧ペアリングの Go を削除 | 完了。Windows 実機は残る（p4-w1/DESIGN.md） |
| P4-P1（再生記録） | 11-12（b30eb041〜57f18763） | 再生記録を契約の一本に。二台の再生回数のシナリオ 87。旧のすぐ送る経路・`/v1/remote/play-event` を削除 | 完了。本物の音声での曲の終わりは未確認（p4-p1/DESIGN.md） |
| 試用版「UX Music Next」 | 11-12 | 新 API 版を別アプリとして /Applications に入れ、実データの複製で使う | 使い始めた。曲一覧の並び順の退行を修正中（native-mac-next-trial-app.md） |
| P4-C2（TV）・C3（Watch）・D（受入） | 未着手 | TV・Watch の再生、受入 | 作業フォルダなし（§8） |

## 5. 主な設計判断

- **契約の唯一の編集元は `api/openapi.yaml`**。拡張は宣言的な印に限る（README §2.1）。
- **生成器は三言語で同じ OpenAPI 3.0.3 を使う**。生成型は入力を検証しないため、Go 側の入口に検証層を置く（README §2.2a）。
- **既存の UUID を残す**。全 ID を振り直さない（README §2.2）。
- **曲は一つの型（Track）に統一する**。在り処は `TrackAvailability` で返し、画面にパスの形から判断させない（README §2.2）。
- **再生の権威は Go に置く**。クライアントは指示を実行し、結果を返すだけにする（README §2.2、phase4-plan.md）。
- **旧経路と新経路を並べて残す**。後方互換は取らない。旧は Phase 5 まで残す（phase4-plan.md、README §1）。
- **新経路を先に製品へ配信してから、クライアントを一つずつ移す**（phase4-plan.md）。
- **TV は受信専用**。操作はホスト経由にする。TV の制御サーバーは廃止する（README §1.1、phase4-plan.md）。
- **保存は SQLite**。JSON の一括書込みは、10 万曲の計測で commit の p95 が 994 ms、追加メモリが 2,215 MiB となり棄却（p1-03/BENCHMARK.md）。
- **patch は Set/Clear 方式**。nullable 方式は Swift の生成型で null が消えるため採らない（README §2.2a）。
- **TLS は自己署名の ECDSA P-256、指紋は SPKI の SHA-256**。AVPlayer には直接渡せないと確認したため、固定した URLSession でダウンロードしてから再生する（README §2.2a）。
- **旧データは起動時に一回だけ変換する**（p4-k6/REPORT.md K6-1）。旧のローカル曲の型 `local` を `file` の元として扱うように規則を変えた。変えないと、実データの 990 曲のうち 717 曲が隔離されていた（同 REPORT）。
- **既定の権限は、ペアリングした端末に全部を許可する**。ただし `local`（設定・ファイル・MTP・終了）と `devices.manage` は渡さない（README §1）。
- **オフライン中の失効には限界がある**。手元にある曲や計画は、遠隔から即時に消せない。即時失効はホストと接続中の端末にだけ効く（contract-decisions.md §6）。

## 6. 途中で見つかった大きな不具合と教訓

- **Mac アプリ内で、契約の操作の半分以上が呼べなかった**（11-11）。Swift の手書きの経路表に、146 件のうち 83 件がなかった。ペアリング・端末・同期・MTP・CD・オフライン計画などが対象で、Mac の QR 表示も実際には動いていなかった。
  - 教訓: IPC 層の検査は Swift の経路表を通らない。アプリ内の経路は別の層で確かめる必要がある（p4-s1/DESIGN.md）。
- **一覧のカーソルが、無関係な書き込みで全部失効していた**（11-08）。全体の revision を見ていたため、再生や観測の書込みで必ず失効した。コレクションごとの revision に変えた（p4-k6/REPORT.md K9-1）。
- **GUI を SIGTERM で終了すると、ソケットの残骸が次回の起動を妨げた**。残骸が生きているかを確かめてから消すようにした（p4-k6/REPORT.md K9-2）。
- **target の往復で、古い epoch の報告がホストの実行器を永久に止めた**（p2-05/INTEGRATION.md）。古い指示と既に動いている新しい指示を区別するように直した。
- **承認待ちの pairing の検査が、旧前提の fixture で誤って失敗していた**（p4-b4/REPORT.md）。契約の承認の仕様は正しく、fixture の前提が古かった。
  - 教訓: 失敗の原因を、契約と fixture のどちらにあるか先に切り分ける。
- **Windows 版の QR が旧形式（pin なし）で、iPhone と TV からペアリングできなかった**。W1b で v2 の QR とコード方式に移して直した（p4-w1/DESIGN.md）。
- **Watch と iPhone のビルドが、同じ生成物の書き出しで衝突した**。Watch は Swift 生成物をまだつないでいない（phase4-plan.md、A3 の結果）。
- **画像の取得に失敗したパスを空文字で保存し、その後の読み直しが止まっていた**（p4-b1/REPORT-k6-m2.md）。
- **Windows で聴いた曲の再生回数が契約に入らず、相手に届かなかった**。P4-P1 で契約の形の記録に直した（p4-p1/DESIGN.md）。
- **二台の同期で見つかったもの**（p4-s1・p4-p1/DESIGN.md）：
  - `pairPeer` でつないだ相手が同期の相手として記録されていなかった。
  - 一回変換した album の revision `0` と、playlist の曲順が運ばれないことで、pull が `invalid_request` になっていた。
  - 再生記録の通し番号を変更の通し番号と取り違え、相手を含む取得が終わらなかった。
  - 失敗の書き込みが契約の形に合わず、同期の job が「実行中」のまま残っていた。
  - 教訓: 二台を実際に立てる検査でしか出ない不具合が多い。
- **検証のときの LAN が 127.0.0.1:8765 を取れてしまい、本番のアプリの port と重なった**。OS が選ぶ port にした（p4-s1/DESIGN.md）。
- **新しい版の曲一覧が曲名の順になり、アルバムがばらばらになった**（11-12、試用版で発見）。並べ替えを Mac から契約の `listTracks` に移したが、アルバム単位の並びを用意していなかった。
  - 教訓: 画面の並べ替えを中核に移すときは、旧の並び方を検査に入れる。
- **既存の iOS の全テストで、3 件（カタログの整合・バンドル ID・Watch の Info.plist）が失敗する**。API 再編より前からの失敗で、main にもある（p4-b2/REPORT.md、phase4-plan.md）。

## 7. 検証の仕組み

検証は三つの層と、台帳の検査からなる（p4-v1/DESIGN.md）。

1. **契約の単体・結合テスト**（`internal/contracttest`）。時計・認証・音声は偽物。テスト関数は 56 件（ソースの数え上げ）。
2. **実プロセス検証**（`tools/e2everify`）。製品のバイナリを起動し、IPC ソケット経由で契約を呼ぶ。OpenAPI の schema で応答を検証する。テストファイルは 5 つ・テスト関数は 12 件（ソースの数え上げ）。
   - 最新の実行（`verify/latest/REPORT.md`、2026-11-11 16:48、合成データ）: 合計 150 操作。**pass 113、fail 0、unavailable（capability_unavailable）24、uncalled 13**。シナリオの表で「合格」の行は 143 件、「不合格」の行は 0 件。
   - データの複製による実行（`verify/copy-latest/REPORT.md`、2026-11-11 02:49）: 合計 150。pass 37、fail 0、unavailable 4、uncalled 109。uncalled が多い理由は記録なし。
   - Mac アプリの GUI による実行（`verify/gui-latest/REPORT.md`、2026-11-11 16:54）: 146 操作がすべて available。シナリオの合格は 25 件・不合格 0 件。概要表は 0 のままで、集計の仕組みは記録なし。
   - 旧機能との突き合わせ（台帳 369 行）の結果は `verify/latest/REPORT.md` の「旧機能との突き合わせ」の節にある。
3. **Mac アプリの実起動による検証**（第 2 層の設計）。設計は p4-v1/DESIGN.md。実施した記録は本調査では見つけられず、記録なし。
4. **台帳の検査**。旧機能の台帳（`UXM_LEDGER_STRICT=1`）は PASS。クライアントの判断の台帳（`UXM_DECISIONS_STRICT=1`）は FAIL で、未解消の 26 行が出ている（`verify/latest/strict-decisions.txt`）。

## 8. 残っていること

### 作業として残るもの

- **Phase 4**: TV の再生（C2）、Watch の再生（C3）、受入（D）。C2・C3 の作業フォルダは無い（記録なし）。
- **未解消のクライアント判断 26 行**（`p4-00/decisions.tsv`）。例: Mac の埋め込み再生の判断（D013・D014）、iPhone の次の曲・前の曲・繰り返し・シャッフル（D019・D023〜D028）、iPhone の選曲と Watch の選曲（D039〜D043・D048）、TV の次の曲（D049）ほか。
- **Phase 5**: 旧の経路・メソッドの削除。コード内の `LEGACY(...)` の印が 77 か所、`P4-DELEGATED(...)` の印が 15 か所（件数はソースの数え上げ）。旧の同期・ペアリング・旧 QR・再生記録のすぐ送る経路（`/v1/sync/library/*`、`/v1/pairing/start`・`confirm`、`/v1/remote/play-event` など）は、P4-W1 と P4-P1 で先に消した。残る旧の経路は `/v1/remote/*` の残りなど（phase4-plan.md）。
- **旧 App の既知の失敗**: `TestMetadataLibrarySaveFailureRestoresFiles`（旧 App と一緒に Phase 5 で消す）と、負荷下の `TestQueueReplaceLarge`（phase4-plan.md）。
- **Windows の同期画面**: 契約への移行は終わった。画面の見た目、ペアリング、取得は Windows の実機で確かめる。この Mac からは Windows 向けのビルドができない（p4-w1/DESIGN.md）。
- **同期の制限**: 5000 曲を超える playlist は相手に届かない（p4-s1/DESIGN.md）。Mac の Swift に、もう届かない `sync-track-download` の解析と `syncSource*` の欄が残る（p4-w1/DESIGN.md）。
- **Mac の同期**: 同じ Mac 同士の LAN でのペアリングと取得、ドロップした曲が相手に届くか（p4-s1/DESIGN.md）。
- **Mac に残る旧経路**: MTP（7 件）、CD 取込（9 件）、連携（13 件）、YouTube 埋め込みの tap（1 件）（p4-v1/DESIGN.md）。
- **契約の追補で残る不足**: K1〜K4 で埋めたものを除く一覧は phase4-plan.md の表にある。K5 の後に残るものは次のとおり。解析ボタンと行の選択がなくなったこと（仕様として受入れ、実機で確認）、保存先がフォルダ名だけで表示されること、旧 `server/app_normalize.go` が旧 event を出し続けること（Phase 5 で消す）、ライブラリへのドロップ取込がまだ旧 scan であること（phase4-plan.md）。
- **実機で確かめること**（記録に残る項目）: 聴感と連続再生（p4-t1/REPORT.md）、本番データの複製での再生・キュー・プレイリストの確認（p4-k6/REPORT.md）、TV の受信と中継、Watch の download-first（contract-decisions.md §6）、C ABI の配置の確認（同）。
- **未確定の実験**: contract-decisions.md §6 の実験の結果は、本調査では確認できず（記録なし）。

## 9. 数字の一覧

| 項目 | 数 | 出典 |
|---|---|---|
| 契約の操作（operationId の行） | 155（検証の登録表は 150。差の理由は記録なし） | `grep -c "operationId:" api/openapi.yaml` |
| 契約のパス（一つのパスに複数の操作が付くことがある）の内訳 | `/v1/local` 50、`/v1/playback-sessions` 11、`/v1/offline-playback-plans` 7、`/v1/sync` 6 など | 同上（`^  /` の数え上げ） |
| 検証の登録表の操作 | 150 | `verify/latest/REPORT.md` |
| Phase 1 完了時の操作 | 143 | `p1-01-report.md` |
| 初期の棚卸し: LAN ルート・tvOS・公開メソッド・C ABI・イベント・DTO | 25・3・155・14・44・82 | `README.md` §1 冒頭、`inventory.md` |
| イベントの台帳 | 50 行 | `README.md` 付近、`contract-decisions.md` §1 |
| 保存の台帳（F01〜F59） | 59 件に対応 | `p1-01-report.md` |
| 旧機能の台帳 | 369 行 | `p3-00/REPORT.md` |
| 再生判断の台帳（D001〜D071） | 71 行。解消 45、未解消 26 | `p4-00/decisions.tsv` |
| 契約の決定（C01〜C13） | 13 件 | `contract-decisions.md` |
| 公開のイベント種類・エラーコード | 17 種類・23 種類 | `p1-01-report.md` |
| 型付き fixture | 220 件（Phase 1 時点） | `p1-01-report.md` |
| 契約のテスト関数（internal/contracttest） | 56 | ソースの数え上げ |
| 実プロセス検証のテスト関数（tools/e2everify） | 12 | ソースの数え上げ |
| Go のテスト関数（internal と server の全体） | 1,326。API 専用の数ではない | ソースの数え上げ |
| 旧ライブラリの曲（変換の検証時） | 990 | `p4-k6/REPORT.md` |
| SQLite 採用の計測（10 万曲の commit p95） | 994 ms（JSON 案は不採用。閾値 100 ms） | `p1-03/BENCHMARK.md` |
| `LEGACY(...)` の印（コード） | 77 | ソースの数え上げ（progress 以外） |
| `P4-DELEGATED(...)` の印（コード） | 15 | 同上 |
| `progress/api-redesign` 配下のファイル | 759（作業単位のフォルダは 59） | ファイルの数え上げ |
| `api/`・`internal/`・`server/` など対象パスへのコミット（2026-11-02 以降） | 743 | `git log --since=2026-11-02 main..HEAD -- <対象パス>` |
| `progress/api-redesign` へのコミット（2026-11-02 以降） | 179 | `git log --since=2026-11-02 -- progress/api-redesign/` |
| 同じ対象パスへのコミット（全期間、2026-09-27 からの分を含む） | 998 | `git log main..HEAD -- <対象パス>` |
| branch の main からのコミット（全部） | 1,062 | `git log main..HEAD` |

注: 998 件には、API 再編が始まる前（2026-09-27 からの Mac のネイティブ化）のコミットが含まれる。API 再編の期間を数えるなら 743 件を使う。

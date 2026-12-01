# Walkman 同期の診断（2026-11-30）と右クリック転送の追加

## 追補（2026-12-01）: MTP マネージャ競合を解消（共有マネージャへ一本化）

下記「残る構造的な問題」の筆頭だった二重マネージャを解消した。

- **実体**: 旧経路は `NewApp()`（server/app.go）が作る `App.mtpManager` を使い、
  セッション所有は App のホットプラグ監視（Initialize/Dispose・接続フラグ・
  ConnectionState）。契約経路は `phase3adapters.New` が `MTPBackend` 未指定時に
  `mtpservice.NewProductionBackend(nil)` で**自前のマネージャを新規生成**し、
  Devices/Open で Initialize、Close とエラー時に Dispose していた。MTP は
  単一セッションしか張れないため、2つ目の Configure が1つ目のセッションを
  リセットしうる（2026-11-30 に契約 API で dependency_unavailable /
  deviceDisconnected を観測）。
- **統一方法**: `App.startAPIRuntime` が `o.Phase3.MTPBackend =
  mtpservice.NewProductionBackend(a.mtpManager)` を渡し、**プロセス内の
  マネージャを App の1つに一本化**。App のない headless 構成（cmd/uxcore の
  headless 起動）では従来どおり backend が自前生成する（その構成に旧経路はない）。
- **所有権ルール**（`internal/mtpservice/backend.go`）: backend は「借りた」
  マネージャを Dispose しない。Close と deviceError は論理ハンドルを落とすだけ。
  自前生成した場合のみ従来どおり Dispose する。
  - 帰結1: 借用時の契約 API の Close/Eject は物理イジェクトにならない
    （論理クローズのみ）。物理イジェクトは所有者である旧経路（MTPEject）の役目のまま。
  - 帰結2: 旧経路でイジェクト済み（ConnectionState.ReconnectSuppressed）の間、
    借用側は Initialize でセッションを復活させない（Devices は
    DependencyUnavailable、Open は ErrDisconnected を返す）。
  - 帰結3: 契約側の転送は旧経路の ActiveTransfers に数えられないため、
    契約転送の最中に旧経路のイジェクトを行うと、Dispose がマネージャの
    ミューテックスで転送完了まで待つ（データが壊れることはない）。
- **検証**: go vet OK。mtpservice / phase3adapters テスト OK（所有権・借用時
  Close・抑制尊重のテストを backend_test.go に追加）。server 全体テストは
  失敗2件（TestMetadataLibrarySaveFailureRestoresFiles /
  TestHostEngineDirectives）だが、**変更前の HEAD でも同一に失敗する既存の
  失敗**であることを pristine ワークツリーで確認済み。Swift MTP 関連
  90テスト OK、unsigned Release ビルド OK。
- 前回までの修正（未接続スキャンのエラー化・容量チェック・失敗理由表示・
  右クリック転送）の挙動は変更していない。

対象: UX Music Next（`UX-Music-Mac` / Go core）。実機: NW-A300Series（USB MTP + ADB インターフェース、シリアル 2010761）。

## 本人申告の症状の根本原因（2026-11-30 追補）: 未接続時の「空の成功」

発端は容量不足ではなく、**Synthion「aquamarine」（8曲・348 MB）を転送しようとしたら
全曲転送済みと判定された**ことだった。実機で切り分けた結果:

- aquamarine の8曲はデバイスのどこにも存在しない（`/Music` 全795ファイルと照合済み）。
- 照合ロジック自体（正規化したファイル名のみで判定）も、正しい入力を与えれば
  8曲すべてを未転送と正しく返す（プローブで再現確認済み）。
- つまり誤判定は照合ではなく、**スキャンが「成功・結果ゼロ」で返った**ケース。
  Go の `MTPGetUntransferredSongs` は `mtpConnected == false` のとき、エラーではなく
  **空の未転送リストを成功として返していた**。Mac 側の接続表示（キャッシュ）と
  Go 側フラグがずれた状態でスキャンすると、UI は「すべての曲が転送済みです 🎉」
  と表示するしかない。これが本症状の経路。
- 接続表示とフラグがずれた引き金自体は、昨夜のアプリのログが残っていないため
  特定できていない。下記「同一プロセス内に MTP マネージャが2つある」問題は
  セッション競合で接続状態を落としうる候補として残る。

### 修正（ユーザーの承認済み・実施済み）

- `server/app_mtp.go`: 未接続時は空の成功ではなく
  **エラー（「デバイスが接続されていません。」）を返す**よう変更。
  Mac 側はこれでスキャン失敗として表示され、「転送済み」と誤認しない。
  右クリック転送（`transferDirectly`）も同じスキャンを使うため、状態がずれた
  状態では理由を表示して止まる。
- Go テスト追加: `TestMTPGetUntransferredSongsRequiresConnection`。

### Wails（Web UI）への影響 — 挙動変更の記録

- `MTPGetUntransferredSongs` は Wails の Web UI からも呼ばれる
  （`src/renderer/js/core/env-setup.ts` の `mtp-get-untransferred-songs`）。
- 変更前: デバイス未接続でも空の結果が成功として返り、Web UI でも
  「未転送なし＝全曲転送済み」に見えうる状態だった。
- 変更後: **未接続時は呼び出し自体がエラー（reject）になる。**
  Web UI 側でこの呼び出しのエラーハンドリングが薄い場合、未接続時の表示が
  変わる可能性がある。将来 Web UI を触る際にここを確認すること。
- Mac（Next）側はこの変更で誤表示が直る。契約 API（`internal/mtpservice`）は
  別経路で影響なし。

## 診断結果

実機プローブ（`pkg/mtp` を使う読み取り専用プログラム + scan/uploadtest モード）で切り分けた。

- **デバイスと MTP スタックは正常。** アプリを終了した状態では接続・ストレージ取得・
  `/Music` 再帰 Walk（963 件 / 795 ファイル）・未転送スキャンの再現・小ファイルの
  アップロード→ダウンロード照合→削除の往復、すべて成功した。
- **アプリ起動中は外部プロセスから接続できない**（アプリが MTP インターフェースを排他保持。
  これは単独では正常な挙動）。
- **根本原因（容量）: 未転送 180 曲 = 5,911,902,620 バイトに対し、デバイスの空きは
  約 5.11〜5.34 GB。約 780 MB 不足しており、「すべて転送」は構造的に完走できない。**
  従来は容量チェックなしで開始し、満杯になった時点で残りが1曲ずつ失敗していた。
- **失敗理由が UI に届いていなかった。** Go の `MTPUploadFilesWithStructure` は
  `errors`（最大20件）を返すのに、Swift の `MTPUploadResult.parse` が成功/失敗件数しか
  読んでおらず、理由は捨てられていた。「何曲失敗」しか分からない状態だった。
- ライブラリ 891 曲中 711 曲（21.14 GB）は転送済みとして正しく照合できた。
  名前照合（NFC + width fold + 小文字化）自体は機能している。

## 今回入れた修正（Swift 側のみ、局所的）

- `MTPStore.uploadSongs` に集約し、転送開始前に **空き容量チェック**を追加:
  既知の合計サイズが空きを超える場合は開始せず、必要量と空きをトーストで明示する
  （`MTPTransferPlan.localBytes`、読めないファイルは 0 として数える）。
- `MTPUploadResult` が Go の `errors` を読むようになり、失敗時は最初の理由を
  完了トーストに含める（表示時間も 4s → 6s）。

## 残る構造的な問題（今回は触っていない、判断待ち）

- ~~**同一プロセス内に MTP マネージャが2つある。**~~ → **2026-12-01 に解消。
  冒頭の追補を参照。**（経緯: レガシー経路（`server.App.mtpManager`、
  Mac UI が実際に使う）と、新契約経路（`internal/mtpservice.ProductionBackend` が
  `NewProductionBackend(nil)` で作る自前マネージャ）が、1つの MTP セッションを取り合う。
  契約 API を叩くと `dependency_unavailable` / `deviceDisconnected` が観測でき、
  `go-mtpfs` の `Configure` はセッション競合時に CloseSession + USB リセットまで行うため、
  相手側のセッションを壊しうる状態だった。）
- ~~`MTPGetUntransferredSongs` は未接続時にエラーでなく空の結果を返すため、
  状態がずれた場合は「すべての曲が転送済みです 🎉」と誤表示になりうる。
  エラー化は Wails（Web）側の挙動も変えるため保留。~~
  → **冒頭の追補のとおり、これが本人申告の症状の根本原因だったため、
  ユーザー承認のうえエラー化を実施済み（Wails 挙動変更は冒頭に記録）。**

## 右クリック転送（タスク2）

- 曲リストのコンテキストメニュー（選択中の曲群が対象）とアルバムグリッドの
  コンテキストメニューに、デバイス接続中だけ「デバイスへ転送」を追加。
- 実装は `MTPStore.transferDirectly`: 既存の未転送スキャンで転送済みを除外してから
  既存のアップロード経路（容量チェック・進捗・トースト込み）に流す。
  転送ページは開かない。再送しても二重転送にならない。
- テスト: `MTPStoreDirectTransferTests` ほか、容量ブロック・理由表示・`localBytes`・
  `errors` パースのテストを追加。

## UI の AI Slop 的ポイント（タスク3、記録のみ）

- ピンク→ブルーの `accentGradient`（Theme.swift）が再生ボタン・設定・デフォルト
  アートワーク・サイドバー選択など無関係な場所に反復され、既定のグラデーション感が強い。
- `MTPBrowserView` のバナーだけ Discord 色（#7289DA）のグラデーションで、色の出所が浮いている。
- Liquid Glass（`readableGlass`）がトースト・モーダル・再生バー・ピル・ポップアップ等
  ほぼ全ての面に適用され、フォールバック色も場所ごとに手書きで不統一（#333/#444、bgLight、bgMedium）。
- アイコン体系が混在: 正式な WebIcons（Material SVG）と SF Symbols の傍ら、
  「📤 すべて転送」「📱 デバイス名」「🎉」など絵文字が UI 文言に混ざる。
- タイポグラフィのスケールがなく `.system(size:)` の直書きが散在。曲リストの
  ハイレゾ列だけ 14.4pt（他は 16pt）など端数サイズもある。
- 角丸が 8 / 12 / Capsule と近接コンポーネント間で不統一。
- `LrcEditorView` の白→透明グラデーションのツヤ表現など、意味のない光沢オーバーレイがある。
- 設定画面の選択ハイライトにもピンク系グラデーションが装飾目的で使われている。

## 追補（2026-12-01 午前）: 真因は契約ライブラリの「パスなし」— スキャンに曲が渡っていなかった

09:00 に新ビルドをインストールしても症状が変わらないとの本人報告を受けて再調査。
インストール自体は正常だった（バイナリ差し替え 09:00:33・起動 09:01:57・クラッシュなし、
Go 修正のエラー文字列「デバイスが接続されていません。」がバイナリ内に存在することも確認）。
つまり従来の修正は彼の実フローに届いていなかった。

### コード経路の確定

転送ページの表示は `MTPStore.scan` → `CoreClient.mtpGetUntransferredSongs` →
legacy ディスパッチャ → Go `App.MTPGetUntransferredSongs` の経路で、Swift 側の
エラー処理（CoreEnvelope はエラー封筒を throw する）も Go 側の照合も正しい。
問題はその手前、**スキャンへ渡す曲リストが常に空**だったこと:

- Mac UI が読む契約ライブラリの Song は `ContractLibraryMapping` が **`path: nil` で
  全曲を構築する**（契約の Track スキーマは設計上ファイルパスを持たない）。
- `MTPTransferPlan.isTransferable` が `Song.path` の存在を必須にしていたため、
  ライブラリ全曲がスキャン前に除外され、Go には 0 曲が渡っていた。
- Go は 0 曲に対して「成功・未転送 0」を返し（デバイスのファイル一覧 795 件は
  実際に歩いて返す）、UI は `.loaded` + 0 件で「すべての曲が転送済みです 🎉」を出す。
- 従来の修正（未接続時のエラー化・マネージャ一本化）はこの経路では無関係だった。
  右クリック転送（transferDirectly）ときゅう転送も同じ入口を使うため同様に無力だった。
- 実データでも裏取り済み: aquamarine の 8 曲は契約リポジトリに track として存在し、
  fileLocators に実ファイルへのパス（/Users/yuki/doc/uxmusic/Synthion/aquamarine/…、
  実在・合計 348 MB）がある。デバイスに無いことも従来どおり。

### 修正（ローカルコミット、未 push）

- `59793985`（Go）: `MTPGetUntransferredSongs` が照合前に、path のない曲について
  API ランタイムのリポジトリの `fileLocators`（track id → FileLocator）を引き、
  契約の転送プラン（mtpservice/plans.go）と同じ方法でパスを解決する
  `resolveMTPUntransferredPaths` を追加。locator のない曲は従来どおり読み飛ばし、
  path を持つ曲（旧ライブラリ・デバッグ経路）とランタイムがない構成は不変。
  テスト `TestMTPResolveUntransferredPathsFromCatalogue` を追加。
- `8a05f0ae`（Swift）: `isTransferable` から path 必須を外し、除外条件を
  remote / YouTube / `hasLocalAudio == false` のみにした。選択テストを新仕様に更新。
- `e12b4817`（UI 文言）: 絵文字の除去（下記）。

検証: go vet OK、go test は mtpservice / phase3adapters / server（全件）OK。
Swift は対象スイート 18 件・94 テスト OK（CODE_SIGNING_ALLOWED=NO で実行。
SSH 経由の通常署名はキーチェーン都合で失敗するため）。unsigned Release ビルド OK、
成果物バイナリに新シンボル `resolveMTPUntransferredPaths` が含まれ、
🎉 入りの文言が消えていることを確認した。

### 絵文字（タスク外のついでではなく本人の指摘）

UI 文言から絵文字を除去した: 「すべての曲が転送済みです 🎉」の 🎉、
転送ページの 📂📋🔍📤、ブラウザの状態メッセージ（📂❌📁）、パンくずの 📱、
デバイスポップアップの 📂、「🔗 公式リンクを開く」の 🔗。文言だけで意味は通る。
残したのはアイコンとして機能しているものだけ: MTP ブラウザのファイル種別アイコン
（🎵🖼️🎬📄📦📁、専用テスト `iconsFollowTheExtension` あり）、デバイスアイコンとして
単独で置かれた 📱 グリフ（ブラウザ見出し・デバイスポップアップ・サイドバー）、
🔄 / ✕ のツールボタン、デフォルト機器を示す ★ 印。これらを SF Symbols 等へ
置き換えるかはデザイン判断として残す。

### 残る実機確認

コードとテストでは確定したが、実機での最終確認はインストール後に Walkman を
接続して転送ページを開くこと: 未転送一覧に aquamarine の 8 曲（と他 172 曲）が
並び、右ペインにデバイス上のファイル 795 件が出るはず。 aquamarine 単体（348 MB）は
空き容量に収まるため、そのまま転送まで確認できる（全曲同期は従来どおり容量不足で完走しない）。

## 追補（2026-12-01 午後）: 右クリック転送の「無反応」感と絵文字残存への対処

新ビルド実機での本人報告: (1) 右クリック転送が機能していないように見える、
(2) 転送の視覚的フィードバックがない、(3) 絵文字がまだ残っている（左側の表示など）。

### 調査結果

- 経路そのもの（SongList/アルバムのコンテキストメニュー → `AppModel.transferToDevice`
  → `MTPStore.transferDirectly` → CoreClient → legacy ディスパッチャ → Go
  `MTPGetUntransferredSongs` / `MTPUploadFilesWithStructure`）は、契約ライブラリの
  path: nil 前提でも正しく配線されていることを静的に確認した（`librarySongs` は
  パスなし曲を落とさず、Go が track id で解決する）。
- 「無反応」に見えた主因はフィードバックの欠落:
  - `transferDirectly` の未転送スキャンはデバイスの /Music 全体を歩くため時間が
    かかるのに、アップロード開始トーストが出るまで何の表示もなかった。進捗
    （`MTPStore.activity`）の描画先は転送ページとブラウザ画面だけで、右クリックの
    発火元であるライブラリ画面からは一切見えなかった。
  - 処理中にもう一度クリックすると `guard !isBusy` が無言で弾いており、
    「押しても何も起きない」を再現する経路になっていた。
- Go 側では `getMTPUntransferredSongs` の `scanDir` が Walk エラーを printf のみで
  握り潰しており、/Music の走査に失敗すると「デバイスは空」と誤読して転送済みの
  曲まで未転送扱いになり得た。

### 修正（ローカルコミット、未 push）

- `transferDirectly`: ビジー時の無言リターンをトースト化し、スキャン開始時点で
  「未転送の曲を確認中...」を出す（完了・失敗・転送済みのいずれかで置き換わる）。
- 進捗の常設表示: サイドバーのデバイス行の下に転送中ラベル＋スピナー、
  フッターのデバイスボタンは転送中スピナーに変わり、ポップアップ内にも
  ラベル＋進捗バーを出す。右クリック経路・転送ページ経路の両方に効く。
- Go: /Music ルートの Walk 失敗をエラーとして返す（「path not found」=
  未作成の新規デバイスだけは従来どおり空として扱う）。テスト追加。
- 絵文字: 前回 (e12b4817) 「アイコンとして機能するもの」として残した分も含め、
  描画される絵文字を全て SF Symbols に置換した — サイドバー／フッター／
  ブラウザヘッダのデバイスグリフ (📱→iphone)、更新ボタン (🔄→arrow.clockwise)、
  ファイル種別アイコン (🎵🖼️🎬📄📦📁→music.note/photo/film/doc.text/archivebox/folder)。
  残したのはテキスト記号として描画される ✕（閉じる）と ★（デフォルト機器マーカー）のみ。

検証: Go は全パッケージ通過（internal/playback の2件は全スイート＋Release ビルドの
並行負荷下で一度フレークしたが、単独再実行で全通過。変更は server のみに閉じている）、
Swift は 1147 テスト / 210 スイート全通過、署名なし Release ビルド成功。
実機での右クリック転送の最終確認はユーザーの再インストール待ち。

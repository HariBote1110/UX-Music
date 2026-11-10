# P4-V1：実プロセス検証ハーネス（2026-11-10）

## 目的

新 API の UX Music を実用段階へ上げるにあたり、機能欠損を人手の実機確認に頼らず見つける。
ユーザーの関与は「最後の聴感・実機器（MTP・CD・他端末）の確認」だけに絞る。

## いまの穴（2026-11-10 の調査）

- `internal/contracttest` は in-process で、時計・認証・音声が偽物。実プロセス・実データ・実ソケットの経路は誰も通していない。
- 任意の operationId を呼べる公開クライアントがない（CLI は固定フラグだけ）。
- Mac アプリには UI テストがなく、`accessibilityIdentifier` もない。あるのは Debug ビルドの `--debug-input-script`（自プロセス内で key・click・state dump を行う）。
- p4-b1・p4-k6 の各報告に「実機で確認すること」が積み上がっており、どれも未確認。
- Mac に残る旧経路：MTP（7 call）、CD 取込（9）、連携（13）、YouTube 埋め込みの tap（1）、sync の設定鍵（2）、通知・トレイの event。

## 構成

三層に分ける。下の層ほど速く、上の層ほど実物に近い。

### 第 1 層：契約の実プロセス検証（`tools/e2everify`）

- データフォルダを一時ディレクトリに用意し、製品のバイナリを `--serve` で起動する。`<data>/ipc/api.sock`（Unix ソケット上の HTTP、同一 UID は local 権限）から契約を呼ぶ。
- データは二通り。
  - `synthetic`：コードで生成する旧形式のデータ（短い音声ファイル、`library.json`、`Playlists/*.m3u8`、`Lyrics/`、`Artworks/`）。起動時の一回変換（K6-1）も一緒に通る。
  - `copy`：指定したフォルダを複製して使う（本番データの複製用）。元のフォルダには書かない。
- 呼び出しは `api/generated/registry` の method・path から組み立てる。operationId と入力（path・query・body）を渡すだけの汎用 invoker にする。
- 応答は OpenAPI の schema で検証する（成功 envelope・`FailureResponse` の両方）。
- **網羅表**：registry の全 operation について、`pass`・`fail`・`unavailable`（`capability_unavailable`）・`waived`・`uncalled` のどれかを出す。`waived` は理由つきの台帳（`tools/e2everify/waivers.tsv`）にあるものだけ。`uncalled` と `fail` が一つでもあれば終了コードを非 0 にする。
- **旧機能との突き合わせ**：`p3-00/ledger.tsv`（旧機能 369 行）の `target` を網羅表に結合し、旧機能の名前で「通った・落ちた・呼んでいない」を出す。これが機能欠損の一覧になる。
- **実データの不変条件**（`copy` のとき）：旧 `library.json` の曲数・m3u8 の曲数・歌詞ファイル数・再生回数と、契約の `listTracks`・`listPlaylists`・`getLyrics` の結果を比べる。
- シナリオは Go の関数で書く（前の応答を次の入力に使うため）。入出力は生成型ではなく生の JSON で扱い、欠けた欄を検出できるようにする。

### 第 2 層：Mac アプリの実起動検証

- Debug ビルドを fixture データで起動し、`--debug-input-script` で操作する。GUI も同じ IPC ソケットを出すので、操作の結果は第 1 層の invoker で外から読む（例：再生ボタン → `getPlaybackSession` が playing で、位置が進む）。
- 音は実際に出る経路（HostPlayer）を通す。音量は契約で 0 にしてから再生する。
- 画面の見た目が要る確認は、スクリーンショットを撮って Haiku のサブエージェントに読ませる（親は画像を読まない）。
- xcodebuild は直列・最小限（一回ビルドして使い回す）。

### 第 3 層：既存の台帳

- `UXM_LEDGER_STRICT=1`・`UXM_DECISIONS_STRICT=1` の contracttest をそのまま回し、結果を同じ報告に載せる。

## 入口と出力

- 入口は `scripts/verify-new-api.sh` 一つ。層は引数で選ぶ（既定は第 1 層と第 3 層）。
- 出力は `progress/api-redesign/verify/latest/` に置く：`REPORT.md`（人が読む）、`results.json`（機械が読む）、プロセスの log。
- 親はこの報告を読んで不足を単位に切り、Haiku に修正を依頼し、同じ入口で再検証する。

## 単位

| 単位 | 内容 | 前提 |
|---|---|---|
| V1-a | runner の骨格：fixture 生成・プロセス起動・汎用 invoker・schema 検証・網羅表と waiver・引数なしで呼べる読み取り系のスモーク | なし |
| V1-b | 書き込み系のシナリオ：ライブラリ走査と取り込み、プレイリスト、歌詞、情報の編集、設定、キューと再生（音なし）、Job、ペアリングと LAN（TLS pin とトークン） | V1-a |
| V1-c | 旧機能台帳との結合、実データの不変条件、`scripts/verify-new-api.sh` | V1-a |
| V2 | Mac アプリの実起動検証 | V1-a |

## 決めたこと

- 範囲は Mac 版と Go ホストを先にする（K6 の DESIGN と同じ）。iOS・Watch・TV は、第 1 層の LAN シナリオで host 側だけを確かめる。
- ハーネスは `go test` ではなく単独の道具にする。網羅表と報告を成果物として残すためである。
- 本番のデータフォルダ（`~/Library/Application Support/ux-music`）には書かない。`copy` は必ず複製を経由する。
- 検証用の host が LAN に広告されて実機の iPhone に見えるのを避ける。LAN を止める手段がなければ、広告だけを止める環境変数を足す。

## 自動では確かめられないもの（ユーザーに残る）

- 聴感（音切れ・音質・EQ の効き）。
- 実機器：MTP 端末、CD ドライブ、iPhone・Watch・TV との実ペアリング。
- YouTube 埋め込みの音声 tap（TCC の許可が要る）。

# ネイティブ Mac 版 第 4 弾（連携・大物）移植計画

作成: 2026-10-17。前提は `markdown/native-mac-ui-plan.md`（Phase 3 Tier 2／Phase 4 Tier 3）と、第 1〜3 弾の記録（`progress/native-mac-*.md`）。

## 1. 現状の整理

| # | 機能 | Go 側 | WebView 依存 | 外部依存 | 規模 |
|---|---|---|---|---|---|
| 1 | ネットワークフォルダ追加 | 揃っている（`ScanLibrary`） | 入力モーダルのみ | なし（UNC 非対応、`/Volumes/…` を使う） | S |
| 2 | YouTube リンク追加 | 揃っている（`GetYouTubeInfo`／`AddYouTubeLink`） | 字幕選択ダイアログ | なし | S |
| 3 | YouTube 公式再生 | 大半あり。**ネイティブに受け手がなく、今は YouTube 曲を再生しても鳴らない** | iframe → WKWebView に置換 | プロセスタップ（macOS 14.2+、Phase 0 で合格） | L |
| 4 | UX Sync＋ペアリング | 揃っている | QR は data URL 画像、進捗はイベント | `dns-sd`（OS 標準） | L |
| 5 | リモート（同期）曲の表示 | `GetLibrarySongs` が `GetUnifiedLibrary` と違いリモート曲を含めない（ネイティブ 836 曲／Web 938 曲の主因） | なし | なし | S〜M（Go 修正あり） |
| 6 | サイドカー | 揃っている（メモリ上のみ） | 長押し・独自メニュー | なし | S |
| 7 | MTP | 揃っている（`MTPGetStatus` は Web 側の死んだ呼び出し） | `confirm()`、独自メニュー | libusb（同梱・静的リンク。Homebrew 不要） | M |
| 8 | 音量ノーマライズ | 揃っている | `confirm()`、Electron 固有の `File.path` | ffmpeg（Homebrew） | M |
| 9 | CD リッピング | 揃っている | `alert()` 多数、FileReader | IOKit、cdparanoia／ffmpeg（Homebrew） | L |
| 10 | クイズ | 専用 API なし。Wails ではスコア保存が未実装で、ランキング表示が例外で落ちる | `new Audio()` | なし | M（＋Go） |
| 11 | メタデータ編集 | 保存 API なし。Web でも入口がなく到達不能（Electron 時代から未完成） | — | タグ書き込み方式が未定 | 新規扱い |
| 12 | park／ハンドオフ | park はネイティブでは不要（設計書 §5.4）。ハンドオフは対応済み | — | — | 0 |

## 2. 順番（提案）

1. **4-A ライブラリ追加の入口**（S×2）: ネットワークフォルダ追加、YouTube リンク追加（字幕選択を含む）。ライブラリのポップアップが WebUI と揃う。YouTube 再生の確認用データもこれで作れる。
2. **4-B YouTube 公式再生**（L）: 現状は YouTube 曲が鳴らない＝実害があるので最優先。設計は §3。
3. **4-C 連携**（L＋S＋S〜M）: UX Sync とペアリング（設定の「連携」欄）→ リモート曲の表示（DL 可能バッジ・`syncPlayCount`・再生前のダウンロード）→ サイドカー（ペアリング済み端末が前提）。
4. **4-D Tier 3 の個別判断**: MTP・ノーマライズ・CD リッピング・クイズは、設計書どおり「移植する／Wails 版専用で残す／廃止する」を機能ごとに決めてから着手する。メタデータ編集は既存機能ではないので、作るなら新機能として別に設計する。

担当: Swift 側の画面は Sonnet、Go 側の変更（§3 の Go 修正、リモート曲、クイズのスコア保存など）は Codex（Sol medium）。Go と Swift は別ユニットにし、Go の API 形を先に固めてから Swift を作る。

## 3. YouTube 公式再生の設計案

### 3.1 方針

- 公式 embed のみ（メモリ `project_youtube`）。ネイティブ版では非公式ストリーミングとダウンロードのモード選択を出さない（設定の詳細欄からも外す）。
- 埋め込みページは Go の既存ループバック `embed_host`（`server/embed_host.go`）をそのまま使う。Phase 0 で、WKWebView に**トップレベルで**読み込めば再生できる（HTML 文字列で読むとエラー 152-4）と確認済み。Wails 版と同じページを共有できる。
- 状態の正本は Go。Swift は WKWebView の器と、メッセージの中継だけを持つ。

### 3.2 構成

```
Go キュー ──queue-play-embed──▶ YouTubeEmbedSession（Swift）
   ▲                               │ WKWebView（127.0.0.1/embed?v=…）
   │  ReportEmbedPlaybackState      │  WKUserScript: postMessage → uxEmbed ハンドラ
   │  QueueAdvanceFinished         │  evaluateJavaScript: play/pause/seek/unmute
   │  AudioStartWebViewTap ────────┘
   └── 再生バー・LAN リモートの操作は、すべて Go の transport を経由する
```

- **YouTubeEmbedSession**: `queue-play-embed` を購読して WKWebView を作り、`GetYouTubeEmbedURL` を読み込む。ほかの曲へ移るか停止したら破棄する。WKWebView は約 80MB の WebKit プロセス群を伴うので、使い終わったら（例: YouTube 以外を再生して 30 秒後）解放する。
- **メッセージ経路**: スパイクと同じく、`WKUserScript`（atDocumentStart・メインフレーム）で `window.postMessage` を `webkit.messageHandlers.uxEmbed` へ転送する。ページを別に用意するより、Wails 版とページを共有できるほうを採る。
- **操作の一本化（Go 修正）**: 再生バーの一時停止・シーク・音量と LAN リモートの操作を、すべて Go の transport に送る。Go は embed セッション中なら `embed-command` イベントをネイティブへ出し、Swift が WKWebView に流す。いまの Web 版は、ローカル操作は postMessage、リモート操作は `remote-embed-command` と経路が二本ある。
- **位置と長さ（Go 修正）**: Swift は 250ms ごとの `time` メッセージを `ReportEmbedPlaybackState` で Go に送る。Go の再生スナップショットは、embed 中はその値を返す。こうすれば再生バー（4Hz）・歌詞・LAN リモートが同じ時刻を見る。
- **ミュート解除の安全策（Go 修正）**: ページは常に `mute:1` で始める。最初の PLAYING で `AudioStartWebViewTap` を呼び、成功したときだけミュートを解除する。Go 側でタップが張れているかを持ち、張れていないときの解除要求は拒否する（Phase 0 の持ち越し事項）。Web 版のように「タップ失敗時は生音で鳴らす」逃げ道は作らない。失敗時はミュートのままトーストを出す。
- **正規化**: `GetYouTubeEmbedLoudness` → `AudioSetNormalisationGain` → `AudioStartLiveLoudnessCorrection` の順（逆にすると補正が 1 周期ずれる）。EQ・音量・ビジュアライザーはタップ後の Go パイプラインで効く。
- **終了とエラー**: ENDED で `QueueAdvanceFinished`。埋め込み拒否（101／150 系）は、Web 版では止まったままになる。ネイティブ版ではトーストを出して次の曲へ進める（Go に理由付きで渡す）。
- **映像**: 右ペインのアートワーク枠を、映像のある曲では 16:9 にし、WKWebView を置く。フルスクリーン表示では映像枠へ移す。AppKit で WKWebView を別の親へ移したときに再読み込みが起きないかは、最初に検証する（Web 版の「移すと再読込」は iframe の DOM の話）。
- **LAN 中継**: 再生開始で `NotifyYouTubePlaybackState(true, …)`、停止で false。Web 版には、YouTube からローカル曲へ切り替えたときに中継とタップが残る疑いがある。これは Go 側で、embed 以外の曲を始めたら自動で止めるように直す。
- **リモートから始めた再生**: `MarkNextPlaybackRemoteInitiated` によるローカル無音化は Go がそのまま扱う。

### 3.3 Go 側の変更（Codex に出す単位）

1. embed セッション中の transport（pause／resume／seek）を `embed-command` イベントにする。LAN リモートも同じ経路にまとめる。
2. embed 中の再生スナップショットに `ReportEmbedPlaybackState` の位置・長さ・再生中フラグを使う。
3. タップ状態を Go に持たせ、ミュート解除の可否を返す API を足す。
4. embed 以外の曲を始めたら、WebView タップと中継を自動で止める。
5. 埋め込み拒否をキューに伝え、次へ進める経路（理由付きの advance）。

### 3.4 検証の段取り

1. スパイク: WKWebView の別の親への付け替え（右ペイン↔フルスクリーン）で再読み込みしないか。タップ中に出力デバイスを切り替えたときの挙動。
2. 確認用の YouTube 曲は 4-A の追加機能で作業用ライブラリに入れる。最初は音量 0 で、タップ成立・ミュート解除の順序・位置の同期・次曲への自動送りをログで確認する。
3. 生音が漏れていないかは、ユーザーの実機での聴感確認が必要（エージェントは音を聞けない）。

## 4. 決定事項（2026-10-17 ユーザー決定）

- Tier 3: **MTP・ノーマライズ・CD リッピングは移植する**。クイズは移植しない（Wails 版のスコア保存の不具合も直さない）。
- YouTube: **ネイティブ版は公式再生のみ**（非公式ストリーミング・ダウンロードのモード選択は出さない）。**プレイリストの取り込みは作る**（Go 側の受け口を新しく作る。公式 embed で再生できる曲として登録し、グレーな抽出には依存しない）。
- メタデータ編集: **新機能として作る**。タグ書き込みの方式（Go のライブラリ選定、対応形式、アートワーク埋め込み、ライブラリ情報との同期）から設計する。

## 5. 確定した順番

1. 4-A ライブラリ追加の入口: ネットワークフォルダ、YouTube リンク追加、YouTube プレイリスト取り込み（Go 新規）
2. 4-B YouTube 公式再生（§3）
3. 4-C 連携: UX Sync＋ペアリング → リモート曲の表示（Go 修正）→ サイドカー
4. 4-D Tier 3: MTP → ノーマライズ → CD リッピング（外部ツールの同梱可否は配布方針と合わせて別途判断）
5. 4-E メタデータ編集（新機能。設計書を別に作ってから着手）

# ネイティブ Mac 版 YouTube 公式再生（第 4 弾 4-B）

## Decision
- 公式 embed のみ。Go のループバック `embed_host` ページを WKWebView にトップレベルで読み込む（HTML 文字列だとエラー 152-4）。状態の正本は Go、Swift は器と中継だけ（`YouTubeEmbedSession`・`EmbedSessionMachine`・`EmbedVideoSlot`）。
- Go API: `EmbedSessionBegin`／`EmbedStartAudioTap`／`EmbedReportEnded`／`EmbedReportError`／`EmbedSessionEnd`（`server/app_embed_native.go`）。再生バー・LAN リモートの pause／resume／seek／stop は、ネイティブ embed セッション中だけ `embed-command` イベントになる。スナップショットは embed の報告位置を補間して返す。
- ページは常にミュートで始め、Go がタップ成立を確認したときだけ解除する。失敗時はミュートのまま通知（生音の逃げ道は作らない）。
- 無音タップの監視: タップ成立後、再生中の累積 3 秒たってもライブ入力に信号（|x|>1e-6）がなければ、`embed-command {"action":"mute"}` と通知を 1 回出す。セッションは壊さず、映像はミュートで続く。Swift はそのセッションでは二度と解除しない。
- 埋め込み拒否（101／150 系）は通知して次の曲へ（理由 "finished" の advance）。
- WKWebView（約 80MB）は embed 以外を再生して 30 秒後に解放。映像枠がないときは非表示のヘルパーウィンドウに退避し、付け替えで再読み込みは起きない。

## Alternatives considered
- Web 版のように、タップ失敗時は生音で鳴らす: EQ・音量を通らない音が出るので不採用。
- 信号を見るのを Core Audio の IO コールバック内にする: 割り当て・ロックを避けるため、Go のリング書き込みループで atomic フラグを立てるだけにした。

## Constraints / Gotchas
- **TCC（システムオーディオ録音）の許可には、ビルド後の Info.plist に `NSAudioCaptureUsageDescription` が必須**。`GENERATE_INFOPLIST_FILE` の `INFOPLIST_KEY_NSAudioCaptureUsageDescription` は書き出されない。説明文がないと tccd が黙って拒否し、タップ作成は成功するのに全サンプル 0 になる（プロンプトも出ない）。`project.yml` の `info:` で実 `Sources/App/Info.plist` を持たせて解決（`youtube_tap_research/notes/silent-tap-root-cause.md`）。
- 仮署名（`-`）だとビルドごとに TCC の許可を求め直される可能性がある。
- 無音監視は一度信号を見たら終わるので、再生途中の許可取り消しは検出しない。曲頭が 3 秒以上本当に無音の動画も誤検知しうる。
- `ReportEmbedPlaybackState` には songId がないので、古いページからの報告は Swift 側で捨てる。
- ウィンドウを閉じても `EmbedSessionEnd` は呼ばれず、ヘルパーウィンドウで再生が続く（仕様未決）。
- CPU は embed 再生でローカル再生より約 +7 pt。
- 2026-10-24 ユーザーの実機確認: 許可後、EQ・音量の効いた音で再生され、生音の漏れもなし。

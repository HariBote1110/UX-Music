# P4-B1 K2 / G1 対応（Mac）

対象は `UX-Music-Mac/`（Sources・Tests）のみ。`project.yml` は変更なし（`xcodegen generate` は新規ファイルの取り込みのため実行、生成物は git 管理外）。台帳 `decisions.tsv` と `api/**`・Go は触っていない。

コミット（feature/native-mac-bridge、push なし）:

- `2d1dd774` test: 失敗するテストのみ（Red。コンパイルエラー一覧は [k2-red.txt](k2-red.txt)）
- `a57fd91f` feat: 実装（Green）

実装後のリファクタリングで整理すべき重複は出なかったため、refactor コミットはない。

## 項目ごとの変更

### 1. preamp
- `GeneratedPlaybackAPI.setEqualiser` が `equaliser.preampDb = payload.preamp` を送る。以前は Settings に保存された値（または欠落）がそのまま送られていた。
- `EqualiserSettings.clampedPreamp`（−24〜+24 dB、非有限は 0）。読込・`backendPayload`・新設の `EqualiserStore.setPreamp(_:)` が使う。EQ オフ時のペイロードは従来どおり平坦（preamp 0）で、保存値は保持して再オンで戻る。
- 復元は従来の保存キー `equalizer`（`preamp`）から。契約 `Settings.playback.equaliser.preampDb` からの復元は行っていない（下の「残課題」）。

### 2. embed（D013 / D014）
- 開始: 現在曲が YouTube の曲になった時（`AppModel` の `onCurrentItemChanged`）に `getTrack` の `source.videoId` / `presentationHint` を読み、`beginEmbedSession(videoId, playbackSessionId)` を呼ぶ。旧 `queue-play-embed` event の受け口と旧 `EmbedSessionBegin` / `EmbedReportEnded` / `EmbedReportError` / `EmbedSessionEnd` / `ReportEmbedPlaybackState` / `GetYouTubeEmbedURL` の呼び出しは削除した。
- 読込: `descriptor.documentUrl` をそのまま WebView に読み込む。URL はログに出さず、保存もしない（`EmbedLog` の URL 出力を削除）。
- 報告: `EmbedReporter` が `engineInstanceId` / `authorityEpoch` / 最初の `deviceSequence` を使い、報告ごとに sequence を 1 ずつ増やして直列に `reportEmbedEngine` する。種別は started / paused / position（1 秒以上進んだ時と巻き戻し時のみ）/ ended / failed。`ended` は observation（entry・track・host device・経過 ms・finishReason=ended）を載せる。曲が変わる・停止・WebContent 終了時は `endEmbedSession`（前のセッションの end を待ってから次の begin）。
- tap / unmute: 操作が無いため旧 `EmbedStartAudioTap` のまま残し、`LEGACY(P4-D013)` を付けた。unmute の漏れ防止（tap 確立後のみ）も従来どおり machine 側。
- **D013 / D014 は解消していない。** 「最初の再生状態で tap を要求する」判断（`EmbedSessionMachine.observe`）がまだ Swift にあるため（`LEGACY(P4-D013)` / `LEGACY(P4-D014)` を付与）。ended の報告そのものは「プレーヤーの事実の報告」で、次曲へ進むかどうかは Go が決める。

### 3. 出力と長さ
- `PlaybackSessionState.outputID`（`outputId`）と `durationSeconds`（`positionAnchor.durationMs / 1000`）。null はそのまま nil。
- `PlayerStore.outputID`。出力ポップアップの現在値は `OutputDeviceList.activeID(current:devices:)` で、保存設定 `audioOutputId` の推測と保存を削除（`AppSettings.audioOutputId` も削除）。session の出力が一覧に無い・nil なら「システムデフォルト」。
- `PlayerStore.timing().duration` は anchor の長さ、null の時だけ `QueueItem.duration`（ライブラリの Track の長さ。表示の既定値）、どちらも無ければ 0。

### 4. イベント
- `playback.transitioned` は同じ entryId でも session を 1 回再読込する（既存の処理）。再読込で session が変わるたびに `PlayerStore.timelineRevision` を進め、停止中の 3 画面（再生バー・全画面・LRC エディタ）はこれで再描画する。
- `runClockPolling`（200 ms）と、`generation` のための周期的な時計の読みを削除。`refreshSession` の後に一度だけ時計の世代を読む。

### 5. G1
- 位置: `uxm_read_clock`（`NativeClock`）。ホストは約 1 秒周期と状態変化で公開するため、表示位置は `ClockSample.position(atUnixNanos:)` で観測時刻から rate 分だけ進める（表示の補間のみ）。旧 `uxm_audio_snapshot` のフォールバックは削除。
- FFT: `uxm_read_fft`（`NativeFFT`。単位 float を 0…255 の byte に戻して既存の `VisualiserMapping` に渡す）。`CoreClient.audioGetFrequencyData` と `AudioGetFrequencyData`、デバッグの `AudioDebugOutputRMS` も `NativeFFT` に置換。
- ロック競合: `uxm_v2_instance_lock_holder`（`NativeBuffer` / `NativeLockHolder`）。旧 `uxm_instance_lock_holder()` の呼び出しは削除。
- ファイル選択: v2 の dialog handler が `selectLocalFiles` を実パネル（`NSOpenPanel` / export の単一ファイルは `NSSavePanel`）で処理し、`FileSelection`（selected / cancelled）を返す。Go が dialog を閉じた（`UXM_DIALOG_CLOSE`）時はパネルを閉じて何も返さない。以前は常に cancelled を返していた。

## テスト

実行コマンド（UX-Music-Mac で。直列化のため `pgrep -x xcodebuild` を待つラッパー経由）:

```
xcodebuild test -scheme UXMusicMac -destination 'platform=macOS' -collect-test-diagnostics never
```

最終結果（[k2-test-summary.txt](k2-test-summary.txt)）:

```
✔ Test run with 961 tests in 175 suites passed after 1.489 seconds.
** TEST SUCCEEDED **
```

途中の 1 回は既存テスト `waitsForTheHostEngineToClaimTheSessionBeforeQueueing`（engine 待ち 500 ms の時間依存）が 1 件落ちたが、再実行で全件成功した（今回の変更とは無関係の負荷依存）。

要求された観点のテスト:
- processing に preamp: `GeneratedPlaybackAPITests`（送る値が payload の preamp であり保存値ではない・平坦時 0）、`EqualiserPreampTests`（復元・適用・保存・±24 clamp・オフ時の平坦）
- embed の報告が descriptor の id を運ぶ: `GeneratedEmbedAPITests`（wire 上の path / sessionId / engineInstanceId / authorityEpoch / deviceSequence / observation）、`EmbedReporterTests`（最初の sequence・増加・順序保持・失敗後も増加・end 後は無視・observation）、`EmbedSessionMachineTests`
- outputId / duration（null 含む）: `GeneratedPlaybackAPITests`、`PlayerStoreTimingTests`（anchor 優先・null で Track の長さ・どちらも無ければ 0）
- transitioned で再読込・ポーリングなし: `PlayerStoreTimingTests.aTransitionWithTheSameEntryRereadsTheSessionOnceAndNothingPolls`（session 読込が差分ちょうど 1 回、600 ms 待っても増えない）
- G1: `ClockInterpolationTests`、`NativeFFTTests`、`NativeBufferTests`（buffer 再試行・lock holder の null）、`FileSelectionDialogTests`（file / folder / files / cancel / close / 不正要求）

## 解消した台帳 id

なし（D013・D014 は上記の理由で open のまま）。

## 残る LEGACY マーカー

- `LEGACY(P4-D013)` / `LEGACY(P4-D014)`: tap の要求（`EmbedStartAudioTap`）と unmute の判断、旧 `embed-command` event の受け口。契約に tap・unmute の操作が無い。
- `LEGACY(P4-B1)`: `uxm_call` / 旧 event・dialog handler。library 側が契約へ移っていない機能（ライブラリのパス、artwork、normalise など）が使う。旧 `uxm_run_headless`（`--serve`）もブロッキング起動のため残している。

## 契約・G1 の不足（見つけたもの）

1. tap / unmute の操作が無い（D013・D014）。現状、旧 `EmbedStartAudioTap` は旧キューのセッションを前提にしており、契約経路の embed では失敗する可能性が高い。その場合は音が出ず（unmute されない）、失敗が toast に出る。
2. embed の directive（play / pause / seek / stop）を実行して ack する経路が Mac に無い。再生バーの操作は Go の directive になるが、WebView には届かない（Wails の B3 と同じ穴）。
3. ホストが `selectLocalFiles` に返す grant は Swift が採番した id で、Go の grant 表に登録されない（`v2Dialogs` は返答をそのまま通す）。後続の操作が grantId を解決できない。パスは `FileGrantRegistry` が持つ。
4. clock / FFT の公開が約 1 秒周期。FFT を 1 秒ごとにしか読めないため、再生インジケーターの動きは実機で粗くなる可能性がある（G1 側の公開周期の課題）。
5. v2 の起動失敗は `UXM_FAILED` のみで、ロック競合は holder の有無で判断している（競合専用の status は契約に無い）。
6. 新しい embed 文書は `?v=` を持たないため、ページからの message の動画 id による古いページの判別は効かない（`ready` を待つ既存の防御のみ）。
7. repeat-one など、同じ曲が続けて current になる場合は current item の変化が起きず、embed の再 begin が走らない。

## 実機で確認すること

- YouTube の公式再生: begin → 文書の読込 → 再生 → started / position / paused / ended の報告が Go に受理されるか（`deviceSequence` が単調増加で拒否されないか）。ended で Go が次曲へ進み、再生回数が 1 回増えるか。曲の切替・停止・WebContent 終了で end が呼ばれるか。tap が確立できず音が出ない状態になっていないか（上記 1）。
- 出力デバイスの切替後、ポップアップのチェックが session の `outputId` に追従するか（「システムデフォルト」を選ぶと既定デバイス側にチェックが付く）。
- 再生・一時停止・シーク後に、位置表示が補間で飛ばず、停止中の表示が更新されるか。
- EQ をオンにして preamp 付きの音量変化が効くか（現状、preamp を変える UI は無く、保存済みの値の適用と `setPreamp` のみ）。
- ライブラリのパス選択などの旧 dialog と、`selectLocalFiles` の選択・取消・Go 側のタイムアウトでパネルが閉じること。別プロセス（Wails・サーバーモード）との競合でロック保持者の案内が出ること。

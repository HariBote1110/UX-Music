# P4-B3 K2 Wails renderer の K2 契約への移行

対象は `src/renderer/` のみ（ソースとテスト）。api/・Go・main.go・`ux-music-sidecar` は触っていない。版は 1.0.0-Beta-96a に上げた。

## 項目ごとの変更

### 1. EQ（preamp）
- 新規 `js/features/equaliser-processing.ts`。`getSettings` で Go の帯域表（frequencyHz・q）と normalisation / liveCorrection / targetLufs を読み、ユーザーの有効/無効・preamp・帯域 gain だけを差し替えて `setPlaybackProcessing`（`PlaybackSession.setProcessing`）で送る。Mac の `setEqualiser` と同じ方式。
- `Equaliser.preampDb` に preamp を載せる。契約の範囲（−24〜+24 dB）への clamp と非有限値の 0 化は入力検証のみで、gain 計算ではない。
- 適用は直列化し、途中の変更は捨てて最後の値だけが Go に届く。session 開始前（`initEqualizer` は session 開始より先に走る）は最新値を保留し、`initPlaybackSession` が session 開始後に `flushEqualiserToHost` で送る。
- `audio-graph.ts` の旧 `AudioSetEqualizer` 呼び出しと警告フラグを削除（Wails では `applyEqualiserToHost`。非 Wails の Web Audio グラフは従来どおり）。

### 2. Embed
- `beginEmbedSession` → descriptor の `documentUrl` をそのまま iframe に読み込む。`mountEmbedPlayer(videoId, documentUrl, callbacks)` に変更し、旧 `GetYouTubeEmbedURL` を削除。documentUrl は embed session に保持せず、ログにも出さない（mount / ready のログから URL を除去。テストで検証）。session を開けなければ embed は始めない（URL が無いため）。mount 失敗時は session を閉じる。
- 報告は descriptor の `engineInstanceId`・`authorityEpoch` と、最初の `deviceSequence` から +1 ずつ。path/body の `sessionId` は descriptor.sessionId。以前の「directive を読んで epoch を得る」「1 から採番」を削除。directive の絞り込みも engineInstanceId で行う。
- 旧 `remote-embed-command` event の購読と `handleRemoteEmbedCommandEvent` を削除（playback-manager.ts）。代わりに `embed.followDirectives(execute)` が `{topics:['engine'], lanes:['directive'], engineInstanceId}` を購読し、`engine.directive` の play / pause / stop / seek を順に実行して `directiveAck`（applied / 実行が throw したら failed）を報告する。他 engine の directive・重複・実行手段の無い kind（setVolume など）は無視。stream が閉じたら再購読し、その時だけ pending を読み直して取りこぼしを補う。embed の終了時に stream も閉じる。実行は `player.ts` の `executeEmbedDirective`（既存の playCurrent / pauseCurrent / seek / stop を呼ぶだけ）。
- tap / unmute は契約に操作が無いので現行機構を `LEGACY(P4-B3-embed-tap)` で残した（後述）。

### 3. 出力と長さ
- `PlaybackView.outputId`（`PlaybackSession.outputId`）を追加。`updateAudioDevices` の選択中表示は view.outputId のみ（null なら印なし）。保存済み `audioOutputId` と「既定にフォールバック」の推測を削除。
- 出力が変わったとき（および session 初回報告時）に一覧を再描画する `createOutputRedrawTracker` を追加（起動時の一覧描画は session 開始前で、これが無いと選択印が出ないため）。
- `clockFromAnchor` は `anchor.durationMs` を使い、null のときだけライブラリの Track duration を使う。

### 4. イベント
- `playback.transitioned` で `getPlaybackSession` を再読込する処理は既存（同じ entryId でも再読込される）。`ANCHOR_REFRESH_EVERY_TICKS` と tick 数による再読込を削除。表示用の時計はローカルで anchor を進めるだけ（ホスト状態を読まない）。名前を `goPoll*` から `clock*` に改めた。旧 `AudioGetStatus` のポーリングは B3a で既に削除済みで、残りはなかった。

## 検証（src/renderer）
- `npx tsc --noEmit`: 新規エラーなし。残る 1 件は既存の `wailsjs/go/models.ts(776,15): TS2414 Class name cannot be 'string'`（生成物。着手前から同一。直していない）。K2 前は playback-clock / playback-session などのテストに durationMs 欠落の型エラーがあったが、fixture を直して解消。
- `npx vitest run`: 65 files / 561 tests passed（着手前 63 files / 544 tests）。
- `npx vite build`: 成功（index-BjBWxEfK.js 336.08 kB）。
- 追加したテスト: `equaliser-processing.test.ts`（payload に preampDb・Go の帯域表を保持・clamp・保留と flush・直列化）、`audio-graph-equaliser.test.ts`（旧 AudioSetEqualizer を呼ばない）、`embed-session.test.ts`（descriptor の ids・first deviceSequence・directive stream の実行と ack・他 engine/重複の無視・stream の close）、`youtube-embed-player.test.ts`（documentUrl をそのまま読み込み・旧 URL 取得なし・URL をログに出さない）、`playback-clock.test.ts` と `player-poll-initial-tick.test.ts`（durationMs と null 時の fallback・時計が session を再読込しない）、`playback-session.test.ts`（transitioned で再読込・outputId・タイマーによる読込なし）、`audio-output-devices.test.ts`（outputId のみで選択、null は印なし）、`playback-manager.test.ts`（旧 event を購読しない・出力再描画・EQ flush）。
- コミット（renderer）: test b465d0d1 → test bd3b37a0 → feat 118e61e4 → refactor e16f3ad5 → chore 75a4906c。

## 台帳 id
今回の項目で新たに解消した台帳 id はない（`decisions.tsv` の client=wails の行は B3b で解消済み）。D068 の `P4-DELEGATED(D068)`（`playCurrent`）は維持した。

## 残る LEGACY と理由
`LEGACY(P4-B3-embed-tap)`（player.ts）。契約に対応する操作が無い。
- `AudioStartWebViewTap` / `AudioStopWebViewTap`、`embedUnmute()`（postMessage による unmute）
- `AudioSetNormalisationGain` / `AudioStartLiveLoudnessCorrection` / `AudioStopLiveLoudnessCorrection`（tap に掛けるゲインと実測補正）
- `NotifyYouTubePlaybackState`（LAN 中継）

ほか LEGACY マーカー無しで残る旧経路（本依頼の対象外）: `AudioGetFrequencyData`（visualizer）、`AudioSetNowPlayingMetadata`、debug-commands の `AudioSetVolume`/`AudioDebugOutputRMS`、`queue-play-embed` event（Go 側の startQueueItem が embed を renderer に委譲する経路）、`audio-devices-changed` / `audio-default-device-changed` event と、後者が参照する保存済み `audioOutputId`（`setAudioOutput` が保存を続けている）。

## 契約ギャップ
- tap 開始/停止・unmute・tap への gain/実測補正の操作（上記 LEGACY）。embed の音が実際に鳴る経路なので、v2 だけでは embed 再生を完結できない。
- directive の `stop` は embed session を閉じる処理と競合する。ack を先に送るため stop を待たない実装にしたが、Go が stop directive の ack をいつまでに期待するかは契約から読めない。
- `setPlaybackProcessing` は processing 全体を要求し、現在値を読む専用操作が無い（`getSettings` の playback から補っている）。settings と session の processing がずれる可能性が理論上ある。
- 既定出力の変更追従（`audio-default-device-changed`）は、outputId を使う形に置き換える契約上の手段（既定 output が変わったことを示す event と「既定に従う」指定）が読み取れなかったため、旧挙動のまま残した。

## 実機で確認が必要なこと
- EQ: 有効/無効・各帯域・preamp（±24 dB）が実音声に効く。起動直後（session 開始前）に保存済み EQ が入っている場合、session 開始後に反映される。
- embed: documentUrl の文書が WebView で再生される（loopback で wails:// から iframe 可能か）。報告（started / position / paused / ended）が Go に受理される（engineInstanceId・authorityEpoch・deviceSequence の連番）。LAN リモートからの play / pause / seek / stop がホストの engine.directive として届き、embed プレイヤーが動いて ack される（旧 `remote-embed-command` は renderer が購読しないため、ホストが directive を発行しない構成では LAN リモートの embed 操作が効かない）。
- 出力: 起動直後と出力切替後に、選択中の出力に印が付く（claim 前は印なし）。
- 時間表示: 長さが anchor.durationMs（実測）で出て、取得前は Track の長さが使われる。

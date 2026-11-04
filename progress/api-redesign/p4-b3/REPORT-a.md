# P4-B3a Wails 再生経路の契約移行

## 移したもの
- 契約クライアント `src/renderer/js/core/api/contract.ts`：`WailsAPI.Invoke/CancelRequest` 上の `invoke(operationId, request)`。型は `api/generated/ts` を import。失敗は `ContractError`（code・retryable・currentRevision など）。応答 envelope の有無の両方を受ける。AbortSignal で CancelRequest。
- event `core/api/events.ts`：`Subscribe/Unsubscribe` と `runtime.EventsOn(id)`。payload の discriminator で既知/未知を分類（未知は snapshot 再取得）。closed frame は `onClosed`。
- `features/playback-session.ts`：session の発見/作成、`replaceQueue`+`play`、`commandPlayback`、`setQueuePolicy`、`getQueue` の頁読み、queue/playback invalidation の購読と再取得。毎回 `getPlaybackSession` の revision を使い、stale は 1 回再試行。
- playback-manager・player・queue-bridge・player-ui（音量）・park（旧 intent 再生を削除）・ipc（解析待ち再生を削除）を session 経由に置換。
- 削除：resolveEffectiveShuffle の queue 入力、shuffle 否定（Go が報告した値の反対を set する形のみ残る）、nextLoopMode（`repeatAfter` は表示値からの要求値）、QueueSet/Jump 選択、download gating、prefetch、非 Wails fallback、resolveLocalPlaybackGain、SongFinished/SongSkipped、remote-play-song / remote-command / queue-* / audio-playback-finished の購読、playback-skip.ts。
- wailsjs を再生成（WailsAPI・wailsapi/Facade 追加）。

## 解消する決定 id（client=wails）
D056, D057, D058, D059, D060, D061, D062, D063, D064, D065, D067, D068（local 部分）。
未解消：D066・D069（embed gain、B3b）、D070（e2e、B3b）。
注記：D060/D061/D065 は契約が set のみのため、ボタンは Go 報告値から次の明示値を指定する（表示上の対応）。

## 検証
tsc：models.ts の既存エラー 1 件のみ（生成物、起因は本単位でない）。vitest 62 files / 513 tests pass。eslint 0 error（既存 2 件の軽微な error を修正）。vite build 成功。

## 実機で確認する項目（UXM_HOST_EXECUTOR=1）
再生開始（曲一覧・アルバム）、自然終了→次曲、シーク、一時停止/再開、前/次、シャッフル/リピート切替と再起動後の復元、音量、キュー一覧からのジャンプ、WebView 駐機後の復帰表示。

## 不足・ブロッカー（契約/Go への依頼）
1. `getQueue`/`getPlaybackSession` に currentEntryId がなく、再読込時の現在曲は `playback.transitioned` 受信まで不明。
2. `getQueue` は entry 順で play order を返さないため、shuffle 中のキュー表示は元順で現在曲のみ強調される。
3. replaceQueue が collection のシャッフル既定を適用しないため、album/playlist の既定シャッフルは再生入力から外れた（inlineTrackIds のみ送信）。
4. 位置・長さ・再生状態は旧 `AudioGetStatus` のポーリングを継続（executor 下でも getter は維持）。
5. 出力デバイス切替・EQ・embed の音量/gain は旧 Audio* のまま（executor 下で拒否/no-op の恐れ）。B3b で `setPlaybackOutput`/`setPlaybackProcessing` へ。
6. YouTube embed は新 session の現在曲変化時に既存 embed 経路を起動する暫定配線。embed の再生回数は旧 `IncrementPlayCount` を残している（B3b で reportEmbedEngine）。

# P4-B1a Mac 再生経路の v2 契約移行

## 移したもの
- bridging header は旧 `uxcore.h` に加え `uxcore_v2.h` を取り込む（旧 ABI は他機能のため併存）。
- 起動: `setenv("UXM_HOST_EXECUTOR","1")` → 旧コールバック登録 → `uxm_v2_start_gui` → `uxm_set_completion_handler` / `uxm_v2_set_event_handler` / `uxm_v2_set_dialog_handler`。終了は `uxm_v2_shutdown(5000)`。
- 再生経路から旧 `uxm_call*` / `uxm_audio_snapshot` を除去（CoreClient の queue*/audio{Pause,Resume,Stop,Seek,SetVolume} 削除）。旧 `queue-state-changed` は無視。

## transport 設計
- `ContractTransport`（swift-openapi-runtime の `ClientTransport`）: HTTPRequest → `{requestId, operationId, input:{path,query,body}}` を `uxm_invoke`、handle 単位の continuation を完了コールバックで再開。Task 取消は `uxm_cancel`。失敗 completion は `ContractError.failure(ContractFailure)`、status 2 は取消。
- パス引数は `ContractRoutes` の手書きテンプレートから復元（テストで `api/openapi.yaml` と照合）。integer は `limit`、array は `topics` のみ型変換。
- `subscribeEvents` は生成クライアントを使わず `subscribe(topics:)` で直接購読（完了は JSON、event は subscriptionHandle で配送）。Go が閉じたら `.resync` を出し再購読（`PlaybackEventSource`）。
- `GeneratedPlaybackAPI` が生成クライアントを `PlaybackAPI` に包む。`PlayerStore` はセッション（起動後最初の操作で作成・host engine の claim を待つ）を使い、各操作の直前に revision を取得、revision_conflict は同一 idempotencyKey で 1 回再試行。
- 再生: replaceQueue(inlineTrackIds, startTrackIndex) → play。toggle/next/previous/jump(entryId)/seek/setVolume は commandPlayback、shuffle/repeat は setQueuePolicy にユーザーが選んだ値を送る。キュー順は getQueue が返した順のまま。リピートボタンは Menu（オフ/すべて/1曲）に変更（サイクル判断を削除）。

## 解決した台帳 row
D009, D010, D011, D012（`TestClientDecisionLedger` の mac 行は一致。wails 行 D056-59/65/67 は別担当の変更で未更新のため全体は FAIL）。

## 検証
- `xcodebuild test`（macOS, 全スイート）成功。新規テスト: ContractTransportTests / PlaybackEventTests / PlayerStoreContractTests。
- GUI は起動していない。

## 実機で確認すべきこと
実再生、自然終了→次曲（transitioned イベント）、シーク、音量、リピート Menu の見た目・クリック動作、起動直後の最初の再生で engine claim が間に合うか、インスタンスロック競合ダイアログ。

## 未解決・Go/ABI の不足
1. `uxm_read_clock` / `uxm_read_fft` を発行する側が Go に無い（`Clock.Publish` の呼出し無し）。暫定で `PlaybackClock` は sequence==0 のとき旧 `uxm_audio_snapshot` に退避。FFT（ビジュアライザ）は旧 `AudioGetFrequencyData` のまま。
2. `uxm_v2_start_gui` はロック競合を UXM_FAILED に潰す。旧 `uxm_instance_lock_holder` の有無で競合を判定。`uxm_v2_instance_lock_holder` は常に "null"。
3. `PlaybackSession` に current entry・volume が無く、現在曲は `playback.transitioned` からのみ得られる（再接続後は不明）。
4. 再生開始は inlineTrackIds のため、コレクション単位の shuffle 設定（kind/key）は適用されない（B1b で CollectionRef へ）。
5. YouTube 埋め込み（旧 queue-play-embed イベント）は v2 経路では届かない。B1b。
6. v2 の selectLocalFiles ダイアログは cancelled を返すスタブ。

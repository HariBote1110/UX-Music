# P4-B3b Wails renderer の契約移行（残り）

REPORT-a.md・phase4-plan.md・decisions.tsv は依頼の記述と一致していた（対象 10 行はすべて open、B3a の記述どおり）。

## 移したもの

1. **session 読取モデル（K1）**
   - `getPlaybackSession` の `currentEntryId` / `volume` / `positionAnchor` を `PlaybackView` に載せた。再読込後の現在曲は `playback.transitioned` を待たずに分かる。
   - `getQueue` は `order=play` で読み、Go の再生順のまま表示する（shuffle 時もその順）。queue 取得キャッシュは `queueRevision` と `shuffle` の組で無効化する（shuffle だけ変わっても再取得する）。
   - album / playlist の「すべて再生」は `CollectionRef`（`listAlbums` / `listPlaylists` が返す id・revision）で `replaceQueue` する。Go 側の一覧に無い場合のみ `inlineTrackIds` に退避する。
   - 位置・長さ・再生状態は `positionAnchor` を rate で補間（`playback-clock.ts`）。`AudioGetStatus` のポーリングと、巻き戻り防止ガード・Wails 呼び出しタイムアウトを削除。他クライアントの pause/seek は event が出ないため、5 tick ごとに session を再読込する。
   - 音量スライダーは Go の session 音量を表示（操作中は上書きしない）。新規 session を作った時だけ保存済み音量を渡す。
2. **リピート（D071）**: 循環ボタンをやめ、共有コンテキストメニューで「リピートしない / すべてリピート / 1曲リピート」を明示選択にした。
3. **出力デバイス**: 一覧は `listOutputs`（利用可能なものを Go の順に、既定に ★）、選択は `setPlaybackOutput`。旧 `AudioListDevices` / `AudioSetDevice` は renderer から外した。
4. **embed**（`embed-session.ts` 新規）: `beginEmbedSession` / `listPlaybackDirectives` / `reportEmbedEngine` / `endEmbedSession`。
   - ゲインは Go が自分宛の directive に載せた `gainDb`（prepare / setProcessing）をそのまま使う。TypeScript では算出しない（dB→線形の単位換算のみ）。directive が無ければ変更しない。
   - 状態報告（started / position / paused）は `reportEmbedEngine`。再生回数は `ended` 報告の observation（`finishReason` は自然終了 `ended`、切断 `stopped`）。旧 `ReportEmbedPlaybackState` / `IncrementPlayCount` / embed 時の `AudioSetVolume` は外した（音量は session の `setVolume`）。
   - embed 自然終了後の次曲送りは renderer から `next` を送らず、`ended` 報告に任せる。
   - 実効ラウドネス取得（`youtube-embed-loudness.ts`）も削除。

## 台帳（client=wails）— 解消した id

| id | symbol | 結果 |
|---|---|---|
| D060 | toggleShuffle | `// P4-DELEGATED(D060)`（setQueuePolicy への薄い呼び出し） |
| D061 | toggleLoopMode | 削除（`setRepeatMode(mode)` が明示値を送る） |
| D062 | runPlaySongWork | 削除（内部関数 `startPlayback` に改名、選択・順序の判断なし） |
| D063 | playNextSong | `// P4-DELEGATED(D063)` |
| D064 | playPrevSong | `// P4-DELEGATED(D064)` |
| D066 | resolveEmbedPlaybackGain | 削除（playback-gain.ts ごと） |
| D068 | play | `// P4-DELEGATED(D068)`（player.ts の playCurrent → commandPlayback） |
| D069 | applyEmbedNormalisationGain | 削除（`applyDirectiveGain` は directive の dB を適用するだけ） |
| D070 | runYouTubeEmbedE2E | ファイルごと削除（renderer.ts の呼び出しも） |
| D071 | repeatAfter | 削除 |

`TestClientDecisionLedger` は上記 10 行すべてで「status=open だが解消済み」の mismatch を報告する（意図どおり。台帳の flip は依頼側）。D001・D002・D008 の mismatch は他担当（Mac）。

## 残る契約ギャップ（旧 Audio* を維持）

- **EQ**: `AudioSetEqualizer` を維持。契約の `Equaliser` に preamp が無く、`setPlaybackProcessing` は normalisation / liveCorrection / targetLufs を毎回まとめて要求するため、置換すると preamp が失われる。10 band の周波数・Q の表も renderer 内の暗黙値。契約側に preamp（または gain 合成の規則）と、現在の processing を読む操作が要る。
- **embed のタップ操作**: `AudioStartWebViewTap` / `AudioStopWebViewTap` / `AudioSetNormalisationGain` / `AudioStartLiveLoudnessCorrection` / `AudioStopLiveLoudnessCorrection`、LAN 中継の `NotifyYouTubePlaybackState` に対応する操作が無い。
- **embed の directive 実行**: play / pause / seek / stop の directive を renderer が実行して ack する経路は未実装（従来の `remote-embed-command` event のまま）。ack は消費した prepare / setProcessing / officialEmbed のみ。
- **その他の旧 Audio***: `AudioGetFrequencyData`（visualizer）、`AudioSetNowPlayingMetadata`、`GetYouTubeEmbedURL`、debug-commands の `AudioSetVolume` / `AudioDebugOutputRMS`。
- **現在の出力**: `PlaybackSession` に現在の outputId が無いので、選択中の表示は保存済み設定 `audioOutputId`（なければ Go の既定）に頼っている。
- **曲の長さ**: anchor に duration が無く、ライブラリの `song.duration` を使う。
- **album / playlist の id**: renderer が持つ albumKey / playlist 名は契約の id と一致しないため、タイトル一致で Go の一覧から探している（同名が複数あると先頭）。library payload に albumId / playlistId が載れば不要。曲行クリックからの開始とコレクション別 shuffle 設定 UI（旧 `GetCollectionShufflePreferences`）は未移行。
- wailsjs の再生成は不要だった。

## 実機確認（UXM_HOST_EXECUTOR=1）

- 再起動・WebView 駐機復帰直後に現在曲・シークバー位置が出る（event 待ちなし）。shuffle 中のキューが Go の順で、現在曲の強調と一覧クリックのジャンプが合う。
- アルバム / プレイリストの「すべて再生」で collection の shuffle 設定が効く（タイトル一致で見つからない場合は元順で再生される）。
- リピートメニュー: 現在値にチェック、キーボード（Enter/Space で開く、矢印、Enter、Esc）、全画面側ボタンからも開く。
- 位置の進みと一時停止・再開・シーク・他クライアントからの操作が約 5 秒以内に反映される。
- 出力デバイス切替（一覧、選択、実際に音が移る）。
- YouTube 公式再生: 音が出る／ゲインが directive の値で効く／自然終了で Go が次曲へ進む（renderer は `next` を送らない）／再生回数が 1 回増える／途中切替で二重に数えない。reportEmbedEngine の `deviceSequence`（embed session 内で 1 から採番）が Go に受理されるか。directive が pending に残っている前提でゲインを読むので、無い場合は正規化なしで鳴る点に注意。
- 新規 session 作成時だけ保存済み音量が入ること。

## コミット（feature/native-mac-bridge、renderer のみ）

64259244 / 254c437b(test) / fae63038 / c95610bc(test) / 66e267ad / bc4c9c15(test) / 1a5fb9b7 / 361c76d7(test) / ee9f6a38 / daf38335(test) / cd62bc41 / de350f9e(refactor)。冒頭の test コミット fec86f47 を含む。各 Red は単独コミット。

付随修正: `showContextMenu` が 1 フレーム内に閉じられた場合に keydown 等のリスナーが残る不具合を修正（リピートメニューのテストで露見）。`bridge.musicApi.playbackStarted` を削除（未使用）。

## 検証出力（src/renderer）

```
tsc: wailsjs/go/models.ts(776,15): error TS2414: Class name cannot be 'string'.   (既存 1 件のみ)
vitest: Test Files  63 passed (63) / Tests  544 passed (544)
eslint: ✖ 113 problems (0 errors, 113 warnings)
vite build: ✓ built in 671ms
go test ./internal/contracttest -run TestClientDecisionLedger: wails の 10 行が上記の mismatch（解消済み・台帳 open）、--- FAIL は台帳 flip 待ちと Mac 側 D001/D002/D008 による
```

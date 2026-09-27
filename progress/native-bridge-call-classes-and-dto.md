# ネイティブ Mac UI: バインディング 134 メソッドの同期／非同期の区分、DTO の差分、renderer にだけある判断ロジック

設計書 `markdown/native-mac-ui-plan.md` の Phase 1 で一覧化すると決めた 3 点の調査結果。2026-09-27 時点の main（cafb3b86）を読み取りで調べた。行番号は当時のもの。

## Decision

### 1. 呼び出しの区分

内訳は sync 45（うち条件付き 13）、async 84、イベント駆動 2、ライフサイクル 3。

- **sync（UI スレッドから `uxm_call` で呼んでよい）:**
  - Ping
  - 音声系の軽い getter／setter（AudioSetVolume・AudioSetEqualizer・AudioSetNormalisationGain・AudioIsPlaying・AudioIsPaused・AudioGetFrequencyData・AudioIsLocalMuted・MarkNextPlaybackRemoteInitiated・AudioDebugOutputRMS）
  - AudioStart/StopLiveLoudnessCorrection・AudioLiveLoudnessCorrectionGain
  - QueueSetShuffle・QueueSetLoopMode・QueueGetState
  - GetLANAddress・GetLANServerStatus・GetPairingURL
  - ReportEmbedPlaybackState・EmbedDebugLog・GetE2EEmbedVideoID
  - GetSettings・GetArtworksDir・ListSyncDevices
  - ListPairedRemoteDevices・Set/GetSidecarTargetDevice
  - GetCollectionShufflePreferences
  - StopDeviceWatcher
  - park 系 4 個（ネイティブ版では使わない）
- **条件付き sync（通常は速いが、ロックの競合やキャッシュ消失で遅れる）:**
  - AudioGetPosition・AudioGetDuration・AudioGetStatus・AudioGetCurrentDevice（`p.mu.RLock`。下記「Gotchas」参照）
  - AudioPause・AudioSetNowPlayingMetadata（OS の Now Playing 更新で、毎回 NSImage をディスクから読む）
  - SaveSettings・SetCollectionShufflePreference（小さなファイルを書く）
  - GetPairingQRDataURL（PNG のエンコードに数 ms）
  - GetLoudnessValue（キャッシュが消えていると loudness.json 全体を読み直す）
  - GetYouTubeEmbedURL（初回だけ loopback の listen を開く）
- **イベント駆動:**
  - NormalizeStartJob（`normalize-worker-result`・`normalize-job-finished`）
  - StartDeviceWatcher（`audio-devices-changed`・`audio-default-device-changed`、3 秒ごとに確認）
- **ライフサイクル（ディスパッチャから除外する）:** Startup・Shutdown・BeforeClose
- **async（必ず `uxm_call_async`）:**
  - 再生系: AudioPlay・AudioResume（長い一時停止の後は ffmpeg を起動し直す）・AudioStop・AudioSeek・AudioSetDevice・AudioListDevices・AudioStart/StopWebViewTap
  - キュー操作: QueueSet・QueueSetWithShuffle・QueueNext・QueuePrev・QueueJump・QueueAdvanceFinished（中で再生開始と IncrementPlayCount を行う）
  - ライブラリ・プレイリスト系:
    - LoadLibrary・RequestInitialLibrary・GetUnifiedLibrary・LoadPlayCounts
    - IncrementPlayCount・SongFinished・SongSkipped
    - GetAllPlaylists・GetPlaylistDetails・GetSituationPlaylists・RequestPlaylistsWithArtwork、およびプレイリストの変更系
    - DeleteSongs・SaveAlbumSongOrder
  - 歌詞: GetLyrics・SaveLrcFile・HandleLyricsDrop
  - アートワーク・スキャン: GetArtworkAsDataURL・SelectAndChangeAlbumArtwork・ScanLibrary・SetLibraryPath
  - 同期（Sync）系、YouTube 系、CD 系、MTP 系（12 個）、正規化系
  - GetPerformanceSnapshot（`ps` を起動する）

### 2. DTO の差分と、ネイティブ版で採る形

| 対象 | 採る形 | 理由と、Go 側で必要な変更 |
|---|---|---|
| Song | LAN `/v1/remote/songs` の形（Mobile の `Song`） | remoteSongsHandler の変換を関数に切り出し、バインディングからも使う。`customOrder` と `syncAvailability`・`syncSource*` を正式な項目にする。Swift 側は `path` を任意項目にする（同期リモート曲には path が無い）。`artwork` オブジェクトは返さず `artworkId` に統一する |
| Album / Artist | Go が返す（§5.2） | 今は renderer と Mobile が別々の規則でまとめている（下記）。Go に集約する |
| Playlist | LAN の `[{name, songIds}]` | id で指定する詳細 API と変更系 API を追加する。照合は `SlashCandidateForms` にそろえる（今のバインディングはパスの完全一致） |
| Situation（おすすめ） | LAN の順序付き配列 | 今のバインディングは順序の無い map を返している |
| Lyrics | LAN の `{found, type, content, translation*}` | 共通の探索関数に切り出して、候補を試す順を一本化する。`lyricsFileBase` を追加する |

### 3. renderer にだけある判断ロジックのうち、Tier 1 の前に Go へ移すもの（優先度: 高）

1. アルバム・アーティストのまとめ方と並べ方（`core/library-model.ts:127-344`、`ui/view-renderer.ts:94-128`）。
   - customOrder → disc → track の順で並べる。
   - YouTube 曲を除外する。
   - アーティストのキーは `albumartist || artist`。
   - アルバム一覧は、ライブラリに初めて現れた順に並べる。
2. id が無いときに path で代用する処理（`library-model.ts:8-111`）。Go の `syncSongMatchKey` と一本化する。
3. 新しいキューのシャッフル既定値と、シャッフル・ループ状態の永続化（`collection-shuffle.ts:33`、`playback-manager.ts:66-91, :458-469, :614-673`）。Go のキューは永続化していない。
4. リモート曲の再生前ダウンロードと、次の 3 曲の先読みの判断（`playback-manager.ts:483-552`）。
5. 歌詞の候補を試す順（`env-setup.ts:206-232`。LAN 側と逆になっている）、LRC の解析と和訳のマージ（`lyrics-translation.ts`）、現在行の判定（ε=0.002 秒。`fullscreen-view.ts:379` だけ ε が無い）、snap と cascade の判定（`lyrics-motion.ts`）。
6. ポーリング結果の巻き戻り抑止（`player.ts:246-259`）。snapshot に世代番号を持たせれば、この仕組み自体が不要になる。
7. artworkId の導出規則の不一致（`now-playing-metadata.ts:13` は 64 桁 hex だけを認め、Go の `hashStemFromArtworkFilename` は `custom_` なども認める）。

Tier 2 以降の候補: YouTube embed のゲイン推定とタップ・unmute の順序（`playback-gain.ts`、`player.ts:690-785`）、embed 再生の開始と再試行、play-song と remote-embed-command の処理。

## Alternatives considered

- 134 メソッドすべてを `uxm_call_async` にする → 軽い getter と setter まで非同期にすると、SwiftUI 側のコードが無駄に複雑になる。区分表に従って使い分ける。
- Mac 専用に新しい DTO を定義する → Mobile の Swift モデルを共有できなくなる（設計書 §4.3）。LAN の形に寄せる。

## Constraints / Gotchas

- **`AudioGetStatus` 系は `p.mu.RLock` を取る**（`pkg/audio/player.go:1458-1483`）。一方で、Play・Seek（ffmpeg を使うデコーダやリモート URL）と SetDevice（PortAudio の再初期化）は、その間ずっと `p.mu.Lock` を握る。そのため、60Hz の `uxm_audio_snapshot` もその間止まる。hot path はロックを取らない形にする（sampleRate・totalSamples・position を atomic で持つ）。
- **`internal/store/store.go:92` の `Save`** は、単一の Mutex を握ったままファイル全体をシリアライズして書き込む。sync に分類した store の読み取りも、大きなライブラリや再生回数の保存中は待たされる。`IncrementPlayCount` は曲送りのたびに全件を再計算して保存する。
- **`setOSNowPlaying`**（`server/os_media_darwin.m:74`）は、呼ばれるたびに NSImage をファイルから読む。ネイティブ版で Swift の MPNowPlayingInfoCenter へ移せば（§5.3）解消する。
- `GetPerformanceSnapshot` は `ps` を起動する。1 秒間隔のポーリングに使ってはいけない（呼び出し元は現状見当たらない）。
- 同期リモート曲には `path` が無い（`app_sync_unified.go:423`）。Mobile の `Song` は `path` を必須にしているので、そのままではデコードに失敗する。
- 未確認: `setOSNowPlaying` と PortAudio の `Stream.Stop` の実際の所要時間、Mobile がアルバムをまとめる前に YouTube 曲を除いているか、Swift の LRCParser と TS の単調化処理が同じか。

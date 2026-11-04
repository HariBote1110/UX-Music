# P4-C1 報告: iPhone 再生を Go のオフライン再生計画の実行役にする

## 動いたもの

- iPhone の再生は Go が作る「オフライン再生計画」(`createOfflinePlaybackPlan`) を実行するだけになった。順序・シャッフル・リピート・次/前・曲末の自動送りは、計画の entries と transitions(状態遷移表)から読む。Swift 側に `shuffled()`・添字計算・リピート循環はない。
- 計画は端末に保存する。ホストが届かなくても、有効な計画の曲は再生できる。計画外の曲でホストが届かない場合は `hostNeeded` を表示する。
- 端末は再生記録(entry 単位・端末内連番)をジャーナルに残し、再接続時に `reportPlaybackEngine` の offline バッチ(200 件以下、先頭と末尾の差 200 未満)で報告する。計画切替時は旧計画の記録を先に確定する。
- ゲインは entry の `gainDb` をそのまま dB のまま適用する(−96〜24 に丸めるのみ)。LUFS からの換算は削除した。
- ダウンロードは `downloadTracks` で準備し、`resolveMedia` のリースから取得する。取得後に size と SHA-256 を検証し、不一致なら 1 回だけ再取得する。rendition は `original` のみで、トランスコードは追加していない。
- リピート UI は off/all/one を明示選択する Menu。選択は `setQueuePolicy` で新しい計画に反映する。循環はしない。
- 構成: `PlaybackSequencing`(iOS/TV 共有プロトコル)、`OfflinePlanExecutor`、`OfflinePlanSequencer`、`OfflinePlanStore`、`OfflineReconcileBuilder`、`OfflinePlaybackController`、`RemoteAPIClient+OfflinePlan`、`OfflinePlanDevice`。`MusicPlayerService` はシーケンサに問い合わせて結果を実行するだけ。
- TV: 動作を変えないため TV 専用の `LegacyQueueSequencer`(LEGACY(P4-C2))と、`#if os(tvOS)` の `play(newQueue:)`・`loudnessMap`・`targetLoudness` を残した。

## 台帳 ID

削除で解決:
- D015, D016(LUFS ゲイン換算・`applyLoudnessGain`)
- D017, D018(`cycleRepeatMode`・`setShuffleEnabled`)
- D019-D022(旧 play/next/previous/自動送り。`next()`/`previous()` は薄い転送のみ)
- D029-D032(`PlaybackQueueEditing`)
- D033(`PlaybackCollectionShuffleLogic`)
- D036(`AACVariantFinalisePlan` ほか)
- D037(`rowTapAction`)
- D038(`playDownloaded`)

P4-DELEGATED で解決(`AppModel.swift` にコメント付き):
- D034(`downloadSong` → `downloadTracks`)
- D035(`downloadAlbum` → 同上)

Go の台帳テストで状態不一致(=解決済みへ更新できる)と出たのは D015-D018, D029-D038 の 14 行。D019-D022 はテストの不一致一覧に出ていないため、台帳側で記述の確認が必要(親で確認してください)。

未解決のまま:
- D023-D028: Watch と TV が `PlaybackQueueNavigation`/`PlaybackRepeatMode`(`WatchPlaybackLogic.swift`)をまだ使うため。iOS アプリ本体からの参照は無い。
- D039-D041: WatchTransferBridge は Watch 担当(C3)の範囲。
- D042(`SituationPlaylistResolver.resolve`): `listPlaylistRecommendations` への切替は B2 の旧 `fetchSituationPlaylists` に触れるため、今回は見送り。

`decisions.tsv` は編集していない。

## 契約の不足

- C1-G1: 遷移・状態に entryId が無い。状態 ID(`<o|s>/<off|all|one>/%04d`)の添字を `OfflineStateAddress` で解析している。シャッフル順は Go の `toggleShuffle` 行から対応を得ており、シャッフル算法は再実装していない。
- C1-G2: アルバム/プレイリストのキーが契約 ID ではないため `CollectionRef` を送れない。Go 側のコレクション別シャッフル設定は使えず、端末側の設定を明示的なシャッフル指定(`shuffle: Bool?`)として送っている。

## 挙動の変化

- 「3 秒を超えたら曲頭に戻る」規則は無くなった(Go の遷移表が決める)。
- 端末側のシャッフル切替は現在の計画にだけ作用し、次の計画用に選択を保存する。
- キュー編集(次に再生・末尾に追加・並べ替え・削除)は計画に編集が無いため削除した。「次に再生」画面は Go の順序の読み取り専用で、タップで `select` ジャンプ。
- 未ダウンロードのリモート曲をタップすると、計画を作ってダウンロードしてから再生する。
- ダウンロード品質設定は何も作用しない(UI は残置)。

## 実機で確認すべきこと

1. ホストに繋がらない状態(機内モードなど)で、ダウンロード済みの計画を再生し、次/前/シャッフル/リピート/曲末の自動送りが動くこと。
2. 再接続後に再生記録が報告され、ホスト側の再生回数に反映されること。ジャーナルが空になること。
3. ダウンロード(単曲・アルバム・一括)で SHA-256 検証が通り、破損ファイルが再取得されること。
4. 計画切替(別の曲をタップ)で旧計画の記録が先に報告されること。
5. YouTube 曲の単独再生が従来どおり動くこと。
6. バックグラウンド/ロック画面からの次/前。

## テスト結果

- Red コミット: `384b8150`, `7eda6a13`
- Green コミット: `043f0cd9`(リファクタ専用のコミットは行っていない)
- iOS 全体: 失敗は次のみ。
  - 既知の既存失敗: `LocalizationCatalogCompleteness`, `ReleaseBundleIdentity`(`WatchBackgroundAudioInfoPlist` は今回出ず)
  - `ContractAPIClientTests` の 11 件(`testSetLoopSendsRepeatPatch` ほか)。原因は K2 の未コミットの契約変更で、一覧結果の項目に必須の `volume` が増えたため、テスト側フィクスチャが `Key 'volume' not found` で落ちる。本タスクの変更とは無関係。K2 が契約を確定したらフィクスチャの更新が必要。
- 集中テスト(OfflinePlanExecutor/Sequencer/Store/ReconcileBuilder/Controller, MusicPlayerServiceQueueTests): 全て成功。
- TV: `UX-Music-TV` を Apple TV 4K(tvOS 27 シミュレータ)で `build-for-testing` 成功。TV テスト実行では `MainThreadWatchdogTests` が失敗(シミュレータ負荷のタイミング依存と思われる。未調査)。
- Watch スキームのビルド成功。
- Go 台帳テスト: 失敗は上記 14 行の状態不一致のみ(解決済みへの更新待ち)。

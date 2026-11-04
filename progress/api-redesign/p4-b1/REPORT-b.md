# P4-B1b Mac の契約移行（残り）

担当 worker の報告を親が保存したもの（worker は報告ファイルを書けなかった）。commit：91534867・12187feb・1a98f6e9・08cdf5da・40b93a42。

## 台帳

| id | 結果 |
|---|---|
| D001 `ordered`・D002 `sortedAlbum` | 削除（`TrackListOrdering` ごと）。曲一覧は `listTracks`、アルバム詳細は `listAlbumTracks` の順 |
| D008 `legacyBands` | 削除。旧 3 band の移行は Go の仕事 |
| D003〜D007（normalise） | 未解消。契約の不足（下記） |
| D013・D014（embed） | 未解消。契約の不足（下記） |

## 移したもの

- 再生：`getPlaybackSession` の現在 entry と音量を使い、起動時に `listPlaybackSessions(target=host)` から現在曲・キュー・shuffle/repeat・音量を復元する。キューは `getQueue(order=play)` の順。アルバムとプレイリストは `replaceQueue` の `CollectionRef` で開始する（アルバムは `getTrack`→`getAlbum`、プレイリストは `listPlaylists` の title 一致。見つからなければ inline の trackIds）。
- 音量の保存は `updateSettings(playback.defaultVolume)`。旧 `volume` 設定は引き継がない。
- 出力は `listOutputs`/`setPlaybackOutput`、EQ は `setPlaybackProcessing`（Go の帯域の周波数・Q はそのままで、有効/無効とゲインだけ差し替える）。旧 `AudioListDevices`・`AudioSetDevice`・`AudioGetCurrentDevice`・`AudioSetEqualizer` は削除した。
- `ContractRoutes` に 10 operation を加えた。テストで `api/openapi.yaml` と全件照合している。`GeneratedLibraryAPI`・`PlaybackProcessingAPI` を新設した。

## 契約の不足

- normalise：`normaliseAudio` は library の trackIds だけを受ける。任意のファイルを渡せない。出力先の `outputGrantId` を発行する手段がない（`selectLocalFiles` は仮実装）。上書き時の `profile` の意味が決まっていない。音割れの事前判定がない。結果が job なので画面を job 読取に変える必要がある。
- embed：`beginEmbedSession` の応答に、`reportEmbedEngine` が必須とする `engineInstanceId`・`authorityEpoch` がない。`localDocumentHandle` から WebView の URL を得る操作がない。音声 tap と unmute の操作がない。
- library の読み：契約の `Track` にローカルパス・customOrder・同期情報がない。そのため library と playlist の読み書きは旧経路のまま。
- `Settings` に置き場のない鍵（`analysedQueue`・`visualizerMode`・`gridDensity`・`youtubePlaybackMode`・`enableEasterEggs` ほか）。
- コレクション別 shuffle 設定：契約は AlbumId/PlaylistId が鍵で、UI は album key と playlist 名が鍵。
- EQ の preamp：契約の `Equaliser` にない。**Mac は旧 `AudioSetEqualizer` を消したので、preamp が送られなくなっている**（Wails は同じ理由で旧経路を残した）。

## 検証

`xcodebuild test`（macOS、全スイート）：908 tests passed、TEST SUCCEEDED。GUI は起動していない。

## 実機で確認すること

起動時の session 復元。shuffle 中の再生順と行ジャンプ。アルバム/プレイリスト再生での shuffle 既定値。曲一覧とアルバム詳細の順。出力の切替と「システムデフォルト」。EQ の on/off・ドラッグ・プリセット（Go の帯域が空だとゲインは送られない）。音量が次回起動に引き継がれるか。

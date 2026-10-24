# ネイティブ Mac 版 UX Sync・リモート曲・サイドカー（第 4 弾 4-C）

## Decision
- 設定に「連携」カテゴリを追加（モバイル連携の QR／URL、LAN サーバー状態、UX Sync 設定シート）。シートは Web と同じ 端末／同期／保存 の 3 タブ。Go の API（`DiscoverSyncDevices`・`StartSyncPairing`／`ConfirmSyncPairing`・`Pull/PushSyncLibraryAssets*`・`SaveSettings`）をそのまま使い、Swift は描画だけ。
- リモート曲: ネイティブ専用の `GetLibrarySongs()` に、同期カタログの曲（`syncAvailability:"remote"`・`syncSource*`・`syncPlayCount`、id は無ければ `sync:<device>:<track>`）を足した。LAN の `/v1/remote/songs` は変えない。
- 再生前ダウンロードは Go のキューで行う（ネイティブは再生順を Go が持つため。Web は画面側の playback-manager で行っている）。リモート曲の番が来たら `DownloadSyncTrack` → キューの項目をローカル曲に置き換え → `LoadLibrary()` → 再生。後続のリモート曲 3 件を `PrefetchSyncTracks` で先読み。失敗時は通知して次へ（一巡で停止、ループ 1 曲でも飛ばす）。進捗は `sync-track-download` {songId,title,state,localSongId?,error?}。
- 自動同期（60 秒周期）でカタログの中身が変わったか曲を取り込んだときだけ `LoadLibrary()` を呼び、両 UI に読み直させる（指紋は更新日時・接続 URL を除いた tracks／displayName）。
- サイドカー: 右ペインのアートワークの右クリックで「このMacでフルスクリーン」「サイドカーに表示」（`ListPairedRemoteDevices`、未接続は無効、同じ端末の再選択で解除）。

## Alternatives considered
- Swift から `GetUnifiedLibrary` を呼ぶ: アートワーク本体を含み、`artworkId` も付かないため不採用。
- 再生前ダウンロードを Swift で行う: LAN リモートや自動送りでリモート曲に来たときに働かないため不採用。

## Constraints / Gotchas
- Web 版も選択曲以降のリモート曲を Go キューへ渡しているので、Go の取得処理は Web 版でも働く。
- `GetPairingURL` と `GetPairingQRDataURL` は呼ぶたびに別の secret を作る（画面の URL と QR は一致しない。Web も同じ）。
- `DiscoverSyncDevices` の結果に `paired` はなく、`ListSyncDevices` とマージする。
- 起動中の UX Music がポート 8765 を使っていると、`TestSyncContactRecoversAndPersistsStalePeerPort` が失敗する（環境要因）。
- エージェントは実機とのペアリング・転送を試していない（ユーザー実機で確認）。

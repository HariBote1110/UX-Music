# P4-B2 報告: iOS/TV 共有通信層の新契約移行

ブランチ: feature/native-mac-bridge（後方互換なし）

## 移したもの

`RemoteAPIClient`（約 29 ファイルが利用）を旧 `/v1/remote/*` から、生成クライアント（UXMAPIClient / UXMAPITypes）経由の新契約へ置き換えた。呼び出し側の公開メソッドはほぼ維持し、DTO と既存モデルの変換は `ContractMapping.swift` の 1 ファイルに集約した。

- 通信: `ContractTransport.swift`。`RemoteLANURLSession`（RFC1918 のプロキシ迂回を維持）上の ClientTransport。Bearer と `X-Request-Id` を付与し、非 2xx は `RemoteAPIError` へ変換。`ClientError` は unwrap して URLError によるホスト切替を維持。
- メディア: `resolveMedia` でリース URL を取得し、リース URL には端末トークンを付けない。
- 画像: 不透明ロケータ `uxmartwork:///<id>` を `RemoteArtworkSource` が解決（画像ローダー 3 箇所を対応）。
- ペアリング: iOS は `redeemPairingInvitation`（招待 ID + 秘密。手入力は `<招待ID>.<秘密>`）、TV は `startPairingSession` + `confirmPairingSession`（招待 ID と確認コードを TV 画面で入力）。トークンは端末側で生成。
- トークン保管: Keychain（`kSecClassGenericPassword`、after-first-unlock、この端末限定）。ホスト・ポート・端末 ID は UserDefaults。旧平文トークンは起動時に削除（移行なし）。`TVServerConfigStore` は `ServerConfigStore` の別名。
- 端末 ID: `DeviceIdentity.deviceId` に `dev_` 接頭辞（契約要件）。
- 再生観測: `PlayObservationLedger` が端末ごとの永続連番と決定的な `obs_` ID を生成し、再送を冪等化。
- TV リレー: `relayRequest()` が async になり、`createRelay` のリース URL を使う（`TVRelayPlaybackController` を対応）。

## 操作対応表

| アプリの機能 | 契約操作 |
|---|---|
| 疎通・名前 | `getIdentity` |
| 認可確認（旧 state ポーリングの代替） | `getCapabilities` |
| 曲一覧 | `listTracks` + `listAlbums`（アルバム名を結合） |
| ラウドネス | `listLoudness`（integratedLufs） |
| 歌詞 | `getLyrics` |
| デスクトップのプレイリスト | `listPlaylists` + 項目取得 |
| 再生コマンド | `commandPlayback`（expectedRevision、revision_conflict は 1 回再試行） |
| 曲を指定して再生 | `replaceQueue` → `play`（セッションが無ければ作成） |
| キュー取得 / シャッフル・ループ / ジャンプ | `getQueue` / `setQueuePolicy` / `jump`（entryId） |
| 音源・ジャケット取得 | `resolveMedia`（リース URL） |
| YouTube 解決・登録 | 解決ジョブ（202）を `getJob` で待ち、`registerYouTube` |
| 再生回数 | `appendPlayObservations` |
| TV リレー | `createRelay` |
| ペアリング | iOS: `redeemPairingInvitation` / TV: `startPairingSession`, `confirmPairingSession` |

## LEGACY 残り（`LEGACY(P4-B2)` タグ付き、`LegacyRemoteHTTP.swift` に隔離）

- `GET /v1/remote/state`: コントローラー向けの現在曲・再生位置・サイドカー指示を読む契約操作が無い（イベントストリームのみ）。リモート画面、サイドカー、TV リレーバナー、TV 制御で利用。
- `POST /v1/remote/command`: TV 自身の制御サーバー（`TVRemoteControlServer`、C2 で撤去予定）向けのみ。
- `GET /v1/remote/situation-playlists`: 推薦バケット一覧はあるが中身の曲を読む操作が無い。
- `GET /v1/remote/file?stream=aac`: 契約のメディアプロファイルは `original` のみで、ライブトランスコードが無い。TV の cache miss 時のストリーム先行再生（C2 の対象）。

TVRemoteControlServer.swift は対象外のため未変更。

## テスト・ビルド結果

- iOS / TV / Watch の 3 スキームとも generic simulator ビルド成功。
- 契約クライアントテスト（約 40 件）、Keychain・ServerConfigStore、フェイルオーバー、接続リゾルバ、TV ペアリング各テストが合格。TV スイートは全件合格（並列テスト無効）。
- iOS フルスイートの失敗は 3 件で、いずれも本作業と無関係の既存不具合: `LocalizationCatalogCompletenessTests`（カタログのキー "1" と Watch 側）、`ReleaseBundleIdentityTests`（バンドル ID が xcconfig 変数化されている）、`WatchBackgroundAudioInfoPlistTests`。
- 最終 grep: iOS/TV ソースの `/v1/remote/`、`pairing/start|confirm` は LEGACY タグ付き行と TVRemoteControlServer.swift のみ。

## 実機で確認が必要なこと

1. PC とのペアリング（iOS の QR/手入力、TV の招待 ID + 確認コード）と、再起動後も Keychain のトークンで接続できること。
2. リモートファイル再生（リース URL による再生・ダウンロード、ジャケット表示）。
3. TV での YouTube リレー受信（`createRelay` のリース URL でのストリーム開始）。
4. 切断時のホスト切替と、旧バージョンからの更新時に再ペアリングが促されること。

# P3-C3 契約・保存追補の引継ぎ

契約と生成 DTO を更新した。公開操作の追加・削除、scope・transport の変更、collection の追加はない。既存 Go 型名を維持し、`FileSelection.cancelled` と `DiscMetadataSearchResult.releasesPageRef` は削除した。実際のサービスの採用は以下の P3-RF2 作業として分ける。

## パッケージ別の変更と採用

### internal/deviceservice

| 決定 | 契約の変更 | 採用単位・P3-RF2 の作業 |
|---|---|---|
| 1 | NetworkStatus に任意 spkiFingerprint / interfaces / peers。NetworkInterface は name / addresses、NetworkPeer は deviceId / addresses / SPKI / reachable と任意 lastSeenAt。pin は既存の padding なし base64url SPKI SHA-256 | P3-17。ホスト TLS identity、interface 列挙、PeerAuthorisationRecord から公開射影を作る。token / secretRef / path を漏らさないことを検証する。今回は各欄を未設定のままとした |
| 2 | SidecarAssignmentSet.primaryReceiverDeviceId を任意化。省略が解除。読取・保存側は元から任意 | P3-17。既存実装の空値→解除の分岐を利用できる。x-go-type-skip-optional-pointer で既存 Go DeviceId 型を維持した。公開境界で省略→nil 応答・保存を通す統合テストを追加する |
| 3 | mDNS は schema 変更なし | P3-17。TXT `spki=<fingerprint>` を広告し、発見した pin を QR / pairing の pin と照合する。広告値だけを信頼の根拠にしない |

### internal/officialyoutube

| 決定 | 契約の変更 | 採用単位・P3-RF2 の作業 |
|---|---|---|
| 4 | YouTubeThumbnail（HTTPS URL / width / height）と YouTubeResolutionResult の任意 thumbnails、最大8件 | P3-12。oEmbed / 公式 Data API のサムネイルをそのまま返し、公式 URL を表示する。画像の artwork import は実装しない。既存 artwork unavailable の扱いと thumbnails の取得可否を分ける。今回は thumbnails は未設定 |

### internal/platformservice

| 決定 | 契約の変更 | 採用単位・P3-RF2 の作業 |
|---|---|---|
| 5 | FileSelection.cancelled を削除。status は selected / cancelled / timedOut | P3-11。コンパイル修正として cancelled boolean の設定とテスト参照を status 比較に置換した。既存 timeout 処理はまだ cancelled を返す。P3-RF2 は timeout と明示取消しを分け、timeout テストの期待 status を timedOut にする |
| 5 | Dependency.problem に任意 enum（notFound / notExecutable / versionUnsupported / probeFailed） | P3-11。probe の結果を enum に正規化する。パス・生エラーを DTO に足さない。今回は未設定 |

### internal/mtpservice

| 決定 | 契約の変更 | 採用単位・P3-RF2 の作業 |
|---|---|---|
| 6 | listMtpStorages の operation / MtpStorageQuery / ListMtpStoragesQuery / Request に entries と同じ cursor / limit / snapshotRevision / filter / sort | P3-09。現行の全件1ページから、principal・session・世代に結合したページへ移す。既定100、最大200。未対応 filter / sort を黙って無視しない |
| 6 | MtpTransferPlanCreate.trackIds（最大5000）と任意 target（storageId 必須、folderEntryId 任意） | P3-09。library track を locator で解決し、指定 storage / folder に転送する。folderEntryId の省略は storage root。target 全体の省略時の扱いは既存 grant 経路を含め採用時に検証する。今回の service は新欄をまだ利用しない |
| 6 | duplicatePolicy と unmatchedReason の既存型付き enum は維持。MtpPlanItemResult.duplicateReason に alreadyOnDevice / nameConflict を追加 | P3-09。計画の skip / conflict 理由を新欄へ設定する。既存の JobItem.error は失敗の ApiError として使う。今回は duplicateReason は未設定 |

### internal/discservice

| 決定 | 契約の変更 | 採用単位・P3-RF2 の作業 |
|---|---|---|
| 7 | DiscMetadataSearchResult の releasesPageRef を必須 releases 配列（最大25）へ置換。DiscRelease は releaseId / title / artist / trackCount / provider、任意 year | P3-10。コンパイル修正では存在しない URL の生成を削除し、空 releases を設定した。候補本体は従来どおり私有検索結果に残る。P3-RF2 は既存の候補順と重複排除を維持して最大25件を公開要約へ変換し、provider と artist を原資料から設定する |
| 7 | DiscMetadata の任意 revision と DiscTrack の任意 title | P3-10。内部 selection revision と Candidate.Titles を契約へ移す。TrackMetadata に title はなかったので DiscTrack のみに追加した。今回は両欄を未設定 |

### internal/syncprotocol・internal/syncrunner

| 決定 | 契約・保存の変更 | 採用単位・P3-RF2 の作業 |
|---|---|---|
| 8 | SyncCheckpointRecord に必須 kind（snapshot / pullCursor / pushCursor）、任意 cursor / direction（pull / push） | P3-18 / P3-08。保存 producer に kind を追加した。それ以外の cursor の保存先はまだ従来の永久 Receipt。P3-RF2 は新欄から再起動復元できるようにして `pull:<peer>` 等の ID 規約と cursor 用 Receipt を廃止する。cursor は opaque な文字列 |
| 8 | SyncSnapshot と SyncSnapshotPage の任意 originWatermarks、各項目は originDeviceId / sequence | P3-18 / P3-08。固定 snapshot に既に含む origin ごとの上限を作成・保存・全ページに返す。ローカル method で entity / provenance / marks を原子的に import し、marks 後の delta を取得する。新しい公開操作はない。未設定の snapshot で圧縮済み履歴を回復したとは扱わない。SyncEntity に changeId / payloadHash を捏造しない |
| 8 | JobItemResult に SyncTransferItemResult。peerDeviceId / direction / imported / deferred / rejected、任意 pauseReason / rejections（最大50、entityId / code） | P3-08。私有 archive の件数・停止理由・拒否要約を公開 JobItem.result に設定する。全件 archive の保持は別に扱う。今回は新 variant の生成だけ |
| 8 | JobItemResult に SyncProposalItemResult。entityId、任意 appliedOwnerRevision / cancelOutcome | P3-08。owner 適用後の revision と取消し結果をこの variant へ設定する。cancelOutcome は Job と同じ3値。今回は未採用 |
| 8 | SyncPauseReason を共通 enum にし SyncRunResult と転送項目が参照 | P3-08。HEAD には指定にある既存 enum がなく自由文字列だった。現実装の peerUnreachable / insufficientStorage / cancelled を採用。Go は string alias で既存代入を維持し、wire は enum で検証 |
| 8 | asset 未着 track は振舞いの変更、schema 追加なし | P3-18 が locator のない catalogue replica と provenance を直ちに保存し、P3-08 / P3-13 が媒体を別途取得する。現 syncprotocol はまだ asset 不足 track を deferred にするので、P3-RF2 で変更する。契約に missingAsset 専用 deferred 理由は存在せず、参照 track 不足の observation 等に必要な deferred status は維持 |

### internal/relayservice

| 決定 | 契約の変更 | 採用単位・P3-RF2 の作業 |
|---|---|---|
| 9 | RelayCreate には LeaseTTL 入力がなかったため削除なし。MediaLease.ttlSeconds=300 は維持。readRelay の説明と RelayStreamDescriptor の任意 lease を追加 | P3-14。media.read を持つ primary receiver に descriptor 読取で新 lease を発行する。旧 lease は自然失効させる。lease token だけで新 lease を発行しない。独立 renew 操作は作らない。内部 Options.LeaseTTL は今も設定可能なので300秒に固定する。今回は lease 欄を未設定 |
| 9 | eventWatermark の schema は変更なし | P3-16。repository ChangeLog sequence を正本にして Broker を揃える |

### internal/storage・tools/apigen・api

| 決定 | 変更 | 採用単位・P3-RF2 の作業 |
|---|---|---|
| 8 | SyncCheckpoints → SyncCheckpointRecord、SidecarAssignment → SidecarAssignmentRecord の既存 Schemas 登録を維持し、layout.go に kind / cursor / direction の保存規約を記載 | P3-08 / P3-18。collection の追加・変更なし。再構築中のため旧保存値の互換処理は追加していない |
| 1〜10 | OpenAPI、Go / TypeScript / registry / C fingerprint / Swift package 入力を apigen で再生成。新旧 DTO の往復、内部性・公開非参照、collection 対応、上限・enum を検証 | P3-16。Swift の型生成・ビルドと全 transport のシリアライズをホストで検証する。既存 Go の型名・トップレベル関数名の削除がないことも HEAD と比較済み |

## P3-16 の作業

| 元の依頼 | 合成で行うこと |
|---|---|
| Round C / D / E の公開イベント | JobDefinition / JobItems を含む entity の ChangeLog は P3-INF が基盤で補う。P3-16 は jobs.progress / completed を通知し、private JobDefinition / PairingSecrets / ReplicaProvenance / Receipt の生 JSON を公開しない射影を検証する |
| eventWatermark | Broker と snapshot / list の watermark を repository ChangeLog sequence に統一し、再接続・再起動・圧縮時の整合を確認する |
| pairing / device | 共通 SecretStore の配置・権限・バックアップ、TLS identity、安定した host ID、mDNS の pin を接続。P3-07 の host 全体60回/分制限も既存依頼どおり確認する |
| platform / MTP / CD | GrantIssuer、Runtime / Instance / Visualisation / Shutdown、実 FreeSpace、DiscBackend / metadata source を接続。pkg/mtp.Manager の複数機器対応を確認する |
| media | P3-INF の DeleteBlob と Promote / 排除ロックを採用し、LeaseChecker / WithLeaseGuard / Touch / queue 認可、evicting 起動時照合・孤立 blob 回収を接続する |
| relay | RelaySource / LeaseVerifier の readRelay 振分け、SessionClosed / SourceChanged / RevokeSubject / RevokeGeneration / Close hook、descriptor の認証済み再取得と古い lease の自然失効を確認する |
| sync | RunAuto を定期処理と peer 発見時に起動。Notifier / Cancel を持つ Jobs wrapper と適用後取消し hook、snapshot import、catalogue と媒体の分離を接続する |
| 共通 HTTP | P3-13 / P3-17 の PinningClient を共通化して失効・pin 不一致を検証する |
| Phase 4 | push 前 transcoding、playlist entry 転送、期限切れ upload 再作成、relay registry / Receipt の保持上限を引き継ぐ。今回の契約で解決したとは扱わない |

## 検証・制約

TDD の変更ファイル、コマンド、実出力、分割コミット案は [REPORT.md](REPORT.md)。指定受入の結果も同書に記載する。git commit と依存更新は行っていない。P3-INF 所有の internal/jobs / internal/uploadservice / internal/media、server/** は編集していない。

ホストでは Swift package の build plugin による生成とビルド、新 union と省略値の decode、実機 CD / MTP / mDNS / TLS、合成後の snapshot 回復・媒体取得・lease 更新・イベント配送を検証する。Swift / Xcode / Simulator と既知の server 単体赤テストは実行していない。

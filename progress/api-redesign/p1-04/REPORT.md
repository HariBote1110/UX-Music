# P1-04 一回移行の実装・検証記録

## 実装範囲

変更は `internal/migration/**` のみ。アプリへの接続、他担当ディレクトリ、契約、生成物、go.mod/go.sum、git の書込みは行っていない。実ユーザーデータは参照していない。

- `legacy.go`: Plan / Apply、入力の読込み・digest、バックアップ、移行記録、単一 commit、冪等性。
- `identities.go`: Track / Album / Artist / Playlist、画像、出自、コレクション設定、選曲統計。
- `history.go`: イベントの解決・重複検査、receipt、累積 base、旧履歴・由来別スナップショット。
- `settings.go`: 型付き設定、端末・秘密情報、ライブラリ root。
- `device_preferences.go`: A05 用の一回輸入口。Go の target 設定を優先し、初回の receipt を保存する。
- `migration_test.go` / `edge_cases_test.go` / `testdata/legacy/**`: 合成入力と検証。

入力形式の根拠は `server/app_playlist.go`、`app_sync.go`、`app_sync_auto.go`、`app_sync_unified.go`、`app_sync_assets.go`、`app_collection_shuffle.go`、`app_scanner.go`、`app_queue.go`、`internal/scanner/scanner.go`、`internal/scanner/artwork.go`、`internal/playlist/playlist.go`、`src/renderer/js/ui/settings/settings-keys.ts`。A05 は `MusicPlayerService.swift` の UserDefaults の repeat / shuffle 保存を確認した。

## TDD 記録

### Red: 初期テスト

追加ファイル: `migration_test.go`、`testdata/legacy/**`。台帳ケースは `api/fixtures/manifest.json` の Field / Schema / Pointer から59件を列挙する。保存スキーマへの参照を辿り、同名の別プロパティを誤って検証しない。CredentialStore は共有 layout の端末別 CredentialRecord から組み立てる論理投影として検査する。

実行:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/migration -count=1
```

出力:

```text
# ux-music-sidecar/internal/migration [ux-music-sidecar/internal/migration.test]
internal/migration/migration_test.go:36:30: undefined: Result
internal/migration/migration_test.go:58:9: undefined: Plan
internal/migration/migration_test.go:63:70: undefined: schemaFor
internal/migration/migration_test.go:83:26: undefined: Plan
internal/migration/migration_test.go:90:121: undefined: Plan
internal/migration/migration_test.go:97:9: undefined: Apply
internal/migration/migration_test.go:98:35: undefined: schemaFor
internal/migration/migration_test.go:105:13: undefined: Apply
internal/migration/migration_test.go:109:68: undefined: Apply
internal/migration/migration_test.go:116:9: undefined: Apply
internal/migration/migration_test.go:116:9: too many errors
FAIL ux-music-sidecar/internal/migration [build failed]
FAIL
```

コミット案: `test: 旧データ移行の台帳・原子性・冪等性テストを追加`

### Green: 最初の実装

追加ファイル: `legacy.go`、`identities.go`、`history.go`、`settings.go`。テストの整形も実施。最初のスキーマ検証で必須 Cursor の空文字が失敗し、保存用の非公開参照へ修正した。

上記と同じコマンドの出力:

```text
ok  ux-music-sidecar/internal/migration  3.086s
```

コミット案: `feat: 旧ユーザーデータの一回移行を単一トランザクションで実装`

### 追加の Red → Green

追加・更新: `edge_cases_test.go`、`device_preferences.go`、既存の実装・テスト。

既存 base、同時刻の複数履歴、ID / sequence 衝突、無効日時、未知種別、秘密情報の回収、native 設定輸入、画像配置を検査した。失敗を確認してから修正した主な追加ケースと出力は以下。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/migration -run 'TestMigrationWebPArtwork|TestMigrationPlanDeterministic' -count=1
```

```text
--- FAIL: TestMigrationWebPArtwork (0.00s)
    edge_cases_test.go:301: scanner WebP artwork rejected
--- FAIL: TestMigrationPlanDeterministic (0.01s)
    edge_cases_test.go:318: same files produced different prospective entities
FAIL
FAIL ux-music-sidecar/internal/migration 0.426s
FAIL
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/migration -run TestMigrationPreservesOriginalNumbersAndUnknownValues -count=1
```

```text
--- FAIL: TestMigrationPreservesOriginalNumbersAndUnknownValues (0.00s)
    edge_cases_test.go:452: legacy numbers rounded to float32
FAIL
FAIL ux-music-sidecar/internal/migration 0.412s
FAIL
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/migration -run 'TestDevicePreferenceExistingGoDefaults|TestMigrationNoOpAfterLaterChanges' -count=1
```

```text
--- FAIL: TestDevicePreferenceExistingGoDefaults (0.09s)
    edge_cases_test.go:489: no receipt when Go defaults took priority
FAIL
FAIL ux-music-sidecar/internal/migration 0.617s
FAIL
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/migration -run 'TestMigrationBackupInsideLegacyDirectory|TestMigrationMarkerRequiresBaseRoot' -count=1
```

```text
--- FAIL: TestMigrationBackupInsideLegacyDirectory (0.07s)
    edge_cases_test.go:546: backup must be outside legacy input directory
--- FAIL: TestMigrationMarkerRequiresBaseRoot (0.00s)
    edge_cases_test.go:563: migrated marker silently erased missing count base
FAIL
FAIL ux-music-sidecar/internal/migration 0.487s
FAIL
```

空 TrackId の旧イベントが path を trackId に使う形式も追加検証した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/migration -run TestMigrationRepairsMissingTrackReferences -count=1
```

```text
--- FAIL: TestMigrationRepairsMissingTrackReferences (0.00s)
    edge_cases_test.go:582: missing track ID reference not repaired
FAIL
FAIL ux-music-sidecar/internal/migration 0.417s
FAIL
```

旧 writer の path fallback に限って一意な参照を修復し、その対応を同一 commit に保存した。修正後は以下の最終 race 実行に含めて検証している。

全件の再実行:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/migration -count=1
```

```text
ok  ux-music-sidecar/internal/migration  4.547s
```

コミット案: `fix: 移行の再実行・既存base・端末設定輸入の境界条件を保護`

### Refactor: 保存処理と決定的な出力の整理

変更: `legacy.go`、`settings.go`、`identities.go`、`history.go` と対応するテスト。保存 collection 名を定数へ集約し、issue の列挙順を固定。バックアップを一時ファイル → chmod 0400 → fsync → rename → directory fsync に統一した。初回結果は移行記録に保存し、後の更新・削除から独立して再取得する。

以下の最終受入コマンドを実行。全て終了コード0。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/migration -run 'TestMigrationAllFields|TestCodeOnlySettingsMigration|TestMigrationRootsAtomicity|TestMigrationIdempotency' -count=1
```

```text
ok  ux-music-sidecar/internal/migration  4.027s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/migration -count=1 -race
```

```text
ok  ux-music-sidecar/internal/migration  10.217s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/migration
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./internal/migration
```

出力なし、終了コード0。

コミット案: `refactor: 移行の保存境界と決定的な出力を整理`

## 決定事項に明記されていなかった選択

- digest は名前順の入力を、名前長・名前・byte長・bytes の長さ付き形式で SHA-256 化する。JSON の空白差も変更として扱う。M3U8・参照用画像も入力に含める。
- root の空ファイルは旧 store adapter と同じく欠損相当。非空の不正 JSON、不正 root 形、読取り失敗は移行全体を中止する。有効な旧 base marker に対応する base root が欠けても中止する。
- 現行 scanner の type 省略は file。不明な明示 type は新 Track を作らず、issue と元入力の読取り専用コピーに隔離する。
- Album は現行コードと同じく trim / 小文字化した旧 album grouping を使い、原文 title を保持する。album artist の不一致は issue。customOrder の同値は旧順を保ち、欠損側を disc / track / 旧順で並べる。
- year 0 / 不正年は releaseDate を省略し、原値を issue と backup に保存する。現契約の releaseDate は nullable ではないため、JSON の null を保存すると検証に失敗する。
- 空 TrackId、local DeviceId、履歴・出現位置・root 等の新規レコードにも入力由来の決定的キーを使用する。既存 local TrackId / dev_ DeviceId は保持する。
- `syncCachePolicy` は mirror → manual、selective → lru。旧 selective は最終アクセス時刻を使うため。`syncPreferredFormat` は original / mp3_320 を保持し、実行可否の広告はホスト側に委ねる。
- `importMode` の balanced / performance は旧 UI で CPU 使用方針を表す。copy / reference へ意味を捏造せず、copy と issue を保存する。
- 旧 browser の hiddenDeviceIds は `Migrator.OutputIDs` に対応があるものだけを移す。未解決値は issue に保持する。
- Plan の秘密参照は `pending:<deviceId>`。Apply は注入された SecretStore を使い、省略時は backupDir/.secrets を使用する。旧 token は失効・scope 空・世代0で保存する。新しい365日 credential を発行する処理は本 unit に含めない。
- 由来不明、又は local 累積値と重なる remote count は隔離し加算しない。由来別日時は発生位置と原値を保存し、履歴 stream では unresolved / baseCovered として区別する。
- A05 の UserDefaults はホストの JSON ファイルには存在しないため、独立した `ImportDevicePreferences` を用意した。target の本人確認・移行期間の制限は呼出側の責務。
- 保存DTOに必須な PageRef は `migration:<resource>` の非公開参照、snapshotRevision 0 を持つ。公開 cursor は application 側で再作成する。
- バックアップの専用サブディレクトリは入力列挙に含まれないため、legacyDir 配下に置いても再実行できる。

## 他担当への依頼

### 共有 storage 担当・P1-10

`AdditionalSchemas` にある以下の collection と契約 schema の対応を共有 layout に追加してほしい。

| collection | schema |
|---|---|
| assets | Asset |
| artworkAssociations | ArtworkAssociation |
| artworkDescriptors | ArtworkDescriptor |
| remoteArtworkAvailability | ArtworkAvailability |
| selectionStatistics | SelectionStatistic |
| observations | PlayObservation |
| legacyHistory | LegacyHistoryEntry |
| legacyHistoryReferences | LegacyHistoryReference |
| legacyOriginCountBases | LegacyOriginCountBase |
| legacyOriginHistory | LegacyOriginHistoryEntry |
| collectionPreferences | CollectionPreference |
| playlistEntries | PlaylistEntry |
| libraryRoots | LibraryRoot |
| libraryRootLocators | FileLocator |
| devicePlaybackDefaults | LegacyDevicePreferenceImport |

画像ファイルは backupRef と IDMappings の `artworkFile:<assetId>` で解決する。playlist entry の親IDは `playlistEntryParent:<entryId>` に保存する。旧ファイル名に依存する参照を公開側に戻さないこと。

### P1-01（契約担当）

現契約の additional properties が許可する範囲で、生成DTOを埋め込んだ保存用構造体を使用している。全保存値は現契約で検証を通るが、次の情報は生成DTOだけでは保持できない。正式な x-internal schema への追加を依頼する。

1. `CredentialRecord.secretRef`。現行生成型は tokenHash のみ。実装では secretRef / needsPairing / legacyPeerAddress を追加している。
2. `MigrationCommit` の初回結果・適用revision・ID対応・backupRef。再実行でアプリによる更新・削除の影響を受けず元結果を返すため、entities / historyAppends / observationReceipts / appliedRevision / idMappings / backupRef を保存する。
3. `ReplicaProvenance` の未検証画像名、由来別 count / history の trackId・隔離状態・原値、Device の未信頼旧アドレス・needsPairing。sha256 不明の remote rendition は捏造せず、取得前の私有情報として保存する。
4. `Track.durationSeconds` / `SelectionStatistic.score` は Go 生成型が float32。実装は同じ JSON number の float64 を重ねて保存して原値を保持する。`format: double` を付けてほしい。
5. `SelectionStatistic.lastSkippedAt` が必須。score だけの旧データでは日時を捏造せず、原レコードを issue / backup に保持する。日時を任意にする必要がある。
6. `TrackMetadata.releaseDate` は省略可能だが null は許可しない。台帳の「null」を JSON の literal null として要求する場合は nullable 化が必要。
7. `library.importPolicy` の copy/reference は旧 importMode のCPU使用方針と意味が異なる。必要なら専用の型付き CPU 方針を追加してほしい。

### モジュール担当

追加モジュールは不要。go.mod / go.sum は変更していない。

## ホストで確認する項目と残るリスク

- アプリを停止した複製ユーザーデータでリハーサルし、元ファイル不変、全入力コピーの一致・0400、曲ID / 台帳値 / 件数 / 履歴 / playlist参照を照合する。
- P1-10 は旧 store の legacy mirror がある非zero revision でも同じ Repository を注入し、移行後に旧保存処理を再開しない。bootstrap 接続そのものは本 unit の対象外。
- ホストの共有 SecretStore と出力ID対応を `Migrator` に注入する。A05 の本人認証・移行期間、pin付き再ペアを統合時に確認する。
- 実際の電源断・容量不足・fsync失敗・OSの秘密ストアを確認する。repo commit の確定が不明な場合は参照中の secret を消さないため、未参照 secret が残る可能性がある。後処理を統合側で行う。
- WebP は RIFF 長・chunk境界・画像フレームヘッダーとSHA-256を検査する。画像ビットストリーム全体のデコード検査はしないため、ホストで実画像の再生確認が必要。
- 元入力、変換結果、初回結果の保存により、大きな入力ではメモリとDB容量を使う。実データ規模で計測する。
- 現契約で表現できない値は issue / backup に残る。特に日時のない選曲score、CPU使用方針、未解決出力IDは、契約・ホスト対応後の救済が必要。
- root全体のビルド、Swift、シミュレーター、GUI 接続は本 unit では実行していない。担当 package の build / test / race / vet は実行済み。

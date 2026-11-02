# P1-04 契約追補への追従

MigrationCommit に appliedRevision・backupRef・summary を保存し、全 ID 対応を MigrationIdMapping として同一トランザクションへ含める。再実行時は要約と対応行から結果を返し、entity・history・receipt の全文コピーを保存・再返却しない。

## Red

変更: `migration_test.go`。要約の実件数、全対応行の保存、公開 Device から旧アドレスの分離、再実行時の全文リプレイ禁止、日時なしの score 保持を検証した。既存 TestMigrationStoredSchemas の検証は緩めていない。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/migration -run 'TestMigrationAmendedStorage|TestMigrationStoredSchemas|TestMigrationIdempotency|TestSelectionScoreWithoutTimestamp' -count=1
```

出力（終了コード1）:

```text
--- FAIL: TestMigrationStoredSchemas (0.25s)
    migration_test.go:289: migrations/migration_1bbf7822f17f2b3446623fb0488f961434991f29f54b55a32224b9b1b5024f57: Error at "/summary/entityCounts": Value is not nullable
        Schema:
          {
            "additionalProperties": {
              "maximum": 9007199254740991,
              "minimum": 0,
              "type": "integer"
            },
            "type": "object"
          }

        Value:
          null
--- FAIL: TestMigrationIdempotency (0.15s)
    migration_test.go:336: re-run replayed entity or history copies
--- FAIL: TestMigrationAmendedStorage (0.14s)
    migration_test.go:460: marker contains entity copies
    migration_test.go:463: incomplete summary: {AppliedRevision:1 BackupRef:/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/TestMigrationAmendedStorage1164650135/003/migration_1bbf7822f17f2b3446623fb0488f961434991f29f54b55a32224b9b1b5024f57 CompletedAt:2026-11-02 08:44:52.104361 +0000 UTC InputDigest:1bbf7822f17f2b3446623fb0488f961434991f29f54b55a32224b9b1b5024f57 Issues:[{Field:A04g Kind:invalid LegacyValue:0x14000647920 Resolution:defaultVolume clamped to [0,1]} {Field:importMode Kind:invalid LegacyValue:0x14000647930 Resolution:typed default: copy} {Field:A04b Kind:ambiguous LegacyValue:0x14000647940 Resolution:converted GiB to minimumFreeBytes using floor(value * 1024^3)} {Field:hiddenDeviceIds Kind:ambiguous LegacyValue:0x14000647950 Resolution:no verified OutputId mapping; legacy reference archived} {Field:F35 Kind:removed LegacyValue:0x14000647960 Resolution:removed; original retained only in read-only backup} {Field:youtubePlaybackMode Kind:removed LegacyValue:0x14000647970 Resolution:removed; original retained only in read-only backup} {Field:A04f Kind:missing LegacyValue:0x14000647980 Resolution:root locator retained as unavailable} {Field:F36 Kind:removed LegacyValue:0x14000647990 Resolution:legacy credentials revoked and archived in SecretStore; TLS-pinned re-pairing required} {Field:F25 Kind:removed LegacyValue:0x140006479a0 Resolution:unofficial provider endpoint removed; original only in backup} {Field:F55 Kind:removed LegacyValue:0x140006479b0 Resolution:legacy artwork endpoint removed; resolve verified assets} {Field:F02 Kind:missing LegacyValue:0x140006479c0 Resolution:locator retained; local audio unavailable} {Field:F31 Kind:missing LegacyValue:0x140006479d0 Resolution:remote artwork names retained in ReplicaProvenance; verify hash on acquisition} {Field:F56 Kind:missing LegacyValue:0x140006479e0 Resolution:remote artwork names retained in ReplicaProvenance; verify hash on acquisition} {Field:F57 Kind:missing LegacyValue:0x140006479f0 Resolution:remote artwork names retained in ReplicaProvenance; verify hash on acquisition} {Field:F07 Kind:invalid LegacyValue:0x14000647a00 Resolution:releaseDate unknown; original year archived} {Field:F31 Kind:missing LegacyValue:0x14000647a10 Resolution:remote artwork names retained in ReplicaProvenance; verify hash on acquisition} {Field:F56 Kind:missing LegacyValue:0x14000647a20 Resolution:remote artwork names retained in ReplicaProvenance; verify hash on acquisition} {Field:F57 Kind:missing LegacyValue:0x14000647a30 Resolution:remote artwork names retained in ReplicaProvenance; verify hash on acquisition}] MigrationId:migration_1bbf7822f17f2b3446623fb0488f961434991f29f54b55a32224b9b1b5024f57 SchemaVersion:1 Summary:{EntityCounts:map[] HistoryAppends:0 Issues:0}}
    migration_test.go:470: counts: map[albums:2 artists:3 artworkAssociations:1 artworkDescriptors:1 assets:2 collectionPreferences:2 credentials:1 devices:2 fileLocators:1 fileProvenance:1 legacyCountBases:3 legacyHistory:3 legacyHistoryReferences:1 legacyOriginCountBases:2 legacyOriginHistory:3 libraryRootLocators:1 libraryRoots:1 localIdentity:1 migrations:1 observations:1 playlistEntries:2 playlists:1 remoteArtworkAvailability:1 replicaProvenance:2 selectionStatistics:1 settings:1 trackStatistics:3 tracks:3 uiPreferences:1] != map[]
    migration_test.go:472: mapping rows=0 want=22
--- FAIL: TestSelectionScoreWithoutTimestamp (0.00s)
    migration_test.go:493: missing collection selectionStatistics
FAIL
FAIL	ux-music-sidecar/internal/migration	0.931s
FAIL
```

コミット案: `test: 移行要約と対応行の保存および再実行契約を検証`

## Green

変更: `legacy.go`、`settings.go`、`identities.go`、`history.go`、`migration_test.go`、`edge_cases_test.go`。生成型へ保存項目を接続し、要約と対応行を保存した。追補で変わった冪等結果に合わせ、後続更新後の再実行テストも全文比較から要約比較へ更新した。

最初の全パッケージ検証では、旧仕様の全文比較が1件残っていた:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/migration ./internal/jobs ./internal/events -count=1
```

```text
--- FAIL: TestMigrationNoOpAfterLaterChanges (0.16s)
    edge_cases_test.go:525: no-op did not return original migration result
FAIL
FAIL	ux-music-sidecar/internal/migration	5.133s
ok  	ux-music-sidecar/internal/jobs	5.812s
ok  	ux-music-sidecar/internal/events	1.875s
FAIL
```

上記テストを追補仕様へ更新後:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/migration -count=1
```

出力（終了コード0）:

```text
ok  	ux-music-sidecar/internal/migration	5.446s
```

コミット案: `fix: 移行要約と ID 対応を原子的に保存して再実行を復元`

## Refactor

変更: `legacy.go`、`settings.go`、`identities.go`、`history.go`、`device_preferences.go`、`migration_test.go`、`edge_cases_test.go`、本書。コレクション名とスキーマ表を storage に統一した。duration・score と秘密参照・旧端末・出自は生成型を使い、保存用オーバーレイを除去した。クラッシュ試験にも対応行の原子性を追加し、後続更新後の再実行で repository revision が進まないことを確認した。

検証コマンド・出力は下記の最終検証を参照。

コミット案: `refactor: 移行保存を共通レイアウトと生成型へ統一`

## 判断・制約・ホスト確認

- 要約の entityCounts は対応行とマーカー自身を含む、同一 commit の全 EntityChange 件数。historyAppends は append 件数、issues は詳細リストの件数とした。
- 対応行の ID は migrationId と従来の種別付き識別子を `/` で連結する。レコードの kind と legacyKey は最初の `:` で分割し、残りの `:` を含む旧キーを保持する。
- 再実行時の Result は Migration.Summary・Issues・IDMappings・Revision・BackupRef・AlreadyApplied を保持する。Entities・Appends・Receipts は空とする。入力 digest の照合だけで既存マーカーを返し、Plan は再実行しない。
- 初回は入力を再読して Plan を作る。途中で digest が変わった場合は保存前に拒否する。
- CredentialRecord は生成型の secretRef と needsPairing を使う。旧アドレスは LegacyDeviceRecord のみに保存する。
- ReplicaProvenance の unverifiedArtworkName には旧 full 名、originCountRaw には JSON 表現の count を保存する。元の artwork と count/history は originalValue に保持する。未検証の artwork は quarantined とする。
- LegacyOriginCountBase / LegacyOriginHistoryEntry の独自追加プロパティは除去した。追跡対象の track は既存の保存 ID に含まれ、原値は旧入力バックアップおよび対応する replica の originalValue に残る。
- SelectionStatistic は日時がなくても score を保存する。不正な日時が明示された場合のみ issue とし、日時を捏造しない。
- 残るリスク: 追補以前のマーカー（summary・対応行なし）を新形式へ変換する互換移行は今回追加していない。ホストに既存データがある場合は統括担当が適用方針を確認する。秘密保存と DB の分散トランザクションは既存の補償削除方針を継続する。
- ホストでは実データで初回移行→再起動→同一 digest の再実行、秘密参照の復元、非公開出自の表示制御を確認する。
- P1-01 への追加契約変更依頼、新規モジュール依頼はない。コミットは実行していない。

## 最終検証

ルートから実行。3コマンドとも終了コード0。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/migration ./internal/jobs ./internal/events -count=1 -race
```

```text
ok  	ux-music-sidecar/internal/migration	10.065s
ok  	ux-music-sidecar/internal/jobs	40.854s
ok  	ux-music-sidecar/internal/events	8.180s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/migration ./internal/jobs ./internal/events
```

出力なし。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./...
```

```text
# ux-music-sidecar/cmd/spike-processtap
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/synctest
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/uxcore
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
```

範囲外にも並行作業中の差分がある。go.mod では既存 golang.org/x/sys v0.47.0 が indirect から direct へ移動していた。新規モジュールの追加ではない。更新の実行元は未特定であり、指定 GOFLAGS=-mod=mod のコマンドによる自動更新の可能性もある。本担当は go.mod / go.sum の手動編集や依存追加をしておらず、範囲外の差分は戻していない。統括担当は範囲外の変更元と統合後の最終検証を確認すること。Swift・シミュレータ等の実行は行っていない。

# P3-RF2d 媒体キャッシュの検証記録

## テスト（Red）

全コマンドは repository root で `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を付けて実行した。コミットは実行せず、以下を分割案とする。

変更: internal/mediadownloads/service_test.go。

### 決定3: FileLocator を作らない

`go test ./internal/mediadownloads -run '^TestDownloadNoLocator$' -count=1`（exit 1）:

```text
--- FAIL: TestDownloadNoLocator (0.43s)
    service_test.go:963: cached replica created a locator
FAIL
FAIL ux-music-sidecar/internal/mediadownloads 0.819s
FAIL
```

提案コミット: `test: キャッシュ replica を locator なしで保存する仕様を追加`

### 決定1: 共有 blob guard と耐久削除

`go test ./internal/mediadownloads -run '^TestEvictionUsesBlobLock$' -count=1`（exit 1）:

```text
--- FAIL: TestEvictionUsesBlobLock (0.49s)
    service_test.go:1006: eviction bypassed shared blob lock
FAIL
FAIL ux-music-sidecar/internal/mediadownloads 0.870s
FAIL
```

追加の再検査テストも実装修正前に実行した。
`go test ./internal/mediadownloads -run '^TestEvictionRechecksReferencesUnderLock$' -count=1`（exit 1）:

```text
--- FAIL: TestEvictionRechecksReferencesUnderLock (0.98s)
    --- FAIL: TestEvictionRechecksReferencesUnderLock/ready (0.46s)
        service_test.go:1180: reference was not rechecked [{<nil> transfer_00000000000000000000 0x1400200bb90 succeeded}]
FAIL
FAIL ux-music-sidecar/internal/mediadownloads 1.359s
FAIL
```

提案コミット: `test: 排除と Promote の共有ロックおよび参照再検査を検証`

### 決定2: 起動時照合

`go test ./internal/mediadownloads -run '^TestReconcile$' -count=1`（exit 1）:

```text
# ux-music-sidecar/internal/mediadownloads [ux-music-sidecar/internal/mediadownloads.test]
internal/mediadownloads/service_test.go:1037:19: f.s.Reconcile undefined (type *Service has no field or method Reconcile)
internal/mediadownloads/service_test.go:1054:18: f.s.Reconcile undefined (type *Service has no field or method Reconcile)
internal/mediadownloads/service_test.go:1055:15: undefined: ReconcileReport
FAIL ux-music-sidecar/internal/mediadownloads [build failed]
FAIL
```

初回実装後は `internal_error` で失敗した。FileBlobStore.StatBlob が欠損も非公開の汎用エラーに変換しており os.IsNotExist が使えなかった。存在判定を ListBlobs へ変更して解消した。

提案コミット: `test: 中断排除の復旧と孤立 blob 回収の仕様を追加`

## 実装（Green・整理）

変更: download.go、service.go、eviction.go、新規 reconcile.go、および上記テスト。

- download.go: prepared.locator と FileLocator の生成・commit を削除。Asset / ready entry / Track.source.assetId と既存の Job・Receipt の原子性を維持。
- service.go: DeleteBlob / ListBlobs / WithBlobLock を狭い BlobStore に追加し、本体で *FileBlobStore の適合を検証。
- eviction.go: guard 内で新しい Snapshot を開き、FileLocator・同じ hash の ready entry・lease を再検査して DeleteBlob。ready に戻された対象自身も保護する。再検査 helper は孤立回収にも共用。
- reconcile.go: 最大200 entry の batch を ChangeLog・内部 Receipt と1 commit に保存。revision 競合は再検査し、8回で resource_busy。孤立回収は全状態の cache entry と Asset も保持条件にする。
- TestEvictionUsesBlobLock: 実 FileBlobStore の guard 保持中に同 hash の Promote を開始し、guard を抜けるまで完了しないこと、DeleteBlob が guard 内にあること、後で公開した参照の bytes / hash が残ることを検証。
- TestReconcileBatches: 201件を seed し、batch 数を式で算出。各 commit の200件上限・ChangeLog・Receipt と全削除数を確認。

決定3の Green（Red と同一コマンド、exit 0）:

```text
ok  ux-music-sidecar/internal/mediadownloads 0.778s
```

決定1の Green（Red と同一コマンド、exit 0）:

```text
ok  ux-music-sidecar/internal/mediadownloads 0.904s
```

追加の参照再検査・batch・全受入ケースの確認:

`go test ./internal/mediadownloads -run '^(TestEvictionRechecksReferencesUnderLock|TestReconcileBatches|TestReconcile|TestDownloadNoLocator|TestEvictionUsesBlobLock)$' -count=1`（exit 0）:

```text
ok  ux-music-sidecar/internal/mediadownloads 2.782s
```

整理時の通常回帰:

`go test ./internal/mediadownloads ./internal/relayservice -count=1`（exit 0）:

```text
ok  ux-music-sidecar/internal/mediadownloads 13.354s
ok  ux-music-sidecar/internal/relayservice 2.797s
```

旧仕様の assertion は次の新仕様へ置換した。検証項目を削るだけにはしていない。

- TestEvictionPolicies: locator がない cache の排除後は未参照 Asset も削除されることを要求。
- TestEvictionOrderingAndProtection: cache の locator を seed せず Track.source.assetId を関連付け、従来と同じ LRU / leastPlayed の順序・pinned / lease 保護を要求。
- TestDownloadAtomicCommit: FileLocators の同時保存要求を「FileLocators を書かない」に置換し、残りの entity・ChangeLog・JobRecord・Receipt の同時保存を維持。
- TestAssetReferenceSurvivesMissingLocatorFile: descriptor に加えて実 blob も保護されることを要求。

提案コミット:

- `refactor: キャッシュ replica の保存を asset と ready entry に統一`
- `fix: 共有 blob ロック内で参照と lease を再検査して排除`
- `feat: 中断したキャッシュ排除の照合と孤立 blob 回収を追加`
- `refactor: 排除と孤立回収の参照判定を共通化`

## ドキュメント

変更: p3-13/INTEGRATION.md、本書、rf2d-race.txt / rf2d-vet.txt / rf2d-build.txt。relay は p3-14/INTEGRATION.md と同ディレクトリの RF2D-REPORT.md。

提案コミット: `docs: 媒体キャッシュの起動時照合と共有ストアの接続手順を更新`

## 選択・契約の補足・残る確認

- ReconcileReport は公開 DTO ではなく、成功した修復・削除の3カウンターを持つ内部型とした。エラー時も完了済み件数を返す。修復 batch は入力 RequestID がない内部処理なので revision と変更内容の digest を内部 Receipt キーに使う。
- 欠損 blob の evicting entry を削除しても Asset descriptor は保持する。決定2は entry の削除を指定しており、別経路の Asset を推測で消さない。descriptor のない evicting は安全に復元できないのでエラーにする。
- 次の追補候補: StatBlob の欠損判定を errors.Is で区別できる形にする。今回は契約を変えず ListBlobs を使用する。大きな store では entry ごとの再列挙コストがある。
- P3-16 は同一 FileBlobStore、media.ActiveLease、LeaseGuard、OnLocalRead→Touch を接続し、受付前に Reconcile を呼ぶ。catalogue の availability 投影が locator なし ready blob を表示することを確認する。
- hash guard は同一インスタンス・同一プロセスだけを保護する。別サービスが Promote を完了してから metadata を公開するまでの区間は、Promote 自体のロックだけでは一体化できない。並行回収を常時行う場合の publication guard / pin は次の基盤追補候補。今回は起動時回収として実装し、外側 guard 中に始まる Promote の競合を検証した。
- 実プロセス停止・電源断からの耐久性、複数プロセス、実 transport の blob fallback、実 TLS・SecretStore・ディスク容量変動はオーケストレータ側で確認する。Swift / Xcode / Simulator と既知の server テストは実行していない。依存追加・go.mod / go.sum 編集・git commit はしていない。

## 最終受入

以下はすべて終了コード0。最終の実出力は各リンクに保存した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/mediadownloads ./internal/relayservice -count=1 -race
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/mediadownloads ./internal/relayservice
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./...
git diff --stat go.mod go.sum
```

最初の最終受入 race（その後、fixture から期待件数を計算するテスト整理と重複する適合 assertion の削除を行い、同じコマンドを再実行）:

```text
ok  ux-music-sidecar/internal/mediadownloads 51.120s
ok  ux-music-sidecar/internal/relayservice 6.578s
```

[race の最終出力](rf2d-race.txt)、[vet の出力](rf2d-vet.txt)、[全体 build の出力](rf2d-build.txt)。vet・build と module 差分確認は出力なし。担当範囲の git diff --check も出力なし。全体 build は共有 checkout のその時点の他 worker の変更も含んで成功した。オーケストレータの統合確定後にも受入コマンドを再実行すること。

テスト整理後の同一受入コマンドの出力（exit 0）:

```text
ok  ux-music-sidecar/internal/mediadownloads 50.091s
ok  ux-music-sidecar/internal/relayservice 4.963s
```

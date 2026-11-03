# P3-INF の TDD・受入検証記録

すべて repository root から実行した。コミットは実行せず、日本語メッセージ案を記録する。スキルの progress/INDEX.md 更新規約は今回の所有範囲に従い、このディレクトリの INDEX.md で代替した。新しい依存・バージョン変更はない。

## A: jobs

### Red（終了コード1）

変更ファイル: internal/jobs/changelog_test.go。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/jobs -run TestJobChangeLog -count=1
```

```text
--- FAIL: TestJobChangeLog (0.36s)
    changelog_test.go:37: Accept: jobDefinitions/31e65e2f-0fb9-4aae-8dbb-f7a6567d8bb0: matching entries = 0
    changelog_test.go:37: Accept: entries = 0, want 1
    changelog_test.go:41: Start: jobDefinitions/31e65e2f-0fb9-4aae-8dbb-f7a6567d8bb0: matching entries = 0
    changelog_test.go:41: Start: entries = 0, want 1
    changelog_test.go:45: ReportProgress: jobDefinitions/31e65e2f-0fb9-4aae-8dbb-f7a6567d8bb0: matching entries = 0
    changelog_test.go:45: ReportProgress: entries = 0, want 1
    changelog_test.go:48: SetResult: jobDefinitions/31e65e2f-0fb9-4aae-8dbb-f7a6567d8bb0: matching entries = 0
    changelog_test.go:48: SetResult: entries = 0, want 1
    changelog_test.go:50: AppendItems: jobDefinitions/31e65e2f-0fb9-4aae-8dbb-f7a6567d8bb0: matching entries = 0
    changelog_test.go:50: AppendItems: jobItems/31e65e2f-0fb9-4aae-8dbb-f7a6567d8bb0/00000000000000000000: matching entries = 0
    changelog_test.go:50: AppendItems: jobItems/31e65e2f-0fb9-4aae-8dbb-f7a6567d8bb0/00000000000000000001: matching entries = 0
    changelog_test.go:50: AppendItems: entries = 0, want 3
    changelog_test.go:51: Finish: jobDefinitions/31e65e2f-0fb9-4aae-8dbb-f7a6567d8bb0: matching entries = 0
    changelog_test.go:51: Finish: entries = 0, want 1
    changelog_test.go:54: Accept: jobDefinitions/c4b3f4f7-d8c2-4d35-b958-7c194050d81f: matching entries = 0
    changelog_test.go:54: Accept: entries = 0, want 1
    changelog_test.go:57: Cancel: jobDefinitions/c4b3f4f7-d8c2-4d35-b958-7c194050d81f: matching entries = 0
    changelog_test.go:57: Cancel: entries = 0, want 1
    changelog_test.go:54: Accept: jobDefinitions/62cebeac-1fb4-459c-85ca-d3bea8971acc: matching entries = 0
    changelog_test.go:54: Accept: entries = 0, want 1
    changelog_test.go:57: Cancel: jobDefinitions/62cebeac-1fb4-459c-85ca-d3bea8971acc: matching entries = 0
    changelog_test.go:57: Cancel: entries = 0, want 1
    changelog_test.go:62: AcceptInCommit: jobDefinitions/07425913-b68d-4c53-a6bf-33b23b82567b: matching entries = 0
    changelog_test.go:62: AcceptInCommit: entries = 1, want 2
    changelog_test.go:63: Recover: jobDefinitions/07425913-b68d-4c53-a6bf-33b23b82567b: matching entries = 0
    changelog_test.go:63: Recover: entries = 0, want 1
FAIL
FAIL	ux-music-sidecar/internal/jobs	0.762s
FAIL
```

コミット案: `test: Job の全更新経路と保存失敗の変更履歴を検証`


### Green（終了コード0）

変更ファイル: internal/jobs/service.go、accept_commit_test.go、changelog_test.go（gofmt）。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/jobs -count=1
```

```text
ok  	ux-music-sidecar/internal/jobs	7.374s
```

コミット案: `feat: Job 定義と項目の変更履歴を同一トランザクションに保存`

accept_commit_test.go の既存1件 assertion は呼出側1件＋jobs1件の厳密な2件に更新した。共通 jobChanges は保存する EntityChange から値を作り、各経路ごとの独立実装を避けた。
### Refactor

共通化済みの commit 経路を点検し、追加の実装変更は不要と判断した。保存済みレコードに対する entry の値・ID・件数の照合、201項目からの2ページ、AcceptInCommit の呼出側 entry 保持、故障時の0件を検証する。最終の全3パッケージ race / vet を下記に示す。

コミット案: `refactor: Job 変更履歴の共通変換と回復経路を整理`

## B: uploadservice

### Red（終了コード1）

変更ファイル: internal/uploadservice/blob_supplement_test.go。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/uploadservice -run 'TestDeleteBlobDurable|TestPromoteDeleteRace|TestBlobLockCancellation' -count=1
```

```text
# ux-music-sidecar/internal/uploadservice [ux-music-sidecar/internal/uploadservice.test]
internal/uploadservice/blob_supplement_test.go:25:14: s.ListBlobs undefined (type *FileBlobStore has no field or method ListBlobs)
internal/uploadservice/blob_supplement_test.go:26:11: s.WithBlobLock undefined (type *FileBlobStore has no field or method WithBlobLock)
internal/uploadservice/blob_supplement_test.go:26:54: s.DeleteBlob undefined (type *FileBlobStore has no field or method DeleteBlob)
internal/uploadservice/blob_supplement_test.go:29:11: s.DeleteBlob undefined (type *FileBlobStore has no field or method DeleteBlob)
internal/uploadservice/blob_supplement_test.go:30:13: s.ListBlobs undefined (type *FileBlobStore has no field or method ListBlobs)
internal/uploadservice/blob_supplement_test.go:31:11: s.DeleteBlob undefined (type *FileBlobStore has no field or method DeleteBlob)
internal/uploadservice/blob_supplement_test.go:40:45: s.DeleteBlob undefined (type *FileBlobStore has no field or method DeleteBlob)
internal/uploadservice/blob_supplement_test.go:44:24: s.DeleteBlob undefined (type *FileBlobStore has no field or method DeleteBlob)
internal/uploadservice/blob_supplement_test.go:52:20: s.WithBlobLock undefined (type *FileBlobStore has no field or method WithBlobLock)
internal/uploadservice/blob_supplement_test.go:54:12: s.WithBlobLock undefined (type *FileBlobStore has no field or method WithBlobLock)
internal/uploadservice/blob_supplement_test.go:54:12: too many errors
FAIL	ux-music-sidecar/internal/uploadservice [build failed]
FAIL
```

コミット案: `test: blob の耐久削除と昇格競合の仕様を追加`


### Green（終了コード0）

変更ファイル: internal/uploadservice/blob.go、blob_supplement_test.go（gofmt）。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/uploadservice -count=1
```

```text
ok  	ux-music-sidecar/internal/uploadservice	7.617s
```

コミット案: `feat: blob の耐久削除と一覧取得および hash ごとの排他を実装`


### Refactor・検証補強

blob_supplement_test.go に、guard 内の DeleteBlob と待機中の Promote の順序、待機中断、未使用ロックの解放、複数 hash の安定順序を追加した。既存 staging / upload の動作は変更していない。media と合わせた通常テストの出力は C の Refactor と共通。最終 race でも100反復を実行した。

コミット案: `test: blob 排除 guard と一覧順序およびロック解放を検証`

## C: media

### Red（終了コード1）

変更ファイル: internal/media/supplement_test.go。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/media -run 'TestActiveLease|TestLeaseGuard|TestOnLocalRead|TestBlobFallback' -count=1
```

```text
# ux-music-sidecar/internal/media [ux-music-sidecar/internal/media.test]
internal/media/supplement_test.go:23:27: cannot use (*Service)(nil) (value of type *Service) as localLeaseChecker value in variable declaration: *Service does not implement localLeaseChecker (missing method ActiveLease)
internal/media/supplement_test.go:27:10: f.s.ActiveLease undefined (type *Service has no field or method ActiveLease)
internal/media/supplement_test.go:29:9: f.s.ActiveLease undefined (type *Service has no field or method ActiveLease)
internal/media/supplement_test.go:31:9: f.s.ActiveLease undefined (type *Service has no field or method ActiveLease)
internal/media/supplement_test.go:35:14: f.s.options.LeaseGuard undefined (type Options has no field or method LeaseGuard)
internal/media/supplement_test.go:42:14: f.s.options.LeaseGuard undefined (type Options has no field or method LeaseGuard)
internal/media/supplement_test.go:49:14: f.s.options.OnLocalRead undefined (type Options has no field or method OnLocalRead)
internal/media/supplement_test.go:66:14: f.s.options.Blobs undefined (type Options has no field or method Blobs)
internal/media/supplement_test.go:72:42: f.s.options.OnLocalRead undefined (type Options has no field or method OnLocalRead)
FAIL	ux-music-sidecar/internal/media [build failed]
FAIL
```

コミット案: `test: lease 連携と読取り通知および blob 配信の仕様を追加`


### Green（終了コード0）

変更ファイル: internal/media/service.go、lease.go、rendition.go、supplement_test.go（gofmt）。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/media -count=1
```

```text
ok  	ux-music-sidecar/internal/media	2.333s
```

コミット案: `feat: media の lease guard とローカル読取り通知および blob fallback を実装`


### 追加回帰 Red（終了コード1）

変更ファイル: internal/media/supplement_test.go。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/media -run TestLeaseGuard -count=1
```

```text
--- FAIL: TestLeaseGuard (0.19s)
    supplement_test.go:83: guard error retained issued lease
FAIL
FAIL	ux-music-sidecar/internal/media	0.570s
FAIL
```

コミット案: `test: guard が発行後に失敗した場合の lease 破棄を検証`


### Refactor・回帰 Green（終了コード0）

変更ファイル: internal/media/service.go、supplement_test.go、internal/uploadservice/blob_supplement_test.go。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/media ./internal/uploadservice -count=1
```

```text
ok  	ux-music-sidecar/internal/media	5.363s
ok  	ux-music-sidecar/internal/uploadservice	25.332s
```

コミット案: `fix: guard 失敗時の lease を破棄して読取り通知の失敗分離を検証`

追加の読取り中断・metadata-only の通知なし、ready / evicting の cache 状態、locator 不在 / 実ファイル消失の検証も最終 race に含む。通知の goroutine は panic を回収し、response の終了を待たせない。
## 最終受入検証

### 対象3パッケージの race（終了コード0）

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/jobs ./internal/uploadservice ./internal/media -count=1 -race
```

```text
ok  	ux-music-sidecar/internal/jobs	70.189s
ok  	ux-music-sidecar/internal/uploadservice	13.058s
ok  	ux-music-sidecar/internal/media	10.515s
```
### vet（終了コード0）

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/jobs ./internal/uploadservice ./internal/media
```

```text
（出力なし）
```
### 全体 build の再実行（終了コード0）

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./...
```

```text
# ux-music-sidecar/cmd/spike-processtap
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/synctest
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/uxcore
ld: warning: ignoring duplicate libraries: '-lobjc'
```
初回は並行担当による契約再生成中に discservice の ReleasesPageRef、platformservice の Cancelled 参照でコンパイル失敗した。約1分以上経過してから再実行し解消した。上記 linker warning は build の失敗ではない。

### jobs 利用パッケージと contracttest の再実行（終了コード1）

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/libraryjobs ./internal/librarymetadata ./internal/loudnessjobs ./internal/lyricsservice ./internal/deviceservice ./internal/officialyoutube ./internal/mtpservice ./internal/discservice ./internal/syncrunner ./internal/mediadownloads ./internal/contracttest -count=1
```

```text
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
--- FAIL: TestAtomicity (0.73s)
    service_test.go:510: orphan changes
--- FAIL: TestRepositoryRollback (1.60s)
    --- FAIL: TestRepositoryRollback/after_entities (0.42s)
        service_test.go:738: changes survived rollback
    --- FAIL: TestRepositoryRollback/after_change_log (0.45s)
        service_test.go:738: changes survived rollback
    --- FAIL: TestRepositoryRollback/after_receipts (0.40s)
        service_test.go:738: changes survived rollback
    --- FAIL: TestRepositoryRollback/after_jobs (0.33s)
        service_test.go:738: changes survived rollback
FAIL
FAIL	ux-music-sidecar/internal/libraryjobs	26.008s
ok  	ux-music-sidecar/internal/librarymetadata	25.440s
ok  	ux-music-sidecar/internal/loudnessjobs	20.520s
ok  	ux-music-sidecar/internal/lyricsservice	8.273s
ok  	ux-music-sidecar/internal/deviceservice	12.398s
ok  	ux-music-sidecar/internal/officialyoutube	13.915s
ok  	ux-music-sidecar/internal/mtpservice	22.031s
ok  	ux-music-sidecar/internal/discservice	18.142s
ok  	ux-music-sidecar/internal/syncrunner	37.828s
ok  	ux-music-sidecar/internal/mediadownloads	28.555s
ok  	ux-music-sidecar/internal/contracttest	50.283s
FAIL
```
失敗は既存の正確な ChangeLog 件数 assertion だけ。テスト名・条件・1行修正案は INTEGRATION.md に記載した。担当外ファイルは変更していない。

### 差分検査（終了コード0）

```sh
git diff --check -- internal/jobs internal/uploadservice internal/media progress/api-redesign/p3-inf
git diff --stat go.mod go.sum
```

両方とも出力なし。server テストは実行していない。

## 決定の補足・未検証事項

- Recover の JobDefinition 再保存、二段階 blob ロック、CacheEntryRecord がない committed Asset の配信、callback の非同期通知と取消しを引き継がない context、guard の発行後エラーに対する lease 破棄を選択した。理由と利用上の制約は INTEGRATION.md に記載した。
- callback の無期限停止は goroutine を残し得る。通知は永続化しない。既存の Touch を timeout 付き adapter で接続することができる。
- fsync の実電源断耐久性、複数プロセスの排他、実 transport・実ディスク・Swift / Xcode / simulator は実行していない。オーケストレータは全 worker 統合後に assertion 修正と P3-16 の配線を行い、全体受入を再実行する。

ドキュメントのコミット案: `docs: P3-INF の接続方法と検証結果を記録`

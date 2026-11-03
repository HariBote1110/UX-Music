# P3-RF2c MTP採用報告

すべてリポジトリルートで `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を指定した。コミットはユーザー指定に従って実行せず、以下に日本語案を記載する。他workerの所有範囲・api・server・go.mod / go.sumは編集していない。共有INDEXとversionファイルも所有範囲外のため編集していない。

## テスト（Red）

変更ファイル: `internal/mtpservice/service_test.go`。fake storage配列とTestMtpStoragePagingを先に追加した。既存のassertionは弱めていない。

`go test ./internal/mtpservice -run '^TestMtpStoragePaging$' -count=1`（終了1）:

```text
--- FAIL: TestMtpStoragePaging (0.43s)
    service_test.go:1050: first page count=205 next=<nil>
FAIL
FAIL	ux-music-sidecar/internal/mtpservice	0.808s
FAIL
```

コミット案: `test: MTP storage一覧のページング契約を検証`

同じファイルにTestMtpPlanTrackIdsを追加した。解決済みtrack、locatorなし、存在しないtrack、既定先、明示root、別storageのfolder、同名同サイズ／別サイズのduplicateReason、5000件超過を検証する。

`go test ./internal/mtpservice -run '^TestMtpPlanTrackIds$' -count=1`（終了1）:

```text
--- FAIL: TestMtpPlanTrackIds (1.24s)
    --- FAIL: TestMtpPlanTrackIds/default (0.46s)
        service_test.go:1128: invalid_request: invalid request
    --- FAIL: TestMtpPlanTrackIds/root (0.27s)
        service_test.go:1128: invalid_request: invalid request
    --- FAIL: TestMtpPlanTrackIds/folder (0.27s)
        service_test.go:1128: invalid_request: invalid request
FAIL
FAIL	ux-music-sidecar/internal/mtpservice	1.631s
FAIL
```

コミット案: `test: MTP計画のライブラリ曲と転送先を検証`

## 実装（Green）

変更ファイル: `internal/mtpservice/reads.go`。storage一覧をentriesと同じpage関数へ移行し、Backend probeと世代再検査を保持した。principal・query・session・世代へcursorを結合する。未対応filter/sortはinvalid_request。

`go test ./internal/mtpservice -run '^TestMtpStoragePaging$' -count=1`（終了0）:

```text
ok  	ux-music-sidecar/internal/mtpservice	0.843s
```

コミット案: `feat: MTP storage一覧に世代付きページングを適用`

変更ファイル: `internal/mtpservice/plans.go`。trackIdsを同じSnapshotのTrack / FileLocatorから直接解決し、target storage/folderを検査する。既存grantIds / entryIds経路を保持。衝突理由をMtpPlanItemResult.duplicateReasonへ設定した。

`go test ./internal/mtpservice -run '^TestMtpPlanTrackIds$' -count=1`（終了0）:

```text
ok  	ux-music-sidecar/internal/mtpservice	1.794s
```

コミット案: `feat: MTP計画で曲IDと指定フォルダーと重複理由を採用`

## 整理・検証補強（Refactor）

変更ファイル: `plans.go`、`service_test.go`。明示trackIdsの検索をID mapへ整理した。cursorの別session利用・credential generation変更・query変更・古い世代を拒否する検証と、別storageへの転送計画の検証を補強した。返却DTOはOpenAPIで検証する。

最終の限定試験はCD側と共に次を実行（終了0）:

`go test ./internal/mtpservice ./internal/discservice -run '^(TestMtp(StoragePaging|PlanTrackIds)|TestDisc(ReleasesInline|MetadataRevisionAndTitles)|TestHTTPProviders)$' -count=1`

```text
ok  	ux-music-sidecar/internal/mtpservice	2.263s
ok  	ux-music-sidecar/internal/discservice	3.921s
```

コミット案: `refactor: MTPの曲ID解決を整理しcursor境界を検証`

## 文書

変更: `INTEGRATION.md`、本書、rf2の試験出力。解決済みのstorageページング・trackIds・target・duplicateReasonとP3-INFのChangeLog依頼を現実装の説明に置換した。旧ラウンドのTDD記録は履歴として保持した。

コミット案: `docs: MTPのP3-C3採用結果と統合条件を更新`

## 決定にない選択・残る確認

- uploadはtrackIdsかgrantIdsの一方を必須とし、両方指定と空trackIdsはinvalid_request。downloadにtrackIds / targetを混ぜることも拒否する。
- 未知trackはnoLibraryMatch、locatorなし・実ファイルなしはmissingLocalFileを使う。ファイルのhash・sizeは従来どおり実バイトから計算する。
- target省略は従来のBackend先頭storage /Musicを維持し、解決した先を私有計画へ保存する。明示targetでpreserveHierarchy=trueの場合も、そのfolder配下にartist/albumを作る。
- duplicateReasonはskipだけでなくrename / overwriteの衝突にも設定する。既存のskipのJobItem.errorも保持する。同名・同サイズをalreadyOnDeviceとする既存ルールは内容一致を保証しない。
- cursorのquery結合はentriesと同じ規則を維持する。limitやsnapshotRevisionの指定有無を途中で変更しない。
- 実MTP機器の別storage・folderへのupload、切断・抜き差し、複数機器対応、USB操作と永続化の間の障害、ホストfacade / event / grant配線を統合側で確認する。Swift / Xcode / Simulatorは未実行。既知のserverテストは実行・変更していない。
- 今回のMTP決定に未解決の契約不足はない。従来の複数機器・USB取消し・外部副作用の非原子性はINTEGRATION.mdの制約を維持する。

最終の両パッケージrace / vet /全体buildと依存差分検査は [CD報告](../p3-10/RF2_REPORT.md) を参照。

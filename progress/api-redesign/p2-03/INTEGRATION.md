# P2-03 offline plan と reconcile の引継ぎ

2026-11-03。`internal/offline` が `application.OfflineService` を実装する。指定の受入4コマンドは成功した。コミット・依存追加・API/生成物・storage・server の編集は行っていない。文書の追加先は本タスクの明示指定に従い、所有範囲外の progress/INDEX.md は編集していない。

## P2-05 が接続する port

`offline.New(offline.Options{...})` の戻り値を `application.Deps.Offline` に渡す。既存 facade は offline/forwarded report をこの port へ振り分ける。core と offline は同じ repository を使い、playback の authority を複製しない。

| 項目 | 接続内容 |
|---|---|
| `Repository` | playback・jobs と同じ `repository.Repository` |
| `Playback` | 既存の `*playback.Core` |
| `Jobs` / `JobAcceptor` | `Accept(ctx, jobs.AcceptRequest) (Job,error)` と `Start(jobId,jobs.Runner) error`。`*jobs.Service` を直接渡せる |
| `Assets` / `AssetResolver` | `ResolveAsset(ctx, Caller, trackId, EngineProfile) (OfflineManifestEntry, available bool, error)` |
| `MaxOfflineBytes` | `uint64`。0 は既定の **10 GiB = 10737418240 bytes**。P2-05 は同じ値を `Deps.Limits.MaxOfflineBytes` で広告する。facade の既定広告値は `"0"`。P2-05 が server の既存 `Deps.Limits` option から上書きした |
| `CredentialExpiry` | 任意の `func(DeviceId) (time.Time,bool)`。存在する expiry と作成日時＋30日の早い方を採用。省略時は30日 |
| `Clock` / `IDs` | Clock はテストで固定する。ID generator は呼出順を serialise するが、他サービスと共有する generator 自体も並行呼出しへ対応すること |

AssetResolver は file の immutable asset/rendition、byteSize、sha256、processing、downloadRequirement を返す。official YouTube と relay は `available=false` とする。この package は音源変換を行わない。entryId/trackId は snapshot の QueueEntry から埋める。P2-05 は任意の `SnapshotAssetResolver` port を追加し、同じ `playback.OfflineSnapshot` の target・processing・analysed policy を runtime adapter へ渡す。従来の AssetResolver も利用できる。adapter が返す任意 gainDb は変更せず保存・配信する。nil の EQ bands は空配列へ正規化する。hash・asset/rendition ID・byteSize の基本検査を行い、その他の媒体可否は resolver の責任とする。

create は durable Accept → service-owned runner。`BuildPlan` は同じ runner 本体を同期実行する統合ハーネス用入口で、公開 API は必ず Job を作る。JobDefinition.input へ元の生成 DTO を保存する。local caller の DeviceID が空なら、Job owner の必須 DeviceId を満たすため snapshot の authorityDeviceId を Accept の owner に設定し、local kind と scopes は維持する。host core の HostDeviceID は有効な `dev_...` を設定すること。

再生不能 entry は failed JobItem として記録する。playable が残れば plan と Job result を成功させ、0件なら失敗する。plan、全 manifest/transition page、ready の OfflinePlanRecord は一括 commit。Job の item/result/status 更新は既存 jobs.Service の別 commit で、Job が取り消された後の plan commit は拒否する。queue は session snapshot のものを使い、create.source による新規構築は行わない。

## manifestHash の正規化

1. playable entries を **snapshot の正規 QueueEntry 順**に並べる。重複 track も別 entry のまま保持する。
2. 生成 Go 型 `OfflineManifestEntry` ごとに `encoding/json.Marshal(entry)` を呼ぶ。配列全体を marshal しない。
3. 各 JSON の直後に LF の1 byte (`0x0a`) を加える。最後の entry にも LF を付ける。
4. 全 byte 列の SHA-256 を、小文字64桁 hex にする。ページ境界は hash に含めない。

JSON のキー順は生成 Go struct の宣言順であり、現在は `assetId, byteSize, downloadRequirement, entryId, gainDb（設定時のみ）, processing, renditionId, sha256, trackId`。processing は `equaliser, liveCorrection, normalisation, targetLufs`、equaliser は `bands, enabled`、band は `frequencyHz, gainDb, q`。空白なし、UTF-8、Go 標準の文字列 escaping（`<`, `>`, `&`, U+2028/U+2029 の escape を含む）と float64 表記を使う。ByteSize は文字列のまま。Swift の JSONEncoder の既定出力や、キーを無条件に並べ替えた JSON が同じになるとは限らない。Phase 4 はこの byte 規則を実装し、Go fixture と照合する。

実行して固定した5件 fixture: hash `6054c29c971889063288fa70be2d38c5f88547e7b07dd3459aef7b385cdcf133`、通常順 `[entry_0 entry_1 entry_2 entry_3 entry_4]`、plan ID `plan_2` の shuffle 順 `[entry_0 entry_1 entry_4 entry_2 entry_3]`、遷移330件。gainDb は nil のため、この既存 hash は変更していない。P2-05 で同じ5件の全 entry に gainDb=6 を設定して実行した fixture は `02cc28a1675b68e5cf0b9d854c9e6169e190213be2355e43613db5a934bcfd3f`。どちらも期待値は計算結果を確認してからテストへ固定した。

## 遷移表と Phase 4 executor

state ID は `<order>/<repeat>/<index>`。order は `o`（通常順）または `s`（shuffle）、repeat は `off/all/one`、index は0始まり4桁（例 `s/all/0002`）。position と phase は state ID に含めない。

通常順は manifest 順。shuffle は現在 entry を先頭へ swap し、残りに Fisher–Yates を適用する。末尾 i=n−1 から2まで、`SHA256(UTF8(planId + "/shuffle/" + decimal(i)))` の先頭8 byte を big-endian uint64 にし、`j=1+(value mod i)`、i/j を swap。executor は Go の表を使い、乱数や shuffle 再計算で順序を変更しない。

表の順は通常→shuffle、repeat off→all→one、各順序の index 昇順、下記 action 順。1 entry 当たり2×3×11=66件。保存ページは200件ずつ。公開ページは1〜200件を受け、必要な保存ページだけを読む。cursor は resource・plan/revision・principal/scopes/generation に紐付け、15分。サービス再生成後の継続 cursor は失効する。

`play, pause, stop, next, previous, ended, toggleShuffle, setRepeatOff, setRepeatAll, setRepeatOne, select`

- play/pause/stop は同じ state の effect。next は repeat one の自己反復をせず、末尾は repeat all だけ先頭へ戻る。ended は repeat one を含めて repeat を反映する。
- previous は前 entry へ進み、位置0から再生する。先頭では repeat off の場合に同じ entry を再開し、repeat all / one の場合に末尾へ移る。offline は3秒規則を評価しない。
- toggleShuffle は entry を保った他方の index へ移る。repeat 切替も entry を保つ。
- select の `selectManifestEntry` effect は manifest 内 entryId を引数に受け、現在の shuffle/repeat の index へ写す。表の nextStateId は引数未指定時の同一 state。`offline.Step` が参照 executor。範囲外 entry は invalid_request。
- seek・volume・queue 作成/編集/並べ替えの action はない。entry を開始する遷移では位置を0へ戻す。pause は位置を保持する。phase/position は effect の実行結果として journal に保存する。

全ページと全必須 asset の sha256/byteSize を検証してから ack する。ack の assetReceipts は最大200件なので分割送信でき、検証済み asset は恒久 protocol receipt に蓄積する。不足中は transferring を保存して `precondition_failed/assets_incomplete`、全件揃うと verified。manifestHash 不一致、別 target からの ack は拒否する。

activation は verified の plan だけに許し、session の offlineExecution（wire state は **activated**）、executionMode=offline、activateOfflinePlan directive、plan active を一括 commit。再送では epoch を増やさない。startingDeviceSequence は同じ core transaction の origin observation receipts・engine reportSequence・過去 reconcile 範囲の最大値＋1（最低1）。executor は activation の session snapshot から取得し、それ以前の未送信 journal を持ち越さない。端末側で activation を原子的に保存してから実行する。期限後は新曲を開始せず停止する。

journal writer は origin Device ごとに一つ。deviceSequence と observationId は永続化し、同じ batch を byte 意味として再送する。observation は plan/session/executionEpoch、entryId、**entryOccurrence** を保持する。entryOccurrence は entry の開始を識別し、同じ実行結果の再送で変えない。online authorityEpoch と offline executionEpoch の数値衝突で履歴を落とさないよう、offline の occurrence dedup key には planId も含める。通常の append と offline の二重送信でも同じ observationId、または同じ planId/occurrence を使う。

reconcileId は一つの plan/executionEpoch の全 batch で固定する。各 batch は最大200 sequence・200 reports・200 observations。report 内 observation も共通観測経路へまとめ、合計200件まで。現 transport の1MiB JSON制限は dispatcher に委ねる。時刻は並び順に使わない。

isFinal では executor を凍結し、最終 boundary と finalState を送る。finalState.phase がある場合は、それが最終 batch の report より優先する。省略時だけ report から推定する。offline の ended / failed は PlaybackSession の enum に対応する stopped へ投影する。先着した isFinal に欠番があれば collecting のまま、missingRanges の範囲を補完する。最終 boundary 以降や新しい isFinal は拒否する。欠番が埋まると自動で finalising→completed。最初の isFinal の応答も completion 後には completed へ更新され、元 batch の観測 receipt を保持する。それ以外の重複 batch は保存済み応答を返す。

position は現在の target/authorityEpoch が plan と一致し、closed でない場合だけ採用する。古い authority の真正な履歴も同じ観測経路で一回だけ計上する。completed では authorityEpoch 増加、offlineExecution retired、online mode、必要な prepare/seek/play/pause/stop directive と ReconcileRecord.result を一括確定する。端末は新 snapshot を適用してから online へ戻る。

## 保存・障害・認可

collection と型は storage の既存定数・生成 DTO を使用。manifest/transition のキーは PlanId/20桁 pageIndex、plan は PlanId、reconcile は受信 ReconcileId。collecting は `AcceptObservations` の共通観測経路へ hook を渡し、履歴・統計・origin sequence index・ranges・batch 応答を一つの commit にする。finalising は独立して耐久化し、その次の authority commit が失敗しても再送で完了する。

`repository.Receipt` の無期限（ExpiresAt=zero）response を、batch hash の応答、execution→reconcileId の束縛、最終 boundary/phase、分割 asset ack、report sequence/hash の protocol checkpoint に使う。entity の独自フィールドや新 collection は追加しない。ReconcileRecord.result は完了応答の正本。completed 後の新しい batch は precondition_failed。

commit 後の応答喪失では、playback は receipt が当該 commit を証明できる場合に pending lane のメモリも同期する。配送は durability 後。実 DB が recovery-required なら reopen と既存 playback.Recover が必要であり、同じプロセスの retry だけでは回復しない。

同じ plan の batch は service 内で serialise。repository revision 競合は snapshot から再試行する。origin sequence index と batch receipt により再送が統計を再加算しない。forwarded は Bearer の deviceId＝relayDeviceId、origin＝plan target、origin Device.reportRelayDeviceIds に relay があることを検査する。署名は不要。現行 origin Device の receiver.report/history.append を検査し、CredentialRecord が存在すれば、その scopes・revocation・expiry・generation も検査する。credential record がない fixture/任意 store では Device の失効・期限・scopes を使う。履歴の attribution は origin。

## 契約の差と他 unit への依頼

P1-01 の 946459a7 で enum・phase・gain の追補を消費した。以下に解消済み事項と継続依頼を区別する。P2-03 / P2-05 は指定どおり api/** を編集していない。

- **解消済み（946459a7 / P2-05）**: OfflineAction は11 action に更新された。OfflineState.phase と OfflineManifestEntry.gainDb も生成型・schema に追加済み。P2-05 は schema 検証を有効にした全 transport の受入、明示 phase の優先、gain を含む manifestHash fixture を追加した。
- **公開 plan に lifecycle state がない**。`PlanRecord` は Clock から expired を投影し、公開 get/list/操作は capability_unavailable/offline_plan_expired を返す。state を公開するには plan の任意 state または別の照会型を追補する必要がある。保存側 OfflinePlanRecord は全 lifecycle を既に持つ。
- **activation request に startingDeviceSequence がない**ため、上記の host 既知最大値から採番する。未送信の activation 前 journal を持つ端末との厳密な調停には、任意の startingDeviceSequence の追加が望ましい。現 executor は事前 flush と session snapshot の値への一致が必要。
- **gain の配線済み**: runtime の offline asset adapter が `playback.NormalisationGainDb` を使い、analysed policy・保存 loudness・現在 processing から計算する。manifest はその値を保持する。plan 作成時の metadata lease は5分で失効し、download は端末から fresh resolve する。
- **P2-01 への継続事項**: core の保存 executionMode は旧 literal `offline`、公開契約は `offlineExecuting`。P2-05 は編集所有範囲に従い server の read model で契約値へ変換した。保存 PlaybackSession の enum 統一は core 所有者が修正する必要がある。

P2-05 は上記 port と capability limit の配線を完了した。P1-01 への未解消事項は公開 lifecycle と activation 前 journal の sequence 調停である。追加 module は不要で、統括への module 変更依頼はない。

## TDD の証拠

Red の変更: `internal/offline/offline_test.go` を追加。コミット案: `test: offline plan と再送に耐える reconcile の仕様を追加`。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/offline -run 'TestOfflinePlanOnly|TestOfflineReconcileDurability|TestForwardedBatch' -count=1 -race
```

実出力（exit 1）:

```text
# ux-music-sidecar/internal/offline [ux-music-sidecar/internal/offline.test]
internal/offline/offline_test.go:31:103: undefined: Service
internal/offline/offline_test.go:32: undefined: New
internal/offline/offline_test.go:32: undefined: Options
internal/offline/offline_test.go:38:80: not enough arguments in call to must
        have (unknown type)
        want (T, error)
internal/offline/offline_test.go:40:94: not enough arguments in call to must
        have (unknown type)
        want (T, error)
internal/offline/offline_test.go:40: undefined: ordersFor
internal/offline/offline_test.go:40: undefined: stateID
internal/offline/offline_test.go:40: undefined: actionNames
internal/offline/offline_test.go:40: undefined: Step
internal/offline/offline_test.go:40: not enough arguments in call to must
        have (unknown type)
        want (T, error)
internal/offline/offline_test.go:40: too many errors
FAIL    ux-music-sidecar/internal/offline [build failed]
FAIL
```

Green の変更: `internal/offline/{service,plans,transitions,reads,reconcile}.go` と `internal/playback/offline.go` を追加し、test fixture に媒体 port を接続。同じコマンドの実出力（exit 0）:

```text
ok      ux-music-sidecar/internal/offline  10.263s
```

コミット案: `feat: iPhone と Watch の offline plan と永続 reconcile を実装`。

Refactor の変更: 上記実装・テスト、`internal/playback/{core,reports,transactions}.go` と本書。観測経路を共通化し、online/offline occurrence の衝突と commit 後応答喪失時のメモリ不一致を修正。ページ読み取りを必要範囲へ絞り、分割 ack・実 Job runner・同時 batch・最終 commit 前後の障害・phase の directive・scope/credential 失効を補強。コミット案: `refactor: offline の観測受理と障害回復を playback core に統合`。

最終の指定コマンドと実出力（すべて exit 0）:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/offline -run 'TestOfflinePlanOnly|TestOfflineReconcileDurability|TestForwardedBatch' -count=1 -race
```

```text
ok      ux-music-sidecar/internal/offline  5.463s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/offline ./internal/playback ./internal/application -count=1 -race
```

```text
ok      ux-music-sidecar/internal/offline      9.957s
ok      ux-music-sidecar/internal/playback    17.108s
ok      ux-music-sidecar/internal/application  7.601s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/offline ./internal/playback
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./internal/...
```

両コマンドとも出力なし、exit 0。git diff --check も成功。

## ホスト側で検証することと残るリスク

- P1-01 の enum 追補後、三 transport を実 DTO/schema 検証付きで通し、部分 plan、TV、別 target、失効 origin、無許可 relay を拒否すること。
- 実プロセスを activation、collecting、finalising、authority commit の前後で終了し、repository reopen → jobs/playback Recover → reconcile の順に履歴・統計・stale position・directive を確認する。unit の障害注入は commit 前/後の装飾 repository と service 再生成によるもので、OS kill の代替ではない。
- Swift executor の canonical JSON、asset SHA-256、固定遷移、journal fsync、entryOccurrence、activation の原子的保存、期限停止、final freeze、snapshot 適用を確認する。Swift build/Simulator は本環境では実行していない。
- AssetResolver の実 media/file adapter と processing/gain の接続、credential expiry cap、origin の scope 縮小を host 実装で確認する。phase と computed gain は解消済み。公開 lifecycle と上記の保存 executionMode の不一致は継続事項。
- protocol receipt と plan lock は実行期間に応じて蓄積する。恒久 dedup を維持する圧縮・保持方針は別途必要。MaxOfflineBytes は manifest に含まれる entry ごとの byteSize の合計であり、同一 asset を複数 entry が参照した分も加算する。
- 全 unit 統合後、受入4コマンドを再実行して差分をレビューし、統括側でコミットする。server/** の並行 unit の変更は本 unit の変更に含めない。

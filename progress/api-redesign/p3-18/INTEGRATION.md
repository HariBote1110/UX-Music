# P3-18 Sync protocol 統合報告

`internal/syncprotocol` に5操作を実装した。必須10シナリオを含む26テストが実 repository、固定時計、OpenAPI schema 検証を使って通る。署名は導入していない。コミットは実行していない。

## 接続方法

```go
spool, err := syncprotocol.NewFileSnapshotSpool(root)
service, err := syncprotocol.New(syncprotocol.Options{
    Repository: repo,
    Clock: clock,
    Random: random,
    HostDeviceID: hostDeviceID,
    Spool: spool,
    Assets: assets,
    SnapshotTTL: 15 * time.Minute,
    MaxSpoolBytes: 2 << 30,
})
```

`New` は `(*Service, error)`、`NewFileSnapshotSpool` は `(SnapshotSpool, error)` を返す。Repository、Spool、空でない HostDeviceID が必須。Clock は省略時 `time.Now`、Random は `crypto/rand.Reader`、SnapshotTTL は15分、MaxSpoolBytes は2 GiB。Random はsnapshot IDに使う。寿命中にHostDeviceIDを変更しないこと。

各メソッドの署名は `context.Context, application.Caller, api.<Operation>Request` → `api.<Result>, error`。

| メソッド | 結果 |
|---|---|
| CreateSyncSnapshot | SyncSnapshot |
| ReadSyncSnapshot | SyncSnapshotPage |
| ListSyncChanges | SyncChangePage |
| ImportSyncChanges | SyncImportResult |
| AckSyncChanges | MutationReceipt |

P3-16がportに追加して直接委譲する。現在の `application.SyncService` はrunnerの2操作だけを持つため、このunitでinterface適合宣言は追加していない。Jobはこのpackageにはなく、P3-08が所有する。

DevicePrincipalはdispatcherでlive credentialとsync.read/writeの検査を受ける前提。serviceはprincipal種別・送信者・owner・relay・observationのhistory.appendを検査する。localはsnapshot/change読取りとsnapshot作成が可能だが、importとackはpermission_denied。

AssetSourceは次の狭いinterface。P3-15の実装を注入する。

```go
type AssetSource interface {
    OpenAsset(context.Context, string) (io.ReadSeekCloser, api.Asset, error)
}
```

参照assetは開閉して存在だけを確認する。not_found/os.ErrNotExistはdeferred、それ以外はbatch全体の型付きエラー。未注入時は要求の同じrepository SnapshotでAssets descriptorを確認する。原本の物理的存在まで確認する本番構成では必ず注入する。artworkIdはassetIdではないのでassetとして扱わない。

## 固定snapshotとspool

- 作成の各試行は一つのrepository Snapshotだけを読む。entityType → entityIdの順で、最大200件のJSONページを保存する。live entityと保持中のtombstoneをページ単位のiteratorで併合する。同じIDの新しいlive entityがあればそちらを採る。
- 各ページ・metadata・cursor鍵は0600、directoryは0700。ファイルとdirectoryのfsyncを終えてからcheckpointをcommitする。返却DTOやserviceエラーにはパスを出さない。
- Spool.Bytesでlive spool全体の容量を制限する。metadataと鍵も容量に含む。上限超過ではinsufficient_storage、checkpoint/receiptは作らず作成中spoolを削除する。
- checkpointIdとsnapshotIdは同じランダムID。SyncCheckpointRecordは `<peerDeviceId>/<snapshotId>` に保存し、固定viewのrevision・ページ数・期限を記録する。checkpointはそのSnapshotでのChangeLog末尾を指す。
- ReadSyncSnapshotはcheckpointの存在・所有者・期限だけをrepositoryで確認し、本文はspoolから1ページだけ読む。limitは1〜200、既定200。保存ページの境界ではlimitより少ない件数を返すことがある。
- カーソルはHMAC付きで、種別・resource・revision・principalのkind/device/generation/scopes・発行時刻に結合する。鍵はspool内に永続化するので、同じrootで再起動しても期限内のsnapshotを読める。鍵はprovenanceの署名ではない。
- 別peerのsnapshotはnot_found、期限切れ・別snapshotのcursorはcursor_expired。期限切れcheckpointは期限切れの判別用に保持する。
- `ExpireSnapshots(ctx) error` は期限切れ・孤立spoolを削除する。Newも同じ照合を行う。作成・清掃と読取りはRWMutexで競合を防ぐ。repositoryとspoolをまたぐtransactionはないため、commitの成否が不明なときはspoolを残し、起動時または清掃時にcheckpointと照合する。

## ownership・revision・delta

自ホストが作ったTrack/Album/PlaylistはDTOのrevisionをownerRevisionとして使う。これは他unitが最終変更commitのrepository revisionを保存する規約に依存する。import済みreplicaは保存したownerとownerRevisionを保持する。ownerRevisionは単調増加で、連続する必要はない。ホストが全repository共通revisionを使うため、C05の「連続ownerRevision」から意図的に外している。

importの各変更について、外側のowner/origin/revision/sequenceとProvenanceの一致を検査する。upsert/tombstoneはorigin=ownerでなければ拒否する。直接送信はcaller=origin=owner、observationはcaller=originかつhistory.appendを要求する。relayはcaller自身のPeerAuthorisationRecordを読み、deviceId/peerDeviceIdの一致、relayAllowedとmayRelay、upsert/tombstoneのowner allowlistまたはobservationのorigin allowlistを検査する。正当なrelayではrelayDeviceIdを送信callerに設定する。remoteからホスト所有entityへの書込み、既存entity/tombstoneと別ownerの書込みはpermission_denied。

ownerRevisionが下がる変更はprecondition_failed。同revision・同kind・同payloadHashはduplicate、同revisionの異内容はprecondition_failed。削除ではTombstoneRecordとentity削除を同じcommitに入れる。古い・同revisionのupsertは拒否する。墓標回収後もprovenanceを残すので復活を許さない。

ListSyncChangesはChangeLogのTrack/Album/Playlist/Observation/Tombstoneを変換する。import由来はprovenanceのChangeLog本文に保存した元changeを使うため、同じentityの過去版が最新値へ置き換わらない。転送時のrelayDeviceIdはホスト。origin端末へのechoは除外する。ホスト由来のoriginSequenceはChangeLog sequence。entityのChangeLogとimport provenanceの両方から同じ変更を返さない。

cursorはprincipalに結合する。最初の残存sequenceとcursorの直前からの読取りで、compactionによる欠落を検出する。欠落・不正cursorはcursor_expired。deltaはimmutable ChangeLogを読み、ページ列の上限sequenceとrevisionを最初の読取りに固定する。NextCursorはその固定headまで、最終SnapshotCursorはその先の変更へ続く。履歴entityの再構築や旧revisionのrepository Snapshotは要求しない。未対応のfilter/sort、範囲外limitはinvalid_request。

## JCSとpayloadHash

`CanonicalJSON([]byte)` と `PayloadHash(any)` を公開した。RFC 8785に従い、payload全体、すなわち `{"kind":...,"value":...}` をcanonicaliseしてSHA-256を取り、小文字hexで表す。payloadなしのtombstoneはJSONの `null` をhashする。

Swift側でも以下を合わせること。

- object keyはUnicode code point順ではなくUTF-16 code unit順。arrayの順序は維持し、空白を付けない。
- stringはUTF-8。quoteとbackslash、制御文字だけをRFCの形式でescapeする。`\b \t \n \f \r` と小文字hexの `\u00xx` を使い、slash・HTML文字・通常の非ASCII文字はescapeしない。Unicode正規化は行わない。
- numberはIEEE 754 binary64の最短往復表現。絶対値が1e-6以上1e21未満なら通常表記、それ以外は小文字eの指数表記。正指数の+は残し、指数の余分な0は除く。負の0は0。
- 重複key、不正UTF-8、孤立surrogate、非有限数、末尾の余分なJSONは拒否する。revision・sequence・byte sizeは数値化せずdecimal stringのまま扱う。

importではduplicate候補にもhashを再検査する。hash不一致はitemのinvalid_requestであり、batch自体は成功する。

## import・履歴・ackの原子性

1batchは1〜200件。entity、各entityと同内容のChangeLog、TombstoneRecord、ReplicaProvenance、SyncAckRecord、永久sequence receipt、command receiptを一つのCommitRequestに入れる。ExpectedRevisionが競合した場合だけ新しいSnapshotから最大8回再計算し、その後はresource_busy。容量不足はinsufficient_storageで、receipt・ackも進めない。repositoryのAfterCommit faultはcommit済みの可能性があるため、repositoryを再openして同じRequestIDで再送する。

commandの冪等キーはprincipal（kind/device/generation/scopes）・operation・Caller.RequestIDに結合する。同じ入力は保存済み結果を返してcommitしない。同じキーの異入力はprecondition_failed、空RequestIDはinvalid_request。receiptの期限は設定しない。deferredの結果も同じキーではそのまま返すため、assetやtrackを補った後の再試行には新しいRequestIDを使う。

observationはobservationIdと(originDeviceId, originSequence)の両方で重複を検査する。同じbodyはduplicate、異内容はrejected。参照trackがない場合はdeferred。適用時はPlayObservation、TrackStatistics（play countと最大lastPlayedAt）、playback共通のObservationReceiptRecord、HistoryStreamのPlayHistoryEntryを同一commitへ入れる。共通receiptのkeyとoccurrence identityはplaybackの規約に合わせた。Syncから受け取った後、playbackへ再送されても共通receiptで二重計上を防げる。観測1件を1回加算する規則は現行playbackに合わせている。

receive stateはoriginごとにReceived/Applied/Rejectedの範囲を持つ。receivedThroughはReceivedの連続prefix、appliedThroughはAppliedの連続prefix。rejectedRangesとmissingRangesを計算する。最大sequenceをackにしない。最初のdurable dispositionは後から別内容の再送や権限変更で書き換えない。deferredの本文・sequence receiptは保存しない。

公開SyncImportResultのackは一つしかない。複数originのbatchもすべて保存するが、返却ackはcallerのoriginを優先し、それがなければorigin ID昇順の先頭。P3-08はoriginごとにbatchを分けること。

AckSyncChangesはホストstreamへのcallerのdurable ackを保存する。streamIdは `sync`、originDeviceIdはHostDeviceID。checkpointにはホストが返したchanges cursorを使う。受信先が生成したimport結果のreceive checkpointとは用途が違う。receivedThrough/appliedThrough/拒否/欠番の整合を検査し、配布上限を超える範囲はinvalid_request。上限はこのprocessでそのprincipalに返した最高ChangeLog sequence。記録がない場合は、指定どおりChangeLog headを上限とする。

送信ackと受信ackは別の永久receiptに保存する。SyncAckRecordの同じdevice keyを両方向が共有しても、内部の両方向状態は失われない。公開SyncAckにreceivedRangesがないため、送信ackの保存は連続prefixと明示rejectedRangesの範囲に限定する。

`CompactTombstones(ctx) (int, error)` は90日以上経ち、SyncAckRecordを持つ全peerの送信ackが削除ChangeLog sequenceまで届いた墓標だけを回収する。送信ack不明のpeerは0として扱い、受信originのackを配布済みackとして流用しない。provenanceとsequence receiptは永久に保持する。ChangeLog自体はcompactしない。

## 保存型の不足と選択

指定されたread-first資料とHEADには以下の不一致・不足があった。新しいschema/collectionや依存moduleは作っていない。

| 不足 | このunitでの扱い・P3-Cへの依頼 |
|---|---|
| ReplicaProvenanceにはowner/revision/hash/sequence専用欄がない。layoutもTrackId keyのみ | 生成DTOの既存OriginalValueに `{change: SyncChange}` を保持。Trackは従来のTrackId、他kindは `kind/entityId` を暫定keyにする。既存Track keyとの衝突と保存済みchangeのkind/ID不一致はpermission_deniedで拒否する。型付きの汎用replica記録と、entityTypeを含む衝突しないkeyの正式化が必要。旧migration provenanceにowner情報がない場合はホスト扱いとなるため、移行時の補完も必要。 |
| SyncAckRecordにはdirection・applied/rejected範囲・拒否理由がない | repositoryの永久Receipt.Responseに補助状態とsequenceごとのhash/結果/拒否理由を保存する。型付きの送受信状態が必要。 |
| ホストが配布したsequenceの永続欄がない | process内の最高配布sequence、記録なし時はheadを使う。durable delivered-throughを追加する。 |
| SyncPlaylistPayloadはPlaylistだけでentry本文を持たない | 空playlistはimport可。非空playlistはdeferredで保存・ackをしない。snapshot/deltaはdescriptorを返すが、entry transferは未完。entries配列または固定entry page参照の契約と親IDの保存形式が必要。未定義JSON fieldは足していない。 |
| payloadなしtombstoneにはentityTypeがない | 既存entity/provenance/tombstoneから一意に推定する。未知ID・複数kindの曖昧なIDはinvalid_request。payloadがあればそのkindを使える。entityType欄が必要。 |
| ChangeLogEntryにはcommit revisionとcompaction floorがない | Track/Album/PlaylistはDTO revision、Tombstoneは記録revisionを使う。revisionを持たないローカルObservationと墓標のないDeleteは読取りSnapshotのrevisionへフォールバックする。この場合「最終変更commitのrevision」の完全な再現はできない。commit revisionと、全件compact後も残るfloor APIが必要。 |
| private collectionも含むChangeLog sequenceをoriginSequenceにする一方、wireにはSync entityしか流れない | 受信originには非公開entry分の欠番が現れ得る。受信prefixを推測で飛ばさない。省略rangeの通知またはSync専用sequenceが必要。runnerは送信側cursor traversalのdurable ackとoriginのreceive ackを区別する。 |
| SyncAckは疎なreceivedRangesを表せない | prefix以降のapplied範囲を正確には保存できない。receivedRangesの任意追加を依頼。 |

## 他unitへの依頼

- **P3-08**: protocolを呼び、originごと・200件以下に分割する。deferredはtrack/asset補完後に新RequestIDで再送する。拒否のfailure archiveを残す。ホスト所有変更はproposal Jobへ送る。allowlist設定時はPeerAuthorisationRecordとAuthorisationのdevice/relay整合を守る。非空playlistは契約追補まで完了扱いにしない。
- **P3-15**: AssetSourceを接続し、未完成assetをOpenAssetで公開しない。not_foundとI/O障害を区別する。
- **P3-16**: 5メソッドのport・registry composition、認証済みCallerと安定したRequestID、同じrepository、private spool root、P3-15 AssetSourceを接続する。Serviceはrootごとに一つ作る。ExpireSnapshotsとCompactTombstonesを定期実行し、終了前に呼出しをdrainする。checkpointとspoolを別々にrestoreしない。全transportのenvelope、error、イベントの公開射影も確認する。ReplicaProvenance.OriginalValueや内部receiptを公開イベントへそのまま流さない。
- **P3-11**: このprotocolにfile selection/grantの依存はない。追加実装依頼なし。spool rootはP3-16のbootstrapから注入する。
- **P3-C**: 上表の型・key・playlist entry transfer・tombstone entityType・送受信範囲・配布watermark・ChangeLog metadataを追補する。公開契約をこのunitでは編集していない。

## TDDの証拠

段階ごとの変更ファイル・実行コマンド・出力・日本語コミット案は[TDD.md](TDD.md)に記録した。最終のraceテスト、vet、package buildはexit 0。

## 検証範囲と残るリスク

必須テストに加え、再起動後の固定ページ、任意limit、全保存entityのschema、8回のrevision競合、RequestID再送・異入力・欠落、同時import、delta head固定、provenance key衝突拒否、共有history/receipt、容量障害、権限縮小、欠落assetも検証した。返却DTOと保存entityはkin-openapiで検証する。期待hashはSHA-256から、範囲・数はfixture操作と計算から求める。

ホスト側では、P3-16の全transport接続とイベント、P3-15の実asset I/O、P3-08の複数peer/outbox/再送とproposal、各クライアントのJCS一致を確認すること。Swift・Xcode・simulator、全moduleのbuild/test、実ディスク満杯や電源断はここでは実行していない。既知のserver赤テストは変更・実行していない。

ChangeLog headや墓標sequenceの探索と、未索引の既存observation検査には全件走査がある。メモリはページ単位だが、長期運用・大規模履歴の速度は未測定。永久receipt/provenanceと期限切れcheckpointの保存量も増える。公開契約追補なしでは非空playlist転送、未知IDの型なし削除、元commit revisionと完全compaction検出を完全には保証できない。これらを完了したものとしてrunnerへ渡さない。

手動編集は担当packageとこのprogress directoryのみ。追加依存・go.modの編集・git書込みは行っていない。指定のGoコマンド実行と並列作業の間に共有ツリーのgo.sum追加差分も観測したが、起因を断定できず、担当外ファイルなのでrestoreしていない。オーケストレーターは他worker分と合わせて確認し、このunitの差分へ混ぜないこと。

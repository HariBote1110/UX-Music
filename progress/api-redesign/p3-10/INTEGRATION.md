# P3-10 CD metadata・リッピングの引継ぎ

編集対象は `internal/discservice/**` と本ディレクトリのみ。別 worker の未追跡ファイルには触れていない。コミット、依存追加、go.mod / go.sum の直接編集は行っていない。終了時の共有ツリーには go.sum の追加 checksum 差分が存在する。途中の status にはなかった差分で、並行作業があるため発生元は断定せず、所有範囲外として変更・復元していない。

## 構築とポート

`discservice.New(Options{Repository, Clock, Random, Jobs, Drives, Metadata, Grants, Issuer, Importer, Artwork}) (*Service, error)`。

- Repository は共通の repository。Clock は `func() time.Time`、Random は `io.Reader`。省略時は実時計と crypto/rand.Reader。Clock は候補参照の15分の期限、Random は一覧の opaque snapshot token に使う。
- Jobs は `AcceptInCommit(context.Context, jobs.AcceptRequest, jobs.CommitExtras) (Job, error)` と `Start(string, jobs.Runner) error` の狭い interface。実体は共通 jobs.Service。
- SearchDiscMetadata / RipDisc は既存 PlatformService と完全に同じ引数・返値。ListDiscs / SelectDiscMetadata / EjectDisc も Caller と生成 Request / Result を使う通常メソッドとして実装。すべて local principal のみ。
- GrantResolver.ResolveGrant は指定どおりの署名。platformservice.Service の構造的適合をテストで確認した。directory grant は絶対パス一つを要求し、resolver の not_found / precondition_failed はそのまま返す。
- GrantIssuer は `IssueFileGrant(context.Context, application.Caller, []string) (GrantId, error)`。HEAD の platformservice にこの発行メソッドはない。P3-16 で platformservice 側の正式な発行経路または同じ所有者・期限規則を持つアダプターを用意すること。
- LibraryImporter.ImportLocalFiles は libraryjobs.Service と同一署名。purpose は `track`。ArtworkImporter.ImportArtwork は librarymetadata.Service の `ImportArtwork(context.Context, application.Caller, LocalFileImport) (Job, error)` と同一署名。両方の構造的適合をテストで確認した。

## ドライブと metadata

DiscBackend は List / RipTrack / Eject。Drive は物理ドライブ ID、cdrip.TOC、任意 CDText を持つ。RipTrack は一曲を指定ファイルへ書き、context の取消しを尊重する。

`RipperBackend{Ripper, Probe}` が pkg/cdrip の製品用アダプター。既定ドライブ ID は `default`。secure を旧 `paranoia`、burst を旧 `burst` / cdparanoia の `-Z` に変換し、encoding と bitrate を渡す。BeginRip / release で低層も予約する。作業ディレクトリを output grant 内に作り、成功ファイルだけを指定先へ移し、途中のファイルとディレクトリを削除する。legacy App と Ripper インスタンスを共有しないこと。

既存 GetTrackList は曲番号・セクター長しか公開しないため、既定アダプターは先頭 LBA=0 と連続セクターを仮定して TOC を再構成する。正確な TOC・CD-Text が必要なホストは Probe を注入する。Probe を使う RipperBackend のドライブ ID も `default` とする。複数ドライブは別の DiscBackend 実装を渡す。この公開低層 API の不足は今回の範囲外であり、実 TOC と再構成 TOC の同一性は保証できない。

disc ID は `disc_` + 小文字16進 SHA-256。入力は `json.Marshal(cdrip.TOC)` のバイト列そのもの（Tracks の Number / StartLBA / Length / Audio、LeadOutLBA）。Probe は物理トラック順を固定すること。タイトル・ドライブ名は含まない。同じ TOC は同じ ID となり、完全に同じ TOC の複数の物理媒体は区別しない。テストでは TOC を JSON 化して SHA-256 を計算し、返された ID と比較する。

CDTextSource と HTTPMetadataSource が MetadataSource を実装する。CD-Text を常に最初に試し、その後は Options.Metadata のプロバイダー順、同一プロバイダー内は score 降順・releaseId 昇順。重複 releaseId は先の候補を採る。cdtext を注入すると既定 CDTextSource を置換できる。HTTPMetadataSource は `Provider: "musicbrainz"` / `"vocadb"` を一つずつ渡す。Client / BaseURL / CoverArtURL はテストやホスト構成で注入可能。MusicBrainz は TOC または文字列検索、VocaDB は文字列検索を行い、詳細の曲情報も取得する。MusicBrainz の同一インスタンス内の送信間隔は1秒。HTTP の失敗はプロバイダー名付き ApiError にして result.errors に残し、他の候補検索を続ける。

search 入力に discId がないため、toc に disc ID または標準 TOC 文字列（空白区切り・`+` 区切り）を受け付ける。toc 省略時は現在のディスクが一つであることを要求する。provider は `all` / `cdtext` / 注入したプロバイダー名。候補は disc ID と search Job の対応をメモリに保持し、排出・媒体消失で削除する。候補参照は15分で失効する。選択では音声 TOC と候補の曲数・曲番号集合を照合し、選択 revision を増やす。検索結果の track count を TOC に合わせて水増ししない。選択済みなら rip 入力 metadata と選択結果の一致を要求する。

## 受付・保存・取消し

変更要求には RequestID が必須。Receipt キーは principal kind / device ID / credential generation / RequestID の SHA-256、内容の hash は operation と入力に束縛する。同じ key と入力は同じ初期応答、異なる入力・operation は precondition_failed。受付は AcceptInCommit 一回で JobDefinition・JobRecord・Receipt を保存し、成功後だけ Start する。Receipt と JobDefinition.Input の key を同じ snapshot から照合して初期 Job を再構成する。競合は新 snapshot から最大8回、尽きたら resource_busy。

通常の Select / Eject は Receipt 一回だけの commit。ディスクと選択は指定どおりメモリ上の状態であり、独自 collection / schema は追加していない。Select の冪等リプレイは revision を増やさない。Eject はサービスがリップを予約している間 resource_busy。force flag は契約にない。物理排出は repository のトランザクションには含められず、排出後・Receipt 保存前の異常終了は厳密には原子的にできない。

リップは一曲ずつ。選択 metadata の曲名でファイル名を作り、曲番号と Job ID を付ける。同名ファイルの上書きを避け、partial を完成先へ排他的にリンクしてから削除する。AAC / ALAC の完成拡張子は m4a。出力ファイルシステムには hard link 対応が必要で、非対応の場合は当該曲が失敗する。ImportLocalFiles の子 Job に `JobId:track:曲番号` の RequestID を渡し、終了と LibraryItemResult.trackId を確認する。

各曲の DiscTrackItemResult（成功時 trackId、失敗時 JobItem.error）、最大一件の JobItemPage、JobDefinition、JobRecord、すべての変更に対する ChangeLog、項目 Receipt を同じ ExpectedRevision の commit で確定する。200件以下というバッチ上限を満たす。最終状態と DiscRipResult も一回の commit にまとめ、結果参照が終端 Job の revision で読み取れるようにする。reading は型付き DiscRipProgress、項目確定は共通 writing 進捗を保存する。

AddedTrackIdsRef / FailedItemsRef はどちらも当該 Job の `/jobs/{id}/items` を指す。trackId を持つ成功項目と error を持つ失敗項目を参照先から選別する。現 jobs の filter 非対応に合わせ、未実装の filter URL は作らない。テストは結果に入った cursor と snapshotRevision をそのまま ListJobItems に渡して検証する。

Cancel と項目 commit の競合は同じ repository revision で再検査する。取消し済みの Job に新しい処理を開始しない。例外として、既に受理された子 import の完了だけは取消し後に照合し、成功 trackId と結果を終端状態を維持したまま同時保存する。親と子の library commit は、指定の ImportLocalFiles ポートを跨ぐため一つのトランザクションにはできない。途中の partial は削除し、インポート済みの完成ファイルは保持する。外部の媒体取り外しも同様。EjectDisc による能動排出は動作中には拒否する。

子 import の通常の待機上限は5分。親取消し後は最大2秒だけ結果を待ち、shutdown が子 Job の中断待ちで長時間停止しないようにする。受理後の結果が不明な完成ファイルは、ライブラリから参照済みかもしれないため削除しない。この場合は trackId を確定できず、子 Job とファイルの後続照合が必要。プロセス異常終了時も同様に、受理済み Job の回復は共通 jobs.Recover に委ねる。

artwork は選択候補の URL または legacy の data:image を取得し、ファイル grant 発行→ImportArtwork→子 Job の終了確認を行う。20 MiB を上限にする。既存 artworkId は descriptor の存在を確認する。取得・発行・import の失敗は artworkWarning にし、音声の成功を失敗にしない。ImportArtwork は素材の保存までを担当し、現在の DiscBackend ポートは音声への画像埋込みや artwork の曲への割当てを行わない。

## P3-16・P3-C への依頼

1. P3-16 は同じ repository と jobs.Service、platformservice の GrantResolver、GrantIssuer、libraryjobs.Service、librarymetadata.Service、ホストの DiscBackend と metadata source を渡し、5操作を配線する。先に jobs.Recover を実行し、終了時は jobs.Close の後に repository.Close とする。
2. P3-11 / P3-16 はプログラムから完成ファイルと artwork の file grant を発行する経路を追加する。テストに用いた発行器は製品用ではない。
3. P3-C は候補ページの契約を確定する。現 releasesPageRef に対応する生成ページ型・取得 operation がない。暫定参照は `/discs/metadata/searches/{jobId}/releases`、cursor は search Job ID、snapshotRevision はメモリ結果の `1`。`MetadataCandidates(ctx, caller, searchJobId) ([]DiscMetadata, error)` で読み出せるが、この URL は既存 dispatcher に未登録。新 operation を増やさない方針なら search 結果への任意候補配列の追加を検討すること。
4. P3-C は DiscMetadata の revision と DiscTrack の title を検討する。現 schema にないため選択 revision は内部のみ、曲名は Candidate.Titles に保持する。手動編集は Select の schema にない。rip の inline metadata にも曲名がなく、未選択時の曲名は Track N となる。search の明示的 discId 追加も候補。
5. P3-C / jobs 基盤は AcceptInCommit と Start / ReportProgress の ChangeLog を補う必要がある。現在の AcceptInCommit は内部採番した JobDefinition ID を呼出側に渡さず、同レコードの ChangeLog を自動追加もしない。呼出側でその ID を予測することはしない。自前の曲・最終結果 commit は全レコードを記録するが、基盤の受付・進捗 commit の ChangeLog はこのままでは不足する。さらに実際の server/apiruntime_events.go は説明文と異なり、library entity の snapshot 差分と jobs.Notifier を使う。自前の原子的な終端 commit は JobHandle.Finish を経由しないため、P3-16 はその ChangeLog / Job 更新から jobs.completed を通知する配線を追加する必要がある。
6. P3-16 は候補の公開方法、選択 revision の表示、画像の埋込み・曲への割当て、子 import 受付後のクラッシュ／取消し時の照合を合成テストで確認する。

## TDD の証拠

全コマンドはリポジトリルートで `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を指定した。開発スキルのコミット規約と共通 progress 索引の更新は、今回の明示的な禁止・所有範囲を優先した。

### Red

変更: service_test.go。必須5テスト、取消し・排出の副ケース、実 repository、fake clock / backend / grant / importer、構造的適合、生成 DTO の OpenAPI 検証を先に追加した。

`go test ./internal/discservice -count=1`、終了1:

```text
# ux-music-sidecar/internal/discservice [ux-music-sidecar/internal/discservice.test]
internal/discservice/service_test.go:30:7: undefined: LibraryImporter
internal/discservice/service_test.go:31:7: undefined: ArtworkImporter
internal/discservice/service_test.go:32:7: undefined: GrantResolver
internal/discservice/service_test.go:33:7: undefined: JobService
internal/discservice/service_test.go:36:45: undefined: Drive
internal/discservice/service_test.go:37:46: undefined: Drive
internal/discservice/service_test.go:46:48: undefined: Candidate
internal/discservice/service_test.go:48:40: undefined: Drive
internal/discservice/service_test.go:48:73: undefined: Candidate
internal/discservice/service_test.go:62:24: undefined: Service
internal/discservice/service_test.go:48:73: too many errors
FAIL ux-music-sidecar/internal/discservice [build failed]
FAIL
```

コミット案: `test: CD metadata とリッピングの契約テストを追加`

### Green

変更: service.go / operations.go / rip.go を追加し、service_test.go の Close の返値に関するコンパイル修正と整形を実施。

同じコマンド、終了0:

```text
ok  	ux-music-sidecar/internal/discservice	5.304s
```

コミット案: `feat: CD metadata 選択と曲単位のリップ Job を実装`

### Refactor・検証補強

変更: backend.go / providers.go / edge_test.go を追加。既存実装の終端 commit と PageRef を整理、排他的な完成ファイル作成、子 import の取消し時照合、context 対応、CDTextSource を補強。schema のロードだけをテスト内で一度にまとめ、各 DTO の検証は継続した。本書と索引を追加。

補強した HTTP テストでは、取消済み context を無視する fake transport に対して VocaDB が成功してしまうことを検出した:

```text
--- FAIL: TestHTTPProviders (2.47s)
    --- FAIL: TestHTTPProviders/vocadb (0.24s)
        edge_test.go:234: cancel ignored
FAIL ux-music-sidecar/internal/discservice 5.627s
FAIL
```

HTTP adapter の送信前 context 検査を追加した。子 import を残したまま jobs.Close する試行では、旧実装の5分待機が残ったため試行を中断した。取消し後の待機を2秒に制限し、TestShutdownDuringImport で終了できることを検証した。最終検証結果は次節に記載。

コミット案: `refactor: CD アダプターと取消し時の結果保存を整理`

## 最終検証とホスト確認

`go test ./internal/discservice -count=1 -race`、終了0:

```text
# ux-music-sidecar/internal/discservice.test
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-4225285199/000012.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
ok  	ux-music-sidecar/internal/discservice	34.523s
```

`go vet ./internal/discservice`、終了0、出力なし。リンカーの警告は上記のとおりで、race テスト自体は成功した。

必須テストに加え、同一要求の並行リプレイ、競合再試行、変更された入力の拒否、項目 commit の全 ChangeLog、結果 PageRef からの実読取り、ローカル制限、grant エラー、曲番号重複、排出後の候補消去、HTTP 応答・低層コマンドの fake、子 import 中の親取消しを検証した。テストは実ドライブ・実ネットワークを使用しない。

ホストでは実 TOC / CD-Text、secure / burst の音声、ffmpeg の全 encoding / bitrate、実媒体の取り外しとドライブ busy、権限のある directory grant、製品の file grant 発行と実 library import、artwork の取得・保存、イベントと候補の UI 接続を確認すること。Swift・Xcode・Simulator、既知の server の red test は実行・変更していない。

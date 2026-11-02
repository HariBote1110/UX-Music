# repository の組み込み

`Open(directory, Options{})` は BENCHMARK.md で選定した SQLite を開く。`Snapshot(ctx)` は取得時の revision に固定される。各読み取りの返却 byte slice は呼出側が変更できるコピーである。読み取り後に `Err()` を確認し、使い終えた snapshot を `Close()` する。長時間保持すると SQLite の WAL checkpoint が進まない。snapshot は repository の生存期間内で使用する。

`Commit` は repository ハンドル内で直列化する。`ExpectedRevision` は十進文字列を完全一致で比較する。空値は旧 store アダプター専用とする。競合は `errors.Is(err, ErrRevisionConflict)` と `errors.As(err, *RevisionConflictError)` で判定でき、結果とエラーの両方に現在の revision がある。成功ごとに revision は 1 増える。entity の削除、change log、receipt、outbox、job、stream append は同一 transaction に入る。

`Subscribe` は解除関数を返す。callback は耐久 commit 後、commit 順に同期実行する。callback から snapshot を読める。callback 内の `Commit` と `Close` は再入できないため、別の処理へ委譲する。遅い callback は次の commit を待たせる。通知内容は revision であり、公開 API event の組み立てと配送は利用側の責務である。他の repository ハンドルや別プロセスの commit は、このハンドルの callback へ配送しない。

`List` は collection 内で ID の昇順、`After` は直前ページ最後の ID を排他的に指定する。`ScanStream` と `ChangeLog` は 1 始まりの連番を十進文字列 cursor とする。cursor は当該 stream の範囲で使う。Limit が 0 以下の場合は 100 件。最終ページの nextKey は空文字列。history fixture の読み取りは ScanStream、queue fixture は単一 entity なので List100 の結果は 1 entity となる。

receipt の有効期限は snapshot 取得時の時計で評価する。期限ゼロは無期限。期限切れ receipt の物理削除は本 unit では行わない。outbox は ID で upsert し、`Delivered` に更新した行は PendingOutbox に出ない。job も ID で upsert する。change log と stream は追記のみ。

`SecretStore.Put(ctx, value)` はランダムな `SecretRef` を返す。repository にはこの参照のみ格納する。file 実装は専用ディレクトリを 0700、ファイルを 0600 とし、保存時に file/directory fsync を実行する。Keychain 化と既存の平文 secret の移行は後続 unit が担当する。SecretStore と repository にまたがる原子的 transaction は提供しないため、先に secret を保存し、repository commit が失敗した場合は未参照 secret を後処理する。

旧 `store` は user data path ごとに遅延 open する。revision 0 なら同じディレクトリ直下の非空 `*.json` を検査し、全件を一つの commit で `legacy` collection へ import する。不正 JSON を一件でも検出したら import 全体を中止する。空ファイルは従来どおり欠損相当として扱う。旧ファイルを削除しない。Load は常に repository から読む。

既存テストが `<name>.json` の生成を要求するため、Save は repository commit 成功後に同名の互換コピーを temp → file fsync → rename → directory fsync で更新する。コピーは読み取りの正ではない。repository とコピーをまたぐ原子性は提供しない。コピーの更新で I/O エラーが起きた場合も repository commit は既に確定している。P1-04 は残存ファイルと repository の revision を区別し、P1-10 は複数 entity の変更を直接一つの repository commit にまとめる。

JSON 候補は `repository_bench_candidates` build tag 専用。同一ディレクトリを複数の JSON ハンドルで書き込む用途は対象外。現在世代と直前世代の二つの document を保持し、検証できた世代だけを採用する。検証できる世代が一つも残らなければエラーにする。crash hook がエラーを返した後はハンドルを閉じて再 open する。

実機での電源断、ファイルシステム障害、C archive への最終リンク、既存 user data の複製を使った P1-04 の移行 rehearsal はホスト側で検証する。公開 API の変更や追加 module は本 unit から要求しない。

# P1-05 application facade の組み込み

`New(Deps)` → `apicore.NewDispatcher(apicore.Options{Capabilities: facade, ValidateResponses: true})` → `facade.RegisterAll(dispatcher)` の順で起動する。transport は dispatcher のみを呼ぶ。GUI の有無は dispatcher の `Headless` に設定する。

registry の 143 操作中、65 操作に handler がある。残る 78 操作は `capability_unavailable`、理由 `notImplemented`。`RegisteredOperations()` は登録対象のコピーをソートして返す。Job を直接返すすべての操作を対象に含めた。handler があることと実サービスの提供は別であり、nil の port は `missingService`、repository 未設定は `missingRepository` を返す。各 port は任意で `Availability` を実装し、`missingPlatform` などの理由を返せる。これらは capabilities と Invoke で共通になる。

## 今回決めた事項

- port は生成済みの要求 DTO 全体を受け取る。path・query・body と `expectedRevision` を保持する。要求が Empty の場合も生成済み DTO を使う。
- port の各呼び出しに `Caller` を渡す。principal・request ID・transport を用いて、port 側が Job の所有者、現行 scope、対象 resource、冪等性などの検査を行う。汎用 scope 検査は dispatcher が担当する。
- 単一 entity の取得では、port の権限検査に成功してから repository の確定済み DTO を読む。port が返す ID は要求した entity の ID と一致させる。getJob は entity collection ではなく `Snapshot.Job` を使う。
- mutation の成功 DTO は port が確定した revision を維持する。receipt・entity・Job の原子的 commit と、受理済み Job の独立した寿命は port の責務である。facade は独自の commit を追加しない。
- 一覧の cursor・watermark・revision は port の snapshot を維持する。単一 entity の最新取得へ置き換えない。
- Track と TrackPage、AlbumTrackPage の可用性は再計算する。FileLocator は repository から読み、実ファイルの可読性と caller に提供可能な replica は `LibraryService.TrackInventory` が返す。保存済み availability の asset/job ID も再利用しない。状態の優先順位は local、downloading、remote、unavailable。YouTube は officialPlayerRequired で、通常音声として playable にしない。
- Track 一覧の FileLocator は一つの repository snapshot で読む。inventory は port がその時点で確認するため、一覧本体の snapshot と可用性の観測時点は一致するとは限らない。可用性には FileLocator の snapshot revision を付ける。
- identity の device ID は保存済み LocalIdentity、fingerprint は `registry.Spec` の SHA-256 を使用する。表示名・roles・version は DeviceService が返す。
- `ConflictError` と `UnavailableError` は、それぞれ sentinel の `ErrConflict` と `ErrUnavailable` を unwrap する。repository の revision conflict も currentRevision を維持して変換する。未知のエラーの内部メッセージは公開しない。
- Limits の既定値は inline/queue 5000、page/batch 200、JSON 1048576 bytes、offline 0 bytes。実運用では `Deps.Limits` に実サービスの上限を渡す。契約の範囲内にする。
- 書き込み範囲の指定を優先し、判断記録と TDD 記録はこのディレクトリに置いた。コミットは実行していない。

## ホスト側で確認すること

P1-10 の adapter を接続し、実際の LAN・bridge・Wails が同じ dispatcher を利用すること、LAN に local 操作が露出しないことを確認する。単一取得の対象 entity、LocalIdentity、受理済み Job が所定の保存先に存在する状態で利用する。

port ごとの resource 権限、Job の owner/scope、冪等性、期待 revision の比較と atomic commit を実サービスで確認する。受理後の Job が要求 context の終了と一緒に取り消されないことも確認する。

実ファイルの削除・権限変更、replica の接続断、download の開始・完了で inventory と availability が変わることを確認する。実機の GUI/dialog、MTP/CD、再生、pairing、Sync は port 接続後の確認対象である。

## 他 unit への依頼と残る範囲

P1-10 は ports.go の interface を実装し、port は並行呼び出しに対応させる。P1-06 の Job adapter は受理済み Job を repository の JobRecord に確定してから返す。P1-07 は ReadEventBatch の port に、topic・subject ごとの検査と cursor の意味を接続する。兄弟 unit の package は import していない。

P1-01 への契約変更要求、追加 module、storage collection の追加要求はない。go.mod・go.sum は変更していない。残る 78 操作、event subscription/byte transfer の配送、実サービス本体は後続 unit/phase の対象である。

# P1-10 統合

## 接続したもの

`server.NewAPIRuntime` を共通の起動点とした。`store.Instance.Repository()` が返す既存ハンドルを利用し、Job 回復 → facade → dispatcher → router の順で組み立てる。runtime が公開する dispatcher は全 transport で共用する。repository を閉じる所有者は store のまま。runtime の終了は冪等で、native bridge、Job、購読、broker、IPC を終了してから、App/ABI 側が store を閉じる。

GUI Startup と headless serve は App の非公開フィールドに runtime を保持する。構築失敗はログに残し、旧 API の起動を継続する。headless は構築時に固定する。ABI v2 も同じ起動点を使用し、従来の GUI dialog callback は専用 Platform port で維持する。

既定で利用可能なのは `getCapabilities`、`getSettings`、`updateSettings`、`getIdentity`、`getJob`、`cancelJob`、`listJobs`、`listJobItems`、`readEventBatch`、`subscribeEvents`。Library/Playlist/Playback/Pairing/Media/Sync/Platform は nil。Device port の discover/pair も missingService とする。ほかの操作の capability 判定は既存 facade/registry に従う。

LAN handler は組み立てるだけで、旧 8765 や別の製品ポートには mount しない。IPC は `ServeLocalIPC` の明示呼出し時だけ起動する。Wails は遅延生成し、main.go の Bind は変更しない。テスト向けに port、時計、repository decorator、credential verifier を差し替えられる。

## 保存とイベント

- Settings の既定値は migration の非公開関数と同じ値を server 内に置いた。facade が保存済み Settings を再読込するため、欠落時だけ既定 DTO を返す読取 view を渡す。起動時にも取得時にも既定 Settings は保存しない。
- Settings の Set/Clear は生成型で処理し、entity・change log・receipt を一度の Commit に含める。Settings の expectedRevision は entity revision と比較し、repository Commit は取得した snapshot revision で保護する。Job/Identity/旧 API が別 collection を更新した場合も、Settings の条件を維持するためである。
- 現契約の SettingsPatch と Caller に独立した冪等性キーはない。暫定的に principal・operation・requestId を receipt のキーに結合し、要求本文の digest も検査する。同じ requestId と本文の再送は、再起動後も保存済み応答を返す。変更した本文でのキー再利用は拒否する。receipt は期限なし。
- LocalIdentity は欠落時に一度だけ生成する。並行呼出しと複数 runtime の singleton mutation を直列化する。hostname を displayName に使用する。Identity にはアプリ版のフィールドがないため、contractVersion は契約の `1.0.0` としている。
- repository の同期 Subscribe callback は snapshot の差分を読み、Phase 1 の library/availability/local.settings/local.network 対象 collection の entity ごとに invalidation を発行する。削除と change log がない Commit も検知し、callback 内から Commit/Close は呼ばない。Job の進捗・終端通知は Notifier で owner と元 scope を付け、古い Job revision を抑止する。
- EventBatch は broker の認証済み cursor を再利用する。現 broker に非同期の一括読取 API がないため、Next に 1 ms の idle timeout を設ける。読み残しは返した cursor から再取得できる。

## 他 unit への引継ぎ

- **P1-01:** SettingsPatch の専用 idempotencyKey、およびアプリ版を載せる必要がある場合の Identity フィールドを確定する必要がある。api/** は変更していない。
- P1-07 の末尾には engine/ack/restart の P1-10 引継ぎがあるが、今回の明示範囲を優先し Phase 2 へ送る。module の追加依頼はない。

## 購読・取消しの追補修正

`subscribeEvents` と `getCapabilities` は runtime が登録する。CapabilityProvider は facade を包み、runtime の登録分を available として、それ以外は facade に委譲する。transport・scope・headless の判定は共通 registry/dispatcher に従う。

application.RegisterAll が固定の capability handler を登録するため、通常の facade 操作は非公開の response 検証付き dispatcher に登録し、共用 dispatcher から委譲する。共用側には EnvelopeSource と response 検証を設定し、通常操作の成功エンベロープ全体を検証する。非公開側は従来どおり内側 DTO を検証し、エンベロープを生成しない。購読の開通応答は EventEnvelope ではないためエンベロープ検証の対象外とし、実際のイベント本文は broker が schema 検証する。不正 Settings DTO の拒否も維持する。internal/application は変更していない。

bridge は nativebridge.Core.OpenSubscription を利用する。Wails は既存 Subscribe 経路を使い、Invoke の購読も同じ経路へ接続する。LAN は apihttp の SSE と Events source をそのまま使う。IPC の bridge HTTP も SSE へ引き渡し、プロセス内 Core.Invoke と区別する。開通した購読は invoke の終了で閉じず、取消し・Unsubscribe・runtime 終了まで継続する。bridge/Wails/LAN/IPC で更新後の invalidation 配送を検証した。

jobs.Service.Cancel は cancelling を途中保存せず、cancelled・取消し結果・JobRecord・definition を一度の Commit で確定する。既存 item page は保持する。runner の取消しと終端通知は成功後だけ行う。repository ExpectedRevision は読み取った snapshot から取り、競合時は新しい snapshot から最大3回再試行する（初回を含め最大4試行）。尽きた場合は競合を返す。ほかの runner mutation の再試行方針は変更していない。

CancelAtRevision も追加し、公開 cancelJob の expectedRevision を同じ mutation snapshot 内で検査する。事前 Get と Cancel の間の競合をなくした。取消しの1 Commit、別 service の並行進捗による実際の revision 競合、再試行上限、保存失敗時に runner を止めないこと、古い Job revision の拒否を検証した。既存取消しテストの中間状態の期待は、仕様に合わせて「cancelled の通知がちょうど一度」に強化し、所有者・scope・context・遅い完了の検査は維持した。以前の P1-06 引継ぎにある2段階 Commit の説明は、この修正で上書きする。

既存 cmd/uxcore の C ハーネスには購読ケースはないため、購読の回帰は server から同じ Core.Invoke を通して検証し、既存 C ハーネスも再実行した。run.sh は直接実行できるよう実行ビットだけ追加し、本文は変更していない。今回の指定 acceptance（server/jobs の race、cmd/store、C ハーネス、通常 build、vet）はすべて成功した。

## 後続 Phase

Phase 2 は playback/queue/directive/engine/report/media の縦切りと再起動回復を接続する。Phase 3 は残りの port、pairing/TLS/credential 検証、機能固有 runner を実装する。Phase 4 は renderer・native client を移行する。Phase 5 で router/Bind を切り替え、旧 API を削除して migration を有効化する。今回 migration は呼び出していない。

## 検証と残る注意

主要3テストと追加の並行呼出し・receipt 再起動・イベント・IPC/Wails・認証済み LAN handler のテストは race 付きで成功。store/cmd のテスト、ライセンス一覧、通常 build、vet、C ABI の symbols/layout/cancel/late-result/barrier も成功した。公開 App メソッドは編集前 HEAD を実行して採取した155件の golden と一致する。ライセンス追加18 module は module cache の LICENSE 類で確認した。

`go test ./server -count=1` は TestMetadataLibrarySaveFailureRestoresFiles で失敗し、無変更 HEAD 4ae1e524 の scratch copy でも同じ失敗を再現した。旧 store は mirror の保存失敗より前に SQLite を確定するため、metadata 側の「cache も元に戻る」という期待を満たさない。この別件は変更しておらず、ホスト確認後に既存不具合として受容された。

`GOOS=windows go build ./...` も HEAD と同じ syscall.Flock、portaudio/USB の build 失敗を再現した。HEAD の比較には git archive と、同じ既存 renderer/dist を使用した。この失敗もホスト確認後に既存不具合として受容された。

ホストでは GUI/headless の実起動・終了、旧 8765 の維持、新 API の未公開、複製データでの legacy/new repository 共有を確認する。snapshot 差分の走査量と receipt の保持量は、後続の大規模ライブラリ統合時に評価する。後続の契約・port 修正後には P1-11 の parity を再検証する。

コミットは実行していない。所有範囲を守り、共通 progress/INDEX.md と package の版は変更していない。

## 既知の負債（親レビュー）

- `server/apiruntime_dispatcher.go` は facade 用の非公開 dispatcher を外側の dispatcher で包む二段構成になっている。原因は、`RegisterAll` が getCapabilities を固定で持ち、runtime が自分で登録した操作（subscribeEvents）を利用可と報告できないこと。入力検証と deadline が二重にかかる。Phase 2 で `internal/application` に runtime 登録操作の可用性を渡す口を設け、一段に戻す。

## P1-11 成功応答エンベロープの修正

- `apicore` が `registry.Spec` の各成功 status の JSON schema を調べ、操作名に対応する `Response` schema に `result` がある場合だけ、6フィールドの成功エンベロープを生成する。`ValidateResponses` はこの schema で内側 DTO を含む全体を検証する。EnvelopeSource が nil の dispatcher は従来の DTO 応答と検証を維持する。
- runtime は外側 dispatcher だけに EnvelopeSource を設定する。handler の呼出し前に broker の最終採番済み sequence を十進文字列として取得し、成功後に新しい repository Snapshot の revision を取得する。未発行の watermark は `"0"`。履歴の間引きや購読ごとの配送件数には依存しない。
- snapshotCursor は `"r1:" + revision` をパディングなし base64url で符号化する。クライアントには**不透明な値**であり、解析してはならない。イベント購読の認証済み cursor やページ cursor と互換ではなく、固定されたページ Snapshot の再開にも使わない。これは handler 後の新しい Snapshot の revision であり、handler が読んだ view 自体を固定する値ではない。読み取り中の変更を扱うため、eventWatermark は必ず handler 前の値にする。
- requestId 未指定時は、dispatcher が既存の実行中要求の追跡用に生成する ID を、エンベロープ対象の Request にも渡す。匿名要求を外部から取り消せない既存動作と、EnvelopeSource が nil の動作は維持する。
- LAN/IPC は共通 Result.Body をそのまま出力する。native bridge と Wails は既存 completion JSON の result にその同じエンベロープを格納する。失敗形式は維持する。
- `writeUpload` の成功 JSON にも契約上エンベロープがあるため、UploadSink は裸の UploadOffset DTO を返す。router は `InvokeWithCompletion` で登録済み handler の成功後に sink を呼び、同じ期限・取消し・watermark/cursor の境界内でアップロード完了を検証する。media/relay のバイト転送と SSE 開通応答にはエンベロープを付けない。
- contracttest は LAN/IPC の status 別 schema で JSON 応答を検証し、SSE は開通時の Content-Type、成功 schema の文字列型、各イベントの EventEnvelope schema を検証する。HEAD は HTTP 上本文を受信できないため、宣言済み status と本文が空であることを検査する。OpenAPI に操作のない OPTIONS の失敗は共通 FailureResponse を検証する。
- parity は requestId・snapshotCursor・eventWatermark の存在と非空を検査してから正規化し、内側の既存可変フィールドの正規化を維持して4 transport のバイト一致を検証する。冪等 receipt は内側 DTO を保存し、再送時のエンベロープ metadata はその呼出しで取得する。command の commit 後に cursor 取得が失敗しても commit は取り消さないため、再送には同じ requestId を使う。

契約・module・生成クライアントは変更していない。ホストでは生成 Swift/TypeScript クライアントから identity を decode できることと、既存 C ABI・GUI/headless の呼出しを確認する。数値 eventWatermark からの replay 接続と broker 再起動時の境界は既存 broker/購読仕様に従う必要があり、本修正では event cursor の形式を変えない。

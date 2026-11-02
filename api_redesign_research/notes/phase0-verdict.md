# Phase 0 判定（契約の穴埋め＋spike）

## 目的 / 仮説
API 再設計（progress/api-redesign/README.md）の土台となる技術上の前提が成り立つかを、小さな実験で確かめる。成り立たなければ、契約を書く前に方針を改める。

1. OpenAPI 3.0.3 の一つの文書から、Go・TS・Swift（4 OS）の型を正しく生成できる。
2. 自己署名証明書と SPKI pin による LAN TLS を、Go サーバーと iOS / tvOS / watchOS の URLSession で扱える。音源は「pin した URLSession でダウンロードしてからローカル再生」、relay は ADTS の逐次受信で成り立つ。
3. ネイティブ橋渡しの C ABI は、非同期 invoke・取消・shutdown barrier・時計の一貫した読取りを、Go c-archive で安全に表せる。

## 環境
- ホスト: この Mac（Apple Silicon, macOS 26 系）。Xcode 26.5 (17F42)、Swift 6.3.2、Go 1.25.5、Node 26.0.0
- 生成器（2 週間以上前の最新版に固定）: oapi-codegen v2.8.0 / runtime v1.7.0、openapi-typescript 7.13.0 / typescript 5.9.3、swift-openapi-generator 1.14.1 / runtime 1.13.1 / urlsession 1.3.2
- simulator: iPhone 17・Apple Watch Series 11・Apple TV 4K（いずれも 27.0 runtime、SDK は 26.5）

## 手順
各ノートを参照（コマンドもそこに記載）。
- [codegen-go-ts.md](codegen-go-ts.md)（Codex GPT-6.1 Sol）
- [codegen-swift.md](codegen-swift.md)（Claude Sonnet 5.5）
- [tls-server-spike.md](tls-server-spike.md)（Codex GPT-6.1 Sol）
- [tls-client-spike.md](tls-client-spike.md)（Claude Sonnet 5.5）
- [cabi-spike.md](cabi-spike.md)（Codex GPT-6.1 Sol）

各成果は親（Claude Opus 5.5）がテストを再実行して確認した: codegen の Go テスト・`tsc --noEmit`・TS の fixture 試験・`swift test`（29 件）、TLS の `go test -race` と `go vet`、C ABI の `go test -race` と `run.sh`。

## 結果

| 仮説 | 判定 | 要点 |
|---|---|---|
| 1. 単一 OpenAPI 3.0.3 → Go/TS/Swift | **採用** | 無変更の同じ文書で 3 言語が生成できた。Swift は DTO だけの target（OpenAPIRuntime のみ依存）と client target を分けられる。macOS / iOS / watchOS は xcodebuild、tvOS は SwiftPM のクロスビルドで全 target が通る |
| 1a. 三状態 patch（省略 / null / 値） | **nullable 方式は棄却、Set/Clear action 方式を採用** | nullable は Go では `nullable-type: true` で通るが、Swift の生成型は null を省略に潰す（手書きの `Patch<T>` と typeOverrides を足せば通る）。action 方式は 3 言語とも生成型だけで全分岐が往復する |
| 1b. 入力の検証 | **生成型だけでは不足、明示的な検証層が必須** | Go は必須欠落・enum・pattern・oneOf を decode で弾かない。Swift は 9 件中 7 件を弾くが、pattern と literal null は通す。TS は実行時の検証をしない |
| 1c. 未知 field の保持 | **保持しない（tolerant reader）** | Go と Swift の生成 struct は未知 field を落とす。未知の event kind は 3 言語とも安全に検出でき、再取得へ移れる |
| 2. LAN TLS（server） | **採用** | ECDSA P-256 自己署名、SPKI SHA-256 は padding なしの base64url（43 文字）。TLS 1.3＋ALPN h2/http1.1。Range・ETag・304・416・lease・ADTS の frame 単位配信・遅い購読者の切断が通る |
| 2a. LAN TLS（Apple client） | **採用** | iOS / tvOS / watchOS の simulator で、pin 一致の接続、不一致時は送信 0 byte で失敗、ダウンロード＋Range 再開＋SHA-256 一致、relay の ADTS 逐次受信（不正フレーム 0）が通る。TLS 1.3 / h2 で、ATS や Info.plist の設定は不要だった |
| 2b. AVPlayer に自己署名 HTTPS を直接渡す | **棄却** | iOS / tvOS とも -1202 で失敗する（想定どおり）。download-first を標準とする方針を確定 |
| 3. C ABI | **採用** | 1200 回の invoke で、completion はちょうど一度、shutdown 後の callback はゼロ。bounded pool で上限を超えた分は同期的に rate-limited。時計の snapshot は seqlock を採用（読取り中央値 5.2 ns、書込みで割当てなし）。atomic pointer 方式は読取り 4.3 ns だが書込みごとに 64 B を割り当てる。`uxm_clock_t` は 56 byte・8 byte 境界で、C と Go の layout が一致 |

## 結論
Phase 0 の前提はすべて成り立った。方針を改める必要のある失敗はない。契約に反映する決定は次のとおり。

1. **patch は Set/Clear action 方式**。値の型ごとに `SetString` / `SetNumber` / `SetInteger` / `SetBoolean` / `SetId` などの名前付き schema と、共通の `ClearValue{kind:"clear"}` を用意する。field を省略すれば変更なし。spike の `SetString` だけで数値を文字列にしていた点は直す。
2. **検証層を明示的に置く**。Go では HTTP と registry の入口すべてで、OpenAPI 文書（kin-openapi）による request の検証を行う。Swift / TS のクライアントは tolerant reader とし、未知 field は無視、未知の kind や enum は検出して再取得する。
3. **Swift の JSON 日時**は runtime の `DateTranscoder(.iso8601)` を使う decoder に固定する（既定の `JSONDecoder` では decode できない）。
4. **Swift の pin 検証**は、session レベルと task レベルの両方の challenge delegate を実装する（`URLSession.bytes(for:)` が接続の最初のリクエストだと、session レベルの delegate が呼ばれない）。SPKI は P-256 の 26 byte ヘッダ＋X9.63 点で DER を組み立てて計算する。
5. **lease URL** は origin 相対で返し、クライアントが base と結合する。304 / 416 はダウンロード管理側で扱う。
6. **C ABI の shutdown** は soft timeout にする。期限を過ぎても callback の復帰を待ってから負の code を返し、「戻った後に callback はゼロ」を守る。
7. **tvOS の xcodebuild** は、ホストに tvOS 26.5 platform がないため動かない（SDK はある）。spike は SwiftPM のクロスビルドと simulator での直接実行で代替した。TV アプリを移行する Phase 4 までに、Xcode > Settings > Components から tvOS 26.5 を入れる必要がある。

## 次の一手 / 未検証事項
- Phase 1 の P1-01 で、上の決定を反映した本番の `api/openapi.yaml` を作る。
- 実機でしか分からないこと（Phase 2〜4 の完了条件に含める）: ローカルネットワーク許可ダイアログと Bonjour、LAN の IPv4 / IPv6 / `.local` 名と SAN、Watch 実機の URLSession 経路（Wi-Fi 直接か iPhone 経由か）、`AsyncBytes` の CPU と電力、バックグラウンド転送、接続中断時の末尾の部分フレーム。
- simulator でも未確認: resume data による自動 Range、lease の失効 → 401 → 再取得、HTTP/1.1 の ALPN と chunked、数分単位の relay、遅い購読者の切断と再接続、Swift の `namingStrategy: idiomatic`。
- 保存方式（JSON の commit document か SQLite か）は Phase 1 の P1-03 で測って決める（基準は contract-decisions.md §6）。

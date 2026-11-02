# Phase 0: LAN TLS Apple クライアント spike（Part B）

## 目的／仮説

2026-11-02。[tls-server-spike.md](tls-server-spike.md) の「Apple 側の検証チェックリスト」を実施した。README §2 の「自己署名・SPKI 固定の LAN HTTPS に対し、Apple 各プラットフォームは pinned URLSession で JSON、Range 付きファイル download、無期限 ADTS ストリームを扱える。メディアは download-first」が成立するかを確認する。

| 仮説 | 反証条件 |
|---|---|
| H1: URLSession の delegate で DER-SPKI の SHA-256 を照合する pin 検証が iOS／tvOS／watchOS で動く | 照合不能、または不一致でも Bearer が送信される |
| H2: Bearer→lease→ファイルへ download、HEAD／Range／If-Range／304／416、中断後の Range 再開が URLSession 越しに期待どおり動く | サーバー仕様と異なる見え方（自動処理で潰れる等） |
| H3: `URLSession.bytes(for:)` の relay を `ADTSFrameParser` に流すと完全フレームのみが得られ、取消が速やかに止まる | フレーム破損、バイト欠落、取消後の残留 |
| H4: 自己署名 HTTPS URL を AVPlayer に直接渡しても再生できない（棄却される想定） | 再生できてしまう（その場合は custom loader 保留の前提が変わる） |
| H5: ATS／Info.plist／ローカルネットワーク許可の設定は pin 方式に必須ではない（loopback 範囲） | 設定が要る |

## 環境

| 項目 | 値 |
|---|---|
| ホスト／Xcode／Swift | macOS 26.6.2 arm64／Xcode 26.5 (17F42)／Swift 6.3.2（tools-version 6.0）。依存パッケージなし（Foundation、Security、CryptoKit、AVFoundation のみ） |
| シミュレータ（実機ではない） | iPhone 17 = **iOS 27.0**、Apple Watch Series 11 (46mm) = **watchOS 27.0**、Apple TV 4K (3rd generation) = **tvOS 27.0**。SDK は 26.5 でビルドし 27.0 runtime で実行（26.5 の iOS／watchOS runtime も存在するが指定 UDID は 27.0 側） |
| サーバー | `api_redesign_research/tls` の Go サーバーをビルドして `-addr 127.0.0.1:18765 -media UX-Music-Mobile/UX-Music-TVTests/Fixtures/relay-sample.aac`、state は既存 `tls/state`（SPKI `hSry_Z6iSuIq64AGOkyL3_MgLOI6Abw73Xfs12gwk_U`）。テストの接続先は `https://localhost:18765`（シミュレータはホストのネットワークを共有） |
| 設定の受け渡し | `scripts/write-config.sh` がサーバー stdout から Bearer と pin を読み、gitignore 済みの `.test-config.json` を生成。テストが `#filePath` から読む |

パッケージ: [tls/client-swift](../tls/client-swift/)。ライブラリ `UXMPinnedTransport`（`SPKIPin`、`PinnedSessionDelegate`、`PinnedSession`、`ADTSFrameParser` のコピー）とテスト `UXMPinnedTransportTests`（Swift Testing 14 本、AVPlayer 直渡しのみ iOS／tvOS）。`ADTSFrameParser.swift` は元ファイルの複製で、変更は「欠落バイト無しの証明」用に `bufferedByteCount` を 1 つ足したのみ（diff で確認可）。

## 手順

```sh
# サーバー起動（バイナリ化して PID で管理。GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod）
cd api_redesign_research/tls && go build -o <scratch>/tlsspike ./cmd/tlsspike
<scratch>/tlsspike -addr 127.0.0.1:18765 -media ../../UX-Music-Mobile/UX-Music-TVTests/Fixtures/relay-sample.aac -state-dir ./state > server.log &
cd client-swift && scripts/write-config.sh <server.log> https://localhost:18765 <media file>
swift test                                                                 # macOS（補助）
scripts/xctest.sh ios     'platform=iOS Simulator,id=5420F836-E4E0-4D94-A28D-277C46D486BD'
scripts/xctest.sh watchos 'platform=watchOS Simulator,id=A60BE8DB-250C-41E9-A872-CD2129F4BAA4'
scripts/xctest.sh tvos    'platform=tvOS Simulator,id=81050F5C-7ED4-47C7-8BC2-33C924D8331C'   # 失敗する（下記）
scripts/run-tvos-sim.sh                                                    # tvOS はこちら
```

`xctest.sh` は `xcodebuild test -scheme UXMPinnedTransport -collect-test-diagnostics never` を直列待ちで 1 回実行する。`run-tvos-sim.sh` は SwiftPM のクロスビルドで `.xctest` を作り、`scripts/swt-runner`（Swift Testing の SwiftPM エントリポイントを呼ぶだけの最小ホスト）を `xcrun simctl spawn` で tvOS simulator 内で動かす。

TDD: Red は実装クラス未定義で失敗（[evidence/red-swift-test.txt](../tls/client-swift/evidence/red-swift-test.txt)、commit 0aa0ce01）。Green の途中で 1 件の実測由来の修正があった（後述の `bytes(for:)`）。期待値のハッシュ・バイト数・フレーム数はファイルとサーバー応答からコードで算出している。

## 結果

### 1. pin の検証（H1）

- SPKI は **EC P-256 の 26 byte の SubjectPublicKeyInfo ヘッダを `SecKeyCopyExternalRepresentation`（65 byte の X9.63 点）の前に付けて DER を組み立てる**。`SecKeyCopyExternalRepresentation` を直接ハッシュした値は別物になることもテストで確認した（`PinTests.spkiMatchesPrintedFingerprint`）。
- 証明: (a) `tls/state/cert.pem` を `SecCertificate` にして計算した値＝サーバーが印字した 43 文字の fingerprint（全 4 プラットフォーム）、(b) 接続中に delegate が観測した leaf の pin＝`/v1/identity` の `fingerprint`＝QR の値（`identityWithCorrectPin`）。
- 検証は **session-level の `urlSession(_:didReceive:completionHandler:)` だけでは不足**で、`URLSession.bytes(for:)` を新しい接続の最初のリクエストにすると session-level メソッドは **呼ばれず（challenge 0 回）`-1202`** になる。`urlSession(_:task:didReceive:completionHandler:)` を session delegate に実装すると解決する（現 delegate は両方実装し共通ロジックを呼ぶ）。`data(for:)`／`download(for:)` は session-level のみで通る。これを固定する試験: `RelayTests.unsupportedSessionLevelOnlyDelegateFailsForBytes`。
- 不一致時（`wrongPinFails`）: `URLError.cancelled(-999)`。delegate は証明書を見たうえで拒否（観測 pin＝本物、不一致）。`URLSessionTaskMetrics` は `countOfRequestHeaderBytesSent == 0`、`requestStartDate == nil`、`responseStartDate == nil`、つまり **リクエスト行も Authorization ヘッダも書き込まれていない**。サーバー側は access log を持たないため、証拠は Go の `http.Server` が出す `http: TLS handshake error from …: EOF`（handshake 未完了の行）で、wrong-pin テスト単独実行の前後で 12→13 行と 1 行だけ増え、ハンドラ実行の痕跡はない。サーバーのアクセスログ化は行っていない（Go 側は変更不可）。
- pin 無しの既定 `URLSession`: `-1202`（`serverCertificateUntrusted`）。自己署名を暗黙許可しない。
- 不正 lease／Bearer 無し → 401（`authorisationFailures`）。

### 2. 取得と Range（H2）

全プラットフォームで次が成功した（試験 `MediaTests.downloadMatchesETag`、`httpSemantics`、`resumeFromPartialFile`、`localFilePlayable`）:

| 項目 | 結果 |
|---|---|
| Bearer→`POST /v1/media-leases`→lease URL（origin 相対）を base に結合→`session.download(for:)` | 200。保存ファイルの SHA-256＝ETag（引用符付き）＝元ファイルの SHA-256、サイズ一致（193626 byte） |
| HEAD | 200、body 空、Content-Length・Accept-Ranges: bytes・ETag |
| Range `bytes=100-199` | 206、`Content-Range: bytes 100-199/<size>`、本文一致 |
| suffix `bytes=-100` | 206、末尾 100 byte |
| If-Range 一致／不一致 | 206／200（全量） |
| `If-None-Match` | **304 がそのままアプリに見える**（キャッシュを無効化した ephemeral 構成。body 空） |
| `bytes=<size+10>-` | 416、`Content-Range: bytes */<size>` |
| 複数 Range | 200 全量（multipart にしない） |
| 同一 lease の再利用 | 上記 8 リクエスト＋再開で再利用できた |
| 中断→再開 | `bytes(for:)` で約 60 kB（61440 byte）書いて取消 → `Range: bytes=61440-` ＋ `If-Range: <ETag>` → 206、`Content-Range` の開始が一致、追記後の SHA-256＝ETag |
| download-first の次段 | ダウンロード済み .aac を `AVURLAsset` で読み込み `isPlayable == true`、長さ約 5.97 s（再生はしていない）。全 4 プラットフォームで成功 |

未実施: `URLSessionDownloadTask` の resume data が自動で Range を付ける条件の観測（ローカルでは 194 kB が即時に完了し中断の再現が不安定なため、手動 Range 再開のみ検証）。lease の 5 分失効→401→再取得（待ち時間のため。サーバー側の Go 試験で境界は確認済み）。

### 3. relay ストリーム（H3）

`session.bytes(for:)` で `/v1/relay/stream` を読み、777 byte（フレーム境界と無関係）ごとに `ADTSFrameParser.feed`、約 5.5 s 後に取消:

| プラットフォーム | フレーム数／受信バイト | 経過 | 不正フレーム | 末尾の部分フレーム | 取消→停止 | 取消の見え方 |
|---|---|---|---|---|---|---|
| macOS（補助） | 249 / 188207 | 5.76 s | 0 | 0 B | 0.001 s | URLError -999 |
| iOS simulator | 238 / 180148 | 5.52 s | 0 | 0 B | 0.192 s | URLError -999 |
| tvOS simulator | 249 / 188404 | 5.76 s | 0 | 0 B | 0.001 s | URLError -999 |
| watchOS simulator | 239 / 180899 | 5.52 s | 0 | 0 B | 0.000 s | URLError -999 |

- 全フレームが 44.1 kHz・2ch・LC で、`payload.count == frameLength − headerLength`。`totalBytes == Σ frameLength + parser の保持バイト` が成立（再同期によるバイト捨てなし）。フレーム数は 5 s ÷ (1024/44100) の 0.9 倍以上を要求し、実測は約 43 フレーム/秒でサーバーの実時間 pacing と一致する（約 256 kbps 相当）。応答は `Content-Type: audio/aac`、Content-Length なし、`Cache-Control: no-store`、`Accept-Ranges: none`。
- 取消後も同一 session で `/v1/identity` が成功した。
- `Range` 付きは 400 `{"code":"range_not_supported"}`（`relayRangeRejected`）。
- 注意: `AsyncBytes` は **1 バイトずつ** イテレートされる。ここでは 32 kB/s なので問題ないが、CPU・電力の評価は実機が必要（特に watchOS）。watchOS simulator では取消したストリームの `URLSessionTaskMetrics` から TLS／プロトコル名が取れなかった（nil）。
- 接続中断時の末尾部分フレームの扱い、実時間 pacing の長時間試験、低速購読者の切断検知は未検証。

### 4. AVPlayer への直接渡し（H4、iOS／tvOS のみ）

`AVURLAsset(url: <lease 付き自己署名 HTTPS URL>)`（lease で認可されるので Bearer 不要）に対して `load(.isPlayable)`。`AVPlayer` は muted／volume 0:

| プラットフォーム | 結果 |
|---|---|
| iOS simulator | 失敗: `NSURLErrorDomain -1202`（"The certificate for this server is invalid…"）。`AVPlayerItem.status` は unknown（0）のまま、`error == nil`（asset の load 側で失敗が出る） |
| tvOS simulator | 失敗: 同じ `NSURLErrorDomain -1202` |

pin 方式の信頼は `URLSession` の delegate に閉じており、AVFoundation の独自ネットワークスタックには引き継がれない。**想定どおり直接再生は不可（試験 `unsupportedAVPlayerDirectSelfSignedHTTPS` が失敗を固定）**。custom loader（`AVAssetResourceLoader`）は watchOS に無い前提であり未検証（README の「保留」方針どおり）。

### 5. TLS／ALPN／設定（H5）

| プラットフォーム | TLS バージョン | ALPN（`networkProtocolName`） | 暗号スイート | 追加設定 |
|---|---|---|---|---|
| macOS（補助） | 1.3（0x0304） | h2 | 0x1301 | 不要 |
| iOS simulator | 1.3 | h2 | 0x1301 | ATS 例外・Info.plist・ローカルネットワーク許可のいずれも **未設定で成功** |
| tvOS simulator | 1.3 | h2 | 0x1301 | 同上 |
| watchOS simulator | 1.3 | h2 | 0x1301 | 同上 |

HTTP/1.1 側の ALPN（h2 を無効にした接続）は強制する手段を用意せず未計測。上記はすべて **loopback（localhost/127.0.0.1）経由**かつ xctest ホスト内の結果で、ATS の LAN IP／`.local` 名の扱い、ローカルネットワーク許可ダイアログ（`NSLocalNetworkUsageDescription`、Bonjour）の要否は **実機かつ実アプリでしか分からない**。

### 6. 実行状況

| プラットフォーム | 実行方法 | 結果 |
|---|---|---|
| macOS | `swift test`（補助） | 13 tests pass |
| iOS simulator（iPhone 17） | `xcodebuild test` | 14 tests／3 suites pass（[log](../tls/client-swift/evidence/xcodebuild-ios.log)） |
| watchOS simulator | `xcodebuild test` | 13 tests pass（AVPlayer 直渡しは対象外、[log](../tls/client-swift/evidence/xcodebuild-watchos.log)） |
| tvOS simulator | **xcodebuild 不可**。`scripts/run-tvos-sim.sh`（SwiftPM クロスビルド＋simctl spawn） | 14 tests／3 suites pass（[log](../tls/client-swift/evidence/tvos-sim-run.log)） |

tvOS の xcodebuild の失敗（最初のエラー）: `Unable to find a destination matching the provided destination specifier`、`error:tvOS 26.5 is not installed. Please download and install the platform from Xcode > Settings > Components.`（[log](../tls/client-swift/evidence/xcodebuild-tvos.log)）。tvOS 27.0 の runtime／simulator はあるが、26.5 の platform コンポーネントが無い。コンパイルは SwiftPM のクロスビルドで通り、実行は上記のホストで行った。`xcodebuild test` が使える環境では tvOS も同じ `xctest.sh` に統一できるはずだが、それは未確認。サーバーは終了し（PID 確認）、シミュレータは全て Shutdown に戻した。

## 結論

| 項目 | 判定 |
|---|---|
| 自己署名＋DER-SPKI SHA-256（base64url）pin の URLSession delegate 検証（iOS／tvOS／watchOS） | **採用**。不一致では Bearer を含むリクエストは一切書き込まれない。EC は 26 byte の SPKI ヘッダを自前で付ける |
| session-level の challenge メソッドのみの delegate | **棄却**（`bytes(for:)` で呼ばれない）。task-level メソッドも実装する |
| pinned URLSession の download-first（lease→ファイル→ローカル再生）を watchOS を含めて採用 | **採用**（simulator 上で download、Range 再開、ETag 一致、ローカル `AVURLAsset` の読込みまで成功。実再生と実機は別途） |
| Range 再開（Range＋If-Range、suffix、HEAD、304、416、複数 Range 200） | **採用**。URLSession は 304／416 を握りつぶさず見える。自動再開（resume data）は未観測 |
| relay を `bytes(for:)`→`ADTSFrameParser` で受ける | **採用**（4 プラットフォームで完全フレームのみ、バイト欠落なし、取消は 0.2 s 以内）。1 byte イテレーションの負荷は実機計測が要る |
| 自己署名 HTTPS を AVPlayer に直接渡す | **棄却**（iOS／tvOS とも -1202）。README の「custom loader は保留」と整合 |
| ATS／Info.plist／ローカルネットワーク設定が不要 | **loopback の範囲で採用**。LAN 実機は未検証 |

README §2 の設計が成立しない箇所: **今回の範囲で不可能と判明したものはない**。ただし契約に書くべき事項が出た: (1) lease URL は origin 相対で、クライアントが base と結合する、(2) 304／416 はアプリ層に露出するので download 管理が処理する、(3) delegate は task-level challenge も実装、(4) tvOS の検証経路（26.5 platform 欠落）。

## 次の一手／未検証事項（実機でしか分からないもの）

- **実機**: ローカルネットワーク許可ダイアログと `Info.plist`（`NSLocalNetworkUsageDescription`、Bonjour）、LAN の IPv4／IPv6／`.local` 名と SAN／ATS の関係、watchOS 実機の URLSession（Bluetooth／Wi-Fi 経由、iPhone プロキシ時の挙動）、`AsyncBytes` の CPU・電力・バックグラウンド、バックグラウンド転送、サーバー切断時の末尾部分フレーム。
- シミュレータ未検証: `URLSessionDownloadTask` の resume data による自動 Range、lease 期限切れ（5 分）の 401 から再取得、HTTP/1.1 の ALPN と chunked の受信、長時間（分単位）の relay、低速購読者の切断と再接続。
- tvOS 26.5 platform の導入後に `xcodebuild test` で tvOS を再確認する。pin 失効（証明書更新、SAN 追加）時の再ペアリング方針は製品側の課題。

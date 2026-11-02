# LAN TLS サーバー spike（Phase 0）

調査日: 2026-11-02。対象: `api_redesign_research/tls` の独立 Go module（Go 1.25.5、標準ライブラリのみ）。既存 `server/` への組込みは行わない。

## 決定と観測結果

- ECDSA P-256 自己署名証明書を初回生成し、`cert.pem` / `key.pem` を state-dir に保存する。鍵は 0600、生成するディレクトリは 0700。有効期間は NotBefore から825日（時計ずれ用に NotBefore は1分前）。localhost、loopback IPv4/IPv6、起動時の各 IP、OS hostname とその `.local` 名を SAN に含める。
- 再起動時は同じ鍵・証明書を読み込み、SPKI fingerprint と、それから導出した spike の deviceId を維持する。不完全な保存状態・破損時はエラーにし、無断で鍵を変えない。期限切れ更新・SAN 追加・保存途中の crash recovery は製品側の残課題。
- QR と identity の fingerprint は **DER SubjectPublicKeyInfo の SHA-256 を padding なし base64url** にする。32バイトが43文字になり、hex の64文字より短く、`+` `/` `=` がなく QR の query に適する。診断用には lowercase hex も出力する。証明書全体のハッシュ、P-256 の裸の公開鍵のハッシュとは異なる。Apple 側の `SecKeyCopyExternalRepresentation` の出力をそのままハッシュしないこと。
- TLS 1.3 minimum、ALPN は `h2` と `http/1.1`。Go pinned client の TLS 1.3 / HTTP/2 接続と TLS 1.2 拒否をテスト済み。iOS / tvOS / watchOS の対象 OS・URLSession 既定値で受け入れられるかは **要検証**。Apple の動作や ATS を本 spike で確認済みとはしない。
- HTTP/1.1 は chunked、HTTP/2 は DATA による無期限ストリームであり、h2 には HTTP/1.1 の chunked transfer coding がない。両方で Content-Length なしの relay を読み、3バイト以下のチャンクから連続する ADTS フレームを再構成できた。HTTP read の境界は ADTS の境界とは一致しない。
- relay は AAC-LC ADTS / 44.1 kHz / stereo / 1 raw data block を検証し、1024 samples ごとに1フレームを publish。fixture をループする。ビットレートは入力依存であり256 kbpsへの変換や検証は行わない。
- 購読者ごとのキューは `ceil(2秒 / frameDuration)`（約2.02秒）。満杯なら購読者を除去してログを出し、deadline で停止中の write/flush を解除する。終了済み writer に触れないよう監視 goroutine を join する。overflow の終了経路では `http.ErrAbortHandler` によりストリームを中断する。低速受信を模した writer で handler 終了を検証した。
- TCP / TLS / HTTP/2 の内部バッファもあるため、「受信停止から必ず2秒で切断」ではない。サーバーはフレーム単位で書くが、通信中断時の末尾は不完全フレームになり得る。クライアントは末尾を破棄し、切断を扱う必要がある。

## メディア・lease の意味と未確定事項

- 起動時に媒体をメモリへ読み込み、不変の snapshot とする。ETag は quoted lowercase SHA-256。Content-Type は拡張子、未登録なら sniff。大きな製品用ライブラリの保持方式は別途必要。
- `GET/HEAD /v1/assets/a/renditions/r` は Bearer または有効な lease で利用できる。単一・suffix Range、206、416 と `Content-Range: bytes */size`、ETag、If-None-Match 304、If-Range 一致/不一致をテスト済み。複数 Range は multipart にせず **200 full**。HEAD の body は空。
- `POST /v1/media-leases` は Bearer 必須。この spike は対象 rendition が1つなので body 不要。返す `url` は同一 origin の相対 URL（base URL に対して解決する）、`expiresAt` は絶対時刻。5分間は再利用でき、Range retry ごとに消費しない。期限ちょうどから401。期限判定は各リクエスト開始時であり、開始済みダウンロードは途中で打ち切らない。lease はメモリ保存で再起動時に失効する。
- 更新は再度 POST して新しい lease を取得する形。製品契約では対象 rendition の指定、更新方法、失効・401からの復帰、origin の表現を明文化する必要がある。長期 Bearer は URL に入れない。
- relay は Bearer 必須、`Cache-Control: no-store`、`Accept-Ranges: none`、Range header は400 `{"code":"range_not_supported"}`。再開可能なファイルとは扱わない。fixture の周回による可聴連続性や再接続後の音声連続性は保証しない。
- README §2 の download-first / lease / relay 方針がサーバー側で実現不能となる結果はなかった。ただし codec 合意・lease 更新・切断後の振舞い・証明書更新は上記の意味を契約に落とす必要がある。
- 本 spike は毎回ランダムな静的 Bearer を1つ印字し、サンプル QR の secret にも使う。pairing redeem endpoint は実装しない。secret を送る前に TLS pin を検証する責務はクライアントにある。

## クライアント spike 用の起動手順

リポジトリルートから次を実行する。`-media` は必須、`-relay` の既定値は同じ TV fixture。state を保持すれば fingerprint は変わらない。

```sh
cd api_redesign_research/tls
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go run ./cmd/tlsspike \
  -media ../../UX-Music-Mobile/UX-Music-TVTests/Fixtures/relay-sample.aac \
  -state-dir ./state
```

既定は `-addr 0.0.0.0:8765`。wildcard は OS が対応する dual-stack listener とし IPv4/IPv6 を受ける。ポート使用中なら `-addr :0`（自動割当）または `-addr :18765`。今回8765番は既存プロセスが使用中だったため、実プロセス確認は `-addr :0` で実施した。全 non-loopback インターフェースの IPv4/IPv6 URL、指紋2種、Bearer、QR URI を印字する。QR は IPv4 を優先するが、複数 NIC / VPN のどれが端末から届くかは接続環境に合わせて選ぶ。特定アドレスへ bind した場合、印字した全 NIC URL が利用できるとは限らない。

IPv6 link-local URL は `%25en0` のように zone をエスケープして表示する。ただし zone はホストのインターフェース名なので、別端末でそのまま使えるとは限らない。通常の LAN IPv4 または global / ULA IPv6 を優先する。mDNS 広告・名前解決サービス自体は実装しない。SAN は初回生成時の snapshot なので、DHCP / IPv6 privacy address の変化による既存証明書の名前不一致にも注意する。pin-only trust での名前・期限の扱いは Apple 側で明確にする。

起動ログの値を設定して確認する（`TLS_SPIKE_BASE` は例）。相対 lease URL は同じ base に結合する。

```sh
export TLS_SPIKE_BASE=https://localhost:8765
export TLS_SPIKE_TOKEN='起動時に表示されたBearer'
curl --cacert state/cert.pem -H "Authorization: Bearer $TLS_SPIKE_TOKEN" "$TLS_SPIKE_BASE/v1/identity"
curl --cacert state/cert.pem -X POST -H "Authorization: Bearer $TLS_SPIKE_TOKEN" "$TLS_SPIKE_BASE/v1/media-leases"
curl --cacert state/cert.pem -I -H "Authorization: Bearer $TLS_SPIKE_TOKEN" "$TLS_SPIKE_BASE/v1/assets/a/renditions/r"
curl --cacert state/cert.pem -H 'Range: bytes=100-' "$TLS_SPIKE_BASE/v1/assets/a/renditions/r?lease=取得したlease"
openssl x509 -in state/cert.pem -pubkey -noout | openssl pkey -pubin -outform DER | openssl dgst -sha256
openssl x509 -in state/cert.pem -pubkey -noout | openssl pkey -pubin -outform DER | openssl dgst -sha256 -binary | openssl base64 -A | tr '+/' '-_' | tr -d '='
```

Ctrl-C / SIGTERM で停止。今回の smoke は Python subprocess でバックグラウンド起動し、20秒の期限付き foreground loop で起動ログを確認、curl を各5秒以内で実行、最後にプロセスグループへ SIGTERM を送り停止した。以下の Bearer / QR は停止済み spike の一時値。

## TDD と実行証拠

コミットは依頼どおり実行していない。他担当の codegen 等の変更には触れていない。

### Red

対象: `tls/server_test.go`。証明書の再読込み・SAN・0600・期限・SPKI、pin / 誤 pin、媒体、lease、relay と overflow のテストを先に作成。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./...
```

```text
# uxm-tls-spike [uxm-tls-spike.test]
./server_test.go:25:33: undefined: Identity
./server_test.go:25:61: undefined: LoadOrCreate
./server_test.go:27:23: undefined: LoadOrCreate
./server_test.go:28:7: undefined: LoadOrCreate
./server_test.go:36:47: undefined: Identity
./server_test.go:36:148: undefined: TLSConfig
./server_test.go:43:48: undefined: Server
./server_test.go:43:228: undefined: NewServer
./server_test.go:43:238: undefined: Config
./server_test.go:44:17: undefined: Server
./server_test.go:43:238: too many errors
FAIL    uxm-tls-spike [build failed]
FAIL
```

提案コミット: `research: LAN TLS と媒体・relay の失敗テストを追加`

### Green

対象: `tls/certs.go`、`tls/server.go`、`tls/cmd/tlsspike/main.go`、`tls/.gitignore` とテストの期待値計算整理。初回テストで h2 handler 終了後の deadline 設定による panic を検出し、監視 goroutine の join で修正した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./...
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race ./...
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./...
```

```text
ok      uxm-tls-spike  0.489s
?       uxm-tls-spike/cmd/tlsspike [no test files]
ok      uxm-tls-spike  1.592s
?       uxm-tls-spike/cmd/tlsspike [no test files]
```

vet は出力なし、exit 0。提案コミット: `research: 自己署名TLSとRange・lease・ADTS配信を実装`

### Refactor・最終検証

対象: 同上。停止時の goroutine 同期、overflow 時の HTTP stream 中断、IPv6 zone 表示、loopback 除外と QR の IPv4 優先を整理。追加検証は低速 transport の write 解除、identity、TLS 1.2 拒否。fixture の byte offset / frame count はテスト内で計算し、relay の接続開始位置を固定せず連続フレームを照合する。clock 注入で lease の期限境界を確認した。

```sh
gofmt -w certs.go server.go server_test.go cmd/tlsspike/main.go
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race ./...
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./...
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./...
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go run ./cmd/tlsspike -addr :0 -media ../../UX-Music-Mobile/UX-Music-TVTests/Fixtures/relay-sample.aac -state-dir ./state
```

```text
ok      uxm-tls-spike  1.581s
?       uxm-tls-spike/cmd/tlsspike [no test files]
```

vet / build は出力なし、exit 0。起動・curl・OpenSSL の出力を以下に転記する。

```text
SPKI SHA-256 base64url: hSry_Z6iSuIq64AGOkyL3_MgLOI6Abw73Xfs12gwk_U
SPKI SHA-256 hex: 852af2fd9ea24ae22aeb80063a4c8bdff3202ce23a01bc3bdd77ecd7683093f5
Bearer token: rXMh621hxemACUb7VDGOMy8cGl5nowBYGhVgsySmuh4
Listening URL: https://[fe80::18cf:5c6d:2bb3:4576%25en0]:55533
Listening URL: https://[240b:10:cd82:b000:185c:9f62:8f89:1a08]:55533
Listening URL: https://[240b:10:cd82:b000:7c16:abdb:8ee:59bc]:55533
Listening URL: https://192.168.1.182:55533
Listening URL: https://[240b:10:cd82:b000:ddbf:5c69:6716:3748]:55533
Listening URL: https://[fe80::cf7:1a0b:5115:bbd1%25en13]:55533
Listening URL: https://[240b:10:cd82:b000:51:b318:ae06:62e3]:55533
Listening URL: https://[240b:10:cd82:b000:513:bd6f:f8f:a8e]:55533
Listening URL: https://192.168.0.231:55533
Listening URL: https://[240b:10:cd82:b000:cdb6:704d:4a16:fd61]:55533
Listening URL: https://[240b:10:cd82:b000:2511:878c:e29d:86f8]:55533
Listening URL: https://[fe80::1867:7472:3f21:b43e%25en1]:55533
Listening URL: https://[240b:10:cd82:b000:145b:f2f5:cede:cbef]:55533
Listening URL: https://[240b:10:cd82:b000:9041:1ffb:b8bf:b7a]:55533
Listening URL: https://192.168.1.189:55533
Listening URL: https://[240b:10:cd82:b000:4584:6a24:d263:d1a5]:55533
Listening URL: https://[fe80::20bc:28ff:fe68:72df%25awdl0]:55533
Listening URL: https://[fe80::fa11:d0b9:ad05:ded6%25utun0]:55533
Listening URL: https://[fe80::2fc:d6af:f6d1:6249%25utun1]:55533
Listening URL: https://[fe80::703b:c966:a8e5:d460%25utun2]:55533
Listening URL: https://[fe80::ce81:b1c:bd2c:69e%25utun3]:55533
Listening URL: https://[fe80::20bc:28ff:fe68:72df%25llw0]:55533
Listening URL: https://[fe80::d211:e5ff:fe9b:87a0%25utun4]:55533
Listening URL: https://100.116.252.72:55533
Listening URL: https://[fd7a:115c:a1e0::d101:fc48]:55533
Listening URL: https://[fe80::2b99:3e3a:a78:a6f%25utun5]:55533
Listening URL: https://[fe80::6b35:efb9:b0f1:79c7%25utun6]:55533
Listening URL: https://[fe80::a881:6e91:122a:fe81%25utun7]:55533
Listening URL: https://[fe80::4ef9:d7f2:25b:eaf9%25utun8]:55533
Local URL: https://localhost:55533
Pairing URI: uxmusic://pair?fingerprint=hSry_Z6iSuIq64AGOkyL3_MgLOI6Abw73Xfs12gwk_U&host=192.168.1.182&port=55533&secret=rXMh621hxemACUb7VDGOMy8cGl5nowBYGhVgsySmuh4
OpenSSL SPKI base64url: hSry_Z6iSuIq64AGOkyL3_MgLOI6Abw73Xfs12gwk_U
OpenSSL SPKI hex: 852af2fd9ea24ae22aeb80063a4c8bdff3202ce23a01bc3bdd77ecd7683093f5
SPKI comparison: MATCH
{"deviceId":"dev_852af2fd9ea24ae22aeb80063a4c8bdf","fingerprint":"hSry_Z6iSuIq64AGOkyL3_MgLOI6Abw73Xfs12gwk_U"}
HTTP/2 200 
accept-ranges: bytes
content-type: audio/x-aac
etag: "0de7a22f6c729116c5a98982c4a26c6408c24b64780a44552d7d7ffae4028169"
content-length: 193626
date: Mon, 02 Nov 2026 03:14:15 GMT

HTTP/2 400 
content-type: application/json
content-length: 31
date: Mon, 02 Nov 2026 03:14:15 GMT

{"code":"range_not_supported"}
Server stopped
```

curl は `--cacert state/cert.pem` と Bearer を使い、identity、HEAD rendition、Range 付き relay の400を確認。OpenSSL の SPKI DER → SHA-256 の2表現がサーバー出力と一致した。上記 IP / port はこの実行時の値である。

提案コミット: `research: TLS配信の切断処理とIPv6表示を整理し検証結果を記録`

## Apple 側の検証チェックリスト（すべて要検証）

- [ ] iOS / tvOS / watchOS の `URLSessionDelegate` の `urlSession(_:didReceive:completionHandler:)` で server trust challenge を受け、DER SPKI の SHA-256 を QR の base64url fingerprint と比較してから credential を受け入れる。self-signed を無条件許可しない。delegate callback の session / task 側の違いも確認する。
- [ ] pin 不一致・別鍵・pin 未登録時に失敗し、Bearer / pairing secret / request body がサーバー handler に届かないことを各プラットフォームで確認する。サーバーの Go テストは handler 未実行を確認済み。
- [ ] 対象 OS の URLSession 既定値と ATS / local network permission で TLS 1.3 が接続可能か、ALPN の h2 / HTTP/1.1 の双方を記録する。設定変更が必要なら理由と最小条件を残す。
- [ ] Bearer で lease を取得し、lease URL を base に結合、pinned URLSession でファイルへ download しローカル再生する。Range + If-Range による部分再開、suffix、HEAD、ETag / 304、416、複数 Range 200、5分以内の lease 再利用、期限切れ401→lease再取得を確認する。URLSession resume data が自動で送る条件も観測する。
- [ ] `URLSession.bytes(for:)` で `/v1/relay/stream` を読み `ADTSFrameParser` に逐次入力する。任意のチャンク境界、CRC header、h2 DATA と HTTP/1.1 chunked、接続開始位置、切断末尾の部分フレームを扱えるか確認する。対象 watchOS での API availability と代替の data delegate 経路も確認する。
- [ ] relay の長時間再生、実時間 pacing、バックプレッシャー、低速購読者の切断検知・再接続、キャンセルを確認する。Range は400になることを確認する。
- [ ] self-signed HTTPS URL を直接 AVPlayer に渡した場合の結果を記録する。custom loader なしでは trust / Bearer の引継ぎができず失敗する想定であり、実測済みではない。watchOS は AVAssetResourceLoader を前提とせず download-first を確認する。
- [ ] LAN IPv4 / IPv6 / mDNS hostname の到達性と SAN、名前不一致・期限切れ時の pin trust 方針を確認する。IPv6 link-local の zone は受信端末側のインターフェースに合わせる。SAN に入れた `.local` が実際に解決するか確認する。

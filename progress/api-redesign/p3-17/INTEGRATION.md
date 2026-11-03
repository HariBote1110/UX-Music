# P3-17 device サービスの統合

## 接続

`deviceservice.New(deviceservice.Options{Repository, Clock, Random, Jobs, Discoverer, Peers, Secrets, Network, TLSPin, HostDeviceID})` は `*Service` を返す。

- `Repository` は全サービス共通の repository。寿命は組立側で管理する。
- `Clock` と `Random` は省略時に `time.Now` と `crypto/rand.Reader`。乱数 reader へのアクセスはサービス内で直列化する。
- `Jobs` は `AcceptInCommit(context.Context, jobs.AcceptRequest, jobs.CommitExtras)` と `Start(string, jobs.Runner)` の狭い interface。P3-C2 の `*jobs.Service` を渡す。Job 受理と Receipt を同じ Commit にするため、通常の Accept だけでは不足する。
- `Discoverer` は `Discover(context.Context, time.Duration) ([]deviceservice.Host, error)`。本番には `deviceservice.MDNSDiscoverer{}` を渡す。公開 uxsync の正規化・service type と既存 zeroconf を利用する。旧 HTTP fallback 探索は呼ばない。
- `Peers` は `Fingerprint(context.Context, address)` と `Redeem(context.Context, address, pin, api.PairingRedeem)`。本番には `deviceservice.NewPinningClient()` を渡す。
- `Secrets` は Put/Get/Delete の interface。pairingservice と同じメソッド集合で、`*pairingservice.FileSecretStore` が適合することをテスト内でコンパイル時に検査する。
- `Network` は `Status(context.Context) (api.NetworkStatus, error)`。P3-16 が実際の待受アドレス・port・portMoveReason を返す probe を渡す。package 内に待受サーバーは作らない。
- `TLSPin` は `func(context.Context) (string, error)`。P3-16 は pairingservice.TLSIdentity の第2戻り値を取り出す関数を渡す。
- `HostDeviceID` は runtime が所有する永続ホスト ID を返す関数。未設定・不正 ID の Job は dependency_unavailable とし、代用 ID を生成しない。

P3-16 は次のメソッドを委譲する。すべて `Method(context.Context, application.Caller, api.<Operation>Request) (api.<Result>, error)` の規約に従う。

| メソッド | 結果 |
|---|---|
| DiscoverDevices | Job |
| PairPeer | Job |
| ListDevices | DevicePage |
| UpdateDevice | Device |
| GetNetworkStatus | NetworkStatus |
| GetSidecarAssignment | SidecarAssignment |
| SetSidecarAssignment | SidecarAssignment |

既存 DeviceService port の GetIdentity は実装しない。P3-16 は runtime の GetIdentity と本サービスの2つの Job メソッドを合成し、残り5メソッドを port/dispatch に追加する。

## 探索と接続先

探索時間は既定5秒、要求値は契約の1〜30000ms。Discoverer に deadline 付き context と時間を渡す。期限による終了では、それまでの候補を成功項目として保存する。協調取消しに対応する Discoverer を使用すること。

候補は DeviceId ごとに重複を除き、自己 ID を除外する。P3-C2 の DiscoveryItemResult を各 JobItem に格納し、最大200件ずつ JobItemPage を保存する。住所・pin はメモリに10分保持し、有効期限ちょうどから新規ペアリングには使えない。再起動では消える。

pairPeer の新規要求は、直近の探索で記憶した host:port または private/link-local/loopback の IP literal:port に限定する。未発見の .local 名も拒否する。URL、public IP、任意の未発見 hostname、範囲外 port は Job 受理前に invalid_request。受理済み要求の再送は、探索記憶の期限後も元の Job を返す。

本番 HTTPS client は TLS 1.3 以上を使い、SPKI SHA-256 の unpadded base64url を接続ごとに検証する。最初の証明書取得は application data を送信しない。HTTP proxy と redirect は使わず、dial/handshake/header/全要求に上限を持たせる。要求 pin と探索 pin の両方が存在する場合は両方との一致を要求し、検証後にだけ秘密を送る。

QR secret は redeem、6桁の数字は start → confirm に使用する。replacementToken と nonce はそれぞれ32byteの乱数から生成する。相手の identity と credential を schema 検証し、探索で得た相手 ID、および credential 内の自ホスト ID と照合する。表示名の取得元が Options にないため、自ホストの candidate.displayName は `UX Music` とした。

## 保存・冪等性・取消し

一覧・設定参照は要求ごとに一つの Snapshot。書込みは ExpectedRevision 付き Commit を使い、競合だけ新しい Snapshot から最大8回再試行し、その後 resource_busy。updateDevice と setSidecarAssignment は entity・対応 ChangeLog・Receipt を一つの成功 Commit に含める。

Caller.RequestID は全変更要求と Job 受理で必須。キーは principal kind/device ID/credential generation/RequestID に束縛し、operation と入力のハッシュを Receipt に持つ。同じキー・入力は保存結果を返して再保存せず、違う入力は precondition_failed。JobDefinition の input は Receipt キーだけで、pairing の secret/code/token を保存しない。再送は受理時の queued Job DTO を返す。

pairPeer は token を SecretStore に置き、Device・PeerAuthorisationRecord・CredentialRecord・JobItemPage・JobDefinition・JobRecord・各 entity の ChangeLog・batch Receipt を同じ一回の Commit で保存する。Commit の再試行で相手の redeem を繰り返さない。PeerPairingItemResult と PeerPairingResult を使う。既定 scope は DefaultDeviceGrant をコードで取得し、local と devices.manage を与えない。relayAllowed は false。roles は相手の Identity から取得する。再ペアリングでは既存の credential generation を増やす。

CredentialRecord.secretRef は外向き接続用 token の参照でもあり、tokenHash は同じ token 文字列の SHA-256。新規 generation は1とした。SecretStore と repository は別の永続領域なので、原子的な一括トランザクションにはできない。repository の Commit が不確かな場合も参照先を失わないよう、Put 後の秘密を削除しない。失敗・取消し・再ペアリング後に未参照ファイルが残り得る。復旧後の参照ベース GC は未実装。

項目保存時は Job の running 状態と repository revision を同じ Snapshot で検査する。Cancel が先に確定すれば後から device や item は確定しない。すでに確定した batch は残る。外部 peer 側の redeem 成功はローカル取消しで取り消せない。受理後にホストが停止した Job は既存 jobs.Recover により interrupted となり、自動再開しない。

## 管理・ページ・sidecar

listDevices は local kind または devices.manage 保持者。全 Device を ID 昇順に返し、失効端末も隠さない。updateDevice は devices.manage を要求し、schema の displayName/scopes/reportRelayDeviceIds だけを変更する。roles の patch は現契約にない。scope の変更は CredentialRecord.scopes も同じ Commit で変更する。匿名 principal に scope 名を付けても許可しない。local 専用操作は kind を検査する。

一覧の既定件数100、上限200。cursor は HMAC 付きで query/revision/principal（scope・generation を含む）に束縛し、15分で失効する。limit 変更は許可する。非空 filter/sort は未定義のため invalid_request。改変・条件/主体/revision/期限の不一致は playback と同様 cursor_expired。cursor 署名鍵はメモリのみ。ページ内 eventWatermark は repository revision、実際の envelope watermark は runtime が処理する。

sidecar は既存 storage.SidecarAssignment の singleton に生成 SidecarAssignmentRecord を保存する。未作成は revision 0・primaryReceiverDeviceId なし。設定先は Device が存在し、未失効で credential が有効期限内であることを要求する。存在しない・失効済み・期限切れは not_found。expectedRevision は singleton の revision と比較する。

## P3-08 が使う情報

同じ repository の storage.PeerAuthorisations を DeviceId キーで読む。roles・relayAllowed=false・reachability.addresses・lastSeenAt・spkiFingerprint が得られる。storage.Devices と Credentials の失効・期限も検査すること。送信時の token は Credentials.secretRef から共通 SecretStore で取得する。

roles は権限に読み替えない。詳細な owner/origin allowlist の authorisation は本単位では捏造せず未設定のままにする。P3-08 が明示的な sync policy と整合させる。継続的な peer の疎通監視・lastSeen 更新は実装していない。保存時刻はペアリング成功時点である。

## 契約差異・他単位への依頼

- **P3-C:** 現 NetworkStatus には addresses/port/portMoveReason/tlsRequired/revision しかなく、interfaces・自ホスト pin・peer 到達情報の返却欄がない。現実装は probe の既存項目を返し、TLSPin を取得・検証するが応答には追加できない。任意の spkiFingerprint/interfaces/peers（PeerAuthorisationRecord の公開射影）の追加を依頼する。既存 addresses に peer のアドレスを混ぜる代用はしていない。
- **P3-C:** SidecarAssignmentSet.primaryReceiverDeviceId は必須 DeviceId で空文字も無効。設定解除を公開 API で可能にするなら、省略または明示 clear を表せる契約への変更が必要。現在の未割当参照と割当設定は動作するが、解除要求は schema 検証で拒否する。
- **P3-C/P3-16:** AcceptInCommit は JobDefinition を追加するが、その既存処理には JobDefinition の ChangeLog がない。項目・device 反映では本サービスが全 entity の ChangeLog を書く。受理時の JobDefinition ChangeLog が必要な場合は jobs 側で JobId の決定と同じ箇所へ追加すること。
- **P3-16:** 上記依存を共有インスタンスで配線し、Jobs の Recover/Close と repository の寿命を管理する。TLSIdentity 取得関数、実 NetworkProbe、変更イベントへの公開射影を接続する。PeerAuthorisations/Credentials の生 JSON や秘密参照を公開イベントへ流さない。実 Router 経由の scope と envelope を確認する。
- **P3-16:** mDNS の既存 BuildMDNSText は SPKI pin を広告しない。本 Discoverer は任意の TXT `spkiFingerprint=` を読む。広告側で pin を追加するか、必須 request.spkiFingerprint を QR から供給する。受信側 package 以外は変更していない。
- **P3-11:** pairingservice と共通の永続 SecretStore の保存場所・権限・バックアップを組み込む。repository と秘密領域を一緒に保全する。

新規 module・collection は追加していない。P3-00 に残る localIdentity/settings への書込み案より、今回の decisions と既存の PeerAuthorisations/SidecarAssignment 配置を優先した。

## 検証

14テストで指定の6項目と network、ページ、scope の同時保存、競合再試行、再ペアリング、取消し、不確かな Commit、host identity 不在を検証する。テストは実 repository・fake clock・fake discovery/peer/probe と1台の httptest TLS server のみ。DTO は api/openapi.yaml を kin-openapi で読み検証し、pin は証明書から計算する。

TDD のコマンド・実出力・コミット案は [REPORT.md](REPORT.md) に記載する。統合担当は実 mDNS/LAN、実 Router/イベント、ホスト間の QR/コード pairing、Swift/Apple pinning と port 合成を確認する。本 worker ではそれらと既知失敗を含む server テストを実行していない。

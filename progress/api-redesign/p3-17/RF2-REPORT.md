# P3-RF2b 実施報告

担当は internal/deviceservice、internal/officialyoutube、internal/platformservice と p3-17 / p3-12 / p3-11 の資料のみ。並行担当の差分は保持した。依存更新、契約変更、git commit、server の実行・変更は行っていない。development スキルを読み、コミット規則は今回の明示的な免除に従い、以下の日本語案に置き換えた。

## テスト先行の共通 Red

各決定のテストを先に追加し、次を実行した。新しい注入ポートが未実装の2パッケージはコンパイル失敗、YouTube は実行時失敗となった。sidecar の解除分岐は HEAD に既にあり、修正対象の不具合はなかった。解除のためだけに既存実装を壊して Red を作ることはせず、生成要求型からの省略・保存・読取り・再送の回帰テストを追加した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/deviceservice ./internal/platformservice ./internal/officialyoutube -run 'TestNetworkStatusProjection|TestSidecarClear|TestMDNSPinMismatch|TestFileSelectionTimeout|TestDependencyProblem|TestIssueGrant|TestYouTubeThumbnails' -count=1
```

実出力（exit 1）:

```text
# ux-music-sidecar/internal/deviceservice [ux-music-sidecar/internal/deviceservice.test]
internal/deviceservice/rf2_test.go:21:14: f.s.options.TLSIdentity undefined (type Options has no field or method TLSIdentity)
internal/deviceservice/rf2_test.go:22:14: f.s.options.Interfaces undefined (type Options has no field or method Interfaces)
internal/deviceservice/rf2_test.go:48:9: undefined: MDNSText
internal/deviceservice/rf2_test.go:49:5: undefined: mdnsPin
internal/deviceservice/rf2_test.go:50:180: undefined: mdnsPin
FAIL ux-music-sidecar/internal/deviceservice [build failed]
# ux-music-sidecar/internal/platformservice_test [ux-music-sidecar/internal/platformservice.test]
internal/platformservice/service_test.go:664:121: unknown field Problem in struct literal of type platformservice.DependencyInfo
internal/platformservice/service_test.go:671:76: unknown field LibraryRoots in struct literal of type platformservice.Options
internal/platformservice/service_test.go:671:104: unknown field AppDataDirs in struct literal of type platformservice.Options
internal/platformservice/service_test.go:672:9: s.IssueGrant undefined (type *platformservice.Service has no field or method IssueGrant)
internal/platformservice/service_test.go:674:8: s.IssueGrant undefined (type *platformservice.Service has no field or method IssueGrant)
internal/platformservice/service_test.go:675:93: s.IssueGrant undefined (type *platformservice.Service has no field or method IssueGrant)
FAIL ux-music-sidecar/internal/platformservice [build failed]
--- FAIL: TestYouTubeThumbnails (0.31s)
    --- FAIL: TestYouTubeThumbnails/#00 (0.16s)
        flows_test.go:459: missing thumbnails
    --- FAIL: TestYouTubeThumbnails/key (0.15s)
        flows_test.go:459: missing thumbnails
FAIL
FAIL ux-music-sidecar/internal/officialyoutube 0.678s
FAIL
```

同じコマンドの初回 Green（exit 0）:

```text
ok  ux-music-sidecar/internal/deviceservice 1.428s
ok  ux-music-sidecar/internal/platformservice 0.728s
ok  ux-music-sidecar/internal/officialyoutube 1.343s
```

## deviceservice

### テスト（Red）

追加ファイル: `internal/deviceservice/rf2_test.go`。

- TestNetworkStatusProjection: 注入 TLSIdentity / Interfaces、保存 peer の公開射影、秘密のキーと値の JSON 不在、接触期限境界、直近発見を確認。
- TestSidecarClear: 生成要求型へ primaryReceiverDeviceId を省略して decode し、解除・永続読取り・同一 RequestID の再送を確認。既存実装が対応済みのため独立の Red はない。
- TestMDNSPinMismatch: TXT の spki 往復、保存済み paired pin との不一致、失敗 JobItem、候補の不採用、保存 pin の不変を確認。

Red のコマンド・出力は共通欄。コミット案: `test: ネットワーク公開射影とsidecar解除・mDNSのpin不一致を検証`

### 実装（Green）

変更: `service.go`、`management.go`、`client.go`、`jobs.go`、新規 `network.go`。

TLSIdentity と InterfaceLister を注入可能にし、既定で up かつ非 loopback の interface を列挙する。NetworkStatus は1回の Snapshot から PeerAuthorisationRecord をページ読取りし、公開型の許可欄だけを組み立てる。pin のない peer は必須の公開 SPKI を作れないため省略する。到達確認は10分未満とした。mDNS は spki を広告・解析し、paired pin と異なる候補は既存 JobItem.error の precondition_failed で表す。探索だけでは保存 pin と権限を書き換えない。

Green のコマンド・出力は共通欄。コミット案: `feat: TLSの公開情報とmDNSのpin照合をdeviceサービスへ追加`

### 整理・資料（Refactor）

変更: `network.go` と `rf2_test.go` の公開射影・発見期限の検証、担当ファイルの gofmt、`p3-17/INTEGRATION.md`、本書。既存 TLSPin callback を維持し、新 TLSIdentity を優先した。既存 assertion の弱体化はない。最終 race / vet / build のコマンド・出力は末尾。

コミット案: `docs: deviceのTLS・mDNS接続条件と公開射影を更新`

## officialyoutube

### テスト（Red）

変更: `flows_test.go` の TestYouTubeThumbnails。fake oEmbed / Data API の metadata から HTTPS サムネイルを要求し、初回は missing thumbnails で失敗した。コマンド・出力は共通欄。

コミット案: `test: 公式YouTubeのサムネイル返却を検証`

### 実装（Green）

変更: `provider.go`。既存公式 metadata の URL / width / height を取得し、HTTPS・正整数寸法を検査して返す。URL の重複を除き最大8件。oEmbed を先に、Data API はキー順で追加する。画像をダウンロード／artwork import せず、artwork unavailable を維持する。コマンド・出力は共通 Green 欄。

コミット案: `feat: 公式メタデータのYouTubeサムネイルを返却`

### 整理・資料（Refactor）

変更: `flows_test.go` の検証を ResolveYouTube の JobResult まで延長。多数の公式 thumbnail、HTTP URL、寸法欠落を混ぜて最大8件と正しい DTO を確認した。`p3-12/INTEGRATION.md` の解決済み不足を置換し、画像取込みを行わない仕様を明記した。既存 assertion は維持した。最終検証は末尾。

コミット案: `docs: YouTubeサムネイルの表示契約と統合条件を更新`

## platformservice

### テスト（Red）

変更: `service_test.go` に TestFileSelectionTimeout / TestDependencyProblem / TestIssueGrant を追加。既存 TestDialogOutcomes/timeout の期待を cancelled から timedOut に変更した。これは P3-C3 の新しい規則への更新であり、明示取消しの assertion は維持した。初回の新 interface 不在による Red は共通欄。

追加検証として TestDependencyProblemExec を実装より先に追加し、PATH 内の非実行ファイルが notFound へ分類される不具合を検出した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/platformservice -run TestDependencyProblemExec -count=1
```

実出力（exit 1）:

```text
--- FAIL: TestDependencyProblemExec (0.20s)
    service_test.go:732: ffmpeg: problem=0x140006855b0 want notExecutable
FAIL
FAIL ux-music-sidecar/internal/platformservice 0.591s
FAIL
```

コミット案: `test: ファイル選択の期限と依存問題・内部grantの境界を検証`

### 実装（Green）

変更: `service.go`、`grants.go`、`reads.go`、`adapters.go`。

deadline は timedOut、明示取消しは cancelled とし、どちらも再送結果を保持する。DependencyInfo.Problem と probe error を公開 enum へ正規化し、path・生エラーを返さない。ExecDependencyProbe は PATH 内の存在と実行権限を確認して notExecutable を区別する。versionUnsupported の最低 version は未指定なので製品用 Probe が指定する。version 取得失敗でも既存の available=true を維持し、problem を追加する。

IssueGrant は library roots / app data dirs 内の内部出力を、選択と同じ store・12時間の期限・local 所有者で発行する。字句境界と symlink 境界を検査し、新規出力は既存祖先を解決する。shutdown 後は拒否する。

共通 Green に加え、上記 TestDependencyProblemExec と同じコマンドの再実行（exit 0）:

```text
ok  ux-music-sidecar/internal/platformservice 0.488s
```

コミット案: `feat: platformの期限・依存問題と許可ルート内のgrant発行を実装`

### 整理・資料（Refactor）

変更: `service_test.go` に app data 内の未作成出力、期限後 ContainsPath、並行 IssueGrant / ResolveGrant の検証を追加。Options のルート slice はコピーし、呼出し元の slice を保持しない。`p3-11/INTEGRATION.md` に P3-09 / P3-10 が切り替える正式署名を記載し、解決済みの timeout / problem 不足を置換した。

```go
type GrantIssuer interface {
    IssueGrant(ctx context.Context, kind api.FileGrantKind, path string) (api.FileGrant, error)
}
```

コミット案: `docs: 内部GrantIssuerの署名と許可ルートの配線条件を記録`

## 整理後の対象回帰検証

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/deviceservice ./internal/officialyoutube ./internal/platformservice -run 'TestNetworkStatusProjection|TestSidecarClear|TestMDNSPinMismatch|TestFileSelectionTimeout|TestDependencyProblem|TestIssueGrant|TestYouTubeThumbnails' -count=1
```

実出力（exit 0）:

```text
ok  ux-music-sidecar/internal/deviceservice 1.942s
ok  ux-music-sidecar/internal/officialyoutube 1.407s
ok  ux-music-sidecar/internal/platformservice 1.206s
```

## 最終受入

全テストは実 repository と fake HTTP / discovery / dialog / clock を使う。追加テストの返却 DTO は OpenAPI で検証する。実行コマンドはすべてリポジトリルートから指定 Go 環境変数を付けた。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/deviceservice ./internal/officialyoutube ./internal/platformservice -count=1 -race
```

実出力（exit 0）:

```text
ok  ux-music-sidecar/internal/deviceservice 42.823s
ok  ux-music-sidecar/internal/officialyoutube 74.381s
ok  ux-music-sidecar/internal/platformservice 5.759s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/deviceservice ./internal/officialyoutube ./internal/platformservice
```

出力なし、exit 0。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./...
```

実出力（exit 0）:

```text
# ux-music-sidecar/cmd/spike-processtap
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/synctest
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/uxcore
ld: warning: ignoring duplicate libraries: '-lobjc'
```

```sh
git diff --stat go.mod go.sum
git diff --check -- internal/deviceservice internal/officialyoutube internal/platformservice progress/api-redesign/p3-17 progress/api-redesign/p3-12 progress/api-redesign/p3-11
```

いずれも出力なし、exit 0。

## 指定以外に決めたこと

- 到達性の「直近」を既存探索記憶と同じ10分未満とし、発見では DeviceID と保存 pin の一致も要求した。未来の接触日時を成功確認にしない。公開 SPKI のない保存 peer は省略する。
- 旧 TLSPin 利用側を維持し、新 TLSIdentity を優先した。製品配線は新 interface へ切り替える。
- サムネイルは公式順序が指定されていないため、oEmbed 優先、Data API キー昇順、URL 重複除去とした。寸法のない URL は推定しない。
- 許可ルートは New の LibraryRoots / AppDataDirs から取得する。未設定は拒否する。まだ存在しない出力を許可するが、既存祖先と symlink の境界を検査する。
- IssueGrant は Caller のない署名に合わせて local / 空 DeviceID の所有者とした。内部発行には RequestID の要求がないため、毎回別 grant を発行する。

## 次の追補へ残す契約差異

- DeviceCandidate に pinMismatch 欄や専用 error reason がないため、不一致は既存の失敗 JobItem と precondition_failed で表した。UI が他の前提条件失敗と区別する場合は理由欄が必要。
- GrantIssuer の指定署名は Caller を持たず、元 Caller ごとの所有者を委譲できない。P3-09 / P3-10 の既存 fallback は Caller と複数パスを取るため、P3-16 は単一パスごとの発行と local 所有者に合わせる必要がある。device principal での内部出力取込みが必要なら別途仕様を決める。
- versionUnsupported に必要なツール別最低 version は未指定。version policy を持つ注入 Probe が Problem を返す。既定 Probe が推測して対応可否を判断することはしない。

## オーケストレータが確認すること・残るリスク

- 全並行担当の差分が確定した後、同じ受入コマンドを再実行する。今回の全体 build はその実行時点の共有 checkout で成功した。
- P3-16 は実ホスト TLSIdentity adapter、NetworkProbe、実 mDNS AdvertiseMDNS の切替と Shutdown、LAN 発見、QR / pairing pin の不一致を確認する。実広告はここでは起動していない。
- 製品の library roots / app data dirs を注入し、MTP / CD の正式 GrantIssuer 配線、local principal による ResolveGrant と import、実ファイル書込み時の os.Root 境界を確認する。検査後のファイル差替えは発行時チェックだけでは防げない。
- grant / selection の記録は従来どおりプロセス内。再起動で消失する。IssueGrant は追加永続 collection を作らない。
- 実公式 API とサムネイル表示、実 native dialog の取消し・期限、同梱依存ツールの version policy を確認する。Swift / Xcode / Simulator と既知失敗を含む server テストは実行していない。

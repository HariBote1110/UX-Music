# P2-02 メディアサービス統合記録

## 実装と配線

`media.New(media.Options{Repository: repo})` は `*media.Service` を返す。Repository は必須で、起動中に共有する。Clock は `func() time.Time`、SecretSource は `io.Reader`。既定値は実時計・crypto/rand・5分である。Inventory を省略すると、通常ファイルを開き1バイト読んで現在の可読性を確認する実装を使う。

- `application.Deps.Media` にサービスを直接渡す。`application.MediaService` への適合はコンパイル時に確認している。
- `apihttp.RouterOptions.Bytes = service.ByteSource()`、`Leases = service.LeaseVerifier()` を指定する。既存の CredentialVerifier、Dispatcher、Clock も指定する。
- resolveMedia / inspectMedia は P2-01 の facade 登録に対応する。readMedia の戻り値も契約の `MediaHeaders`。
- **P2-01 への引継ぎ**: 現在の facade は readMedia を登録していない。MediaService port に ReadMedia を足し、route と capability 判定も登録する必要がある。Dispatcher は転送前にも handler を呼ぶため、Bytes / Leases だけでは配信できない。本単位の router テストは実サービスの ReadMedia を Dispatcher に明示登録して検証した。
- port に残っている DownloadTracks / EvictCache は Phase 2 では capability 不可として返す。OperationAvailability でも広告しない。Phase 3 の cache Job 実装時に引き継ぐ。

readMedia / inspectMedia のヘッダー取得と実転送は、同じ Open 検証を通る。Range / If-Range / If-None-Match / 206 / 416 / HEAD の HTTP 処理は apihttp に任せる。元ファイルのサイズまたは mtime が変わると再計算し、旧 asset の URL は not_found。新しく resolve した URL に旧 ETag の If-Range を送ると、router が200と全体 bytes を返す。

## 認証と失効フック

- 端末の失効時に `service.RevokeSubject(deviceID)` を呼ぶ。
- credential rotation 時に `service.RevokeGeneration(deviceID, oldGeneration)` を呼ぶ。
- 対象 lease の Done は呼出し中に閉じる。LAN router はこれを受けてコンテキストを取り消し、書込み deadline を進めて転送を停止する。expiry でも timer が Done を閉じる。
- renewal の最終検証と発行は同じ mutex 内で行い、その間に revoke が入り込むことを防ぐ。旧 lease は自身の期限まで有効だが、subject 上限64件で最古のものが追い出された場合は停止する。
- ローカル principal は LocalIdentity の DeviceId を subject に使い、未登録なら `local`。generation が空の場合は decimal string `0` を用いる。ローカル lease は bridge 経路で使う。LAN router は Local principal の lease を認証しない。
- **apihttp 担当への引継ぎ**: bridge の principal 処理は LeaseVerifier を呼ばず、LeaseGrant.Done / ExpiresAt を router に渡さない。サービスは Open と読込み時に lease を検査するが、bridge で既にブロックした socket 書込みを revoke が直ちに解除する保証はない。ローカル転送にも LAN と同じ停止保証が必要なら、bridge の lease grant 受渡しを担当側で追加する。
- lease のみの LAN 認証は secret 所持に基づく。router は lease query があると Bearer より優先し、要求 principal を lease subject にする。サービスへの明示的な別端末 principal、別 asset / rendition、別 subject による renewal は拒否する。ただし、漏れた secret の実際の所持者を端末として識別する機能は既存 API にない。Bearer 端末との二重要件を求めるなら apihttp の認証仕様を見直す必要がある。

## 本単位で選んだ詳細

- profile 名は `original`。acceptedProfiles にこれがなければ profile_not_accepted。暗黙の形式変換はしない。
- 期限切れからさらに LeaseTTL の間を「最近失効した lease」の更新猶予とする。既定では発行から10分未満で、期限切れ lease での配信は猶予中も401 credential_expired。
- ハッシュ計算と asset 登録をサービス内 mutex で直列化する。同じ path / size / mtime の同時 resolve は同じ計算結果を再利用する。異なるファイルの初回計算も直列になる。
- asset の初回登録は repository の ExpectedRevision と競合時の再読込みで冪等化する。track→asset collection は作らず、再起動後の AssetRef は FileLocators をページ走査してハッシュ索引を再構築する。
- **資料との差異**: README と contract-decisions はルート直下でなく `progress/api-redesign/` にあった。MediaResolution の discriminator は古い説明の state ではなく生成済み契約の kind を使う。MediaResource には ArtworkRef もあるが、本単位は指定された TrackMediaRef / AssetRef を対象とする。
- **Content-Type の差異**: server/ 内を調べたが、指定された拡張子別の表は存在しなかった。app_remote_stream.go の audio/aac と app_sync_assets.go の audio/mpeg を参照し、原本の拡張子表を rendition.go に定義した。未知の拡張子は application/octet-stream。担当レビューでこの表を確認すること。
- LeaseTTL オプションはテストにも使えるが、公開 schema の ttlSeconds は300固定なので、本番配線では既定5分を使う。

## TDD 記録

実行場所はリポジトリルート。以下の全コマンドに `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を付けた。git commit と依存モジュール変更は行っていない。

### Red

変更ファイル: service_test.go。

```text
go test ./internal/media -run 'TestLeaseRangeResume|TestResolveMedia|TestLeaseIsolation' -count=1 -race
internal/media/service_test.go:29:26: undefined: Service
internal/media/service_test.go:39:6: undefined: New
internal/media/service_test.go:39:10: undefined: Options
FAIL ux-music-sidecar/internal/media [build failed]
FAIL
```

コミット案: `test: メディア解決とlease更新・Range再開の受入テストを追加`

### Green

変更ファイル: service.go / lease.go / service_test.go。

```text
go test ./internal/media -run 'TestLeaseRangeResume|TestResolveMedia|TestLeaseIsolation' -count=1 -race
ok  ux-music-sidecar/internal/media  3.982s
```

コミット案: `feat: 原本assetの解決と短期メディアleaseを実装`

### port 適合の Red → Green

変更ファイル: service_test.go / ports.go。既存 Job port は未対応を明示する実装を追加した。

```text
go test ./internal/media -count=1
*Service does not implement application.MediaService (missing method DownloadTracks)
FAIL ux-music-sidecar/internal/media [build failed]
FAIL

go test ./internal/media -count=1 -race
ok  ux-music-sidecar/internal/media  4.531s
```

コミット案: `fix: メディアportへ適合し未対応cache操作を明示`

### 直接 inspect の Red → Green

変更ファイル: service_test.go / service.go。

```text
go test ./internal/media -run TestChangedOriginalSameSize -count=1
--- FAIL: TestChangedOriginalSameSize (0.10s)
    service_test.go:420: error = <nil>; want not_found
FAIL
FAIL ux-music-sidecar/internal/media 0.554s
FAIL

go test ./internal/media -run TestChangedOriginalSameSize -count=1
ok  ux-music-sidecar/internal/media 0.569s
```

コミット案: `fix: 直接inspectでも変更済み原本の旧assetを拒否`

### Refactor

変更ファイル: service.go / rendition.go / lease.go / ports.go / service_test.go / INTEGRATION.md。

ファイル識別・Open・転送元の処理を rendition.go に分離し、renewal の最終検証と発行を同じロックにまとめた。期限後更新、世代別失効、64件上限、ローカル identity、再起動後 AssetRef、timer expiry、同サイズの変更、bridge 転送も検証した。大容量テストは生成した8 MiBの一時ファイルのみを使う。

コミット案: `refactor: rendition検証を分離しlease更新と失効を直列化`

## ホストでの確認と残る範囲

- P2-01 の readMedia 登録を含む application facade と runtime の配線を確認し、統合後に全体の Go テスト・ビルドを実行する。本単位では対象 package の受入コマンドを実行した。
- credential revoke / rotation の実経路から失効フックが呼ばれること、LAN とローカル IPC の転送停止、ホスト再起動後の再 resolve を確認する。
- 実機の TLS pin、URLSession download、再開後の全体 SHA-256 確認は後続統合で実施する。長期 token は URL に渡さない。
- stat の size / mtime を意図的に同一に保った改変はキャッシュ判定では検知しない。転送開始後の in-place 書換えは固定 fd の内容も変えるため、受信側の全体ハッシュ検証が必要。原本更新側は原子的なファイル置換を使う。
- 初回 AssetRef 解決の走査・異なるファイルのハッシュ直列化は大きなライブラリで遅くなる可能性がある。
- API / schema の変更が必要な場合は P1-01 へ引き継ぐ。追加モジュールは不要。
- Phase 3 は YouTube の公式 player 経路、複数 rendition と profile、preparing Job、cache Job を実装する。Phase 2 は ready / unavailable のみを返すが、MediaPreparing を含む生成済み union の型を維持する。

この文書の希望配置先は `progress/api-redesign/p2-02/INTEGRATION.md`。本タスクの変更許可が `internal/media/**` のため、ここに置いた。統合担当が希望配置先に移動する。

## 最終検証結果

以下はいずれも終了コード0。実装整理後に再実行した。

```text
$ GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/media -run 'TestLeaseRangeResume|TestResolveMedia|TestLeaseIsolation' -count=1 -race
ok  ux-music-sidecar/internal/media  3.938s

$ GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/media -count=1
ok  ux-music-sidecar/internal/media  1.869s

$ GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/media
（出力なし）

$ GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./internal/media
（出力なし）

$ GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/media -count=1 -race
ok  ux-music-sidecar/internal/media  5.747s
```

gofmt の未整形ファイルなし。go.mod / go.sum の変更なし。全体の `go build ./...` は未実行で、P2-01 の進行中変更について成否の推測はしていない。

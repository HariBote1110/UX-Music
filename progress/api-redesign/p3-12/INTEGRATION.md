# P3-12 YouTube 公式経路の統合

## コンストラクターとポート

`officialyoutube.New(Options{Repository, Clock, Random, Jobs, Provider, Playlists, Playback, APIKey})` は `*Service` を返す。Repository は必須。Clock は既定で `time.Now`、Random は `crypto/rand.Reader`。現在、ID は動画IDまたは Jobs／Playback 側で発行するため、このサービス自体は Random を消費しない。

- `ResolveYouTube(ctx, application.Caller, api.ResolveYouTubeRequest) (api.Job, error)`
- `RegisterYouTube(ctx, application.Caller, api.RegisterYouTubeRequest) (api.Track, error)`
- `ImportYouTubePlaylist(ctx, application.Caller, api.ImportYouTubePlaylistRequest) (api.Job, error)`
- `BeginEmbedSession(ctx, application.Caller, api.BeginEmbedSessionRequest) (api.EmbedSessionDescriptor, error)`
- `EndEmbedSession(ctx, application.Caller, api.EndEmbedSessionRequest) (api.MutationReceipt, error)`
- `ReportEmbedEngine(ctx, application.Caller, api.ReportEmbedEngineRequest) (api.ReportAck, error)`

最初の3件は既存 LibraryService と同じシグネチャ。残りは P3-16 がポートへ追加する。dispatch の scope 検査とは別に、embed は local のみ許可し、所有者を principal kind／device ID／credential generation に束縛する。register の resolution Job は operation、成功状態、所有者、指定動画IDとの一致を確認する。

`JobService` は `AcceptInCommit` と `Start` のみ。`*jobs.Service` をそのまま注入できる。終了順は Jobs.Close、repository.Close。起動時の Jobs.Recover は composition の責任であり、再起動後の途中 Job は再開しない。

`PlaylistWriter` は `CreatePlaylist` と `AddPlaylistEntries` の正確な既存シグネチャのみ。テストで `*playlistservice.Service` の構造的適合をコンパイル検査し、実サービスで取込みを検証した。

## 公式情報と取得不能値

Provider 未指定時は `HTTPProvider` を使う。oEmbed から曲名と投稿者を取得する。APIKey が空なら Data API は呼ばず、durationSeconds／description／captionTracks／contentLoudness は unavailableFields に記録する。contentLoudness は明示的な `status: unavailable` と理由を持つ。取得不能値を推定しない。

APIKey が非空なら公式 Data API の videos、captions、playlists、playlistItems を利用する。captions の権限不足などは captionTracks の unavailable とし、キャンセルは伝播する。videos の失敗は型付きの Job エラーにする。音量は Data API 経由でも unavailable。captionPreference は caption ID または言語コードの優先順として並べ替える。字幕本文の取得は実装しない。

**P3-C3 採用済み:** oEmbed の thumbnail_url / thumbnail_width / thumbnail_height と Data API snippet.thumbnails を `YouTubeResolutionResult.thumbnails` へ返す。HTTPS、正整数の寸法、重複URL除去、最大8件を適用する。oEmbed を先にし、Data API はキー昇順で追加する。欠けた寸法は推定せず候補を除外する。画像自体は取得・保存せず、artwork は従来どおり省略し unavailableFields に残す。

動画URLは watch、youtu.be、shorts、embed、music.youtube.com、および11文字の動画IDを受け付ける。playlist は YouTube の `/playlist?list=` のみ。別ホスト、userinfo、明示ポート、不正ID、重複 v/list パラメーターを拒否する。大文字ホストは正規化する。

watch HTML、ストリームURL抽出、ダウンロード、非公式 fallback は使用しない。HTTPProvider は接続先を固定し、注入した Client もコピーして redirect を拒否する。非公式経路の禁止文字列は非テスト Go ソースを走査するテストで検査する。旧 internal/youtube は非公式経路を含むため import していない。

## 保存・Job・冪等性

register は同一 Snapshot の tracks を動画IDで検索し、存在すればその Track を返す。新規 Track の source は youtube／officialEmbed、availability は officialPlayerRequired、localAudio は false。メタデータなしの場合はタイトル欄に動画IDを置き、投稿者や長さを作らない。track ID は `yt_` と動画IDの連結。公式再生の成功は登録時には保証しない。

すべての永続書込みは期待 revision を指定し、競合時だけ新しい Snapshot から最大8回再試行する。使い切れば resource_busy。Register の entity、ChangeLog、Receipt は1 commit。既存動画でも別 RequestID の受付 Receipt は1 commit する。同じ RequestID・入力の再送は commit しない。同じキーの異なる入力は precondition_failed、空の RequestID は invalid_request。キーは principal kind／device ID／credential generation、operation、RequestID に束縛する。

Job 受付も `AcceptInCommit` で Receipt と原子的に確定する。再送時は同じ Job の現在状態を返す。resolve は入力1件につき JobItem を1件保存し、metadata は JobResult の YouTubeResolutionResult に保存する。JobItemResult union に resolution 型がないため、resolve の item.result は省略する。

playlist の公式アクセスがなければ capability_unavailable で Job を失敗させ、Track／Playlist／PlaylistEntry を作らない。取得後は最大5000件、1バッチ200件まで。private／unavailable／duplicate は YouTubeImportItemResult.skipReason に保存する。現契約では skipReason は enum ではなく文字列である。登録済み動画も duplicate としてスキップし、既存曲を取込み先へ再追加しない。

各バッチは tracks、JobItemPage、JobDefinition、JobRecord、entity 全件分の ChangeLog、Receipt を1 commit に含む。Job が running かつ Snapshot revision が一致する場合のみ確定する。Cancel が先に commit した場合、そのバッチの Track と item をともに破棄する。確定済みバッチは保持する。

既存取込み先の存在は曲登録前に検証する。Playlist の作成・entry 追加は PlaylistWriter の公開操作を利用し、Job ID 由来の RequestID で冪等に呼ぶ。entry 追加も最大200件。スキップがあれば partiallySucceeded。結果の itemsPageRef は SetResult と Finish による2回の Job revision 更新を計算して作る。この計算は現在の jobs 実装に依存するため、更新方式を変える場合は TestImportResultPageReference を維持すること。

PlaylistWriter は独立した commit を行うため、取込み全体は単一トランザクションではない。後続の playlist 操作が失敗した場合や途中取消しでは、確定済み Track／Playlist／entry が残り得る。既存 destination が事前検査後に削除された場合も同様。各サービスの commit 間での取消しは協調的であり、playlist 操作との原子的な取消し保証はない。

## EmbedPlayback と P3-16 の接続

`EmbedPlayback` は以下を供給する。

- Begin: caller と EmbedSessionCreate を受け、公式ページの EmbedSessionDescriptor と権威 epoch の十進文字列を返す。
- End: caller と descriptor を受け、プレイヤーを終了する。
- Report: caller、descriptor、EmbedEngineReport を受け、core の ReportAck を返す。

Begin adapter は playbackSessionId の所有者・現在の queue entry・動画ID・engine の一致を core に照会し、公式プレイヤーのローカル document handle を発行する。authorityEpoch は descriptor の現行 schema にないため、クライアントは PlaybackSession の epoch を report に使う。P3-16 はこれを接続すること。

セッションはプロセス内で管理し、再起動をまたがない。Begin の再送は同じ descriptor、End は同じセッションに対して一度だけ core に通知する。report は session epoch、期限、厳密増加する deviceSequence を検査し、終了後・古い epoch・重複／逆順を precondition_failed とする。core が Report を受理した後にだけ sequence を進める。メソッド間は mutex で直列化するため adapter はサービスへ同期的に再入しないこと。終了済みセッションは冪等 End のためメモリに保持するので、長期稼働時の上限／掃除は今後の検討点。

このサービスは次曲を決めず、再生観測を core へ渡すだけ。P3-16 は Jobs notifier をイベント基盤へ、APIKey func を設定の読取りへ接続する。キーを request、Job input、ログへ入れない。設定の既存保存形式は変更していない。

## P3-11・P3-14・P3-C への依頼

- P3-11: headless／公式プレイヤーの可用性とローカル document の lifecycle を adapter 側で扱う。未接続 Playback は capability_unavailable。OS の録音権限や音声タップの可用性を metadata の取得成功と混同しない。
- P3-14: PC 上の公式プレイヤーが実際に出した音声だけを tap／relay に接続する。Begin／End とセッション終了、epoch の変化、tap の失敗を関連付け、失敗時には型付き unavailable を返す。metadata から再生URLを作る経路は設けない。PCM、tap handle、relay lifecycle は本 package の責務外で、次曲の判断は core に残す。
- P3-C3: サムネイル参照は採用済み。resolution item.result の専用 variant は引き続きなく、JobResult を使う。新規 collection／schema／module は追加していない。
- P3-16: 6操作の facade 接続、EmbedPlayback adapter、PlaylistWriter、APIキー設定、公式プレイヤー能力広告、OS上の実再生とイベント配送を検証する。

## TDD と検証記録

前回の部分成果6ファイルを読み、削除せず引き継いだ。再開前の Red 出力は残っていなかったため捏造せず、再開後に追加した回帰テストの Red を記録する。コミットは依頼により行っていない。他担当の api、jobs、storage 等の差分には触れていない。共通 progress/INDEX.md は所有範囲外なので更新せず本書へ集約した。

### Red

変更: `service_test.go`、`flows_test.go`。大文字ホスト、存在しない取込み先、結果ページ参照の検証を先に追加。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/officialyoutube -run 'TestURLForms|TestImportMissingTargetCreatesNothing|TestImportResultPageReference' -count=1
```

出力（exit 1）:

```text
--- FAIL: TestImportMissingTargetCreatesNothing (0.44s)
    flows_test.go:306: missing target left registered tracks
--- FAIL: TestImportResultPageReference (0.38s)
    flows_test.go:322: revision_conflict: revision conflict
--- FAIL: TestURLForms (0.00s)
    service_test.go:58: https://YOUTU.BE/dQw4w9WgXcQ  invalid_request: invalid request
FAIL
FAIL ux-music-sidecar/internal/officialyoutube 1.219s
FAIL
```

コミット案: `test: 公式YouTubeのURL解釈と取込み整合性の回帰テストを追加`

### Green

変更: `service.go`、`jobs.go`。ホスト正規化、取込み先の先行検証、Job revision に一致する結果ページ参照を実装。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/officialyoutube -count=1 -race
```

出力（exit 0）:

```text
ok  ux-music-sidecar/internal/officialyoutube 46.284s
```

追加の Red: 注入 Client が redirect を追う場合をテスト。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/officialyoutube -run TestOfficialProviderRejectsRedirect -count=1
```

```text
--- FAIL: TestOfficialProviderRejectsRedirect (0.00s)
    flows_test.go:442: redirect accepted
FAIL
FAIL ux-music-sidecar/internal/officialyoutube 0.375s
FAIL
```

`provider.go` で Client をコピーして redirect 拒否を強制後、同コマンド（exit 0）:

```text
ok  ux-music-sidecar/internal/officialyoutube 0.370s
```

コミット案: `feat: YouTube公式メタデータと登録・取込み・embedサービスを実装`

### Refactor と最終受入

ページ参照の revision 計算を `resultPageRef` に分離し、gofmt を適用した。追加検証は201件のバッチ境界、Cancel の commit 競合、同一 RequestID の再送による commit 不発生、redirect 拒否。既存の必須6テストも維持している。実 repository、固定時計、偽 Provider／HTTP transport／Playback と実 playlistservice を使用し、返却 DTO と保存 JobItemPage を api/openapi.yaml で検証する。テストの外部通信はない。

最終コマンドと出力:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/officialyoutube -count=1 -race
```

```text
ok  ux-music-sidecar/internal/officialyoutube 56.596s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/officialyoutube
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./internal/officialyoutube
```

いずれも出力なし、exit 0。指定ディレクトリに対する `git diff --check` も exit 0。ただし新規ファイルは未追跡のため、この検査で staged diff の検証を代用してはいない。

コミット案: `refactor: 公式YouTubeの結果参照とHTTPクライアント境界を整理`

## この環境で実施しない検証

実際の oEmbed／Data API、OAuth が必要な字幕一覧の権限、OS公式プレイヤー／document handle、画面・音声収録権限、PCM relay、native bridge・HTTP・Wails の実配線、Swift／Xcode／Simulator は、P3-16 と実機で確認する。ルート全体のテストと既知の server テストの扱いは統合担当が行う。go.mod／go.sum は変更していない。

## P3-RF2b の検証

TestYouTubeThumbnails は fake 公式 HTTP から resolve JobResult まで、oEmbed / Data API、HTTPS 除外、寸法、最大8件、artwork 未取込みを OpenAPI とともに検証する。実 API の応答・表示は P3-16 で確認する。TDD と受入出力、コミット案は [RF2-REPORT.md](../p3-17/RF2-REPORT.md)。

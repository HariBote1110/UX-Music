# P3-16a（H1＋H1b）実装・TDD報告

## 結果と範囲

H1の全operationのport/route、17サービスの合成、共有資源、周期処理、移行・hookを保持し、H1bの判断A〜Gを実装した。既存applicationテストの3群、MTPの契約応答、共通pinning client、到達通知、歌詞export/upload入力、動的grant root、playlist revisionの不足を解消した。serverの切替えはH2で行う。

対象全11パッケージのrace検査、vet、除外付きbuild、root build、契約テスト、strict ledgerは成功。serverは指定済みの既知の1件だけ失敗した。最終出力は末尾に掲載する。公開契約・生成物・server・jobs・go.mod/go.sumを編集していない。gitへの書込み・コミットは行っていない。

以下のGoコマンドはすべてrepository rootで `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を指定した。出力は実行結果の抜粋で、リンク先txtに全出力がある。コミット案はH1とH1bをパッケージ単位でまとめるための提案である。

## internal/application（A・B、H1を含む）

### Red：テスト

H1：phase3_test.goを追加。H1b：facade_test.go、projections_test.goを変更。registryの全操作がnotImplementedにならないこと、nil RelayがmissingServiceになることを検査し、他のassertionを維持した。共通fixtureへUpload/Relay fakeを加え、nilの検査にはDepsの任意設定口を使う。

H1のRed：

    go test ./internal/application ./internal/phase3adapters -run 'TestEveryOperationRouted|TestCompositionPortsComplete|TestSharedResources' -count=1
    --- FAIL: TestEveryOperationRouted/ackSyncChanges
        missing port method AckSyncChanges
        missing route ackSyncChanges
        nil port: false notImplemented

[H1全出力](red.txt)。H1bのRed：

    go test ./internal/application ./internal/mtpservice -run 'TestCapabilityUnavailable|TestCapabilityAdvertisement|TestRegisteredOperations|TestSessions' -count=1
    --- FAIL: TestCapabilityUnavailable (0.17s)
        facade_test.go:798: unrouted operation: readMedia
        facade_test.go:798: unrouted operation: subscribeEvents
    --- FAIL: TestRegisteredOperations (0.08s)
        --- FAIL: TestRegisteredOperations/closeMtpSession (0.00s)
        --- FAIL: TestRegisteredOperations/ejectMtpDevice (0.00s)

[全出力](h1b-ab-red.txt)にはnil Upload/Relayの失敗も記録。ここでのMTPのrun名TestSessionsは一致せず、Bでは正しいTestSessionLifecycleで再実行した。

コミット案：`test: 全契約操作の経路とnilサービスの理由を検証する`

### Green・整理：実装

ports.go、facade.go。H1の50追加route、Upload/Relay Deps、互換拡張interfaceを維持し、close/ejectをMutationReceiptへ変更した。readMedia/subscribeEventsは既存transport専用handlerの担当なので、facade単体ではtransportHandlerRequiredを返す。未知操作だけをnotImplementedとする。

    go test ./internal/application ./internal/mtpservice -run 'TestCapabilityUnavailable|TestCapabilityAdvertisement|TestRegisteredOperations|TestSessionLifecycle|TestCommandIdempotency' -count=1
    ok  	ux-music-sidecar/internal/application	0.870s
    ok  	ux-music-sidecar/internal/mtpservice	1.500s

[全出力](h1b-ab-green.txt)。H1のphase3_test.go内のMTP fakeも契約型に追従させた。テストの検証対象を減らしていない。

コミット案：`feat: Phase 3の全操作をapplicationへ接続しMTP応答を契約へ揃える`

## internal/mtpservice（B）

### Red：テスト

service_test.go。既存session lifecycleのclose/eject出力検証をMutationReceiptに変更した。

    go test ./internal/mtpservice -run TestSessionLifecycle -count=1
    --- FAIL: TestSessionLifecycle (0.43s)
        service_test.go:438: MutationReceipt: Error at "/requestId": property "requestId" is missing
    FAIL
    FAIL	ux-music-sidecar/internal/mtpservice	0.645s
    FAIL

[全出力](h1b-b-red.txt)。追加のTestEndCommandReceiptReplayはclose/eject両方で、実Commit revision・requestId・commitIdと再生成サービスからの保存済み応答再生を検査する。期待revisionは直前snapshotから既存next関数で計算する。

コミット案：`test: MTP終了操作のMutationReceiptと永続再生を検証する`

### Green・整理：実装

sessions.go。既存commandのReceipt Commitを利用し、CAS対象revisionの次をacceptedRevision、uploadserviceと同じcmt_<revision>をcommitIdに使う。競合時はrevisionを読み直し、USB処理は既存preparedフラグで一度だけ実行する。sessionは従来どおりmemory管理なのでsession entityは追加していない。

上記applicationとのGreenに加え：

    go test ./internal/mtpservice ./internal/phase3adapters -run 'TestEndCommandReceiptReplay|TestPlaylistRevisionFromService|TestPeerReachableCloseDrains' -count=1
    ok  	ux-music-sidecar/internal/mtpservice	1.381s
    ok  	ux-music-sidecar/internal/phase3adapters	2.683s

コミット案：`fix: MTP終了操作でReceiptのCommitに対応する応答を返す`

## internal/deviceservice（C・D）

### Red：テスト

rf2_test.goにTestPeerReachableAfterCommitを追加。snapshotで永続化済みLastSeenAtを確認し、command/memory lock外、初回・再到達のみの発火を検査する。既存service_test.goのpin検査は維持した。共有clientの実通信検査は下記media/syncの既存テストへ追加した。

    go test ./internal/deviceservice ./internal/phase3adapters -run TestPeerReachable -count=1
    internal/deviceservice/rf2_test.go:138:14: f.s.options.OnPeerReachable undefined (type Options has no field or method OnPeerReachable)
    FAIL	ux-music-sidecar/internal/deviceservice [build failed]
    FAIL	ux-music-sidecar/internal/phase3adapters [build failed]
    FAIL

[全出力](h1b-d-red.txt)。この初回コンパイルにはCの実装途中の構文エラーも混在した。OnPeerReachable未定義という接続口のRedとは区別する。

コミット案：`test: peer到達通知の永続化順序と遷移条件を検証する`

### Green・整理：実装

client.go、service.go、jobs.go、reachability.go。PinningClient.DoPinnedを公開し、peerごとのpinをrequest単位で渡す。redirectと環境proxyを無効にし、body.Closeで専用transportを閉じる。deviceの総期限15秒をrequest contextで維持する。共有配信に総30秒の期限を一律にかけない。

DiscoverDevicesは保存済みpinに一致する既知peerのLastSeenAtをCommit後に通知する。pairPeerも同じ10分の到達判定で遷移を検査する。callbackはCommit成功後、serviceのlock外。Subscribe callbackからCommitしない。

    go test ./internal/deviceservice ./internal/phase3adapters -run 'TestPeerReachable|TestSharedResources' -count=1
    ok  	ux-music-sidecar/internal/deviceservice	0.977s
    ok  	ux-music-sidecar/internal/phase3adapters	2.390s

コミット案：`feat: 共有可能なpin付き通信と確定後のpeer到達通知を追加する`

## internal/mediadownloads（C）

### Red：テスト

peer_test.go。既存TestPeerMediaPinningの全assertionを、client=nilと共有PinningClientの両方で実行する。切断後Range再開、hash、pin不一致拒否を維持した。

    go test ./internal/mediadownloads ./internal/syncrunner ./internal/phase3adapters -run 'TestPeerMediaPinning|TestHTTPSPeer|TestPeerClient|TestSharedResources' -count=1
    internal/mediadownloads/peer_test.go:82:18: opts.Client undefined (type PeerOptions has no field or method Client)

[全出力](h1b-c-red.txt)。

コミット案：`test: mediaの共有pinning clientと既定動作を検証する`

### Green・整理：実装

peer.go。小さなローカルPinnedClient interfaceと任意Client欄を追加。nilなら既存transportを使い、指定時はDoPinnedへ渡す。stream bodyのCloseは従来と同じく呼出側が行う。

    go test ./internal/deviceservice ./internal/mediadownloads ./internal/syncrunner ./internal/phase3adapters -run 'TestPinningClient|TestPeerMediaPinning|TestPeerSyncPinning|TestSharedResources' -count=1
    ok  	ux-music-sidecar/internal/deviceservice	0.486s
    ok  	ux-music-sidecar/internal/mediadownloads	1.247s
    ok  	ux-music-sidecar/internal/syncrunner	1.940s
    ok  	ux-music-sidecar/internal/phase3adapters	2.243s

コミット案：`feat: media peerへ共有pinning clientの注入口を追加する`

## internal/syncrunner（C）

### Red：テスト

service_test.go。既存TestPeerSyncPinningの全assertionをnil/共有clientの両方で実行し、秘密送信前のpin拒否と応答契約検証を保持した。

Cの上記Redコマンドの出力：
    internal/syncrunner/service_test.go:580:18: opts.Client undefined (type PeerClientOptions has no field or method Client)

コミット案：`test: syncの共有pinning clientと応答検証を確認する`

### Green・整理：実装

peer.go。任意Clientを追加し、nilは既存動作。共有時もsyncの総期限30秒をrequest contextへ設定する。上記C Greenおよび最終raceで確認した。

コミット案：`feat: sync peerへ共有pinning clientの注入口を追加する`

## internal/media（E）

### Red：テスト

supplement_test.goにTestPublishBlobAssetを追加。新規text blobの登録・本文読取り、他principalの拒否、不正byte sizeの拒否、失効を検査する。

    go test ./internal/media ./internal/uploadservice -run 'TestPublishBlobAsset|TestOpenCommittedUpload' -count=1
    internal/media/supplement_test.go:237:20: f.s.PublishBlobAsset undefined (type *Service has no field or method PublishBlobAsset)
    internal/media/supplement_test.go:246:18: f.s.PublishBlobAsset undefined (type *Service has no field or method PublishBlobAsset)

[全出力](h1b-e-red.txt)。新テストの初稿は既存apiRequest helperがleaseを付けないことを見落としていた。helperを緩和せず、新テストでlease URLのtokenを明示して所有者・失効を検査するよう修正した。

コミット案：`test: 共有blobの公開と通常media leaseの制約を検証する`

### Green・整理：実装

publish.go。PublishBlobAssetは既存blobのhash/size/content typeを検査し、Assetを登録、通常ResolveMedia経由でleaseを発行する。新しいlease storeや秘密形式は作らない。

    go test ./internal/media ./internal/uploadservice ./internal/phase3adapters -run 'TestPublishBlobAsset|TestOpenCommittedUpload|TestLyricsCommittedUploadAndExport' -count=1
    ok  	ux-music-sidecar/internal/media	0.662s
    ok  	ux-music-sidecar/internal/uploadservice	0.457s
    ok  	ux-music-sidecar/internal/phase3adapters	1.609s

コミット案：`feat: 検証済み共有blobをAssetとして公開しmedia leaseを発行する`

## internal/uploadservice（E）

### Red：テスト

service_test.goにTestOpenCommittedUploadを追加。未確定の拒否、確定後のbytesとAsset、他所有者・異用途の拒否を検査する。

上記E Redコマンドの出力：
    internal/uploadservice/service_test.go:577:16: f.s.OpenCommittedUpload undefined (type *Service has no field or method OpenCommittedUpload)
    internal/uploadservice/service_test.go:581:19: f.s.OpenCommittedUpload undefined (type *Service has no field or method OpenCommittedUpload)
    internal/uploadservice/service_test.go:586:16: f.s.OpenCommittedUpload undefined (type *Service has no field or method OpenCommittedUpload)
    internal/uploadservice/service_test.go:588:16: f.s.OpenCommittedUpload undefined (type *Service has no field or method OpenCommittedUpload)

コミット案：`test: 確定済みupload読取りの所有者と用途を検証する`

### Green・整理：実装

committed.go。OpenCommittedUploadは既存ownedでscopeと所有者を確認し、用途とcommitted状態を検査してOpenAssetへ委譲する。committed後はstaging期限で拒否しない。opaque stagingRefを他packageへ漏らさない。上記E Greenで確認した。

コミット案：`feat: 所有者と用途を検査して確定済みuploadを開く`

## internal/platformservice（F）

### Red：テスト

service_test.goにTestIssueGrantDynamicAndSelectedRootsを追加。変更後rootのMTP/CD出力、選択済みdirectory、許可外・symlink脱出、root削除、grant期限を検査する。合成側でも選択grant失効後にcatalogueの新rootで同じMTP/CD用GrantIssuerが動くことを検査した。root_imports_test.goではfake USB/CD backendと実MTP/CDサービス・実libraryjobsを使い、親Jobの成功と新root内のFileLocator・本文まで検査する。

    go test ./internal/platformservice ./internal/phase3adapters -run 'TestIssueGrantDynamicAndSelectedRoots|TestGrantIssuerNewLibraryRoot' -count=1
    # ux-music-sidecar/internal/platformservice_test [ux-music-sidecar/internal/platformservice.test]
    internal/platformservice/service_test.go:787:63: unknown field RootsProvider in struct literal of type platformservice.Options
    FAIL	ux-music-sidecar/internal/platformservice [build failed]
    --- FAIL: TestGrantIssuerNewLibraryRoot (1.12s)
        grants_test.go:128: permission_denied: permission denied
    FAIL
    FAIL	ux-music-sidecar/internal/phase3adapters	1.577s
    FAIL

コミット案：`test: 更新後rootと選択済みdirectoryのimport grantを検証する`

### Green・整理：実装

service.go、grants.go。RootsProviderを各IssueGrantでlock外に読み、既存の静的root/AppDataDirsと合成する。有効で所有者が一致する選択済みdirectory grantも許可する。内部IssueGrantで発行したdirectoryは選択済みと区別した。symlink検査と公開DTOを維持した。追加結合テストのpath期待値もrootとlocatorの両方をEvalSymlinksで正規化して包含を検査した。MTPが出力先をcanonical化し、設定時のroot表記と異なるため拒否されることを検出した。canonical化済みの出力も、解決後の許可root内なら受け付ける。root外へのsymlinkは引き続き拒否する。

同じテストコマンドのGreen：
    ok  	ux-music-sidecar/internal/platformservice	0.482s
    ok  	ux-music-sidecar/internal/phase3adapters	1.566s

追加Red：

    go test ./internal/phase3adapters -run 'TestNewRootMTPAndCDImports/mtp' -count=1
    --- FAIL: TestNewRootMTPAndCDImports (1.17s)
        --- FAIL: TestNewRootMTPAndCDImports/mtp (1.17s)

[全出力](h1b-f-import-red.txt)。転送item自体はsucceeded、親Jobはimport用grantでpermission_deniedになった。さらに所有packageでも再現した：

    go test ./internal/platformservice -run TestIssueGrantCanonicalRoot -count=1
    --- FAIL: TestIssueGrantCanonicalRoot (0.00s)
        service_test.go:835: permission_denied: permission denied
    FAIL ux-music-sidecar/internal/platformservice 0.389s

[全出力](h1b-f-canonical-red.txt)。canonical rootの修正後：

    go test -race ./internal/platformservice ./internal/phase3adapters -run 'TestIssueGrant|TestGrantIssuerNewLibraryRoot|TestNewRootMTPAndCDImports' -count=1

    ok  	ux-music-sidecar/internal/platformservice	2.983s
    ok  	ux-music-sidecar/internal/phase3adapters	47.785s

終了コード0（[全出力](h1b-f-import-race.txt)）。

コミット案：`feat: grant発行に現在のlibrary rootと有効なdirectory選択を反映する`

## internal/librarycatalog（G）

### Red：テスト

catalog_test.goのdelegated fakeにrevisionを追加し、TestPlaylistCollectionRevisionで期待revisionに一致するID列と、変更後のprecondition_failedを検査する。既存resolverの5000件上限等は保持した。

    go test ./internal/librarycatalog -run TestPlaylistCollectionRevision -count=1
    --- FAIL: TestPlaylistCollectionRevision (0.16s)
        catalog_test.go:329: got <nil>, want precondition_failed
    FAIL
    FAIL	ux-music-sidecar/internal/librarycatalog	0.541s
    FAIL

[全出力](h1b-g-red.txt)。初稿の補助関数名を既存nextRevisionへ修正してから、この動作上のRedを取得した。

コミット案：`test: playlist CollectionRefの期待revisionを検証する`

### Green・整理：実装

catalog.go、resolver.go、reads.go。注入PlaylistTracksがIDと同じrevisionを返し、ResolveCollectionが比較する。listTracksのplaylist絞込みは返却revisionを使わず、既存動作を保持する。

    go test ./internal/librarycatalog ./internal/phase3adapters -run 'TestPlaylistCollectionRevision|TestCollectionResolver|TestCompositionPortsComplete' -count=1
    ok  	ux-music-sidecar/internal/librarycatalog	0.735s
    ok  	ux-music-sidecar/internal/phase3adapters	1.465s

コミット案：`fix: playlist集合の解決時に期待revisionを照合する`

## internal/phase3adapters（H1・C〜G）

### Red：テスト

H1のテスト：composition_test.go、lifecycle_test.go、preferences_test.go、media_relay_test.go、grants_test.go。port網羅、blob/secret/spool共有、Reconcile→ticker順、Close、移行の一Commitと冪等性、media/relay/revoke、artwork・複数grant・lyrics用途を検査する。

H1の主なRed：

    go test ./internal/phase3adapters -run 'TestStartReconcileThenSchedules|TestImportLegacyDevicePreferences|TestCompositeAvailability' -count=1
    internal/phase3adapters/lifecycle_test.go:88:13: c.start undefined
    FAIL ux-music-sidecar/internal/phase3adapters [build failed]

    go test ./internal/phase3adapters -run TestArtworkUsesSharedBlobs -count=1
    --- FAIL: TestArtworkUsesSharedBlobs
        artwork bypassed shared blob store

    go test ./internal/phase3adapters -run TestImportLyricsPurpose -count=1
    --- FAIL: TestImportLyricsPurpose
        capability_unavailable: capability unavailable

[H1 hook](hooks-red.txt)、[artwork](artwork-red.txt)、[grant](grants-red.txt)、[lyrics](lyrics-red.txt)。H1最初のRedにはrepository.Open fixture引数不足が混在した。SourceChangedはrelay行を永久停止するhookではないため、追加テストの初稿をサービスの説明に合わせ、SessionClosedによる停止とlease失効を検証した。既存サービスのassertionは変更していない。

H1bではcomposition_test.goのTestSharedResourcesにclient同一性を追加し、lifecycle_test.goに30秒抑制・Close後無視・実行中RunAutoの取消し完了待ちを追加。grants_test.goにcommitted upload→lyrics→export→media bytes→Close失効、MIME形式引継ぎ、動的rootを追加。playlists_test.goは実playlistserviceのrevision変更をcatalogueが拒否することを検査する。root_imports_test.goでMTPのdownloadとCDのripから新rootへのライブラリ取込みを検査する。

C/D/FのRedは各節のコマンド・ログを参照。Eの合成Red：

    go test ./internal/phase3adapters -run TestLyricsCommittedUploadAndExport -count=1
    --- FAIL: TestLyricsCommittedUploadAndExport (1.19s)
        grants_test.go:93: import: {CancelOutcome:<nil> Error:<nil> ItemsPageRef:0x14003f1bad0 JobId:32d62a0a-06ef-46a9-9368-5eb2bf1f8034 OperationId:importLyrics OwnerDeviceId:dev_6debd7fc-b20e-4137-9382-8eb9a63b26ce Progress:{BytesDone:<nil> BytesTotal:<nil> ItemsDone:1 ItemsTotal:<nil> Stage:writing} Result:0x1400325b758 ResultKind:0x1400379d7d0 ResumeCapability:none Revision:5 Status:partiallySucceeded}
    FAIL
    FAIL	ux-music-sidecar/internal/phase3adapters	1.727s
    FAIL

[全出力](h1b-e-composition-red.txt)。lease tokenの生成フィールドがpointerであるfixture誤りを直してから取得した。追加の形式検査：

    go test ./internal/phase3adapters -run TestLyricsUploadFormat -count=1
    --- FAIL: TestLyricsUploadFormat (1.29s)
        --- FAIL: TestLyricsUploadFormat/text/vtt;_charset=utf-8 (0.13s)
        --- FAIL: TestLyricsUploadFormat/application/x-subrip (0.04s)
        --- FAIL: TestLyricsUploadFormat/application/x-lrc (0.04s)
    FAIL
    FAIL	ux-music-sidecar/internal/phase3adapters	1.753s
    FAIL

コミット案：`test: Phase 3合成の共有資源と全接続口の動作を検証する`

### Green・整理：実装

H1：composition.go、ports.go、hooks.go、identity.go、preferences.go、schedules.go、artwork.go、grants.go。17サービス、遅延参照・複合port、共有store、migration staging、一CommitのReceipt、4周期処理、lease/relay/revokeを実装。

H1b：上記のcomposition.go、ports.go、hooks.go、schedules.goを変更し、playlists.goを追加。共通PinningClientを三者へ注入し、到達callbackを同じlifetime/WaitGroupへ接続。lyrics TextAssets/FileReader、RootsProvider、revisionを伴うplaylist adapterを接続した。playlistの各pageを初回revisionへ束縛し、変更途中のIDを混ぜない。

MIMEからvtt/srt/lrcを選択し、元ファイル名が契約にないその他の入力はplainとする。歌詞の新規Asset/lease発行はCloseと同じWaitGroupで追跡する。

    go test ./internal/phase3adapters -run TestLyricsUploadFormat -count=1
    ok  	ux-music-sidecar/internal/phase3adapters	1.723s

[E結合Green](h1b-e-green.txt)、[資源共有Green](h1b-c-green.txt)、[到達通知Green](h1b-d-green.txt)、[root Green](h1b-f-green.txt)、[playlist Green](h1b-g-green.txt)。H1終了時のrace失敗は[旧ログ](acceptance-race.txt)に保持し、現在の結果と区別する。

コミット案：`feat: Phase 3を共有資源で合成しサービス間の不足接続を完成する`

Refactor：変更Goファイルをgofmt。共有clientはpinをrequest引数で受け取り、別peerの検証設定を共有mutable stateへ置かない。media全体へ総期限を強制せず、device/syncの期限を呼出側contextへ残した。追加のrace検査：

    go test -race ./internal/deviceservice ./internal/mediadownloads ./internal/syncrunner ./internal/phase3adapters -run 'TestPinningClient|TestPeerMediaPinning|TestPeerSyncPinning|TestSharedResources|TestPeerReachable|TestLyricsUploadFormat|TestPlaylistRevisionFromService' -count=1

出力は[h1b-refactor-race.txt](h1b-refactor-race.txt)。最終の全パッケージraceにも含める。

整理のコミット案：`refactor: 共有peer通信の期限を利用側のcontextで管理する`

## internal/lyricsservice

コード・既存テストは変更していない。既存TextAssets/FileReaderを合成側から満たせたため、新しい公開契約やサービスAPIは不要だった。既存全テストを最終raceで実行した。コミット対象はない。

## 文書（各パッケージのテスト・実装の後）

INTEGRATION.md、REPORT.md、TDD/検証のtxtを更新・追加した。H1分を含めてoperation map、Composition APIとH2の構築・Attach・port充填・Start・Close順、共有資源の配置、周期処理、hook、availabilityの理由、transport作業と未接続口を記録した。progress/INDEX.mdは許可範囲外なので変更していない。

コミット案：`docs: H1の検証結果とH2の接続手順および残課題を更新する`

## 最終受入検証

以下の各実行ログを参照。root buildで生成された追跡対象のux-music-sidecar binaryはHEADの内容へ戻し、差分に含めていない。

### race

    go test -race -count=1 ./internal/application ./internal/phase3adapters ./internal/mtpservice ./internal/deviceservice ./internal/mediadownloads ./internal/syncrunner ./internal/media ./internal/uploadservice ./internal/lyricsservice ./internal/platformservice ./internal/librarycatalog

    ok  	ux-music-sidecar/internal/application	11.294s
    ok  	ux-music-sidecar/internal/phase3adapters	214.730s
    ok  	ux-music-sidecar/internal/mtpservice	101.584s
    ok  	ux-music-sidecar/internal/deviceservice	66.708s
    ok  	ux-music-sidecar/internal/mediadownloads	85.827s
    ok  	ux-music-sidecar/internal/syncrunner	220.104s
    ok  	ux-music-sidecar/internal/media	18.369s
    ok  	ux-music-sidecar/internal/uploadservice	20.962s
    ok  	ux-music-sidecar/internal/lyricsservice	42.482s
    ok  	ux-music-sidecar/internal/platformservice	10.669s
    ok  	ux-music-sidecar/internal/librarycatalog	74.950s

終了コード0（[全出力](h1b-acceptance-race.txt)）。既存のcgo/Mach-O linker warningは出たが、race検出・テスト失敗はない。

### vet・build

    go vet ./internal/application ./internal/phase3adapters ./internal/mtpservice ./internal/deviceservice ./internal/mediadownloads ./internal/syncrunner ./internal/media ./internal/uploadservice ./internal/lyricsservice ./internal/platformservice ./internal/librarycatalog

終了コード0、出力なし（[ログ](h1b-vet.txt)）。

    go build $(go list ./... | grep -v -E '^ux-music-sidecar$|/api/fixtures|/internal/contracttest$')

終了コード0（[ログ](h1b-build.txt)）。

    # ux-music-sidecar/cmd/spike-processtap
    ld: warning: ignoring duplicate libraries: '-lobjc'
    # ux-music-sidecar/cmd/synctest
    ld: warning: ignoring duplicate libraries: '-lobjc'
    # ux-music-sidecar/cmd/uxcore
    ld: warning: ignoring duplicate libraries: '-lobjc'

    go build .

終了コード0。renderer embedの既知エラーも発生しなかった。[ログ](h1b-build-root.txt)は既存duplicate -lobjc linker warningのみ。

### 契約・ledger・server

    go test ./internal/contracttest -count=1

    # ux-music-sidecar/internal/contracttest.test
    ld: warning: ignoring duplicate libraries: '-lobjc'
    ok  	ux-music-sidecar/internal/contracttest	83.489s

終了コード0（[全出力](h1b-contract.txt)）。

    UXM_LEDGER_STRICT=1 go test ./internal/contracttest -run TestLegacyCoverageLedger -count=1

    # ux-music-sidecar/internal/contracttest.test
    ld: warning: ignoring duplicate libraries: '-lobjc'
    ok  	ux-music-sidecar/internal/contracttest	0.488s

終了コード0（[全出力](h1b-ledger.txt)）。

    go test ./server -count=1

    --- FAIL: TestMetadataLibrarySaveFailureRestoresFiles (0.18s)
    FAIL
    FAIL	ux-music-sidecar/server	76.229s
    FAIL

終了コード1。失敗は指定済みのTestMetadataLibrarySaveFailureRestoresFilesだけ。[全出力](h1b-server.txt)。server/repository.sqliteを実行後に削除し、不在を確認した。serverのコードは編集していない。

    git diff --check
    git diff --stat go.mod go.sum

ともに出力なし。go.mod/go.sumは変更していない。

## 判断に明記されていなかった選択

- H1のDevice/Media/Sync互換拡張interface、getIdentityのLocalIdentity再利用、platform署名のgrant adapter、同じstoreを用いる複数fileのgrant group、production既定値を維持した。H1のmigration stagingは既存移行規則と要求Receiptを実Repositoryへ一Commitで保存する。
- Aの「registry操作はnotImplementedにならない」を満たすため、transport担当のreadMedia/subscribeEventsにはfacade単体でtransportHandlerRequiredを返す。H2は専用handlerとCapabilityProviderを接続する。JSON facadeへbytes操作を偽装して登録しない。
- CはHTTPClient/Transportの固定TLS設定を共有せず、DoPinned(request, pin)という公開メソッドと小さなローカルinterfaceを選んだ。peerごとのpinを混線させず、同じPinningClient pointerを三者に渡せる。各requestのtransportはbody.Closeで終了し、共有poolや永続goroutineは増やしていない。注入を使わないmedia/syncの経路は従来どおり。
- Dは到達の定義を既存NetworkStatusの10分に揃えた。保存済みpinに一致する発見のみ永続化し、未知peerは自動syncの対象にしない。RunAutoにはpeer引数がないため、通知peer単位で30秒抑制して既存policyのRunAutoを呼ぶ。Start前の通知は処理しない。
- Eの元ファイル名は契約に存在しない。upload AssetのMIME型からvtt/srt/lrcを選び、それ以外はplainとした。text/plainとして送ったLRCをファイル名から復元することはできない。アップロードのstaging参照は所有packageだけが解釈する。
- FのIssueGrantは既存署名を維持したため、内部発行主体はlocal/空DeviceID。選択directoryもこの所有者と一致させ、IssueGrantで内部発行したdirectoryは選択扱いにしない。既存AppDataDirs・静的LibraryRootsも維持し、可変catalogue rootだけをProviderから追加する。MTPが使用するcanonical化済み出力は、解決後の許可root内である場合に限り受け付ける。
- Gではplaylistservice自体を編集せず、その公開entry pageのrevisionとcursorを使うadapterを合成側へ置いた。返却revisionとID列を別々の無条件読取りで組み合わせない。

## 残るサービスの接続口とH2の作業

- CoreのSessionClosed/SourceChanged通知、EmbedPlayback、PlaybackGain、host/embed PCM tapはホスト側adapterが必要。CompositionのRuntime/Optionsへ差し込み、lifecycle hookの登録解除と実行完了待ちを実装する。
- writeUploadはJSONだけでは本文がない。H2の専用handlerがstream readerをWithUploadBodyへ設定してUploads().WriteUploadを呼び、readerを閉じる。
- relay descriptorの通常routeに加えて、H2がRelays()をstream source/lease verifierへ接続する。readMediaとsubscribeEventsも既存transport handlerを接続する。
- event projection、私有記録の除外、ChangeLogに基づくeventWatermark、全transport fixtureはH2で実装・検証する。今回はeventWatermarkを偽って埋めていない。
- runtimeからmediaやpairingを直接呼ぶ場合にも、lease subjectの終了処理とcredential rotation後のRevokeGenerationを維持する。

## 契約の不足・残るリスク

- lyrics uploadに元ファイル名・明示formatがなく、Content-Typeと内容形式の対応は呼出側が守る必要がある。公開契約は変更していない。
- embed descriptorには元playback IDがないため、runtime adapterが関連を保持する。localAudio広告は従来FileLocatorを基準とし、blobのみのtrackの可用性投影は別途整合が必要。
- exportLyricsのReceipt再生は保存済みleaseも再生する。期限切れ後に再exportする場合は新しいRequestIDを使用する。準備後に歌詞Commitが失敗した場合、未参照Asset/blobや期限まで有効なleaseが残り得る（既存TextAssets契約の許容範囲）。
- USBへの副作用とrepositoryの永続化は一つのtransactionにできない。MTPは既存のprepared/Receipt規則を維持するが、USB成功後のdurability不確定・process停止には実機確認が必要。旧MtpSession型のclose/eject Receiptを持つrepositoryの移行は追加していない。旧要求の再送を伴う切替えはH2で確認する。
- root変更後も、すでに発行済みの有効なfile grantを即座に無効化する仕様は追加していない。動的Providerは新しいIssueGrantへ反映する。symlink検査とopenの間のfilesystem変更に対するOSレベルの耐性は今回の対象外。
- 新しい型・seamの追加でテストのassertionを緩和していない。Aのobsolete期待とBの契約型以外は維持し、Cは既存assertionをnil/共有の両方で実行する。

## ここでは実行できなかった確認（オーケストレータへ）

Goの受入コマンドは実行した。追加で、実MTP機器のclose/eject・download後import、新rootへの実CD ripとimport、native file dialog、実音声tap/ffmpeg、mDNS/LANの複数peer・証明書更新、電源断/fsync・複数process、Swift/Xcode/Simulatorを確認してほしい。新rootテストはfake backendでMTP download/CD ripを実サービスから実行し、libraryjobsによる取込みを実Repositoryで確認した。実USB/CD・実タグ読取りはfakeなので、実機処理の確認は別途必要である。

H2で現行runtimeをCompositionへ切り替え、TLS/認証・source address・broker・bytes/stream・eventWatermarkの全transport結合を確認する。今回の実機依存はfakeへ差し替えており、ここでのGo検証だけで実機動作を確認済みとはしていない。

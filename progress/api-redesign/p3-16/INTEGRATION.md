# P3-16a（H1＋H1b）合成の引継ぎ

## 対象と資料との差異

server/runtimeは切り替えていない。Phase 3の17サービスを合成層で構築する。

生成registryから集計すると143操作、HEADの明示ルートは90件、追加は50件。getCapabilitiesはfacade自身、subscribeEvents/readMediaは従来のserver担当であり、合計141操作をfacadeへ登録する。依頼文の「88ルート・未追加55件」とは一致しなかった。

LibraryService・PairingService・PlatformServiceは既存interfaceを拡張した。Device・Media・Syncは既存interfaceを埋め込むPhase3DeviceService・Phase3MediaService・Phase3SyncServiceを追加した。変更禁止のserver.runtimeDevice、media.Service、syncrunner.Serviceの型適合を維持するためである。Depsの既存フィールドは基底interfaceを保ち、追加ルートは拡張interfaceへの型検査で取得する。部分実装では追加操作がmissingServiceとなる。

## 新規port・operation対応

全メソッドはcontext.Context、application.Caller、生成Request型を受け、所有サービスと同じ結果型を返す。UploadとRelayをDepsへ追加した。nilのportもルートとして登録しmissingServiceを返す。

| port | 委譲先 | 今回追加したoperation |
|---|---|---|
| Device | deviceservice | getNetworkStatus、getSidecarAssignment、listDevices、setSidecarAssignment、updateDevice |
| Device | migration | importLegacyDevicePreferences |
| Library | librarycatalog | getCollectionPreferences、setCollectionPreferences |
| Library | officialyoutube | beginEmbedSession、endEmbedSession、reportEmbedEngine |
| Media | mediadownloads | getCache、planPrefetch、setCachePolicy |
| Pairing | pairingservice | cancelPairingInvitation、getPairingInvitation、getPairingSession、listPairingInvitations、revokeDevice、rotateCredential |
| Platform | discservice | ejectDisc、listDiscs、selectDiscMetadata |
| Platform | mtpservice | closeMtpSession、createMtpDirectory、ejectMtpDevice、listMtpDevices、listMtpEntries、listMtpStorages、openMtpSession |
| Platform | platformservice | getDependencies、getDiagnostics、getLocalInstanceStatus、getVisualisation |
| Relay | relayservice | createRelay、listRelays、readRelay、stopRelay |
| Sync | syncprotocol | ackSyncChanges、createSyncSnapshot、importSyncChanges、listSyncChanges、readSyncSnapshot |
| Sync | syncrunner | getSyncPolicy、setSyncPeerAuthorisation、setSyncPolicy |
| Upload | uploadservice | cancelUpload、commitUpload、createUpload、writeUpload |
既存操作の委譲先もunits.mdに従う。Libraryはcatalog/jobs/metadata/loudness/lyrics/officialyoutube、Platformはplatform/MTP/disc、Syncはrunner/protocol。Playlistはplaylistservice。librarycatalogのrecommendationへplaylistserviceを、playlistへ同じサービスを包むplaylistTracksを注入する。playlistTracksは最初のentry pageのrevisionに後続pageを束縛してIDとrevisionを返す。CollectionRefの期待revisionと不一致ならprecondition_failedとなる。

importLocalFilesはpurpose=trackをlibraryjobs、artworkをlibrarymetadata.ImportArtwork、lyricsをlyricsservice.ImportLyricsへ振り分ける。lyricsのJob.operationId/resultは所有サービスのimportLyrics/lyricsImportResultとなる。

## Composition APIとH2の起動順

1. 同じRepository、Broker、jobNotifier、jobs.Serviceを作り、jobs.Recoverを完了する。JobsとRepositoryは同じ実体を使う。
2. New(ctx, Options{Repository, Jobs, Clock, DataDir, ...})。外部依存はOptionsで差し替える。Newはスケジューラーを開始しない。
3. media.New(composition.MediaOptions(base))。baseのRepository/Clock/その他設定は呼出側が指定する。Blobs・LeaseGuard・OnLocalReadは合成側の共有資源／hookへ置き換える。
4. playback構築時、Collectionsにcomposition.CollectionResolver()、HostDeviceIDにcomposition.HostDeviceID()を渡す。media resolverは合成Media portのResolveMediaを使うと終了時のsubject追跡も有効になる。
5. Attach(Runtime{Media, MediaPort, Playback, EmbedPlayback, PlaybackGain, Events, OnSessionClosed, OnSourceChanged})。Mediaは必須、MediaPort省略時はMedia。Attachは一回だけ、Start前に実行する。Eventsはjobs.Notificationを受けるEventPublisher（Notify）で、H2の同じjobNotifierへ接続する。nilでも通知以外は動く。
6. composition.Ports()へJobs・Events・Playback・Offline・Settingsを現行runtimeで埋め、application.Newへ渡す。Repositoryはすでに設定済み。JobService.CancelJobはcomposition.CancelJobへ接続し、適用済みproposalのtooLate結果を保存する。
7. Start(ctx)成功後に外部受付を開始する。TLS/認証はPairing().TLSConfigとPairing().Verifyを利用し、送信元IPはH2でWithSourceAddressへ接続する。
8. 終了は外部受付と新規再生を停止→Composition.Close（周期処理・callbackを待機しrelay.Close）→runtimeのmedia lease終了処理→Jobs.Close→イベント／Broker終了→Repository.Close。Compositionは借用したJobs/Repositoryを閉じない。

OnSessionClosed/OnSourceChangedはcallback登録関数で、登録解除・実行中callbackの完了待ちを行う関数を返す。registrarを持たないruntimeでは、確定後にSessionClosed/SourceChangedを直接呼ぶ。Attachのregistrarは合成へ同期的に再入しないこと。

## 共有資源

| 資源 | 配置・共有先 |
|---|---|
| FileBlobStore | rootは&lt;DataDir&gt;/blobs。確定blobはblobs/blobs/&lt;sha256&gt;、stagingはblobs/staging/&lt;opaque ref&gt;（いずれもDataDirからの相対位置）。upload・media.Blobs・mediadownloads・artwork本文・歌詞export本文に同一pointer |
| FileSecretStore | &lt;DataDir&gt;/secrets。pairing・device・peer media・peer syncへ同一pointer。directory 0700、file 0600 |
| FileSnapshotSpool | &lt;DataDir&gt;/sync-snapshots。cursor-keyとsnapshot別directory内のmetadata/pageを保持し、syncprotocolへ同一実体 |
| PinningClient | composition内に一個。同じpointerをdeviceの既定PeerClient、mediadownloads.PeerOptions.Client、syncrunner.PeerClientOptions.Clientへ注入する。DoPinnedがリクエストごとにpeerのSPKIを検証する |

LocalIdentityの既存singletonを再利用し、未作成時のみ現行serverと同じdev_UUIDを保存する。別のidentity storeは作らない。TLS鍵とSPKIはpairingserviceの既存FileSecretStore/TlsIdentityを利用する。RepositoryはH2から借用する既存の実体であり、compositionは別のrepositoryを作らない。Repository・blobs・secrets・spoolはセットでバックアップ／復元する。

FreeSpaceの既定値はDataDir volumeのStatfs。Clock/FreeSpace/fakeは並行アクセスに対応させる。production defaultsはMTP ProductionBackend、CD RipperBackendと公式metadata source、YouTube HTTPProvider、mDNS Discoverer、既存HTTPS peer、FFmpegEncoder/FFmpegAdapter。file dialog・音声tap・instance/shutdown/visualisationはホスト実装をOptionsから渡す。

## 起動時照合と周期処理

Startはmediadownloads.Reconcileを一度実行し、成功後にだけtickerとgoroutineを作る。evictingとorphan最終blobを既存ListBlobs/WithBlobLock経路で照合する。upload stagingはこの照合で消さない。

| 処理 | 間隔 |
|---|---|
| ExpireUploads | 1分 |
| ExpireSnapshots | 5分 |
| CompactTombstones | 6時間 |
| RunAuto | 15分 |

Options.NewTickerでTicker（C、Stop）を注入できる。各処理は別goroutineで直列に動く。到達通知によるRunAutoもStart後の同じcontextとWaitGroupへ登録し、peerごとに前回起動から30秒未満の通知を抑制する。RunAuto自体は現行のsync policy全体を走査するAPIである。Start前とClose後の通知は無視する。失敗時は固定task名だけをログへ書き、次のtickで再試行する。エラー本文・token・秘密参照・パスをログへ出さない。Closeはcontextを取消し、全tickerの停止と実行中処理を待つ。NewはUpload sweepを行わず、最初の実行は1分後。

## hookと設定移行

- LeaseGuardはmediadownloads.WithLeaseGuard、OnLocalReadは最大5秒のcontextでTouch。Attach後のLeaseCheckerはmedia.ActiveLease。facade経由で発行したsubjectはCloseでも失効する。runtimeからmediaを直接使う場合の追跡は既存wrapperも維持する。
- Pairing.RevokeDeviceのCommit後callbackはrelay/mediaのRevokeSubjectを呼ぶ。facade経由のRotateCredential成功後は旧世代のRevokeGenerationを両者へ送る。直接Pairing()からRotateCredentialを呼ぶ場合はruntimeもhookを呼ぶ必要がある。
- SessionClosedはstreamを停止・leaseを失効。SourceChangedは旧sourceを閉じ、次のreadで再開する。端末失効はleaseのDoneを閉じる。relay registryの行を削除する操作ではない。
- relay SessionReaderはRuntime.Playbackへ委譲する。playback.controlのみのcallerでは内部照会に限りplayback.readを複製scopeへ加える。外部callerのscope mapは変更しない。
- queue readerは受け取った同じSnapshotからsession/queueを読み、deviceはtargetDeviceId一致を要求する。localは読める。
- runnerJobsは共有jobs.Serviceを埋め込み、Cancelを保持し、NotifyをRuntime.Eventsへ送る。適用後取消しはComposition.CancelJobからCancelAppliedProposalへ送る。
- GrantResolver/Issuerは同じplatformserviceを使う。IssueGrantの署名へ変換し、複数fileは各platform grantのIDだけをまとめる。別のgrant storeは作らない。各IDの所有者・期限をplatformで再検査する。内部file grantはlocal/空DeviceIDに限定する。
- platform許可rootは呼出時のLibraryRootLocators、Options.LibraryRoots、DataDir、利用者が選択した有効なdirectory grant。RootsProviderがRepositoryを毎回読み、起動後の追加・削除を反映する。directory grantの所有者は既存IssueGrantの暗黙のprincipal（local/空DeviceID）と一致させる。内部発行したdirectory grantは選択済みroot扱いにしない。設定時のroot表記、または既にcanonical化済みの出力表記を受け付け、symlink解決後も許可root内であることを必須にする。未作成出力も既存の最寄り祖先から検査する。
- deviceservice.OnPeerReachableは既存pinと一致する発見、およびpairPeerの確定時に、到達可能への遷移だけをCommit後・lock外で通知する。到達判定は既存NetworkStatusと同じ10分。未pairの発見やpin不一致は自動syncを起こさない。compositionはRunAutoへ接続し、Closeがcontext取消しと実行完了待ちを行う。
- lyricsFilesはgrantまたはuploadを読む。uploadservice.OpenCommittedUploadは所有者・scope・用途lyrics・committed状態を検査して共有blobを開く。opaque stagingRefを合成層で解析しない。元のファイル名は契約にないため、MIME型からvtt/srt/lrcを選び、それ以外はplainとして読む（text/plainで送られたLRCを名前から推定することはできない）。lyricsのJobがlocal callerへhost IDを補う場合だけ、grant照会時に既存local/空IDへ戻す。
- lyricsAssets.Prepareは本文を共有FileBlobStoreへ保存し、media.PublishBlobAssetがhash・byte size・content typeを検証してAssetを登録し、ResolveMediaと同じguard・principal・TTL・失効規則でleaseを発行する。exportLyricsはAttach後に利用できる。発行subjectをcompositionで追跡し、Closeでも失効する。歌詞側のCommitが競合した場合は既存の再試行に任せる。保存済みexport Receiptの再生では同じleaseを返すため、期限切れ後は新しいRequestIDでexportする。
- CloseMtpSession/EjectMtpDeviceは既存のcommand ReceiptのCommitからMutationReceiptを返す。AcceptedRevisionはCAS対象revisionの次、CommitIdはuploadserviceと同じcmt_<revision>。同一要求は永続Receiptを再生し、USB処理やCommitを繰り返さない。sessionは従来どおりmemory管理であり、新しいsession永続化は追加していない。

importLegacyDevicePreferencesはfacade→Device port→migration.ImportDevicePreferences。staging repositoryでmigrationの検証・一回限りの規則・entity/ChangeLog/移行Receiptを再利用し、要求Receiptを加えて実Repositoryへ一回だけCommitする。migration自身のCommitを先に永続化しない。

要求Receiptはprincipal kind/device/generation/RequestIDに束縛し、入力hashを保持する。同一キー・同一入力は保存済みMutationReceipt、異入力はprecondition_failed、空キーはinvalid_request。Deviceは自分のtargetのみ、localとdeviceのplayback.controlを検査する。revision競合は最大8回再読込みする。既に移行済みのdeviceへ別RequestIDで要求した場合、既存defaultを変更せず要求Receiptだけ保存する。

## H2へ残す接続口

- playback lifecycle：CoreにSessionClosed/SourceChangedの登録口・setterがない。H2側で確定した再生変更から呼ぶadapterが必要。CollectionResolverはCore構築時に渡す。
- embed/gain/PCM：Coreはofficialyoutube.EmbedPlaybackやloudness.CurrentGainをそのまま実装しない。Runtimeの対応adapterと実audio tapをH2/Phase 4側で渡す。embed descriptorに元playback IDの公開欄がないため、EndからのSourceChangedはruntime adapterが関連を保持する。
- writeUploadのbytes、relay stream transport、イベント射影、eventWatermarkは下記のとおりH2担当。
- availability投影は既存FileLocatorを必要とする。mediaがready blobを配信できても、locatorなしtrackのlocalAudio広告は別途整合が必要。

H1で不足していた共通pinning client、到達通知、歌詞export、committed upload読取り、MTP応答型、root更新、playlist revisionの接続口はH1bで追加・接続した。公開契約と生成物は変更していない。

## Availability

所有サービスがAvailabilityを実装する操作はその理由を透過する。実装しないサービスはavailableとする。従ってembed/tapなどの未接続依存は、広告上availableでも実行時に既存のcapability_unavailable/dependency_unavailableを返す場合がある。

| 理由 | 条件 |
|---|---|
| missingService | nil port、拡張interface未実装、Attach前のmedia resolve/inspect |
| missingRepository | facadeにRepositoryがない |
| streamBodyRequired | composition.UploadのwriteUpload。JSON requestに本文bytesがない |
| transportHandlerRequired | facade単体へのreadMedia/subscribeEvents照会。H2のtransport専用handlerで広告を上書きする |
| notImplemented | 未知のoperationへの照会。facadeではregistry内の全操作に返さない |
| unavailable | 既存facadeによる空理由の正規化 |

## writeUpload・stream・イベント：H2の作業

- writeUploadの生成Requestはoffset/byteSizeだけ。apicore.Request.InputもJSONのみなので、facade上は登録するがcompositionではstreamBodyRequired。H2は既存dispatcherのhandler map/CapabilityProviderへ専用handlerを追加し、apihttp.UploadSink.Writeのreaderをuploadservice.WithUploadBody(ctx, body)へ入れ、Uploads().WriteUploadへCaller/生成Requestをそのまま渡す。readerのCloseはtransport担当。成功statusはregistryから取得する。
- readRelayの通常facade routeは認証済みreceiverへのdescriptor。lease付きstreamはRelays()をapihttp.RelaySourceへ渡し、LeaseVerifierはoperationId=readRelayならRelays()、readMediaならruntime.Mediaへ振り分ける。HTTP/IPCのstream bodyの配線はH2で行う。
- readMedia・subscribeEventsの既存server handlerは維持する。これらはfacadeへ追加しない。
- イベント射影、ChangeLog sequenceのeventWatermark、PairingSecrets/JobDefinitions/ReplicaProvenance/Receipt等の私有記録除外、全transport fixtureはH2担当。既存Broker/runtimeへ二重配線していない。

## 検証状況

結果と日本語コミット案は[REPORT.md](REPORT.md)。H1bでは既存applicationテストの意図を保持して期待とfixtureを更新し、許可されたサービスの接続口を補った。server・公開契約・go.mod/go.sumは変更していない。最終検証のコマンド・出力・実機での確認事項は同レポートに記録する。

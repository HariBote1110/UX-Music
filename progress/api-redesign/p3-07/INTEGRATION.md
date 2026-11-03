# P3-07 ペアリング・資格情報・TLS identityの引継ぎ

P3-RF更新済み。今回の変更・Red/Green・受入結果は [P3-RFレポート](../p3-rf/REPORT.md) を参照。以下の初回TDD出力は過去の記録として保持する。


## 構築と接続

`pairingservice.New(Options{Repository, Clock, Random, Secrets, Revoker, HostDeviceID})` は `*pairingservice.Service` を返す。同じホストでは一つのインスタンスを全transportで共有する。RepositoryとSecretsは必須で、寿命は呼出側が管理する。Clockは省略時time.Now、Randomは省略時crypto/rand.Reader。注入するClock・SecretStore・HostDeviceIDは並行呼出しに対応させる。RandomへのアクセスはService内で直列化する。

HostDeviceIDには起動時に確定したホストのDeviceIdを返す関数を渡す。未指定時のdev_hostは補助既定値であり、製品ではLocalIdentityの実IDを注入する。本単位はLocalIdentityを変更しない。

既存のapplication.PairingServiceの4操作にそのまま適合する。P3-16で追加する6操作も、既存生成Request型を引数に取る同じ規約で公開した。

| メソッド | Request型 | 戻り値 |
|---|---|---|
| CreatePairingInvitation | CreatePairingInvitationRequest | PairingInvitation |
| StartPairingSession | StartPairingSessionRequest | PairingSession |
| ConfirmPairingSession | ConfirmPairingSessionRequest | DeviceCredential |
| RedeemPairingInvitation | RedeemPairingInvitationRequest | DeviceCredential |
| GetPairingInvitation | GetPairingInvitationRequest | PairingInvitation |
| GetPairingSession | GetPairingSessionRequest | PairingSession |
| ListPairingInvitations | ListPairingInvitationsRequest | PairingInvitationPage |
| CancelPairingInvitation | CancelPairingInvitationRequest | PairingInvitation |
| RotateCredential | RotateCredentialRequest | DeviceCredential |
| RevokeDevice | RevokeDeviceRequest | MutationReceipt |

すべて `Method(context.Context, application.Caller, Request) (Result, error)`。同期操作で、Job依存はない。秘密・コード・tokenをエラー詳細やログへ出力しない。サービスエラーはapicoreの既存コンストラクタから返す。

## HTTP・TLSの配線（P3-16）

Service自身がapihttp.CredentialVerifierに適合するので、RouterのVerifierへ渡す。Verifyは要求ごとにSnapshotを一つ読み、repository revisionが変わった場合だけ資格情報のハッシュ索引を再構築する。通常の検証は索引検索と定時間ハッシュ比較であり、資格情報一覧を毎要求走査しない。CredentialGenerationもPrincipalへ設定する。

HTTP入口ではRemoteAddrを解析したnetip.Addrを `pairingservice.WithSourceAddress(ctx, addr)` で設定する。クライアントの任意ヘッダをそのまま信頼しない。IPv4-mapped IPv6はUnmapで同一アドレスにまとめる。アドレス未設定・無効アドレスのlocal transportには制限をかけない。

start・confirm・redeemで、送信元ごとに直近1分の新規試行を10回まで受け付ける。さらにホスト全体で直近1分の新規試行を60回までに制限する。別送信元でも61回目はrate_limited。送信元の11回目もrate_limitedで、RetryAfterとDTOのretryAfterMillisecondsに最古の試行が窓を出るまでの時間を返す。不正形式・未知招待への試行も数える。保存済みReceiptの再送は試行回数を増やさず、revision競合の内部再試行も二重加算しない。

`TLSIdentity(ctx) (tls.Certificate, string, error)` の第2戻り値がSPKI pin。`TLSConfig(ctx)` はMinVersion TLS 1.3、NextProtos `h2` / `http/1.1` と証明書を設定した構成を返す。HTTPサーバーのTLS設定へ渡し、平文LAN公開を有効にしない。TLSConfigは取得時の証明書を持つので、稼働中の期限更新の適用は呼出側で再取得・再設定する。

P3-16は `DeviceRevoker{RevokeDevice(string)}` をAPIRuntime.RevokeDeviceへ接続する。呼出しは失効Commit成功後だけで、同一Serviceから同じ失効を再送しても再実行しない。これによりMediaLeaseとevent subscriptionを閉じる。Commit確定と外部callbackの間のプロセス停止は原子的ではないため、起動時は永続資格情報のrevokedAtを権威にする。

## 招待・保存・冪等性

作成・取得・一覧・取消しはlocal kindかつlocal scopeを必要とする。失効はlocal kindかつdevices.manageを必要とする。端末がscope名を偽装してもlocal操作は許可しない。rotationは本人のdevice kind・DeviceId・現在のCredentialGenerationを検査する。

QRは32byte乱数のunpadded base64urlで5分、コードは乱数byteの棄却法による偏りのない6桁数字で2分。有効期限ちょうどから無効。既定scopeはregistry.DefaultDeviceScopes（現在のFeatureScope全9件）から取り、localとdevices.manageを渡さない。明示した空scope配列は空のまま保持する。指定外scopeはinvalid_request。

PairingInvitesには公開PairingInvitationのsecret/codeを除いたJSON、PairingSecretsにはsha256のhex・残試行数5・期限を保存する。secret/codeはlocal作成応答だけに含む。公開start応答はsessionId・state・expiresAtのみ。未知・期限切れ・消費済み・取消済み・枯渇済み招待は同じnot_found。誤入力は残試行数を減らすCommitを行い、5回目で招待もexpiredにする。契約にはtoo_many_attemptsがないため枯渇後もnot_found。

成功時は招待redeemed・secretのconsumedAt・Device・CredentialRecordの4entity、その全ChangeLog、Receiptを一つのCommitで確定する。初回の招待作成時にTLS identityがなければ、それも招待と同じCommitに含む。各要求はSnapshotを一つ使用し、ExpectedRevision競合時は新しいSnapshotから最大8回試み、以後resource_busy。二重redeemはconsumedAtと状態を再検査する。

Caller.RequestIDは全変更要求で必須。Receiptキーはprincipal kind・DeviceId・credential generation・RequestIDに束縛し、operationと入力のハッシュも検査する。同じキー・入力なら保存結果を返しCommitしない。異なるoperationまたは入力ならprecondition_failed。誤入力の失敗Receiptも保存するため、ネットワーク再送で試行を二重消費しない。

招待作成応答のReceiptにはsecret/codeが必要なので、応答をAES-256-GCMで暗号化する。個別の復号鍵をSecretStoreのreceipt_参照へ保存し、repositoryには暗号文・参照・入力ハッシュだけを置く。再起動後も同じSecretStoreがあれば同じ作成応答を再送できる。資格情報tokenの平文は一切保存せず、CredentialRecord.secretRefはnone。

repositoryのReceipt期限はRound Aと同じ未指定。復号鍵・旧TLS鍵・Commit失敗後の孤立ファイルの自動GCは実装していない。Commit結果が不確かな場合に鍵を消して復旧不能にしないため、確実なrevision競合時のReceipt鍵以外は保持する。

## セッションとページ

コードセッションはメモリのみ。招待・candidate・nonceを束縛した192bit乱数IDを持ち、同一招待の同時candidateは一つに制限する。同一candidate・nonceでのstart再試行は同じセッションを返す。別candidateはresource_busy。getは招待の保存状態に従いawaitingCode / redeemed / cancelled / expiredを返す。

ホスト再起動でセッションを失う。古いstartのReceiptを再送すると旧セッションDTOは返るがconfirmはnot_foundになる。クライアントは新しいRequestIDでstartし直す。期限後15分を超えたメモリ上のセッションは次のstart成功時に掃除する。IP制限履歴も再起動で失う。複数Serviceインスタンスや複数ホストプロセスを並列に使う構成ではセッションとIP制限を共有しないため、単一インスタンスを接続する。

一覧の既定件数100、上限200。sortはinvitationId / -invitationId / expiresAt / -expiresAt。filterはstateの完全一致、またはInvitationIdの部分一致。HMAC付きcursorを条件・repository revision・principal（generationとscopeを含む）に束縛し、15分で失効する。limit変更は許可する。cursor改変・条件変更はinvalid_request、revision/principal変更・時間切れはcursor_expired。再起動時の署名鍵変更もcursorを無効にする。ページのeventWatermarkは既存サービスと同じ0で、外側envelopeの実watermarkはruntimeが採取する。

## 資格情報と移行

replacementTokenは端末が生成・保存する。unpadded base64urlのアルファベットのみを許可し、strict decode後32byte以上を必要とする。サーバーで実際の生成エントロピーを測定することはできない。別端末と同じtokenHashは拒否する。rotationは同じtokenの再利用も拒否する。

CredentialRecord.tokenHashは既存migrationと同じtoken文字列全体のSHA-256 lowercase hex。初回generation 1、有効期限365日、再ペアリングは既存generation+1。rotationはexpectedGeneration不一致で現在値付きrevision_conflict、成功直後に旧tokenが認証不能となる。端末は期限30日前から自動更新を始める。

VerifyはrevokedAtまたはneedsPairingをunauthenticated、期限ちょうど以降をcredential_expiredとする。失効後はcallbackの成否と無関係に次のVerifyから拒否する。

移行済みのCredentialRecord（needsPairing=true、generation 0、revokedAt付き）は旧tokenを受け付けない。同じDeviceIdで新しい招待を取得してconfirm/redeemすると、generation 1・新tokenHash・365日期限へ置き換わり、needsPairingとrevokedAtが解消する。Deviceも新しいcandidateとscopeへ更新する。LegacyDevicesの履歴行は変更しない。

## TLSと秘密領域（P3-11）

ECDSA P-256のPKCS#8 PEM秘密鍵はSecretStoreのtls_参照に保存する。repositoryのTlsIdentityRecordはPEM証明書・SPKI fingerprint・NotBefore/NotAfter・generation・privateKeyRefだけを持つ。pinは証明書全体ではなくDER SubjectPublicKeyInfoのSHA-256をunpadded base64urlにした値。

SANはux-music.localとDNS-safeにしたHostDeviceID。英小文字・数字・ハイフンを残し、それ以外をハイフンに変換する。63文字を超える名前にはハッシュ接尾辞を付ける。NotBeforeは1分前、NotAfterは生成時から暦年10年後。期限に達したときだけ新しい鍵へ更新しgenerationを増やす。秘密鍵欠落・証明書との不一致・pinや期限メタデータ不一致はinternal_errorで停止し、無断再生成しない。

NewFileSecretStore(dir)は `(*FileSecretStore, error)` を返す。専用dirを0700にし、参照名を `^[a-z0-9_-]{1,64}$` で検査する。Putは同じdirのtemp fileを0600で作成し、file sync・rename・directory syncで公開する。Getは通常ファイルを読み、Deleteは未存在を成功として扱う。ストア領域は信頼できるホスト所有ディレクトリに置き、他プロセスによる書換えから保護する。

P3-11にはこの秘密領域の場所・バックアップ・OS保護の接続を依頼する。repositoryと秘密領域は必ずセットで保全する。失われた鍵を再生成して既存端末のpinを維持することはできない。

## 他単位への依頼と契約差異

- P3-16: 6メソッドのport追加・dispatch、共有Service、RemoteAddrからのWithSourceAddress、Verifier、TLSConfig、Revokerを接続する。各変更collectionのイベント変換も実APIで確認する。PairingSecretsのChangeLogには非公開ハッシュがあるため、raw JSONを公開イベントへ流さない。
- P3-11: 秘密領域をホスト私有の永続データ領域へ配置し、権限・バックアップ・破損時の復旧を組み込む。
- P3-C：決定6の送信元別10回/分・ホスト全体60回/分をP3-RFで実装・検証済み。追加schema・collection・moduleは不要。
- P3-17/P3-08: PeerAuthorisationRecordの到達先・peer許可は本単位では捏造しない。DeviceCredentialとDeviceの信頼済みIDを基に別途設定する。

P3-00の古い所有欄にはlocalIdentityがあるが、今回のdecisionsとP3-CのTlsIdentity配置を優先した。APIRuntime.RevokeDeviceの現行位置はserver/apiruntime_playback.goであり、依頼文のserver/apiruntime.goとは異なる。既存portは4操作のままなので、この単位ではportファイルを編集していない。

## 検証と残作業

受入6項目の指定名と、冪等性・再ペアリング・実Commit内rollback・別Service間競合・並行IP制限・移行資格情報・ページ束縛・鍵不一致・ファイル原子更新を合わせて20テストを実行した。公開結果の全schemaと各保存entityをkin-openapiで検証し、hash・pin・期限はコードから算出する。TDDコマンドと実出力は[REPORT.md](REPORT.md)を参照。

統合担当には全体Goテスト、実Router経由の認証・失効後のストリーム終了、LANのTLS 1.3 / ALPNとApple pinned URLSessionでの動作確認を依頼する。この作業ではserver既知失敗テスト、Swift・Simulator・xcodebuild、LAN接続を実行していない。

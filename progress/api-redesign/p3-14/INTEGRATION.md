# P3-14 音声 relay の統合

## コンストラクターとポート

`relayservice.New(Options{Repository, Clock, Random, Sessions, Devices, HostAudio, EmbedAudio, Encoder, Headless, RingFrames, SubscriberBuffer, Grace})` は `*Service` を返す。

- Repository は必須。list と stop の応答 revision を Snapshot から取得する。relay 自体は永続化せず、Commit・session 書換え・Job 受付を行わない。
- Clock は `func() time.Time`、既定は `time.Now`。Random は `io.Reader`、既定は `crypto/rand.Reader`。起動時の暗号鍵にも使用する。
- SessionReader は `GetPlaybackSession(context.Context, application.Caller, api.GetPlaybackSessionRequest) (api.PlaybackSession, error)`。存在・open 状態を検査する。`*playback.Core` とシグネチャは一致する。ただし core の読取り scope と create の control scope が異なるため、P3-16 は control だけを許可した caller の照会も確認すること。
- DeviceChecker は `Paired(context.Context, string) (generation string, paired bool, err error)`。未登録・失効端末を除外し、現在の credential generation を返す。P3-17 の devices／credentials と sidecar 割当てを読む adapter を渡す。
- AudioTap は `Open(context.Context, sessionID string) (PCMSource, error)`。PCMSource は `io.ReadCloser` と `Format() PCMFormat` を実装する。形式は little-endian の interleaved float32、Format は sample rate と channel 数。Close は Read を解除し、tap を解放する。
- Encoder は `Open(context.Context, PCMSource) (apihttp.FrameReader, error)`。Next は完全な ADTS フレームを1個返す。Close は Next を解除し、内部 worker を回収する。
- `FFmpegEncoder{Path: func() (string, error)}` が製品用 adapter。256 kbps AAC-LC／ADTS、低遅延出力、注入した実行ファイルの解決を使用する。stdin は PCMSource、Close で tap／stdout を閉じ、子プロセスを取消して Wait する。
- RingFrames は既定512、SubscriberBuffer は64、Grace は10秒。ring は完全フレームだけを保持する。購読待ちキューは購読者ごとに上限があり、過去の ring を新規購読者へ再生しない。
- lease は300秒固定。Options.LeaseTTL は削除した。乱数初期化失敗は internal_error。

P3-16 が追加する4メソッドは以下。`api` は `ux-music-sidecar/api/generated/go`。

```go
CreateRelay(context.Context, application.Caller, api.CreateRelayRequest) (api.Relay, error)
ReadRelay(context.Context, application.Caller, api.ReadRelayRequest) (api.RelayStreamDescriptor, error)
ListRelays(context.Context, application.Caller, api.ListRelaysRequest) (api.RelayPage, error)
StopRelay(context.Context, application.Caller, api.StopRelayRequest) (api.MutationReceipt, error)
```

dispatch が playback.control／playback.read／media.read を検査する。relay は create の所有者を principal kind・device ID・credential generation に束縛する。stop と create による既存 relay の lease 再発行はその所有者だけ。主受信端末は media.read と現在の credential generation が一致する認証済み Device caller として ReadRelay を呼ぶと、descriptor.lease に新しい300秒 lease を取得する。旧 lease は自然失効する。list は所有者、または主受信端末の relay を返す。SessionReader の resource-level 検査は注入先が担当する。

## P3-16 の接続

HTTP の `RelaySource` と `LeaseVerifier` を実装する。Router の Relay に Service を渡す。既存 media の LeaseVerifier と共用する際は operation ID で readRelay を本サービスへ振り分ける。ReadRelay は認証済み主受信端末への descriptor と新 lease の発行、OpenRelay は lease による実際の購読を開始する。ReadRelay の再取得は lease query を付けず、端末の bearer credential を使う。HTTP は lease query があれば lease 認証を優先するため、ReadRelay は lease query の存在を拒否する。VerifyLease で得た principal だけを再取得へ流用しない。

- playback の終了イベントから `SessionClosed(sessionID)` を呼ぶ。stop と同様に全 stream と tap／encoder を終了し、lease を失効させる。
- 公式 embed の Begin／End、authority epoch の変更、tap の交換は `SourceChanged(sessionID)` に接続する。古い stream を終了し、次回読取りで新しい tap／encoder を開いて generation を増やす。Begin は新しい公式音声が利用可能になった時点で通知する。
- tap／encoder の失敗は failed 状態と型付きエラーに保持し、stream を終了する。読取りはそのエラーを返し続ける。復旧後の SourceChanged が失敗を解除する。未知の tap エラー／EOF は capability_unavailable、ADTS 不正は media_format_unavailable。
- 端末失効を `RevokeSubject(deviceID)`、資格更新による旧世代失効を `RevokeGeneration(deviceID, generation)` に接続する。lease の Done が閉じ、実行中の Next も終了する。
- 終了時は `Service.Close()` を呼び、その完了後に repository を閉じる。Close は全 pump の WaitGroup と ffmpeg の Wait 完了を待つ。
- adapter は同期的に本サービスへ再入しない。依存呼出しと source の切替は registry mutex 内で直列化する。Close／取消しで必ずブロッキング読取りを解除できる adapter が必要。

## フレーム・grace・lease

1 session に生存 relay は1個。create で source を開き、starting から最初の完全 ADTS フレームで active へ移る。Headless の hostAudio、未接続 tap／encoder、再生されていない公式 embed は capability_unavailable。

購読は次の完全フレームから始まり、過去の ring を再送しない。各フレームは検証・コピーして共有し、Next の返却時にもコピーする。他の読取り側による内容変更は伝播しない。registry mutex を解放してから購読キューへ非ブロッキング送信する。満杯の購読者だけを終了し、残りの購読者を止めない。遅延イベントは追加していない。

最後の購読者が去ると Grace 後に source を閉じ、state は active のまま保持する。次の読取りは新しい generation で source を開く。購読が一度もなくても create から Grace 後に解放する。偽時計の試験では時刻変更後に `Sweep()` を呼ぶ。実運用は timer が同じ期限処理を呼ぶ。

lease の期限切れ・失効も購読の離脱として扱う。Sweep または失効 hook は対象購読者を能動的に取り除き、最後の購読者なら Grace を開始する。受信端末が Next や Close をもう一度呼ぶことには依存しない。他の有効な lease の購読者は維持する。

lease は主受信端末の ID と credential generation に束縛する。assetId は relay ID、renditionId は live、etag は発行時の `"<generation>"`、URL は `/v1/relays/{id}/stream?lease=<secret>`。TTL は300秒。秘密の照合表は SHA-256 のみを保持する。冪等再送と一覧に必要な可逆コピーはプロセス専用 AES-GCM 鍵で暗号化する。公開 DTO に含まれる URL をログへ出さない。

認証済み caller は subject と generation の両方が一致する必要がある。HTTP の認証前の匿名 caller は secret により Device principal を取得する。停止・失効は unauthenticated、期限切れは credential_expired、別 subject／generation／resource は permission_denied。旧 generation の stream は source 変更で終了するが、未失効 lease は再接続に使用でき、descriptor が現行 generation を返す。

HTTP の Range 拒否は既存 apihttp が行う。OpenRelay も内部入力に range／headers.range が渡された場合は RangeNotSupported を返す。生成済み ReadRelayRequest 自体には header 欄がないため、plain ReadRelay に Range を追加していない。

## 冪等性・一覧・契約の確認事項

Caller.RequestID が空の create／stop は invalid_request。同一 principal・キー・operation・入力は保存済み DTO を返し、異なる入力／operation は precondition_failed。Receipt はプロセス内限定で再起動をまたがない。同じ session／source／受信端末に別 RequestID で create すると lease を再発行し、旧 lease は自身の期限まで残る。停止済み relay から新規作成する場合は新しい ID を発行する。

list は ID 昇順、limit 既定100・1〜200。非空 filter／sort は構文が未定義のため invalid_request。cursor は乱数によるプロセス内参照で、15分、principal／scopes／query（limit を含む）／repository revision／registry 内容・generation に束縛する。変化・改ざんは cursor_expired。明示 snapshotRevision の不一致は precondition_failed。

revision と eventWatermark は同じ repository Snapshot から取得する。Snapshot にイベント基盤の watermark API がないため、eventWatermark は同 Snapshot の最後の ChangeLog.Sequence、空なら0を採用した。runtime の Broker は独立にイベントを採番するため、同一性を保証できない。P3-16 は envelope の権威 watermark との対応を確認し、必要なら合成層で補正すること。独自 collection は設けていない。

P3-C への確認依頼:

- P3-C3 の descriptor.lease を採用した。独立 renew 操作は追加せず、認証済み主受信端末の ReadRelay ごとに新 lease を発行する。lease secret だけの caller、別端末、scope 不足、旧 credential generation は拒否する。
- Options.LeaseTTL を削除し、発行期限・timer・ttlSeconds を同じ300秒定数へ統一した。
- repository Snapshot と Broker の eventWatermark を対応付ける情報。ChangeLog.Sequence をイベント再生の cursor と同一視しないこと。
- relay.receiverLagged は追加不要。phase3-plan の遅延通知不足という記述より、OVERRIDES の追加しない決定を優先した。

## Phase 4／5 と残るリスク

P3-11 は host output と公式プレイヤーの実 PCM tap、録音権限、対象 PID と session／epoch の関連付けを実装する。公式プレイヤーがこの PC で実際に出した音声だけを流し、metadata から再生 URL を作らない。次曲の判断は playback core に残す。部屋間の厳密同期は保証しない。

実音の AAC デコード、ffmpeg の配布パス・停止、OS capture の解除、GUI/headless、TV／iPhone の再接続、TLS と lease 認証、native bridge/Wails の facade は P3-16 と実機で確認する。今回の必須試験には実 ffmpeg・音声装置・ネットワークを使っていない。Swift／Xcode／Simulator は実行していない。

registry、停止済み relay、Receipt、期限切れ lease の保持数はプロセス寿命に比例する。cursor は期限処理で削除する。長期運用の上限／掃除は、冪等再送と credential_expired の保持期間を決めてから追加する必要がある。

今回の検証コマンド、実出力とコミット案は [RF2D-REPORT.md](RF2D-REPORT.md)、初回実装の履歴は [VALIDATION.md](VALIDATION.md) に記録した。コミットは作成していない。共通 INDEX、ポート、schema、module、他 unit のコードは変更していない。

読取り資料との相違として、現 HEAD の `internal/application/ports.go` に relay の4操作はまだない。既存 port の呼出規約に合わせた plain method として実装した。P3-16 が interface／facade を追加する。Job 操作はこの unit に存在しないため、Jobs 依存は追加していない。

# P1-07 イベント基盤の引継ぎ

## 組み込み

`NewBroker(Options{})` で broker を作成し、終了時に `Close()` する。`Subscribe(ctx, SubscribeRequest)` は `Subscription` を返す。transport は `Next(ctx)` で `Frame` を読み、`Envelope` を契約の JSON に変換する。`Frame.Error` は終端通知であり、EventEnvelope ではない。終端通知の次は EOF。`Done()` は overflow・明示終了・context 取消で閉じる。通知が届かない切断でも snapshot を取り直す。`Next` は subscription ごとに一つの consumer から呼ぶ。

`Envelope` は生成済み EventEnvelope を埋め込む。producer が指定する `ResourceID` は progress の合流キーに使う内部情報であり、wire には含めない。`jobs` には元操作の `RequiredScope` と `OwnerDeviceID` も必須。固定 topic はコード内の scope 表、jobs は個々の元操作 scope と owner で検査する。local は全 topic を購読できる。engine topic は `EngineInstanceID` が必須であり、端末 principal には targetDeviceId も一致する directive だけを届ける。

全イベントは公開前に kin-openapi で EventEnvelope スキーマに適合することを検証する。加えて envelope/payload の kind 一致、topic/lane の組合せ、十進文字列の uint64 上限を検査する。eventId と sequence は broker が付与する。イベント入力、配信 DTO、snapshot 用 directive はコピーして返す。

`Publish` は commit 完了後の producer 用。commit 前に登録する場合は、起動時に一度 `AttachRepository(repo)` を呼び、`Enqueue(ctx, revision, envelope)` で依存 revision を渡す。Subscribe callback と初期 snapshot の間で commit を取り逃がさない登録順にしている。callback はメモリ内配送だけを行い、Commit/Close に再入しない。snapshot は必ず Close する。指定 revision 以下が耐久化した時点で解放するため、commit 後に Enqueue しても配送する。

`Enqueue` の上限超過は `resource_busy`。producer は必ず戻り値を扱う。commit 解放時に重複 directiveId 等で配送できなかった場合は、イベントを保持し、subscription を resync で閉じ、`Broker.Err()` にエラーを残す。この場合は producer を修正して snapshot から回復する。単なる進捗欠落として握り潰さない。未確定 revision を Enqueue した後に commit 自体が失敗した場合、同じ revision が別の commit に使われ得るため、producer は **commit 成功後の Enqueue** を原則とする。commit 前に予約する producer は、その revision が必ず対応する変更として確定することを保証する必要がある。

`PendingDirectives(sessionId)` は snapshot 組立て用の内部 API。公開時は receiver.report＋対象 device/engine の projection に限定する。通常の playback.read へ本文を公開しない。ページ分割・最大200件・pendingDirectivesPageRef の生成は session facade 側が行う。本 API は全件を返す。

`Ack(ctx, principal, directiveId)` は端末 identity と receiver.report を検査して `AckStore` を呼び、保存成功後だけメモリから削除する。AckStore 未設定なら `dependency_unavailable`。保存失敗なら directive を残す。AckStore 呼出し時に broker/outbox のロックは保持しない。保存側は重複 ack を冪等に扱うこと。report handler は engine instance、authority epoch、directive sequence、outcome を先に検査する。ack 済みの ID に対する再度の Broker.Ack は not_found になるため、ack 応答喪失の回復は P1-10 の永続 watermark と report の冪等処理で行う。

権限縮小・credential 失効時は `Revoke(deviceID)` を呼ぶ。既存 subscription の principal はコピーされるため、principal の map を書き換えても既存接続の権限は変わらない。新しい購読は新しい principal で作る。

## 補足した設計判断

- invalidation / progress / directive の容量は各256。progress は topic＋kind＋resource ごとに最新だけを保持し、異なる resource で満杯になれば最古を捨てる。
- 非 progress の overflow はキューを破棄し、終端 resync_required を一回返して終了する。subscriber の読み取りを Publish が待つことはない。
- 読取りは各レーンの最小 sequence から行う。古い未 ack directive の再配送では cursor watermark を巻き戻さない。
- 再接続用のメモリ履歴は既定4096件・24時間。履歴の範囲外は cursor_expired として snapshot へ誘導する。producer の occurredAt と保持期限の時計を分けた。
- cursor は principal kind、device ID、credential generation、scope 集合、topic 集合、lane 集合、engine ID に結合する。集合の並びと重複は無視する。プロセス共通のランダム HMAC key と、broker ごとのランダム epoch を使う。
- commit 待ちキューは4096件。directive outbox は ack まで保持し、再接続時に未 ack 分を再配送する。directiveId は broker 内で一意とし、pending の同一 ID を再 Publish すると precondition_failed。
- outbox 自体は保存しない。collection・module の追加はない。ホスト再起動時の session interrupted 化は session 側の責務。

## ホストでの確認と依存先

- P1-08/P1-09: Next/EOF/Done と transport 切断を結び、終端 frame 未到達でも再取得すること。生成 EventSubscription には lanes フィールドがないため、現契約の transport では全レーン購読にする。公開 lane filter が必要なら P1-01 に lanes 追加を依頼する。
- P1-10: commit 後の Publish/Enqueue、Job owner/scope の供給、device/engine projection、201件以上の directive のページ化、engine/epoch の検査、AckStore の永続 watermark と冪等性、権限変更時の Revoke、再起動後の interrupted を統合検証する。
- host: 三 transport の snapshot → cursor 再購読、通知喪失、slow client、実際の切断・再接続・ホスト再起動を確認する。
- 残る制約: 履歴と未 ack directive はメモリのみ。大量の未 ack directive の期限切れ・session 終了時の解放は lifecycle 所有者が broker の運用範囲と合わせて設計する。スキーマ検証と配送は broker 内で直列化されるため、大規模運用での throughput は別途計測する。
- 変更が必須となる契約・module はない。`resourceId` は現 EventEnvelope に存在しないため、合流用 metadata として内部でのみ扱っている。

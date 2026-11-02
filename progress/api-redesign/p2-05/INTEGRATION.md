# P2-05 Phase 2 統合・受入

## 配線と単一権威

`APIRuntime.wirePlayback` で shared repository・playback.Core・jobs.Service・Clock を `offline.New` へ渡し、`Deps.Offline` に接続した。`CredentialExpiry` は target の CredentialRecord.expiresAt を読む。plan の有効期限が credential の24時間後で打ち切られることを公開 Job 経由で検証した。

MaxOfflineBytes はサービスの10 GiB（10737418240）と同じ値を、server から既存の `Deps.Limits` option で広告する。`internal/application` の既定値は変更していない。他の Limits の指定は保持する。

既存 AssetResolver の引数には session がない。任意の `SnapshotAssetResolver` を追加し、plan 構築に使用する同じ `playback.OfflineSnapshot` の target・processing・analysed policy を渡す。従来の port はそのまま利用できる。runtime adapter は `runtimeMediaResolver.Resolve` を再利用し、操作要求元の権限ではなく **target の credential scopes / generation** で resolve する。Ready の assetId・renditionId・byteSize・sha256・processing・required・gainDb を manifest に渡し、Ready 以外は available=false とする。

metadata resolve の lease は media.Service の5分 TTL で失効させる。既存 subject の全 lease を revoke すると実再生・download も止まるため、plan 作成時には subject 単位の revoke を行わない。runtime 終了時は既存の close で回収する。offline download は端末が fresh resolve する。media の subject 当たり64 lease 上限は共有されるため、大きな plan の metadata resolve が古い再生 lease を追い出す可能性は残る。P2-02 所有者には個別 lease の破棄 port、または metadata 専用 issuer の検討を引き継ぐ。実機では64件超の plan 作成中の再生継続も確認する。

`playback.NormalisationGainDb(processing, measured, ok)` が gain の唯一の計算関数である。normalisation 有効・有限な保存 measurement があるとき、targetLufs−measured を−24〜12 dBへ clamp する。呼出側が analysed policy を確認する。prepare と setProcessing、server の offline asset adapter が同じ関数を使い、offline service は受け取った値を manifest に保持する。host executor は setProcessing.gainDb のみを使い、省略時は0 dBを適用する。executor 内の loudness 読取り・再計算は削除した。Player の再生開始時 gain に対する差分で適用する既存方式は保持した。

finalState.phase が report 推定より優先する。省略時の既存推定は維持する。session enum に ended / failed がないため、この2値は stopped に対応させる。先頭 previous は repeat off では同じ entry を play、all / one では末尾を play とする。gain nil の既存 hash fixture は変更せず、gain=6 の5件 fixture をコードで計算して追加した。詳細は [P2-03](../p2-03/INTEGRATION.md)。

## 受入シナリオ

全シナリオを LAN・IPC・native bridge・wails で実行する。registry の公開範囲を使い、local 操作が LAN に公開されない既存検査も維持する。成功・エラーを schema 検証し、native completion の ApiError と成功 envelope、読んだ全 event frame も検証する。byte response は binary schema と SHA-256・byteSize を検証する。

fake iPhone は DevicePrincipal / paired credential を用い、attach・ack・単調 deviceSequence の report・ended observation を LAN から送る。指示の購読・再接続は各シナリオの transport が提供する API（SSE / bridge subscription / Wails Subscribe）を通す。IPC・bridge・wails の認証 principal は仕様上 OS-local 固定なので、その購読はローカルユーザーを代理する。これを device principal に偽装する製品用 bypass は追加していない。LAN 側で別 device・scope の隔離を別途検証する。

fake は prepare / play / seek 等をメモリ内で実行し、時計を明示的に進める。次曲を選ばず、ended を core に報告して次の directive を待つ。待機は waitLimit の deadline、channel または条件 poll を使い、テストに sleep を追加していない。runtime・subscription・IPC server は cleanup で閉じる。

| テスト | 証明すること |
|---|---|
| TestPhase2EndToEnd | listTracks → session → queue → target claim → play directive → ack → position report → resolve → bytes → ended → core の次曲選択。playback / queue / statistics event と履歴も照合 |
| TestDirectiveRecovery | 同じ idempotencyKey の二重 next は状態・revision を変えず、別 key は次へ進む。旧 instance / epoch の report は batch 内で rejected、新 report は applied。初回配送を読んだ後に購読を閉じ、未 ack の全指示が再配送される |
| TestSessionTargetLifecycle | fake HostPlayer の host → fake iPhone → host → iPhone。旧 host report を fencing し、detach 後は interrupted・target 維持・他出力の再生なし・履歴不変 |
| TestHostRestartRecovery | playing のまま pending を残して close / 同じ DataDir で reopen。interrupted、authorityEpoch+1、bootEpoch 更新、pending 空、旧 report 拒否、履歴不変、自動再生なし |
| TestLargeQueueSelection | 5000件の一括置換、5001件の契約どおり invalid_request と無変更、全ページ読取り、entry index 4999 の再生。online の正式操作名は jump |
| TestOutputReadModelIsolation | playback.read なしは session/list/outputs と購読を拒否。有効 scope の別 device は core が許可する session metadata を読めるが、別 target の pending directive / engine event は見えない |
| TestOfflineToOnline | 公開 Job を待ち、manifest / transition を複数ページ取得して hash を再計算。全 asset ack・activate・Step で実行・欠番を残す順不同 batch・isFinal・補完で完了。online directive を適用し、全 batch 再送でも各 observation は一度、統計と履歴が一致 |

TV は OfflineTargetKind の enum にないため、直接指定は invalid_request になる。iPhone targetKind と TV engineProfile を使う有効な request は Job が `capability_unavailable/offline_target_unsupported` で失敗する。両方を検証する。

listTracks の製品用 runtime adapter はまだないため、テストでは repository の fixture 曲を公開する Library port のみ注入する。playback・media・offline・Job・repository・dispatcher・transport は実実装を使う。native transport の byte transfer は LAN / IPC の byte serving と別であるため、native resolve の schema を検証した後、paired device の fresh resolve で LAN の bytes を照合する。

## 統合で補完した判断と残るリスク

- 起動時 LocalIdentity commit は維持した。contracttest は構築後の revision と changelog の sequence を別々に baseline とし、fault injection は構築後に arm する。settings の1 commit・atomic entity/log/receipt・historical replay の assertion は維持する。
- target 往復で旧 epoch の report / directive がホスト実行器を永久 fencing する不具合を検出した。live attachment は停止して idle に戻し、置換・detach 済み instance は永久 fencing する。古い epoch の指示で既に動いている新 epoch を停止しない。
- **P2-01 への依頼**: core が保存する executionMode の literal `offline` は公開 PlaybackSession schema の `offlineExecuting` と不一致。許可された core の変更が gain に限られるため、server の runtimePlaybackView が公開 session 応答を変換する。公開 schema 検証を無効化していないが、保存値自体の enum 統一は未解消である。新たな API 変更を依頼する前に、core 所有者が既存契約値へ統一すること。
- PlaybackSession の metadata は現 core では playback.read を持つ全 device が読める。target 固有の隔離対象は pending directives と engine lane。session metadata 自体を所有者限定へ変える判断は行っていない。
- Job / host executor と競合する expectedRevision は、テスト client が revision_mismatch の場合だけ最新 snapshot から再試行する。他の失敗は即座に assertion failure とする。
- receipt の恒久保持・大量 session の走査・native byte transfer のキャンセル保証は既存の継続課題。テストの runtime reopen は OS kill / fsync の実プロセス障害の代替ではない。

## Phase 3 / 4 / 5 とホストでの確認

- Phase 3: YouTube 公式再生、pairing / credential rotation / revoke と実 device の接続。P1-01 の継続検討事項は plan lifecycle の公開と activation 前 journal の sequence 調停。今回 API・生成物・module は変更していない。
- Phase 4: Swift / TS executor の directive / computed gain / canonical manifest JSON / Step 遷移 / journal fsync / final freeze / snapshot 適用を Go fixture と照合する。実機の offline 期限、Range download、再接続を確認する。
- Phase 5: renderer / playqueue の次曲判断と Player 操作を移行し、SetOnFinished を executor が単独所有した後に HostPlayer を有効にする。製品 startup の HostPlayer=nil は保持した。
- ホストでは GUI / headless の実起動・終了、実音声の play / pause / seek / 曲末、遅い LAN での revoke、実プロセス終了からの復旧、旧 renderer と callback 所有権を検証する。Xcode・Swift build・Simulator は実行していない。

検証コマンド、出力、各 TDD phase の変更ファイルと日本語コミット案は [TDD.md](TDD.md)。git commit は実行せず、progress/INDEX.md は所有範囲外のため編集していない。

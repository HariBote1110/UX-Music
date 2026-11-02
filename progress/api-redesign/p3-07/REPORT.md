# P3-07 実装・TDD報告

## 変更範囲

変更はinternal/pairingservice配下のGoファイル9個と、このp3-07配下の文書2個のみ。go.mod/go.sum・api・internal/storage・internal/application・serverは編集していない。コミットとsub-agent起動は実行していない。

## Red

変更ファイル: internal/pairingservice/service_test.go。実装前にポート適合、期限、試行/IP制限、start秘密非公開、redeem原子性、資格情報lifecycle、TLS identity、再送・再ペアリングを定義した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/pairingservice -count=1 -race
```

実出力（終了コード1）:

```text
# ux-music-sidecar/internal/pairingservice [ux-music-sidecar/internal/pairingservice.test]
internal/pairingservice/service_test.go:34:38: undefined: Service
internal/pairingservice/service_test.go:35:38: undefined: Service
internal/pairingservice/service_test.go:45:26: undefined: Service
internal/pairingservice/service_test.go:51:6: undefined: New
internal/pairingservice/service_test.go:51:10: undefined: Options
internal/pairingservice/service_test.go:79:11: undefined: WithSourceAddress
internal/pairingservice/service_test.go:80:30: undefined: WithSourceAddress
internal/pairingservice/service_test.go:98:10: undefined: New
internal/pairingservice/service_test.go:98:14: undefined: Options
internal/pairingservice/service_test.go:100:39: undefined: NewFileSecretStore
internal/pairingservice/service_test.go:100:39: too many errors
FAIL ux-music-sidecar/internal/pairingservice [build failed]
FAIL
```

コミット案: `test: ペアリングと認証情報・TLS identityの受入テストを追加`

## Green

追加ファイル: service.go、transactions.go、invitations.go、credentials.go、reads.go、tls.go、secrets.go。テストと実装にgofmtを適用した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/pairingservice -count=1 -race
```

実出力（終了コード0）:

```text
ok  ux-music-sidecar/internal/pairingservice  4.210s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/pairingservice
```

実出力なし、終了コード0。

コミット案: `feat: ペアリング・資格情報更新とホストTLS identityを実装`

## 追加RedとGreen

変更ファイル: edge_test.goを追加し、service_test.goに観測用Snapshotを追加。実トランザクションのAfterReceipts障害、別Service同時redeem、競合再試行上限、誤入力Receipt、移行資格情報、scope制約、cursor、セッション再起動、秘密鍵不一致、並行ファイル書込み、暗号化Receiptの再読込、context取消し、認証索引を検証した。

同じraceコマンドの実出力（終了コード1）:

```text
--- FAIL: TestPublicReplayDoesNotSpendRateLimit (1.93s)
    edge_test.go:40: retry 9: rate_limited: rate limited
--- FAIL: TestMalformedAttemptsAreRateLimited (0.07s)
    edge_test.go:59: got invalid_request: invalid request want rate_limited
FAIL
FAIL ux-music-sidecar/internal/pairingservice 4.439s
FAIL
```

修正ファイル: transactions.go、invitations.go、credentials.go、service.go。Receiptを先に確認し、新しい公開要求だけをIP制限に数えるよう修正。不正形式の検査をIP制限後へ移した。tokenの改行も拒否し、認証索引をハッシュmapにした。

修正後の実出力（終了コード0）:

```text
ok  ux-music-sidecar/internal/pairingservice  6.169s
```

索引観測テスト追加後:

```text
ok  ux-music-sidecar/internal/pairingservice  5.885s
```

コミット案: `fix: ペアリング再送と不正入力の試行制限を整合させる`

## Refactor

変更ファイル: service.go、tls.go、transactions.go。乱数Readerのロック処理とAES-GCM構築の重複をまとめ、証明書設定を読みやすく整理した。INTEGRATION.mdと本書に設計判断・配線・残作業を記録した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/pairingservice -count=1 -race
```

実出力（終了コード0）:

```text
ok  ux-music-sidecar/internal/pairingservice  5.687s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/pairingservice
gofmt -l internal/pairingservice
```

両方とも実出力なし、終了コード0。

コミット案: `refactor: 乱数とReceipt暗号化の共通処理を整理`

## 明示決定以外の選択・残リスク

- 秘密を含むlocal作成応答を再送するため、ReceiptをAES-256-GCM暗号化し、個別復号鍵をSecretStoreへ分離した。平文のコード・secret・tokenはrepositoryへ保存しない。
- 同一RequestIDの別operation使用もprecondition_failedにした。公開試行の保存済みReceipt再送はIP制限を消費しない。不正形式の新規試行は消費する。
- 別DeviceIdのtokenHash重複と、rotationでの旧token再利用はinvalid_request。実際の乱数エントロピーはサーバーから検証できず、形式・decode後のbyte長を検証する。
- 冪等Receipt・復号鍵は既存Round Aと同じ無期限保持。孤立秘密ファイル・旧TLS鍵のGCは今後の運用課題。保存結果が不確かなCommitエラーでは鍵を消さない。
- セッション・IP履歴・cursor鍵はメモリで、再起動時に失う。同一ホストの全transportへServiceを一つだけ注入する。複数プロセスでの共有セッションは対象外。
- revoker callbackと永続Commitの間のプロセス停止は外部副作用の境界として残る。callbackはCommit後にだけ実行し、通常の再送・二重失効では一回だけ実行する。
- cursorは条件・revision・principalに束縛、15分、既定100/最大200。filter/sortの自由文字列に文法がないため、INTEGRATION記載の規則を採用した。
- NotBeforeを1分前、NotAfterを生成時から暦年10年後とした。SANのDeviceIdをDNS-safeに変換する。TLSConfigの稼働中更新は統合側が適用する。

## 統合側への依頼・未検証

- P3-16: 追加6portとdispatch、WithSourceAddress、Verifier、TLSConfig、APIRuntime.RevokeDevice、collection別イベント変換を接続する。実HTTPで期限切れエラーの通過、token rotation直後の旧token拒否、失効後のMediaLease/SSE終了を確認する。
- P3-11: SecretStoreの専用永続領域、バックアップ、OS保護、鍵破損時の復旧を接続する。
- P3-C: 契約説明のhost全体60回/分と、今回の送信元別10回/分のみという決定を整合させる。schema・collection追加は不要。
- 統合担当: 全体Goテストと各言語生成型のビルドを実施する。serverの既知失敗テストは実行していない。Swift・xcodebuild・Simulator・実LAN/Apple接続も本作業では実行していない。既存TLS spikeは参考資料として読み、今回の製品配線を検証済みとはしていない。

詳細は[INTEGRATION.md](INTEGRATION.md)を参照。

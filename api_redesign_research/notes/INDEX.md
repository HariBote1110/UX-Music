# api_redesign_research ノート索引（新しい順）

Phase 0（契約の穴埋め＋spike）の記録。確定方針は progress/api-redesign/README.md。

- [phase0-verdict.md](phase0-verdict.md) — Phase 0 判定: 単一 OpenAPI 3.0.3 で 3 言語・4 OS 生成可、patch は Set/Clear action 方式、明示検証層が必須、LAN TLS（SPKI pin・download-first）と C ABI（seqlock・shutdown barrier）を採用

- [LAN TLS サーバー spike](tls-server-spike.md) — 自己署名SPKI固定、Range・lease、ADTS relay、Go検証証拠とApple側チェックリスト。

- [codegen-go-ts.md](codegen-go-ts.md): 単一 OpenAPI 3.0.3 の Go／TS 生成、三状態 patch、41 fixture、3.1 probe、Swift への検証引継ぎ。
- [cabi-spike.md](cabi-spike.md): 単一invokeの取消・固定worker・shutdown障壁、C ABI layout goldenと時計2方式の実測、Swift側の所有権要件。
- [codegen-swift.md](codegen-swift.md): 同一 OpenAPI 3.0.3 の Swift 生成（swift-openapi-generator 1.14.1）、三状態 patch と typeOverrides、41 fixture 往復、4 プラットフォームのコンパイル行列。
- [tls-client-spike.md](tls-client-spike.md): Apple クライアント（iOS/tvOS/watchOS）の SPKI pin 付き URLSession、Range 再開、relay ADTS ストリーム、AVPlayer 直渡しの実測。

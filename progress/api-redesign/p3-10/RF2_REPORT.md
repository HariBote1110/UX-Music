# P3-RF2c CD採用報告

すべてリポジトリルートで `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を指定した。コミットはユーザー指定に従って実行せず、以下に日本語案を記載する。他workerの所有範囲・api・server・go.mod / go.sumは編集していない。共有INDEXとversionファイルも所有範囲外のため編集していない。

## テスト（Red）

変更ファイル: `internal/discservice/service_test.go`。TestDiscReleasesInlineで候補順・重複排除・25件上限・provider・artist・schemaを検証し、TestDiscMetadataRevisionAndTitlesで実選択revision・タイトル・冪等リプレイ・既存候補読取りを検証した。実装前の出力:

`go test ./internal/discservice -run '^TestDisc(ReleasesInline|MetadataRevisionAndTitles)$' -count=1`（終了1）:

```text
--- FAIL: TestDiscReleasesInline (0.42s)
    service_test.go:517: releases count=0 want=25
--- FAIL: TestDiscMetadataRevisionAndTitles (0.26s)
    service_test.go:580: selection revision=<nil> want=1
FAIL
FAIL	ux-music-sidecar/internal/discservice	1.070s
FAIL
```

コミット案: `test: CD候補の要約と選択revisionと曲名を検証`

## 実装（Green）

変更ファイル: `internal/discservice/operations.go`、`service.go`。既存整列と重複排除後の先頭25件をDiscReleaseへ射影する。Candidateに元資料のartist / yearと検索元providerを保持し、タイトルをDiscTrackへ設定する。選択revisionをReceipt応答とselectedの両方に同じ値で保存する。

`go test ./internal/discservice -run '^TestDisc(ReleasesInline|MetadataRevisionAndTitles)$' -count=1`（終了0）:

```text
ok  	ux-music-sidecar/internal/discservice	1.155s
```

コミット案: `feat: CD検索候補と選択revisionと曲名を公開DTOへ反映`

## プロバイダーの補強（Red → Green）

テスト先行: `internal/discservice/edge_test.go`。既存HTTP fakeに発売年・artistを追加し、原資料の欄を保持するassertionを追加した。既存assertionは弱めていない。

`go test ./internal/discservice -run '^TestHTTPProviders$' -count=1`（終了1）:

```text
--- FAIL: TestHTTPProviders (2.67s)
    --- FAIL: TestHTTPProviders/musicbrainz (2.40s)
        edge_test.go:226: provider release fields missing
    --- FAIL: TestHTTPProviders/vocadb (0.27s)
        edge_test.go:226: provider release fields missing
FAIL
FAIL	ux-music-sidecar/internal/discservice	3.054s
FAIL
```

コミット案: `test: CDプロバイダーの発売年とartist保持を検証`

実装: `internal/discservice/providers.go`。MusicBrainzのdateとVocaDBのreleaseDate.yearを取得し、fromReleaseを通して年を保持した。

同じコマンド（終了0）:

```text
ok  	ux-music-sidecar/internal/discservice	3.238s
```

コミット案: `feat: CDプロバイダーの発売年を候補へ保持`

## 整理・検証補強（Refactor）

変更ファイル: `operations.go`、`service.go`、`service_test.go`。要約生成をreleaseSummaryへ抽出し、CD-Textのartist / yearと不明年の省略を検証した。fromReleaseでは不明・契約範囲外の年を省略する。限定試験のコマンドと出力は [MTP報告](../p3-09/RF2_REPORT.md) に記載（終了0）。途中のMTP試験補強でCredentialGenerationを数値と誤認したコンパイル失敗を修正し、最終出力を保存した。

コミット案: `refactor: CD候補の公開要約生成を整理`

## 文書

変更: `INTEGRATION.md`、本書、rf2の試験出力。releasesPageRef・revision/titleと基盤ChangeLogの解決済み依頼を現実装へ置換した。初回構築時のTDD記録は履歴として保持した。

コミット案: `docs: CDのP3-C3採用結果と契約差異を更新`

## 決定にない選択・契約差異・残る確認

- 現HEADのOpenAPI・生成Request・discserviceにはgetDiscMetadata操作が存在しない。P3-C3にも新操作はない。契約凍結に従い追加せず、既存のMetadataCandidatesを最も近い読取り経路として、選択済みreleaseは現在のselected metadata（revision / title付き）を返す。公開getDiscMetadataの追加・接続方法は次の追補で確定する必要がある。
- providerはMetadataSource.Nameから保持する。artistは元releaseを優先し、注入Candidateで省略時は先頭曲のalbumArtistText、次にartistTextを使う。原資料にないartistは空文字、年は省略する。候補本体は従来どおりメモリ内に全件保持し、公開要約だけ25件に制限する。
- 選択revisionはサービス内の実revisionで、同一要求の再送は以前の応答を返す。別要求での再選択はrevisionを進める。候補・選択のメモリ保持と15分期限は従来どおり。
- 候補タイトル、MusicBrainz / VocaDBの実応答、実TOC / CD-Text、選択後のrip入力、ホストUI / facade / event接続を統合側で確認する。物理排出とReceiptの非原子性、子import受付後の照合など既存の制約は維持する。
- Swift / Xcode / Simulator・実機は未実行。既知のserverテストは実行・変更していない。ネットワーク通信はfake transportだけで検証した。

## 最終受入結果

以下は最終のRefactor後に実行し、すべて終了0。コンパイラーの一時オブジェクトパスは保存出力・転載で省略した。

`GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/mtpservice ./internal/discservice -count=1 -race`:

```text
# ux-music-sidecar/internal/mtpservice.test
ld: warning: '[一時パス省略]' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
# ux-music-sidecar/internal/discservice.test
ld: warning: '[一時パス省略]' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
ok  	ux-music-sidecar/internal/mtpservice	64.967s
ok  	ux-music-sidecar/internal/discservice	40.516s
```

`GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/mtpservice ./internal/discservice`:

```text
（出力なし）
```

`GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./...`:

```text
# ux-music-sidecar/cmd/spike-processtap
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/synctest
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/uxcore
ld: warning: ignoring duplicate libraries: '-lobjc'
```

リンカー警告はあるが終了0で、race検出はない。Goの既存server単体テストは実行していない。

`git diff --stat go.mod go.sum`、担当範囲の `git diff --check`、`gofmt -l internal/mtpservice internal/discservice` はいずれも終了0・出力なし。モジュールの追加・更新はない。並行workerの他パッケージ差分は変更・復元していない。

ホストでの必須確認は、実機MTP/CD、実metadata provider、Swift DTOのdecodeとビルド、公開操作の接続・イベント・grant連携、および次回追補でのgetDiscMetadataの扱い。今回指定されたGoの受入検証に未実行項目はない。

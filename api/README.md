# UX Music API 契約

編集元は `openapi.yaml`。操作の削除・変更理由は `OVERRIDES.md`、固定幅のnative ABIは `abi/uxm_abi.h` に置く。`generated/` は直接編集しない。

## 生成と確認

生成器は製品とは別のGo moduleである。Nodeツールは `tools/apigen/ts/package-lock.json` に固定している。この環境ではPhase 0の `node_modules` をコピー済み。

```sh
cd tools/apigen
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go run . generate
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go run . check
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./... -count=1
```

`check` は一時ディレクトリへ再生成してファイル集合と全バイトを比較する。SwiftPMの `.build/`、`.swiftpm/`、`Package.resolved` はホストのビルド成果物として比較から除外する。

## 利用側の境界

GoのDTOは `ux-music-sidecar/api/generated/go`、registryは `ux-music-sidecar/api/generated/registry` からimportする。`registry.Spec` は編集元と同一バイト列であり、P1-02の検証器へ渡す。registryの `ResponseSchema` は結果DTOの名前。HTTPのJSON成功応答はoperationごとの `*Response` envelopeを使う。

各操作の `*Request` はHTTPとの対応を明示する。`path`、`query`、`headers`、`body` の名前付きDTOを持ち、必要なものだけが存在する。bridge/Wailsも同じDTOを受け取る。

```ts
import type { Invoke } from './generated/ts/operations';

declare const invoke: Invoke;
const track = await invoke<'getTrack'>('getTrack', { path: { id: 'track-id' } });
const queue = await invoke<'replaceQueue'>('replaceQueue', {
  path: { id: 'session-id' },
  body: {
    expectedRevision: '9007199254740993',
    source: { kind: 'inlineTrackIds', trackIds: ['track-id'] },
  },
});
```

`x-input-schema` は元の入力DTO、`x-request-schema` は全transport共通の要求DTO、`x-response-schema` は結果DTOを指定する。byte転送は別のstream adapterで行い、`writeUpload` の `transfer` はoffsetとサイズの記述だけを運ぶ。`inspectMedia` はHTTP HEADではbodyなし、bridge/Wailsでは `MediaHeaders` を返す。subscriptionのframingとcallback配送もadapter側の仕事である。

`x-scopes` は通常すべて必要。uploadの `x-scope-mode: any` はいずれか一つでよい。Jobは元操作の現行scopeとowner、eventはtopicとsubject、engineは本人targetを追加検査する。これらの条件は各operationのdescriptionにも記載している。`authenticated` だけでJobやeventを全公開しない。

未知のeventはtyped decodeの前にkindを調べ、再取得へ移る。TSの `eventPayloadSchemas` は判定用の有限集合であり、catch-all payloadは契約にない。`jobs.progress` は `JobProgressEvent.progress` 内のunionで進捗の型を区別する。

Swift packageは `generated/swift/`。DTOだけの `UXMAPITypes` とHTTP clientだけの `UXMAPIClient` を分離している。fixtureテストの日時変換は `DateTranscoder.iso8601` を使う。

## fixtureとABI

`fixtures/manifest.json` がfixtureの索引。各field fixtureは元台帳のF番号と、保存先schemaのpropertyへのJSON Pointerを持つ。廃止fieldは `MigrationIssue.resolution` を指す。非公開保存DTOの `x-internal: true` は公開operationへの露出許可ではない。

Go生成型のdecodeとschema検証は別々に試験する。Go/TSの未知fieldは無視でき、Goの未知unionはdiscriminatorから検出できる。入力検証・scope検査・業務処理は後続unitが実装する。

C ABIのlayoutは `cc` でheaderをcompile・実行して得る。clockのサイズ・alignmentはPhase 0の計測済みgoldenとも比較する。callbackのバッファはcallback中だけ有効であり、受信側がその場でcopyする。shutdownはsoft timeoutでもcallbackをdrainしてから戻る。

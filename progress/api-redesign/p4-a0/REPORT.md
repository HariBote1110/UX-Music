# P4-A0 クライアント再生判断の台帳と検査

## 結果

`p4-00/decisions.tsv` に D001〜D070 の70行を作成した。全行が現在のファイル内に存在する識別子を指し、status はすべて `open`。通常モードは成功、strict モードは70行の未解消を列挙して終了コード1となる。集計は実行結果から取得した。

| client | 行数 |
|---|---:|
| mac | 14 |
| ios | 28 |
| watch | 6 |
| tv | 7 |
| wails | 15 |

Swift/TS、契約、生成物、依存定義は変更していない。共有チェックアウト内の他担当の変更にも触れていない。git commit は指示どおり実行していない。

## Red

変更ファイル：`internal/contracttest/client_decisions_test.go`。

台帳のパース、値の検証、OpenAPI からの operationId 検査、status の整合性検査、strict 切替、識別子検出のテストを先に作成した。既存の `TestLegacyCoverageLedger` に合わせて `encoding/csv`、相対 root、OpenAPI loader を使用した。流用できる汎用ファイル読込ヘルパーは同台帳テストにはなかった。

実行コマンド（すべてリポジトリ root から実行）：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 ./internal/contracttest -run 'TestClientDecision(Ledger|Identifier)$' -v
```

終了コード1。台帳がまだ存在しないことによる期待した失敗。生ログ：[red.txt](red.txt)。末尾：

```text
=== RUN   TestClientDecisionLedger
    client_decisions_test.go:25: open ../../progress/api-redesign/p4-00/decisions.tsv: no such file or directory
--- FAIL: TestClientDecisionLedger (0.00s)
=== RUN   TestClientDecisionIdentifier
=== RUN   TestClientDecisionIdentifier/identifier
=== RUN   TestClientDecisionIdentifier/longer_identifier
=== RUN   TestClientDecisionIdentifier/line_comment
=== RUN   TestClientDecisionIdentifier/trailing_comment
=== RUN   TestClientDecisionIdentifier/URL_before_identifier
--- PASS: TestClientDecisionIdentifier (0.00s)
    --- PASS: TestClientDecisionIdentifier/identifier (0.00s)
    --- PASS: TestClientDecisionIdentifier/longer_identifier (0.00s)
    --- PASS: TestClientDecisionIdentifier/line_comment (0.00s)
    --- PASS: TestClientDecisionIdentifier/trailing_comment (0.00s)
    --- PASS: TestClientDecisionIdentifier/URL_before_identifier (0.00s)
FAIL
FAIL	ux-music-sidecar/internal/contracttest	0.535s
FAIL
```

## Green

変更ファイル：`progress/api-redesign/p4-00/decisions.tsv`。

survey の各ファイルを開き、現在の関数・型・プロパティ名を確認して記録した。複数の判断を持つ調査行は識別子ごとに分割し、単なる呼出しラッパーによる重複は避けた。委譲先は現在の `api/openapi.yaml` に存在する operationId のみ。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 ./internal/contracttest -run 'TestClientDecision(Ledger|Identifier)$' -v
```

終了コード0。生ログ：[green.txt](green.txt)。末尾：

```text
--- PASS: TestClientDecisionLedger (0.29s)
=== RUN   TestClientDecisionIdentifier
=== RUN   TestClientDecisionIdentifier/identifier
=== RUN   TestClientDecisionIdentifier/longer_identifier
=== RUN   TestClientDecisionIdentifier/line_comment
=== RUN   TestClientDecisionIdentifier/trailing_comment
=== RUN   TestClientDecisionIdentifier/URL_before_identifier
--- PASS: TestClientDecisionIdentifier (0.00s)
    --- PASS: TestClientDecisionIdentifier/identifier (0.00s)
    --- PASS: TestClientDecisionIdentifier/longer_identifier (0.00s)
    --- PASS: TestClientDecisionIdentifier/line_comment (0.00s)
    --- PASS: TestClientDecisionIdentifier/trailing_comment (0.00s)
    --- PASS: TestClientDecisionIdentifier/URL_before_identifier (0.00s)
PASS
ok  	ux-music-sidecar/internal/contracttest	0.786s
```

## Refactor と最終確認

変更ファイル：`internal/contracttest/client_decisions_test.go`。

未解消行のログ出力を一箇所にまとめた。通常時は `t.Logf`、strict 時は `t.Errorf` を選び、行の書式を共通化した。件数に固定の期待値を埋め込まず、台帳と現在のソースから毎回集計する。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 ./internal/contracttest -run TestClientDecisionLedger -v
```

終了コード0。生ログ：[refactor.txt](refactor.txt)。末尾：

```text
    client_decisions_test.go:123: open D069 [wails/gain] src/renderer/js/features/player.ts:applyEmbedNormalisationGain -> delegate:listPlaybackDirectives
    client_decisions_test.go:123: open D070 [wails/gain] src/renderer/js/features/youtube-embed-e2e.ts:runYouTubeEmbedE2E -> delete
    client_decisions_test.go:130: client mac: 14 rows
    client_decisions_test.go:130: client ios: 28 rows
    client_decisions_test.go:130: client watch: 6 rows
    client_decisions_test.go:130: client tv: 7 rows
    client_decisions_test.go:130: client wails: 15 rows
    client_decisions_test.go:133: kind selection: 10 rows
    client_decisions_test.go:133: kind order: 4 rows
    client_decisions_test.go:133: kind next: 7 rows
    client_decisions_test.go:133: kind previous: 5 rows
    client_decisions_test.go:133: kind shuffle: 9 rows
    client_decisions_test.go:133: kind repeat: 8 rows
    client_decisions_test.go:133: kind gain: 14 rows
    client_decisions_test.go:133: kind prefetch: 2 rows
    client_decisions_test.go:133: kind cacheEviction: 1 rows
    client_decisions_test.go:133: kind downloadFirst: 8 rows
    client_decisions_test.go:133: kind embedPolicy: 2 rows
    client_decisions_test.go:135: decision rows: 70; resolved: 0; open: 70
--- PASS: TestClientDecisionLedger (0.38s)
PASS
ok  	ux-music-sidecar/internal/contracttest	1.085s
```

```sh
UXM_DECISIONS_STRICT=1 GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 ./internal/contracttest -run TestClientDecisionLedger
```

終了コード1。Phase 4 全体の期待した Red。生ログ：[strict.txt](strict.txt)。末尾：

```text
    client_decisions_test.go:123: open D067 [wails/gain] src/renderer/js/features/playback-gain.ts:resolveLocalPlaybackGain -> delegate:listPlaybackDirectives
    client_decisions_test.go:123: open D068 [wails/gain] src/renderer/js/features/player.ts:play -> delegate:listPlaybackDirectives
    client_decisions_test.go:123: open D069 [wails/gain] src/renderer/js/features/player.ts:applyEmbedNormalisationGain -> delegate:listPlaybackDirectives
    client_decisions_test.go:123: open D070 [wails/gain] src/renderer/js/features/youtube-embed-e2e.ts:runYouTubeEmbedE2E -> delete
    client_decisions_test.go:130: client mac: 14 rows
    client_decisions_test.go:130: client ios: 28 rows
    client_decisions_test.go:130: client watch: 6 rows
    client_decisions_test.go:130: client tv: 7 rows
    client_decisions_test.go:130: client wails: 15 rows
    client_decisions_test.go:133: kind selection: 10 rows
    client_decisions_test.go:133: kind order: 4 rows
    client_decisions_test.go:133: kind next: 7 rows
    client_decisions_test.go:133: kind previous: 5 rows
    client_decisions_test.go:133: kind shuffle: 9 rows
    client_decisions_test.go:133: kind repeat: 8 rows
    client_decisions_test.go:133: kind gain: 14 rows
    client_decisions_test.go:133: kind prefetch: 2 rows
    client_decisions_test.go:133: kind cacheEviction: 1 rows
    client_decisions_test.go:133: kind downloadFirst: 8 rows
    client_decisions_test.go:133: kind embedPolicy: 2 rows
    client_decisions_test.go:135: decision rows: 70; resolved: 0; open: 70
FAIL
FAIL	ux-music-sidecar/internal/contracttest	0.713s
FAIL
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 ./internal/contracttest -run TestClientDecisionIdentifier -v
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/contracttest
```

両方終了コード0。識別子の完全一致、長い識別子との区別、行コメント・末尾コメントの無視、引用符内の URL 後にある識別子を確認した。生ログ：[identifier.txt](identifier.txt)、[vet.txt](vet.txt)。vet の出力：

```text
exit=0
```

## status 不一致の検証

次の Python コマンドで台帳全体の一時コピーを作り、D001 の status だけ `resolved` に変更した。元の TSV は変更せず、一時コピーは検証後に削除した。

```sh
python3 - <<'PYCODE'
import csv
from pathlib import Path
unit = Path('progress/api-redesign/p4-a0')
rows = list(csv.reader(Path('progress/api-redesign/p4-00/decisions.tsv').open(), delimiter='\t'))
rows[1][6] = 'resolved'
with (unit / 'temporary-decisions.tsv').open('w') as output:
    csv.writer(output, delimiter='\t', lineterminator='\n').writerows(rows)
PYCODE
UXM_DECISIONS_FILE=$PWD/progress/api-redesign/p4-a0/temporary-decisions.tsv UXM_DECISIONS_STRICT=0 GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 ./internal/contracttest -run TestClientDecisionLedger
# UXM_DECISIONS_STRICT=1 でも同じ不一致を検出することを確認した。
rm progress/api-redesign/p4-a0/temporary-decisions.tsv
```

両モードとも終了コード1。不一致の実出力（抜粋）：

```text
    client_decisions_test.go:119: D001: status mismatch: status=resolved, symbol present=true (UX-Music-Mac/Sources/Core/Presentation/TrackListPresentation.swift:ordered)
    client_decisions_test.go:135: decision rows: 70; resolved: 0; open: 70
FAIL
FAIL	ux-music-sidecar/internal/contracttest	0.810s
FAIL
exit=1
```

生ログ：[status-mismatch.txt](status-mismatch.txt)、[status-mismatch-strict.txt](status-mismatch-strict.txt)。

追加で Python の `subprocess.run` から、一時 TSV を `UXM_DECISIONS_FILE` に指定する同じ Go コマンドを実行した。未知の client・kind・operationId、無効な resolution・status・symbol、重複ID、リポジトリ外への path、空セル、列不足、`open` のまま消えた識別子の11ケースをすべて拒否した。逆に、識別子が消えた行とファイルが消えた行を `resolved` にした2ケースは成功した。生ログ：[checker-cases.txt](checker-cases.txt)。

## 設計上の選択と文書との差分

- `phase4-plan.md` は「Go に任せる印付き呼出し」も解消条件に含むが、今回の明示指示を優先し、ファイル消失または `//` コメントを除いた単語境界一致での識別子消失のみを解消とする。印や呼出し先だけでは解消扱いにしない。
- survey の Wails の `js/core/` は現状の `src/renderer/js/features/` に補正した。Swift の省略パスもリポジトリ相対の完全なパスに補正した。
- TV の stream/cache 判定には指定 kind に `stream` がないため、`shouldStream` を `downloadFirst`、委譲先を `resolveMedia` とした。
- iOS/Watch 共有の `Core/WatchPlaybackLogic.swift` は survey の分類に合わせて `ios` とし、Watch の呼出し元は別の行で追跡する。
- Mac の古い EQ 移行計算、Wails の非 Wails fallback と E2E 固定 gain は `delete`。通常の next/previous は `commandPlayback`、自然終了通知は `reportPlaybackEngine`、offline の遷移判断は `listOfflinePlanTransitions`、gain の受取りは `listPlaybackDirectives` に委譲する。
- ソース内の URL を `//` コメントと誤認しないよう引用符を含む部分を保持する。完全な Swift/TS パーサーは導入していない。
- 開発スキルの commit・版更新・progress/INDEX.md 更新は、今回の明示された編集範囲と commit 禁止を優先して行っていない。設計判断はこの報告書に記録した。

## ホスト側での確認事項と残るリスク

- clean worktree で通常モードの成功、strict の期待した失敗、status 不一致、`go vet ./internal/contracttest` を再確認する。
- 本単位はテストと台帳のみなので、単独での Xcode・GUI・実音声検証は不要。Phase 4 の各移行単位でホスト側のビルドと実機確認を実施する。
- 識別子の存在を監視する検査であり、単なるリネームや別ファイルへの判断ロジック移動の意味までは検証できない。移行時のレビューで Go への委譲を確認する必要がある。
- 同じファイルの別用途でも識別子が残れば未解消になる。特に `record`・`play`・`next` などは呼出し元・同名 overload を含めて残存を検出する。文字列・ブロックコメント内の単語も仕様どおり単語境界で一致し得るため、その場合は移行担当が台帳とソースを確認する。
- 台帳が空の場合は失敗するが、70行を固定する検査ではない。移行では行を削除せず、実態と一致するよう status を `resolved` に更新する運用を維持する。
- 初回の status 不一致検証に linker の `ignoring duplicate libraries: '-lobjc'` 警告が出たが、期待した台帳エラーも確認した。Go 依存ファイルの差分はない。

## コミットメッセージ案（テスト → 台帳実装 → 文書）

1. `test: クライアント再生判断の台帳検査を追加`
2. `feat: Phase 4のクライアント再生判断70件を台帳化`
3. `docs: P4-A0の検証結果と移行時の注意点を記録`

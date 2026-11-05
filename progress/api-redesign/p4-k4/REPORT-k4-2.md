# K4-2: 旧 EQ（legacy `equalizer`）の契約 Settings への移行

## 変更内容

- `internal/migration/equaliser.go`（新規）: 旧 `equalizer` 値を契約 `Equaliser` へ変換する共通関数 `ContractEqualiser` と `LegacyEqualiser` を追加した。
  - 10 バンドはそのまま写し、周波数は 31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000 Hz、Q は 1 とした。
  - 3 値は `js/ui/equalizer/eq-maths.ts` の `legacyBandsFromSimpleControls` と同じ重みで折り込んだ（bass, bass, bass×0.5, mid×0.5, mid, mid, mid×0.5, treble×0.5, treble, treble）。
  - プリアンプは契約範囲 -24..24 dB へクランプし、NaN と Inf は 0 とした。
  - バンドの値が NaN や Inf の場合も 0 とした。
- `internal/migration/settings.go`: 初回取り込み（`planner.settings()`）で `equalizer` を変換するようにした。`bands` が空のときだけ適用する。`active` が bool でない場合は issue を記録してスキップする。
- `server/apiruntime_settings_migration.go`: 起動時の一回限り移行 `migrateLegacyEqualiser` を追加した。
  - 旧設定は repo の `storage.Legacy` / `settings`（`internal/store` が保持する legacy JSON の正本）から読む。
  - 契約 `playback.equaliser.bands` が空で、かつ旧 `equalizer` があるときだけ、契約 Settings を 1 回のコミットで書き換える（revision は一度だけ進む）。
  - 再実行は「契約 bands が空でない」ことで止まる。`migrateEqualiserPreamp` と同じく状態で再実行を防ぐ。旧値のキーは削除しない。
  - 不正な値は `slog.Warn` で記録してスキップし、起動は失敗させない。
- `server/apiruntime.go`: `migrateEqualiserPreamp` の直後に `migrateLegacyEqualiser` を呼ぶ配線だけを追加した。

## コミット

- `549113fd` test: 旧 EQ 設定の契約 Settings への移行テストを追加（`internal/migration/equaliser_test.go`、`server/apiruntime_settings_migration_test.go`、`progress/api-redesign/p4-k4/red-eq.txt`）
- `fc2f9407` feat: 旧 EQ 設定を契約 Settings の playback.equaliser へ移行する（`internal/migration/equaliser.go`、`internal/migration/settings.go`、`server/apiruntime_settings_migration.go`、`server/apiruntime.go`）
- リファクタ・docs コミットは本報告のコミットのみ。

red の出力は `progress/api-redesign/p4-k4/red-eq.txt` にある。新関数が未定義のため、ビルドが失敗した状態で赤になった。

## テスト結果

- `go vet ./server ./internal/migration`: exit 0
- `go test -count=1 ./internal/migration`: `ok ux-music-sidecar/internal/migration 4.548s`
- `go test -count=1 ./server -run 'Settings|Equaliser|Migration'`: `ok ux-music-sidecar/server 2.938s`（新規 6 件 `TestMigrateLegacyEqualiser*` を含む全件 PASS）
- `go test -count=1 ./internal/...`: 1 回目は `internal/platformservice` の `TestNativeSelectionRejectsBadPaths` が失敗した。これは別ワーカーが同じチェックアウトで編集中だったためで、同パッケージを再実行すると `ok`。2 回目の全件実行では `internal/playback` の `TestQueueReplaceLarge` が負荷で予算超過になった（既知の失敗）。同テストを単独で実行すると `ok`。それ以外は全パッケージ `ok`。

## 3 値の折り込みの検算

折り込み結果は `node` で `src/renderer/js/ui/equalizer/eq-maths.ts` の `legacyBandsFromSimpleControls` を直接実行して求めた。
- 入力 bass=3, mid=-1.5, treble=0.5（ゼロバンドに適用）: `[3,3,1.5,-0.75,-1.5,-1.5,-0.75,0.25,0.5,0.5]`
- 入力 bass=2, mid=4, treble=6: `[2,2,1,2,4,4,2,3,6,6]`
- Go のテストは前者の値を期待値に使っている。

Swift（`UX-Music-Mac/Sources/Core/Equaliser/EqualiserMaths.swift` の 93-140 行付近）には 3 値の折り込み規則が無かった。Swift は `EqualiserSettings(persisted:)` で、バンド数の不足・過剰を 10 に揃え、非有限値を 0 にし、プリアンプを -24..24 にクランプしている。両クライアントで食い違うのは「折り込みの有無」だけなので、eq-maths.ts に従った。

## 生成型の変更

- 生成型（`api/generated/**`）は変更していない。`Equaliser` と `EqualiserBand` は既存のまま使った。
- クライアント（Mac Swift、Wails TS）への影響は無い。

## ホストでの確認事項

1. 旧 `settings.json` の実データを確認する。レンダラの `saveSettings` は `state.equalizerSettings` を丸ごと保存するため、`bass`, `mid`, `treble` のキーも一緒に残っている可能性が高い。今回の変換は `active`, `preamp`, `bands` だけを読むので、`bass`, `mid`, `treble` が 0 以外の旧ユーザーでは、旧 3 ノブの値が移行で失われる。TS 側は初回ロードで `migrateLegacySimpleSettings` によりこれを bands へ折り込むが、Go 側はその規則を持たない。実機で該当するユーザーの有無を確認し、必要なら `bass`, `mid`, `treble` も読むよう拡張が必要である（今回は brief の指示どおり `bands` の 3 値で止めた）。
2. 契約 Settings の `legacy/settings` が移行元として正しく見えるかを、既存インストールで確認する（`internal/store` が legacy JSON を repo の `legacy` コレクションへ取り込んでいる前提）。
3. 契約 `gainDb` には min/max が無いため、ゲインは有限値チェックのみで、クランプしていない（Swift の `backendPayload` と同じ扱い）。
4. 再実行防止は「契約 bands が空でない」ことに依存する。ユーザーが契約 bands を空にすると、次の起動で旧値が再び取り込まれる。現行 UI は 10 バンドを常に書くので通常は起きないが、ホストで確認すること。
5. Q は 1 固定とした（旧 EQ に Q の概念は無い）。

## 訂正: 簡易ノブは独立キー bass/mid/treble

前記の「bands の3値を折り込む」は誤りだった。旧 `equalizer` の簡易ノブは `bands` の3値ではなく、`bass`, `mid`, `treble` という独立キーとして保存される。`src/renderer/js/ui/equalizer.ts` の 28-40 行（`migrateLegacySettingsIfNeeded`）と `eq-maths.ts` の `legacyBandsFromSimpleControls` に合わせて修正した。

- 変換（`internal/migration/equaliser.go`）: `bass`, `mid`, `treble` のいずれかが 0 以外のときだけ、`bands`（無ければ 0 の10バンド）へ `legacyBandsFromSimpleControls` と同じ重みで加算する。3値 bands の折り込みは削除した（TS に該当の処理は無い）。
- 初回取り込み（`planner.settings`）と起動時移行（`convertLegacyEqualiser`）の両方が同じ変換を使う。
- 不正値（非数値の `bass` など）は警告を出してスキップし、起動は失敗させない。NaN/Inf は 0 とする。
- 期待値は node で `eq-maths.ts` を直接実行して求めた:
  - bass=3, mid=-1.5, treble=0.5（bands なし）: `[3,3,1.5,-0.75,-1.5,-1.5,-0.75,0.25,0.5,0.5]`
  - bands=[1..10], bass=2, mid=4, treble=6: `[3,4,4,6,9,10,9,11,15,16]`
  - bands=[1.25,-2,0.5,3,-4,0,2,2,-1,0.75], bass=-1, mid=2.5, treble=-0.5: `[0.25,-3,0,4.25,-1.5,2.5,3.25,1.75,-1.5,0.25]`
  - 全部 0: bands は変化しない（no-op）
- コミット: `061c145d` test（red は `progress/api-redesign/p4-k4/red-eq-fold.txt`、修正前は失敗）、`6604ef13` fix。
- 生成型の変更は無い。

# アクティブビジュアライザー再設計（iPhone Dynamic Island 準拠）

状態: 実装済み（ブランチ `feature/visualizer-redesign`、実アプリでの見た目確認は未実施）。2026-11-15

実装時に設計から変えた点は「9. 実装時の変更」を参照。決定の記録は `progress/visualizer-dynamic-island-redesign.md`。

根拠となる実測とモデル当てはめ:

- `visualizer_research/notes/dynamic-island-measurement-results.md`
- `visualizer_research/notes/dynamic-island-model-fit.md`

## 1. 目標

曲リストの再生中インジケーター（6 本バー）を、iPhone の Dynamic Island のウェーブフォームと同じ動きにする。

実測で分かった本家の性質:

| 性質 | 本家 | 現行 UX Music |
| :--- | :--- | :--- |
| 解析の頻度 | 毎秒 7〜12 回の抜き取り | 約 46 ms ごとに連続解析＋時定数約 200 ms の平滑化 |
| 帯域の値 | 帯域内ビンの振幅合計 | dB 化済みバイト値の平均 |
| 音量の扱い | 絶対レベル（自動ゲインなし） | 帯域別の自動ゲイン |
| 動き | 目標値へ等速。上り約 70 ms、下り約 200 ms | 毎フレーム指数補間 |
| 入力 | 左チャンネル | 左チャンネル（現行も同じ） |

## 2. 全体構成

```
再生コールバック（左 ch、音量・正規化の前）
   └─ 既存の fftChan → 解析ゴルーチン
         └─ WaveformAnalyser（新規・純粋ロジック）
               100 ms ぶんのサンプルごとに 1 回:
               Hann 窓 → FFT → 6 帯域の振幅合計 → dB 窓 → レベル 0〜1
         └─ イベント "audio:waveform" で 6 個のレベルを送出
フロント
   └─ WaveformAnimator（新規・純粋ロジック）
         新しい目標値を受けたら現在値から等速で移動（上り 70 ms／下り 200 ms）
   └─ 描画: 各バーの height を書き換え、中心から上下対称に伸縮
```

解析を Go 側で完結させ、フロントは 6 個の数値を受けて動かすだけにする。SwiftUI 版（ネイティブ Mac UI）でも同じ解析結果をそのまま使える。

## 3. Go 側: `pkg/audio/waveform.go`（新規）

再生系から独立した純粋な型にして、単体テストできるようにする。

```go
type WaveformConfig struct {
    WindowSeconds float64    // 0.0213（48 kHz で 1024 点）
    TickSeconds   float64    // 0.100
    EdgesHz       [7]float64 // 0, 108, 194, 581, 1529, 4845, 10013
    DBLow         float64    // -45.56
    DBHigh        float64    // 1.69
    Gamma         float64    // 2.914
}

type WaveformAnalyser struct { /* リング、窓、FFT 作業領域、サンプル計数 */ }

func NewWaveformAnalyser(sampleRate int, cfg WaveformConfig) *WaveformAnalyser
// Push は左チャンネルのサンプルを受け取り、tick をまたいだ回数だけ
// レベル（各 0〜1、長さ 6）を emit に渡す。
func (a *WaveformAnalyser) Push(samples []float64, emit func(levels [6]float32))
func (a *WaveformAnalyser) Reset()
```

処理:

1. FFT 長は `sampleRate × WindowSeconds` 以上の最小の 2 のべき乗（44.1／48 kHz で 1024、88.2／96 kHz で 2048、176.4／192 kHz で 4096）。ビン幅を約 43〜47 Hz に保つ
2. 直近 FFT 長ぶんのサンプルをリングに保持する
3. 受け取ったサンプル数を数え、`sampleRate × TickSeconds` に達するたびに 1 回解析する。タイマーではなくサンプル数で刻むので、再生位置に対して決定的になる
4. 解析: Hann 窓 → FFT → 振幅を `2 / Σ窓` で正規化（フルスケール正弦波が 1.0）
5. 帯域 i の値 = ビン中心周波数が `EdgesHz[i]` 以上 `EdgesHz[i+1]` 未満のビンの振幅の合計
6. `dB = 20·log10(値)`、`n = clamp((dB − DBLow)/(DBHigh − DBLow), 0, 1)`、`level = n^Gamma`

負荷は 100 ms に 1 回の 1024 点 FFT で、現行（約 46 ms ごとの 2048 点 FFT）より軽い。

### 再生系との接続（`pkg/audio/player.go`）

- 既存の `fftChan`／`fftProcessor` をそのまま入力経路に使う（リアルタイムスレッド側の変更なし）。現行のタップは音量・正規化ゲインを掛ける前の左チャンネルで、本家と同じく「音量つまみに依存しない」表示になる
- `fftProcessor` 内で `WaveformAnalyser.Push` を呼ぶ
- 曲の切り替え・シーク・停止で `Reset()`。サンプルレートが変わったら作り直す
- 一時停止・停止時は全バー 0 のレベルを 1 回送る（点に戻す）
- 送出の有効／無効フラグを持ち、無効の間は解析自体を省く

### 受け渡し（`server/`）

- 既存のイベント送出口（`server/app.go` の emit）で `"audio:waveform"` を送る。ペイロードは長さ 6 の数値配列
- `AudioSetWaveformEnabled(enabled bool)` を追加。フロントは「表示モードがアクティブ」かつ「インジケーターが画面内」のときだけ有効にする
- ポーリング・base64 変換・0〜255 量子化は廃止する
- 旧 `AudioGetFrequencyData`／`calculateFFT` は、フロント移行後に参照がなくなれば削除する（`cmd/spike-tapplayer` も使っているので、そちらの扱いを決めてから）

## 4. フロント側

### `visualizer-animator.ts`（新規・純粋ロジック、`visualizer-mapping.ts` を置き換え）

```ts
export interface BarAnimation { from: number; target: number; startMs: number; durationMs: number; }
export function createAnimatorState(nowMs: number): BarAnimation[]              // 6 本、すべて 0
export function setTargets(state: BarAnimation[], levels: number[], nowMs: number): void
export function sampleLevels(state: BarAnimation[], nowMs: number): number[]    // 各 0〜1
export function isSettled(state: BarAnimation[], nowMs: number): boolean
```

- `setTargets`: 各バーについて、その時点の表示値を `from` にし、新しい値が大きければ `durationMs = 70`、小さければ `200`
- `sampleLevels`: `from` から `target` へ線形補間。到達後は `target` を保持
- 行き過ぎ・ばね・自動ゲイン・ノイズゲートは入れない

### `visualizer.ts`

- `"audio:waveform"` を購読して `setTargets` を呼ぶ。ポーリング（`setInterval`）とバッファ切り替えのコードは削除
- `requestAnimationFrame` では `sampleLevels` を描画するだけ。全バーが到達済み（`isSettled`）なら書き込みを省く
- エコモード（画面外で停止）、FPS 上限、静的モードは現行どおり残す。画面外・静的モードでは `AudioSetWaveformEnabled(false)`
- Wails 以外の経路（WebAudio の `AnalyserNode`）は現行のまま据え置きとし、この再設計の対象外にする

### 描画（`views.css`／`element-factory.ts`）

- バーは固定の高さの要素にし、`transform: scaleY(...)` で伸縮する（`height` の書き換えをやめ、レイアウト計算を避ける）。`transform-origin: center` で上下対称
- 最小は点（幅と同じ高さの丸）、最大はコンテナの高さ
- 色は現行のグラデーション（`--eq-color-1`／`--eq-color-2`）を維持する。本家の灰色は Dynamic Island の配色であり、合わせる対象にしない

寸法は本家の比率（幅 2.33 pt／すき間 1.33 pt／高さ 2〜22 pt）に対し、現行は幅 2.5 px／すき間 2 px／高さ 4〜20 px。合わせるかどうかは決定事項（下記）。

## 5. テスト方針（TDD）

- Go `waveform_test.go`
  - 無音 → 全レベル 0
  - ビン上のフルスケール正弦波 → 該当帯域のみ反応、他は 0
  - tick がサンプル数で刻まれること（任意の分割で Push しても emit の回数と値が同じ）
  - サンプルレート別の FFT 長
  - **実測との照合**: `tone_sweep`・`level_steps`・`band_noise` の実測表（研究ノートの値）を fixture にし、同じテスト信号を流したときの定常レベルが、高さ換算で RMS 3.5 px 以内・最大 15 px 以内であること。テスト信号は Go で同等に生成するか、研究ツールで書き出した短い WAV を testdata に置く
- TS `visualizer-animator.test.ts`
  - 上り 70 ms・下り 200 ms で線形に到達すること、途中で目標が変わっても不連続にならないこと、到達後は保持すること
- 既存の `visualizer.test.ts`（旧マッピングのテスト）は、旧モジュール削除と同時に置き換える

## 6. 実装の分割（各単位を 1 依頼で）

| # | 内容 | 触るファイル |
| :--- | :--- | :--- |
| 1 | `WaveformAnalyser` と単体テスト・実測照合テスト | `pkg/audio/waveform.go`, `pkg/audio/waveform_test.go`, `pkg/audio/testdata/` |
| 2 | 再生系への接続、有効フラグ、イベント送出、バインディング | `pkg/audio/player.go`, `server/app_audio.go` ほか |
| 3 | `visualizer-animator.ts` と単体テスト | `src/renderer/js/features/visualizer-animator.ts` ほか |
| 4 | `visualizer.ts` の差し替え、CSS の `scaleY` 化、旧マッピング削除、実機での見た目確認 | `src/renderer/js/features/visualizer.ts`, `src/renderer/styles/views.css` ほか |
| 5 | 旧 FFT 経路の削除、版番号更新（新機能なので PhaseVer +1）、`progress/` への決定記録 | `pkg/audio/player.go`, `server/app_audio.go` ほか |

1 と 3 は独立しており並行できる。2 は 1、4 は 2 と 3 に依存する。

## 7. 未確定の値（後から差し替えるパラメータ）

| 値 | 暫定 | 状況 |
| :--- | :--- | :--- |
| 抜き取り間隔 | 100 ms | 実測は 83〜150 ms の範囲までしか絞れていない |
| 上り／下りの補間時間 | 70 ms／200 ms | 実測の読み取り値。上下を分けたモデルでの当てはめは未実施 |
| 帯域境界・dB 窓・指数 | 当てはめ 1 位の値 | 同じデータで当てはめて評価した値（RMS 2.83 px）。別音源での検証なし |
| 低域の精度 | — | モデルは 100〜125 Hz でバー0 を過大、250〜500 Hz の単音でバー2 を過小に出す |

すべて `WaveformConfig` とアニメーターの定数に閉じ込め、追加の実測で差し替えられるようにする。

## 8. 決定が必要な点

1. **正規化ゲインを解析に含めるか**: 現行のタップは音量・ラウドネス正規化の前。本家に自動ゲインはないので、このままだと音圧の低い曲ではバーが小さく、高い曲では大きく動く。正規化ゲインだけ掛けた後で解析すれば曲間の差は縮まるが、本家の挙動からは離れる
2. **バーの寸法**: 本家の比率に合わせるか、現行の寸法を保つか
3. **YouTube 埋め込み再生**: 音が Go を通らないためレベルが得られない。現行どおり対象外とするか

## 9. 実装時の変更

| 項目 | 設計時 | 実装 | 理由 |
| :--- | :--- | :--- | :--- |
| 解析の窓 | 再生レートのまま約 21 ms（48 kHz なら 1024 点） | 抜き取りのたびに直近の窓だけを 22.05 kHz・512 点（23.2 ms）へ変換してから FFT | 当てはめ 1 位が 22.05 kHz・512 点で、48 kHz・1024 点は誤差が 3.45 px に悪化する。ビン振幅の合計はビン間隔に依存するため、固定レートにしないと再生レートごとに結果が変わる |
| 帯域の指定 | Hz の境界 | ビン番号 `[0,3,5,14,36,113,233]` | 固定レートにしたのでビン番号で一意に決まる |
| 窓関数 | Hann | 周期 Hann（`0.5 − 0.5·cos(2πi/N)`） | 当てはめに使った参照モデルと同じ定義に合わせた |
| バーの伸縮 | `transform: scaleY` | `height` の書き換え＋コンテナに `contain: layout style` | `scaleY` はピル形の丸い両端まで潰し、静止時の丸い点が作れない |
| 一時停止・停止時 | Go が全バー 0 を 1 回送る | Go は送らず、フロントが停止時にバーを点へ戻す | 解析ゴルーチンの遅れた抜き取りと順序が競合しうるため、責務をフロントに寄せた |
| Wails 以外の経路 | WebAudio の `AnalyserNode` 経路を据え置き | 削除 | Wails 版では到達しない経路で、旧マッピングへの依存が残るため |
| 寸法 | 未決定 | 幅 2.33 px／すき間 1.33 px／高さ 2.33〜22 px | 本家の比率に合わせる（ユーザー決定） |
| 正規化ゲイン | 未決定 | 解析に含めない | 本家どおり（ユーザー決定） |

実測との照合（Go 実装、`pkg/audio/waveform_test.go`）: iPhone 実測 324 値に対し RMS 2.77 px・最大 13.3 px、Python 参照モデル 7092 値に対し RMS 0.05 px・最大 1.8 px。

# アクティブビジュアライザーを iPhone Dynamic Island 準拠に再設計

設計全体は `markdown/visualizer-redesign.md`、根拠の実測とモデル当てはめは `visualizer_research/notes/`。
本ノートは [visualizer-perceptual-mapping.md](visualizer-perceptual-mapping.md) と [visualizer-fft-normalisation.md](visualizer-fft-normalisation.md) の方式を置き換える（両ノートの対象コードは削除済み）。

## Decision

- 再生中インジケーター（6 本バー）を、iPhone Air（iOS 27.2.1）の Dynamic Island を実測して当てはめたモデルに置き換えた。
- 解析は Go 側の `pkg/audio/waveform.go`（`WaveformAnalyser`）で完結させる。左チャンネル（音量・正規化ゲインの前）の直近 23.2 ms を、再生音声 100 ms ごとに 1 回だけ解析する。
  - 抜き取りのたびに直近の窓だけを 22.05 kHz・512 点へ変換（窓付き sinc、Kaiser β=5）→ 周期 Hann 窓 → FFT → 振幅を `2/Σ窓` で正規化
  - 6 帯域はビン番号 `[0,3,5,14,36,113,233]` の区切り（約 0／108／194／581／1529／4845／10013 Hz）で、帯域内ビンの振幅を合計
  - `n = clamp((dB + 45.56)/47.25, 0, 1)`、`level = n^2.9135`
- 受け渡しは Wails イベント `audio:waveform`（長さ 6 の配列、各 0〜1）。`AudioSetWaveformEnabled(bool)` で解析自体を止められる。フロントは「再生中・アクティブ表示・バーあり・（エコモードなら画面内）」のときだけ有効にする。
- 表示は `visualizer-animator.ts` が現在値から目標値へ等速で動かす（上り 70 ms、下り 200 ms、行き過ぎなし）。バーは中心から上下対称、幅 2.33 px／すき間 1.33 px／高さ 2.33〜22 px。
- 自動ゲイン・ノイズゲート・指数補間・ポーリング・base64・0〜255 量子化は廃止した。
- 一時停止・停止時に Go はゼロを送らない。フロントが停止時にバーを点へ戻す。
- イベントは「その抜き取りの音が鳴る時刻」に送る。出力コールバックは 4096 フレーム（44.1 kHz で約 93 ms）単位でサンプルを渡してくるため、塊の到着時刻＋塊内の位置（`offset / sampleRate`）＋ストリームの出力遅延（`StreamInfo.OutputLatency`、0〜500 ms に制限）だけ遅らせて `time.AfterFunc` で配信する。送出待ちの間に世代番号が変わるか無効化された値は捨てる。

## Alternatives considered

- **48 kHz のまま 1024 点で FFT する案**: 却下。当てはめの誤差が 3.45 px に悪化し（22.05 kHz・512 点は 2.83 px）、「ビン振幅の合計」はビン間隔に依存するためサンプルレートごとに結果が変わる。窓だけを固定レートへ変換する方式なら 22.05〜192 kHz で同じ結果になる。
- **帯域の値をパワー合計や最大ビンにする案**: 却下。当てはめ誤差がそれぞれ 6.05 px・8.60 px（振幅合計は 2.83 px）。
- **`transform: scaleY` で伸縮する案**: 却下。ピル形の丸い両端まで潰れ、静止時の丸い点が作れない。`height` を書き換え、コンテナに `contain: layout style` を付けた。
- **正規化ゲインを解析に含める案**: 不採用（ユーザー決定）。本家に自動ゲインはなく、音圧の低い曲ではバーが小さくなるのが本家どおりの挙動。
- **連続解析して滑らかにする従来方式**: 却下。本家は毎秒 7〜12 回の抜き取りで、10・30 ms の短い音やクリックの一部には反応しない。この「粗い抜き取り＋等速補間」が本家の動きの質を作っている。

## Constraints / Gotchas

- 抜き取り間隔（100 ms）と補間時間（70／200 ms）は暫定値。実測では間隔を 83〜150 ms までしか絞れておらず、上下を分けたモデルでの当てはめは未実施。`WaveformConfig` と `visualizer-animator.ts` の定数を差し替えれば調整できる。
- 帯域境界・dB 窓・指数は、当てはめに使ったのと同じデータで評価した値（別音源での検証なし）。モデルは 100〜125 Hz でバー0 を約 11 px 過大に、250〜500 Hz の単音でバー2 を約 12 px 過小に出す。
- Go の実装は `pkg/audio/testdata/waveform_fixture.{wav,json}` で iPhone 実測（RMS 2.77 px）と Python 参照モデル（RMS 0.05 px）に照合している。fixture は `visualizer_research/tools/export_go_fixture.py` で再生成できる。パラメータを変えるときは fixture の `model_px` も作り直すこと。
- `WaveformAnalyser` は並行利用不可。`fftProcessor` ゴルーチンからのみ駆動する。曲開始・シーク・停止は世代番号（`waveformGeneration`）で通知し、解析器の履歴と抜き取り位相をリセットする。
- リアルタイムスレッド（`processAudio`）は変更していない。サンプルの受け渡しは既存の `fftChan` を使い、満杯時は取りこぼす（その分、抜き取りの位相がわずかにずれる）。
- 抜き取りはサンプル数で刻むので、音が流れていない間（一時停止・バッファ枯渇）はイベントが出ない。
- 遅延配信を入れる前は、イベント間隔が 93 ms（約 92%）と 186 ms（約 8%）に偏っていた（実アプリで計測）。入れた後は 100 ms ± 5 ms（10 秒間 100 回、中央値 100.0 ms）。
- コールバック（`SetOnWaveform`）は解析ゴルーチンではなくタイマーのゴルーチンから呼ばれる。
- YouTube 埋め込み再生は音が Go を通らないため、バーは動かない（従来どおり対象外）。

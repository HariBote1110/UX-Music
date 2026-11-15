# ネイティブ Mac 版のビジュアライザーを Dynamic Island 準拠の 6 帯域モデルへ置き換え

方式そのもの（実測・モデル・定数の根拠）は `feature/visualizer-redesign` ブランチの `markdown/visualizer-redesign.md` と `progress/visualizer-dynamic-island-redesign.md`、`visualizer_research/notes/` にある。本ノートはネイティブ版へ持ち込む際の決定だけを書く。

## Decision

- 解析器（`pkg/audio/waveform.go`）と供給部（`pkg/audio/waveform_feed.go`）を Wails 側のブランチからそのまま取り込んだ。左チャンネル・音量前の直近 23.2 ms を再生音声 100 ms ごとに解析し、6 帯域の値（0〜1）を「その音が鳴る時刻」に配信する。
- 受け渡しは既存の `uxm_read_fft` の経路を使い回す。波形に対応したプレイヤーでは、FFT バッファに旧来のビン列ではなく **6 個の値（0〜1）** を載せる。C の ABI（`uxm_fft_t`）・`cmd/uxcore`・`api/` は変えていない。
- ホスト側は任意インターフェース `hostWaveformSource`（`SetOnWaveform`／`SetWaveformEnabled`）で対応を判定する。対応していないプレイヤー（テスト用の代役など）は従来どおり旧ビン列を載せる。
- 解析器のコールバック（タイマーのゴルーチン）は値を保存して FFT バッファへ直接書く。定期の `publishNative()` は保存値を書き直し、再生していない・一時停止中はゼロにしてから書く（解析器は無音を送らないため）。
- Swift 側は約 60 Hz（16 ms）でバッファを読み、値が 6 個のときだけ目標値として採用する。表示は `VisualiserAnimator` が等速で動かす（上り 70 ms、下り 200 ms、行き過ぎなし）。寸法は `VisualiserGeometry`（幅 2.33／すき間 1.33／高さ 2.33〜22 pt）。
- 旧 `VisualiserMapping`（対数帯域・自動ゲイン・平滑化）は削除した。

## Alternatives considered

- **専用の C 関数（例 `uxm_read_waveform`）を足す案**: 不採用。ABI と契約テストに手が入り、Swift 側の読み取りも二重になる。既存バッファは長さ可変の float 列なので 6 値をそのまま運べる。
- **`pkg/audio/player.go` から旧 FFT を消す案（Wails 側と同じ）**: 今回は見送り。このブランチでは旧ビン列を読む経路（波形非対応プレイヤー向けの分岐、`GetFrequencyData`）が残っているため、追加だけにとどめた。

## Constraints / Gotchas

- FFT バッファの中身は、プレイヤーによって「6 個の 0〜1」か「旧ビン列」かが変わる。Swift は個数が 6 でなければ無視するので、旧ビン列のときバーは動かない。
- 旧 FFT の計算（`calculateFFT`）は実プレイヤーでも毎バッファ走り続けている。読む側がいなくなったので無駄になっており、消すなら `main` 側との `player.go` の統合と合わせて行う。
- 一時停止・停止の直後に、予約済みの配信が 1 回だけ遅れて届くことがありうる（世代番号の変化で大半は捨てられる）。次の定期書き込みでゼロに戻る。
- `publishPlaybackState` でも `waveformSampleRate` を更新している。このブランチでは `p.sampleRate` の代入がそこにもあるための追加で、Wails 側にはない。
- 解析はホストの実行中ずっと有効にしている（表示の有無で止めていない）。負荷は 48 kHz の音声 1 秒あたり約 0.4 ms。
- `api/openapi.yaml` などに「spectrum」と書かれた説明が残っている可能性がある。契約ファイルは今回触っていない。
- 検証は Go・Swift の自動テストまで。実アプリでの見た目と音とのずれは未確認。
- `go test ./server/` の `TestMetadataLibrarySaveFailureRestoresFiles` は移植前のコミット（`447e84ed`）でも失敗する既存の不具合で、本件とは無関係。

## バーの色の見やすさ（1.0.0-Beta-102b）

- ジャケットの頻出 2 色をそのまま使うと、暗いジャケットでバーが暗い行に埋もれていた。`VisualiserColours.resolve` で、再生中の行の背景（`#1C1C1E` に白 10% を重ねた sRGB 51,51,53）に対するコントラスト比が 3.0 未満の色だけ、色相と彩度を保ったまま HSL の明度を必要最小限まで上げる。
- すでに 3.0 以上の色は変えない（既定のピンク／青もそのまま）。暗くする方向の補正はしない。黒・灰色は (124,124,124) になる。
- 白へ混ぜる案は不採用。色味が薄まり、暗い紺が灰色がかった水色になる。
- 基準は再生中の行。選択中・ホバー中の行は背景が少し明るいので、比は 3.0 をわずかに下回りうる。
- 全画面表示の背景（`FullscreenPalette`）は元の色のままで、この補正を通らない。
- 彩度の高い暗色は見た目が大きく変わる（例: 32,0,0 → 249,0,0）。画面での見え方は未確認。

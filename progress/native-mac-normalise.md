# ネイティブ Mac 版 音量ノーマライズ（第 4 弾 4-D）

## Decision
- 入口は Web と同じライブラリのポップアップ「音量をノーマライズ」。画面はファイル／フォルダ／ライブラリから追加 → 解析 → 目標（−24〜−6、既定 −18）に合わせて適用。Go の `NormalizeStartJob` と `normalize-worker-result`／`normalize-job-finished` をそのまま使う。ファイル選択は Go の Select* が native のダイアログ経路で NSOpenPanel に届く（キャンセルは null）。
- Go の不具合修正（Web 版にも効く）:
  - 適用成功時に保存ラウドネス（と truePeak）へ適用ゲインを加算。これまでは古い値のままで、再生時に補正が二重にかかっていた（−23 → −18 に上書きした曲が約 −13 で鳴る）。別フォルダ出力は出力先に保存し元は不変。元の値がなければ作らない。
  - `-vn` で埋め込みジャケットが消えていたのを、mp3／flac／m4a・mp4 で attached_pic を残すように修正（ffmpeg 8.0.1 で実変換して確認）。
  - 出力先の相対パス判定を `filepath.Rel` に（`/Music` と `/Music2` の取り違え）。
- 追加 API: `NormalizeGetFFmpegStatus()`（{available,path}。無いと画面に案内を出し操作を無効化）、`NormalizeCancelJob()`（ffmpeg を止め一時ファイルを消す、`cancelled:true`）。実行中の二重開始は `rejected:true` で拒否。並列数は最大 4。
- Web の画面の不具合は移さずに直した: 進捗の 1 件ずれ、ドロップの `File.path`（Electron 専用）とライブラリ取り込みの誤発火、エラーがコンソールだけ、解析済みを再解析できない、共通基準パスを先頭と末尾の 2 件だけで求める、効かないスライダー。

## Alternatives considered
- 適用後に再解析して保存値を更新: ffmpeg をもう一周回すコストに見合わないので算術加算にした（丸めを除き適用量と一致）。

## Constraints / Gotchas
- ffmpeg は同梱していない（PATH → /opt/homebrew/bin などを探す）。配布方針と合わせて別途判断。
- 確認ダイアログは既存のモーダル（クリッピングは OK＝自動調整して続行、mp3 再エンコード警告）。
- 未確認: 実際のドラッグ＆ドロップ、別フォルダ出力モード、ffmpeg がないときの案内、中止ボタンの実押下（ストアと Go のテストのみ）。

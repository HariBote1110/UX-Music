# ネイティブ Mac 版 CD リッピング（第 4 弾 4-D）

## Decision
- 入口は Web と同じライブラリのポップアップ「CDからインポート (Beta)」。画面は曲目（選択チェック付き）、自動 TOC 検索（1 件なら適用・複数なら候補）、MusicBrainz／VocaDB の手動検索、手入力（年を含む）、AI 用プロンプトのコピーと JSON 貼り付け、ジャケット（NSOpenPanel → `artworkPath`）、形式（flac/alac/wav/aac/mp3、aac/mp3 は品質）、進捗・中止・取り出し、結果。状態は `AppModel` が持つストアにあり、画面を離れても取り込みは続く。
- Go の修正（Web 版にも効く）:
  - 1 曲失敗しても続け、できた分を取り込む。結果は `{count, outputDir, failed[], cancelled, artworkWarning?}`、追加イベント `cd-rip-finished`（更新曲 ID を含む）。
  - `CDCancelRip`（ffmpeg／cdparanoia を止めて一時ファイルを消し、完了分は取り込む）、`CDEject`（`drutil eject`、取り込み中は拒否）、二重開始の拒否。
  - 候補と曲に `date`／`year`（Web は候補のアーティスト・年が常に Unknown／----、年の入力も無効だった）、任意の `albumArtist`。
  - 保存先を `CD Rips/<アルバムアーティスト>/<アルバム>/NN - 曲名` に（以前はアーティスト直下。既存ファイルは動かさない）。
  - ジャケット: 15 秒・20 MiB 上限、2xx と画像の種類を確認（以前は 404 の HTML を jpg として保存して曲ごと失敗）。失敗しても取り込みは続ける。優先は artworkData → artworkPath → artworkUrl（native は 1 種類だけ送る）。
  - MusicBrainz に正しい User-Agent と 1 秒間隔。曲の対応は position を使う。
  - CD なしは「CD が見つかりません。ディスクを入れてから再読込してください。」（native は空状態で表示）。
- Web の `alert()` はトースト・シート内表示に置き換え。完了トーストに「Finder で表示」。

## Constraints / Gotchas
- `ReleaseInfo` のアルバム名は `title`（適用結果は `album` を優先し、なければ `title`）。
- 目視確認は DEBUG の `--debug-cdrip <状態>`（Swift のストアに偽データ。Go と実ドライブは使わない）。
- 未確認: 実ドライブでの読み取り・取り込み・中止・取り出し、データトラック混在ディスク、実ネットワークでの検索、各形式のタグと画像。
- ネイティブ IOKit 読み取り（`UX_MUSIC_CDRIP_NATIVE=1`）では、中止は読み取り中のブロックが戻ってから効く。

## 未挿入判定と自動再読込（2026-10-25 追記）

- libcdio 2.2.0 の cdparanoia は未挿入時に「No CD/DVD/BD media」「Unable find or access a CD-ROM drive with an audio CD in it.」と出す（"to" が抜けた表記）。判定語に追加し、`ErrNoDisc` / `ErrDriveBusy` を型付きで返す。「Resource busy」（ミュージックが掴んでいる等）は使用中の案内に分ける。
- 挿入直後は macOS がまだ回転中で「未挿入」と返るため、Swift 側は DiskArbitration（`IOCDMedia` かつ Whole のみ）で挿入を検知し、1.5 秒待って読み込み、未挿入・使用中の間は 2・3・4 秒で再試行する（計約 10 秒）。ポーリングは採らない（常時 cdparanoia を起動するのは重い）。
- 画面を開いていないときは古い印とトーストのみ。起動時に入っていたディスク（登録直後の再送）は無視。取り込み中・自分の取り出しでは空状態に戻さない。
- 実機未確認: 実際の挿入でコールバックが来ること（説明辞書の仮定）。

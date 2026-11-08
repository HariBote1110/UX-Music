# P4-K6：新 API の Mac アプリを本番データで実用にする

## わかったこと（2026-11-08）

- このブランチの Mac アプリは一度も起動して使われていない。確かめたのはビルドとテストだけ。
- 本番データ（旧 JSON 14 個、`Playlists/*.m3u8`、`Artworks/`）の複製で新 runtime を起動した。
  - 結果：旧 `GetLibrarySongs` は 890 曲を返した。契約の `listTracks`・`listAlbums`・`listPlaylists` は 0 件だった。
  - Mac は旧の曲 id を `replaceQueue` に渡しているが、`invalid_request`（`Unknown track`）で拒否される。**このままでは曲を再生できない。**
- 旧データを契約の collection に変える `internal/migration`（`Migrator.Apply`）はできている。ただし製品からは呼ばれていない。README §5 で「データ変換の有効化」を Phase 5 に置いていたためである。
  - 旧の曲 id はそのまま track id にする。プレイリスト（m3u8）・artwork・再生履歴・設定も変換する。
- `internal/store` は保存のたびに旧 JSON を書き直す（mirror）。そのため、旧アプリと同じデータフォルダを共有すると、互いの形式を書き換え合う。

## 決めたこと（ユーザー、2026-11-08）

- **切替を前倒しする**：データ変換を Phase 5 から前に出す。Mac のライブラリ操作も契約に移す。変換したあとは契約が正で、旧から新へ自動で反映し続ける仕組みは作らない。
- **試用はコピーで行う**：本番フォルダを別フォルダに複製し、新アプリはそちらを使う。`/Applications` の旧アプリはそのまま使える。

## 単位

1. **K6-1（Go）起動時の一回変換**：runtime の起動で、`Migrations` に印がなく、旧 `library.json` があれば `Migrator.Apply` を一度だけ走らせる。
   - backup はデータフォルダ内の `migration-backup/` に置く。
   - 印があれば何もしない。旧 JSON は mirror で変わるため、`Apply` をもう一度呼ぶと「input differs」で失敗するからである。
   - 変換に失敗したら起動を失敗にし、原因を log に出す。半端な状態で起動しない。
   - 受入：fixture の旧データで、次がすべて成り立つこと。
     - 起動のあと、旧 id で `getTrack` と `replaceQueue` が通る。
     - その曲の media（file）が解決できる。
     - m3u8 のプレイリストが `listPlaylists` に出る。
     - 同じ root で契約のライブラリ scan を走らせても、曲が二重にならない。
     - 二度目の起動で何も変わらない。
2. **K6-2 以降（Mac）ライブラリ系を契約へ**：次の操作を、旧 channel から契約の operation に移す。各操作の対応表は K6-1 のあとで作る。
   - 一覧（曲・アルバム・プレイリスト・再生回数）
   - 走査と追加
   - 削除
   - プレイリストの作成・改名・削除・追加。名前ではなく id で扱う。title 一致での照合もやめる。
   - 情報の編集
   - 歌詞
   - artwork
   - コレクションの shuffle 設定
3. **試用の手順**：本番フォルダを複製し、`UXM_USER_DATA_PATH` で複製を指して起動する script を作る。
4. **実機での確認**：再生、曲送り、キュー、プレイリスト、ノーマライズ、YouTube。

## 後に回すもの

- YouTube の音声 tap（D013・D014）は、実機で音が出るかを見てから扱う。
- Sync・LAN・MTP・CD 取込は、Mac 単体の実用には要らないので後に回す。
- iOS・Watch・TV も後に回す。

## 契約の追補 K7（2026-11-08 の調査から）

- **K7-1**：旧 `Lyrics/` フォルダの歌詞も、一回の変換に含める。今の変換は JSON・m3u8・Artworks しか読まないので、このままでは歌詞約 246 件が失われる。
  - 曲との突き合わせは旧と同じ規則で行う。音声のパスの stem、次に表題。`_` は空白とみなす。`.lrc` を `.txt` より、`.ja.lrc` を `.ja.txt` より先に取る。
- **K7-2**：二つの欄を足す。
  - `LyricsDocument`・`LyricsUpdate` に `translationFormat`（lrc・plain）を足す。旧の `.ja.lrc` と `.ja.txt` の区別に当たる。
  - `TrackMetadataPatch` に `albumTitle` を足す。アルバム名を文字で編集するためのもので、アルバムは見つかればそれを使い、なければ作る。
- **K7-3**（次）：
  - `YouTubePlaylistImportResult` に `playlistId`・`playlistTitle` を足す。項目に `title` を足す。既存の曲もプレイリストに入れ、`updatedCount` で数える（旧の挙動に戻す）。
  - おすすめ（`PlaylistRecommendation`）に `title`・`description` を足し、Go が決める。「%s の特集」のように中身で変わる表題がある。
- 契約は変えずに扱えるもの：
  - 歌詞の保存は `putLyrics`、ドロップは `grantDroppedFiles`→`importLyrics` で行う。
  - 年は `releaseDate`（PartialDate）で扱う。
  - 画像の差し替えは `importLocalFiles`（artwork）のあと `updateTrackMetadata`（artworkId）で行う。
  - 情報の編集の結果は、Job の項目（`MetadataUpdateItemResult`）から読む。
  - YouTube の登録は `resolveYouTube`→`registerYouTube` で行う（公式の埋め込みだけ）。
- 設定：契約に足すものはない。
  - `analysedQueue.enabled` は `playback.selectionPolicy` に当てる。
  - `cdRipFormat` は `import.discEncoding.format` に、`cdRipMode` は paranoia を secure として当てる。
  - `hiddenDeviceIds` は `platform.hiddenOutputIds` に、音量は `playback.defaultVolume` に当てる。
  - `visualiserMode`・`gridDensity`・`enableEasterEggs` は表示だけの好みなので、Mac の UserDefaults に置く。
  - `importMode`・`decayDays`・`youtube*` は旧 Go でも使われていなかったので、移さない。
- 失うもの：YouTube の字幕を LRC にする機能。非公式の取得に頼っていたので、方針どおりなくす。

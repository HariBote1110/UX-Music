# メタデータ編集 設計書（第 4 弾 4-E）

作成: 2026-10-24。前提は `markdown/native-mac-wave4-plan.md` §4（「新機能として作る」）。

## 1. 現状

- **Go にタグを書く処理はない。** 読み取りは `github.com/dhowden/tag`（`internal/scanner/scanner.go`）で、読むだけ。ライブラリ（`library.json`）の値を書き換える API もない。例外は、アルバム単位のアートワーク差し替え（`SelectAndChangeAlbumArtwork`）と曲順（`SaveAlbumSongOrder`）だけ。
- **Web 版（Wails）の編集画面は使えない。** モーダル（`src/renderer/js/features/edit-metadata.ts`）は残っているが、開く手段も、保存先の Go の処理もない。Electron 時代は mp3 だけ `node-id3` で書いていた。
- **再スキャンでは、外で書き換えたタグが取り込まれない。** `mergeScannedSong` は、値が空か代替値（ファイル名・「Unknown …」）のときしか上書きしない。

## 2. 方針

1. **ファイルのタグとライブラリの両方を書き換える。** ファイルが正本で、ライブラリはそれに合わせる。書き込めない曲（YouTube・WAV など、§4）はライブラリだけを書き換え、画面にそう出す。
2. **曲の `id` と `path` は変えない。ファイルの名前も場所も変えない。** 再生回数・ラウドネス・プレイリスト・歌詞・LAN の `/v1/remote/file` は、`path` や `id` で曲を見分けている。名前を変えると、これらが全部切れる。アーティストやアルバムを直しても、ファイルは元のフォルダに残す（§7 の未決事項）。
3. **書き込みは「一時コピーに書く → 読み直して確かめる → 元のファイルと差し替える」。** 途中で失敗しても元のファイルは壊れない。再生中の曲でも、macOS では差し替えた後も古い中身を読み続けるので安全（Phase 0 で確認する）。
4. **状態の正本は Go。** Swift は編集画面を出し、変えた項目だけを Go に渡す。

## 3. タグの書き込み方式

| 方式 | 対応形式 | 長所 | 短所 |
|---|---|---|---|
| **A. go-taglib（TagLib の WebAssembly 版、`go.senan.xyz/taglib`）** | mp3・FLAC・m4a（AAC/ALAC）・Ogg・Opus など TagLib が扱う全形式 | cgo 不要（wazero で動く）。Windows の Wails 版でもそのまま使える。ファイルをその場で書き換える。アートワークの読み書きもある（`WriteImage`）。wasm は約 380 KB | LGPL-2.1 の wasm を同梱する（libusb と同じ扱いで、ライセンス一覧に足す）。wazero の起動コストとメモリ量は実測が要る。依存の wazero が擬似バージョン |
| B. ffmpeg で `-map 0 -c copy -metadata` してから差し替え | ffmpeg が扱う形式 | 今の依存の範囲で済む | ffmpeg は同梱しておらず、ないと使えない。ファイル全体を書き直す。独自のフレームや atom が落ちることがある |
| C. 形式ごとの純 Go ライブラリ（id3v2・go-flac など） | mp3・FLAC くらい | 依存が小さい | m4a・Ogg を書けるまともなライブラリがない |
| D. TagLib を cgo で静的リンク | 全形式 | 最も完全 | C++ のビルドを c-archive と Windows に持ち込むことになる |

**A を採る。** 対応形式が広く、ビルドに C++ を持ち込まずに済み、Mac 版と Windows（Wails）版の両方で使えるため。採否は Phase 0 の結果で最終判断し、だめなら D に切り替える。

## 4. 編集できる項目と対象

- **項目:** 曲名、アーティスト、アルバム、アルバムアーティスト、年、ジャンル、トラック番号／総数、ディスク番号／総数、作曲者、アートワーク（差し替え・削除）。歌詞は既存の LRC／TXT の仕組みに任せ、ここでは扱わない。
- **一度に編集できる範囲:** 1 曲、複数の曲（選択した曲）、アルバム全体。複数の曲で値が違う項目は「複数の値」と表示し、触らなかった項目は書き換えない。
- **形式ごとの扱い:**

| 対象 | タグ | ライブラリ |
|---|---|---|
| mp3・FLAC・m4a・Ogg/Opus | 書き換える | 書き換える |
| WAV | 書き換えない（dhowden/tag が WAV のタグを読めず、再スキャンで読み戻せない） | 書き換える |
| YouTube の曲 | ファイルがない | 曲名・アーティストなど表示用の値だけ書き換える |
| リモート（UX Sync）の曲 | 相手のファイルなので触れない | 編集できない（メニューに出さない） |

## 5. Go の API（案）

```go
// 変えた項目だけを渡す。値が nil の項目は変えない。"" は消す。
func (a *App) UpdateSongMetadata(req SongMetadataUpdate) (SongMetadataResult, error)

type SongMetadataUpdate struct {
    SongIDs []string          `json:"songIds"`
    Fields  map[string]*string `json:"fields"`  // title, artist, album, albumArtist, year, genre, trackNumber, trackTotal, discNumber, discTotal, composer
    Artwork *ArtworkChange    `json:"artwork"` // {mode:"replace", path} | {mode:"remove"} | nil
}

type SongMetadataResult struct {
    Updated   []string               `json:"updated"`   // ファイルとライブラリの両方を書き換えた曲
    LibraryOnly []string             `json:"libraryOnly"` // ライブラリだけ書き換えた曲（WAV・YouTube）
    Failed    []SongMetadataFailure  `json:"failed"`    // {songId, title, error}
}

// 編集画面の初期値。ファイルのタグを読み直し、ライブラリの値と食い違えば知らせる。
func (a *App) GetSongMetadata(songIDs []string) (SongMetadataSnapshot, error)

// 外で書き換えたタグを、ライブラリに取り込み直す（今の再スキャンではできない）。
func (a *App) ReloadSongTagsFromFile(songIDs []string) (SongMetadataResult, error)
```

- **書き込みの手順（曲ごと）:**
  1. 同じフォルダに一時コピーを作る。
  2. go-taglib で書く。
  3. dhowden/tag で読み直して、書いた値になっているか確かめる。
  4. 元のファイルと差し替える（rename）。
  5. ライブラリの項目を更新し、保存する。
- **アートワーク:** 既存の `PersistArtworkBytes` で `Artworks/` に保存し、編集した曲の `artwork` を差し替える。アルバム全体を編集したときは、同じアルバムの曲がすべて対象になる。
- **イベント:** 新設の `song-metadata-changed` {songIds}。Swift の `LibraryStore` と Web は、これを受けてライブラリを読み直す。進捗は `song-metadata-progress` {current, total, title}（多数の曲を編集するとき用）。
- **同時実行:** 編集は 1 件ずつ順番に処理する。CD 取り込みやノーマライズで同じファイルを書いている最中は、その曲を `failed` にする。
- **改訂番号:** 曲に `metadataRevision`（整数）を持たせ、編集のたびに 1 増やす。同期のスナップショットにそのまま載るので、相手の端末が変更に気づける。

## 6. ほかの機能への影響

- **UX Sync:** 照合キー（アーティスト・アルバム・曲名・長さのハッシュ）が変わる。相手の端末では、古い曲が消えて新しい曲が現れる。再生回数は `trackId`（`id`）で送っているので引き継がれる。照合キーは今のまま変えない。
- **アルバムの分け方:** アルバム名で分けているので、アルバム名を変えるとアルバムが移る。これは期待どおりの動き。アートワークの共有キー（`albumArtist---album` のハッシュ）も変わるため、アルバム名を変えたときはアートワークを付け直す。
- **MTP:** 転送済みかどうかはファイル名で判定しているので、影響しない。
- **スマホ（`/v1/remote/songs`）:** 毎回ライブラリから作り直しているので、そのまま反映される。再生中の曲のアートワークは、次に状態を取りにくるまで古いままのことがある。
- **再スキャン:** `id`・`path` が変わらないので、重複はできない見込み。ただし外部フォルダからの取り込み（`importSongsToLibrary` のコピー）で重複しないかは、Phase 0 で確かめる。

## 7. 画面（ネイティブ）

- **入口:** 曲の右クリック「情報を編集...」（1 曲・複数選択）、アルバムの右クリック「アルバム情報を編集...」、⌘I。
- **シート:** 「詳細」タブと「ファイル」タブ（形式・ビットレート・サンプルレート・場所・Finder で表示、読み取りのみ）。
- **値の表示:** 複数の値は「複数の値」と表示する。変えた項目には印を付ける。
- **アートワーク:** ドロップ・選択・削除できる。
- **保存:** 書き込みに失敗した曲は、曲ごとに理由を出す。WAV・YouTube の曲は「この曲はファイルのタグを書き換えられないため、UX Music の中だけで変更します」と出す。
- **Web 版（Wails）:** 今回は Go の API だけを用意し、画面は作らない（保守モードのため）。

## 8. 段取り

1. **Phase 0（研究、`metadata_research/`）:**
   - go-taglib を c-archive に入れてビルドできるか。
   - 起動時間とメモリ量（常駐メモリが増えないか）。
   - 形式ごとの書き込み → dhowden/tag での読み戻し（日本語・複数アーティスト・アートワーク）。
   - m4a の独自 atom や ReplayGain が残るか。
   - 再生中のファイルを差し替えたときの挙動。
   - 外部フォルダから取り込み直したときに重複しないか。
   - 合格しなければ方式 D に切り替える。
2. **Phase 1（Go、Codex）:** §5 の API。テストは一時フォルダで行い、各形式のサンプルは生成する。
3. **Phase 2（Swift、Sonnet）:** §7 の画面。Go の API の形を先に固め、Phase 1 と並行して作る。
4. **Phase 3（確認）:** 作業用のライブラリで、各形式を編集 → 再生・同期・スマホでの表示を確かめる。ユーザーの実機で最終確認する。

## 8.1 Phase 0 の結果（2026-10-25）

- **方式 A（go-taglib v0.15.0）を条件付きで採用。** 詳細は `metadata_research/notes/go-taglib-verdict.md`・`in-app-memory.md`。
- 書き込み対象は mp3・FLAC・m4a（AAC／ALAC）・Ogg Vorbis・Opus。WAV はライブラリのみ。m4a のジャケット削除は、読み取り側を直すまで出さない。
- 書いたあとは go-taglib と dhowden/tag の両方で読み直して確かめる（mp3・WAV は壊れたファイルでも成功が返るため）。
- 番号の形式: mp3／m4a は `3/12`、FLAC／Vorbis／Opus は TRACKNUMBER と TRACKTOTAL を分ける。複数アーティストは 1 本の連名文字列で書く。
- **再スキャンの重複を直すこと。** アルバム名やアルバムアーティストを変えてから読み直すと、`importSongsToLibrary` が新しいフォルダへコピーし、曲が 2 件になる。ライブラリの中のファイルはコピーしない。
- メモリ: リンクしただけでは増えない。最初の編集から常駐が増え、裏に回して約 40 秒後で中央値 +12.4 MiB（初回）／+6.5 MiB（キャッシュあり）。そのあと編集を続けても増えない。wazero のランタイムは解放できないので、初期化は最初の編集のときまで遅らせる。Phase 1 で `debug.FreeOSMemory()` の効果を確かめる。

## 9. 決定事項（2026-10-24 ユーザー決定）

1. **ファイルは移さない。** アーティストやアルバムを直しても、ファイルの名前と場所はそのまま。
2. **作曲者は含める。** コメント・BPM・歌詞の埋め込みは対象外。
3. **Web 版（Wails）は Go の API だけ**を用意し、画面は作らない。

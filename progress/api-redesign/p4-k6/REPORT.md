# P4-K6 作業報告

## K6-1：起動時の旧データ一回変換（Go）

### 変えたこと
- `server/apiruntime_legacy_migration.go`（新規）：`migrateLegacyLibrary` を追加。`Migrations` の印がなく、データフォルダに `library.json` があるときだけ `migration.Migrator.Apply` を一度走らせる。backup は `migration-backup/`、secret は `secrets/`（pairing・device と同じ場所）に置く。失敗は `legacy migration: %w` で包んで起動を失敗させる。成功時は issue 数を log に出す。
- `server/apiruntime.go`：`NewAPIRuntime` で repository を得た直後、equaliser の二つの移行より前に呼ぶ。
- `server/apiruntime_settings_migration.go`：`migrateLegacyEqualiser` は印があれば何もしない。変換済みの equaliser を旧 settings で上書きしないため。
- `internal/migration/identities.go`：旧 song type `local`（ローカル曲）を `file` 元として扱う。
  - 理由：旧レンダラーはローカル曲を `type: "local"` で書く（`src/renderer/js/features/*`）。変換側は `file` と型なししか受けず、実データの 990 曲のうち 717 曲が F22 で隔離されていた。これは再生に直結するため、規則の変更が必要と判断した（brief の例外条件）。変更は 4 行。

### コミット（`feature/native-mac-bridge`）
- `8dbfd9a1` test: 起動時変換のテスト 7 件（Red。出力は `red-k6-1.txt`）
- `ccccab97` feat: runtime 起動時に旧データを契約の collection へ一度だけ変換する
- `50f6a794` test: gofmt に揃える（書式のみ）
- `4e92e021` test: song type `local` の曲も変換されることを検証（Red。出力は `red-k6-1-local-type.txt`）
- `04248eb8` fix: 旧データの song type `local` を `file` 元として変換する

テストの fixture は実データの形に合わせた。曲 a・b は `type: "local"`、曲 c は型なし。

### テスト結果（末尾）
- `go vet ./server ./internal/migration`：出力なし（成功）
- `go test -count=1 ./server -run 'LegacyMigration|Migration|Legacy|Equaliser' -v`：`ok ux-music-sidecar/server 17.488s`（25 件 PASS）
- `go test -count=1 ./internal/migration ./internal/libraryjobs ./internal/store`：
  - `ok ux-music-sidecar/internal/migration 6.420s`
  - `ok ux-music-sidecar/internal/libraryjobs 9.419s`
  - `ok ux-music-sidecar/internal/store 1.198s`
- `go test -count=1 ./server`（全体）：`--- FAIL: TestMetadataLibrarySaveFailureRestoresFiles` のみ（既知の失敗）。`FAIL ux-music-sidecar/server 175.341s`。

### 受入項目の結果
1. `listTracks` に旧 id が出る。`getTrack` が通る：PASS。
2. `createPlaybackSession` と `replaceQueue`（旧 id）が通る：PASS。
3. media が実ファイルに解決し、取得したバイト列が一致する：PASS。
4. `listPlaylists` に m3u8 が出る。`listPlaylistEntries` で 2 件が c → a の順：PASS。
5. 再起動で失敗せず、印は 1 件のまま、repository revision が変わらない。library.json を書き換えた後も変換値が残る：PASS。
6. `scanLibrary`（ルート指定なし）の後も曲は旧 id の 3 件のまま：PASS。
   - 注意：テストは曲 id の集合だけを見ている。scan job の status は確かめていない。scan が曲を追加しなかった場合も通る。重複がないことは確かめられたが、scan が実際に走ったことは確認していない。
   - 出典の照合（`libraryjobs` の dedupe 修正）は不要だった。
7. library.json がないフォルダは印なし・エラーなしで起動：PASS。

## 実データ確認（コピーのみ、一回限り）

`~/Library/Application Support/ux-music/` から、トップレベルの `*.json` 14 個と `Playlists/` を scratchpad の複製へコピーし、そこで起動した。Artworks は除外した（brief どおり）。複製は確認後に削除済み。実フォルダには書き込んでいない。

- 変換：成功（`legacy library migrated issues=5183 already_applied=false`）。
- 件数（`listTracks` を全ページ走査）：曲 1820、アルバム 100（最初の 1 ページ分の数えで、全件確認はしていない）、プレイリスト 6。
- 旧 library.json の曲数は 990。残り 830 は `sync-remote-catalog.json` 由来の replica として曲になっている（`replicaProvenance: 830`）。曲として一覧に出るかは K6-2 の前に決める必要がある。
- issue 上位 10（field 別。5183 件のうち）：
  1. F43 missing 767 / F42 missing 767（artwork ファイルが Artworks/ を除外したため無い）
  2. F57 missing 620 / F55 removed 620 / F31 missing 620 / F56 missing 620
  3. F13 invalid 270
  4. F05 ambiguous 255（"Unknown Album"）
  5. F07 invalid 231
  6. F18 invalid 207
  - 上位 10 の残りは省略。
- `replaceQueue` に最初の旧 id（`3030b09b-a835-45f7-9e14-41de6557b5d5`）を渡す：成功。

修正前の複製（`local` の規則が古いまま変換した状態）では曲 373、replaceQueue は失敗していた。この複製は印が残っていたため再変換されなかった。

## Mac（Swift）と Wails（TS）のクライアントが従うべき変更

生成型の変更はなし（`api/generated/**` は触っていない）。
- `replaceQueue` の旧曲 id は、変換後もそのまま track id として通る。

## 本番で確認すること（ホスト）

- 本番フォルダを複製して起動し、再生・曲送り・キュー・プレイリストを実機で確かめる（K6 の受入）。
- ノーマライズ・equaliser：印がある状態では旧 settings からの取り込みを止めているので、移行後の値が正になっているかを見る。
- secret の置き場所：移行の認証情報は `DataDir/secrets` に書いている。pairing と device が同じ形式で読めるかは、認証情報のある旧データでは未確認。
- 830 件の replica 曲を一覧に出すかどうか。
- Artworks を含めた複製で、artwork の F42・F43 が解消するか。
- 旧 `local` 規則の修正前にすでに変換された複製（印つき）は再変換されない。開発中の複製は作り直すこと。

## K7-1：旧 Lyrics フォルダの歌詞を一回限りの移行で取り込む（Go）

### 変更内容
- `internal/migration/legacy.go`：`readInputs` が `Lyrics/` 直下の `*.lrc` と `*.txt` を入力に加える（入力ダイジェストと backup に含まれる）。`Plan` が新しい `p.lyrics()` を呼ぶ。
- `internal/migration/lyrics.go`（新規）：旧アプリと同じ突き合わせ規則を移植した。
  - 候補名は曲のファイルのステム、次にタイトルの順。`_` は空白に置き換え、旧 `internal/lyrics` と同じく禁止文字を `_` にする。最初に当たった候補で止まる。
  - 本体は `<base>.lrc` を優先し、なければ `<base>.txt`（`plain`）。本体が空白のみの場合は候補を飛ばす（旧 `findSongLyrics` と同じ）。
  - 翻訳は `<base>.ja.lrc` を優先し、なければ `<base>.ja.txt`。空白のみの `.ja.lrc` は翻訳なしで探索を止める（旧 `attachJaTranslation` と同じ）。
  - 1 曲につき 1 つの `storage.Lyrics` 文書を作る（`Available: true`、`Revision: "1"`、`Cues: []`）。同じファイルを複数の曲が使う場合は、それぞれに付く。
  - どの曲にも使われなかった `Lyrics/` のファイルは、既存の issue 種別 `missing`、`field: "lyrics"`、`legacyValue: "Lyrics/<名前>"` で記録する。ファイル自体は backup に残る。
- api/**・contract・生成型には触れていない。`internal/lyricsservice` などは変更していない。

### コミット
- `d9ea194a` test: 移行で歌詞ファイルを取り込む規則のテストを追加（`internal/migration/lyrics_test.go`、`server/apiruntime_legacy_migration_test.go`）
- `522caccf` feat: 一度きりの移行で旧 Lyrics フォルダの歌詞を取り込む（`internal/migration/lyrics.go`、`internal/migration/legacy.go`）
- 本レポートの docs コミット（`red-k7-1.txt` を含む）。

### テスト（Red は `red-k7-1.txt` に保存）
- 赤の確認：Lyrics テスト 5 件と server の `TestLegacyMigrationImportsLyricsForGetLyrics` が、歌詞が出ない理由で失敗することを確認した。
- `go vet ./internal/migration ./server`：出力なし（問題なし）。
- `go test -count=1 ./internal/migration -run Lyrics -v`：5 件すべて PASS。
- `go test -count=1 ./internal/migration`：`ok ux-music-sidecar/internal/migration 5.176s`
- `go test -count=1 ./server -run 'Migration|Legacy|Lyrics'`：`ok ux-music-sidecar/server 24.965s`
- 要求された 6 件のうち、(1) パス stem と `.ja.lrc`、(2) タイトル照合、(3) `.lrc` 優先、(4) `.txt` は plain、(5) 未対応ファイルは issue のみで文書なし、(6) getLyrics が本文と翻訳を返す、を確認した。

### 判断したこと・注意
- テスト (2)「ファイル名の `_`」は、旧アプリの規則に合わせて解釈した。タイトルが `Under_Score` の曲は `Under Score.lrc` に当たる。ファイル名が `Under_Score.lrc` の場合は、旧アプリでも当たらない（候補の `_` が空白に変わるため）。
- 旧アプリは macOS のファイルシステム上で大文字小文字を区別せず一致させていた可能性がある。ここでは完全一致のみ。`A.LRC` のような名前は取り込まれず、issue に残る。
- `LyricsSync/` は、このリポジトリの旧アプリのコードには見当たらなかった。`lyrics-sync` は Swift のアライナ CLI と解釈できるもので、曲ごとの歌詞データではないと判断した。取り込んでいない。オーナーの実データで中身を確かめること。

### クライアント（Mac Swift・Wails TS）が従う変更
- なし。API の形は変えていない。ただし歌詞の `cues` は移行時に空になる（下記）。

### 既知の制限（要対応）
- `lrc` の時刻付き `cues` は作っていない。`parseLRC` が `internal/lyricsservice` 内の非公開関数で、この作業では同パッケージに手を入れられなかった。そのため、移行直後の `lrc` 歌詞は本文と翻訳は返るが、時刻による同期表示は効かない。歌詞を一度保存し直すと `cues` が入る。対応策は、lyricsservice に `parse` の公開ラッパーを作るか、移行側で cues を組み立てる（別ユニットで対応を決めること）。

### 本番で確認すること（ホスト）
- オーナーの実データにある約 246 件の歌詞が、移行後に `getLyrics` で返るかを数える。移行の issue（`field: "lyrics"`）の件数も見ること。
- `LyricsSync/` の中身を確認する。
- 大文字小文字の違うファイル名が残っていないかを確認する。
- 移行後の `lrc` 歌詞で同期表示が効かないこと（上の既知の制限）を、UI で確認する。

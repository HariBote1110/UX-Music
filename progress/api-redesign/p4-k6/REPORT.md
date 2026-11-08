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

## K7-2：歌詞の翻訳形式とアルバム名の変更（契約・Go）

### 変更内容
- 契約：`LyricsDocument` と `LyricsUpdate` に任意の `translationFormat`（`lrc` / `plain`）を追加。`TrackMetadataPatch` に `albumTitle`（StringPatch）を追加。`TrackMetadataPatch` の説明に、`albumId` と `albumTitle` を同時に送れないことを書いた。
- 歌詞（`internal/lyricsservice`）
  - `putLyrics` は `translationFormat` を保存する。省略時は保存済みの値を保つ。翻訳を形式なしで設定したときは `plain`。翻訳を消したときは形式も消す。
  - `importLyrics` は翻訳ファイルの拡張子から形式を決める。`.ja.lrc` は `lrc`、それ以外（`.ja.txt` を含む）は `plain`。
  - `getLyrics` は形式を返す。翻訳がなければ項目は出ない。
- 曲（`internal/librarymetadata`）
  - `albumTitle` の `set` は `reloadAlbum` と同じ規則で、タイトルと作者（AlbumArtistText、なければ ArtistText）からアルバムを探す。なければ作る。曲をそのアルバムへ付け、ALBUM タグへ書く。
  - `albumTitle` の `clear` は `albumId` の clear と同じく、アルバムを外す。
  - `albumId` と `albumTitle` を同時に送ると `invalid_request`（受付の時点で判定する）。
  - `GetTrackMetadata` の `writableFields` に `albumTitle` を加えた。

### コミット
- `5c85297f` test: 歌詞の翻訳形式と曲のアルバム名変更の失敗するテストを追加（`internal/lyricsservice/service_test.go`、`internal/librarymetadata/service_test.go`、`red-k7-2.txt`）
- `4d2f65ef` feat: 歌詞の翻訳形式（translationFormat）と曲のアルバム名変更（albumTitle）を契約・実装へ追加（`api/openapi.yaml`、`api/generated/**`、両パッケージの実装）
- 本レポートの docs コミット（このセクションだけを追加）。
- リファクタのコミットはなし。

### テスト
Red（`red-k7-2.txt` に保存）：
- `internal/lyricsservice`：新しいフィールドが無いためビルドに失敗（`undefined: api.LyricsUpdateTranslationFormat` など）。
- `internal/librarymetadata`：`albumTitle` の 4 件がすべて失敗（アルバムが変わらない、タグが書かれない、`invalid_request` にならない）。

Green（最後の実行）：
- 生成器を二回実行。二回目で `api/` に差分なし（`.build` を除く）。
  - 実行：`npm_config_offline=true go run -C tools/apigen . generate`（二回）
- `go test -C tools/apigen -count=1 ./...`
  - 末尾：`ok  	ux-music/tools/apigen	11.449s`
- `go vet ./internal/... ./server`：終了コード 0、出力なし。
- `go test -count=1 ./internal/lyricsservice ./internal/librarymetadata`
  - 末尾：`ok  	ux-music-sidecar/internal/lyricsservice	3.974s` / `ok  	ux-music-sidecar/internal/librarymetadata	10.780s`（gofmt 後の再実行）
- `go test -count=1 ./internal/lyricsservice ./internal/librarymetadata ./internal/contracttest ./api/...`
  - 末尾：`ok  	ux-music-sidecar/internal/contracttest	348.956s` / `ok  	ux-music-sidecar/api/fixtures	0.380s`。`api/generated/go` と `api/generated/registry` はテストファイルなし。
- 生成器の fixture は追加しなかった。生成器と contracttest の要求を満たしていた。

### 判断したこと・注意
- 翻訳が `.ja.srt` や `.ja.vtt` のとき、形式は `plain` にした。契約の列挙は `lrc` と `plain` だけで、翻訳は位置で合わせるため。
- `translationFormat` だけを送り、翻訳が無い（または消した）ときは無視した。エラーにはしていない。
- `albumTitle` の `set` で値が空文字のときは `clear` と同じ扱い（`reloadAlbum` の規則と同じ）。
- 既存アルバムは、大文字小文字や前後の空白を除いて一致したものを使う。そのためタグには、依頼の文字列ではなく保存済みアルバムのタイトルを書く。GetTrackMetadata の比較が食い違わないようにするため。
- `albumTitle` と `WriteTags: false`（またはファイルなし）のときは、ライブラリだけ更新し、タグは書かない。既存の albumId と同じ。
- 実装のコミットで、テストに二点の修正を入れた。
  - fixture の `t2` は書けないトラック（`Writable: i != 2`）なので、「既存アルバムの再利用」のテストは書けるトラック `t1` で行うよう直した。
  - patch ごとに一意な RequestID を使うようにした。同じ本文の patch が前の receipt と衝突していたため。
  - いずれも Red のテストの前提の誤りを直したもの。振る舞いの期待値は変えていない。
- `internal/migration/**`、`UX-Music-Mac/**`、`src/renderer/**`、`UX-Music-Mobile/**`、`go.mod`、`go.sum`、`p4-k6/decisions.tsv`、`p4-a1/wails-generation-data/` には触れていない。

### クライアント（Mac Swift・Wails TS）が従う変更
- `LyricsDocument.translationFormat`（任意、`lrc` / `plain`）と `LyricsUpdate.translationFormat`（任意）が増えた。翻訳を時刻で合わせるか位置で合わせるかは、この値で決める。
- `TrackMetadataPatch.albumTitle`（任意、StringPatch）が増えた。`albumId` と同時に送ってはいけない（`invalid_request`）。
- `writableFields` に `albumTitle` が加わった。
- 生成型は `api/generated/go`、`api/generated/ts`、`api/generated/swift` に入っている。Swift と TS のビルドは、この作業では実行していない。

### 本番で確認すること（ホスト）
- 実際の `.ja.lrc` と `.ja.txt` を取り込み、Mac の歌詞表示で翻訳が時刻どおり（lrc）、または行の位置どおり（plain）に合うかを確認する。
- 実際のファイル（FLAC、MP3、M4A）に `albumTitle` を設定し、ALBUM タグが書かれ、再読み込みで同じ値に戻るかを確認する。
- 既存のアルバムと大文字小文字だけ違うタイトルを設定したとき、アルバムが増えず、タグが保存済みのタイトルになることを確認する。
- Mac の Swift と TS の生成型が、この契約の変更でビルドできることを確認する。

## K7-2b：移行した歌詞の時刻付きカードと翻訳形式（Go）

### 変更内容
- 移行（`internal/migration/lyrics.go`）の歌詞は、保存時と同じ解析（`lyricsservice.ParseCues`）で cues を作る。K7-1 の既知の制限（移行直後の lrc は時刻同期が効かない）を解消した。
- 翻訳の `translationFormat` を拡張子から決める。`.ja.lrc` は `lrc`、`.ja.txt` は `plain`。
- `lyricsservice.ParseCues` を公開した。中身は既存の `parse` の呼び出しだけ。

### コミット
- `d3683cef` test: 移行した歌詞の時刻付きカードと翻訳形式の失敗するテストを追加（`internal/migration/lyrics_test.go`、`server/apiruntime_legacy_migration_test.go`、`red-k7-2b.txt`）
- `d753047d` feat: 移行した歌詞に putLyrics と同じ時刻付きカードと翻訳形式を付ける（`internal/lyricsservice/formats.go`、`internal/migration/lyrics.go`）
- 本レポートの docs コミット（このセクションだけを追加）。

### テスト
Red（`red-k7-2b.txt` に保存）：
- migration：cues が空（`cues=[]`）、`translationFormat=<nil>`。
- server：`migrated cues [] differ from putLyrics cues [{... Line A} {... Line two}]`。

Green（最後の実行）：
- `go vet ./internal/... ./server`：終了コード 0、出力なし。
- `go test -count=1 ./internal/migration ./internal/lyricsservice`
  - 末尾：`ok  	ux-music-sidecar/internal/migration	5.286s` / `ok  	ux-music-sidecar/internal/lyricsservice	5.180s`
- `go test -count=1 ./server -run 'Migration|Legacy|Lyrics'`
  - 末尾：`ok  	ux-music-sidecar/server	20.432s`

### 判断したこと・注意
- 移行の文書と putLyrics の文書は、`revision` だけが違う。移行は "1" を使い、putLyrics はリポジトリの revision を使う。cues・形式・翻訳・翻訳形式は同じ。
- 時刻付き LRC が解析できないときは、本文を残し cues は空にする。issue（`field: "lyrics"`、`kind: "invalid"`）を記録する。putLyrics なら拒否される入力なので、この扱いは移行だけの判断。
- `api/**` と `UX-Music-Mac/**` には触れていない。`server/app_sync_*_test.go` の gofmt 指摘は、この作業と無関係の既存の差分（未編集）。
- `internal/migration/**` は K7-1 のワーカーが終えた後に編集した（指示どおり）。

### クライアント（Mac Swift・Wails TS）が従う変更
- API の形は変わらない。移行した歌詞は `cues` と `translationFormat` を持つようになる。

### 本番で確認すること（ホスト）
- 所有者の実データを複製して移行し、約 246 件の lrc 歌詞が同期表示されるかを確認する（再保存なしで効くこと）。
- 翻訳が `.ja.lrc` のものは時刻で、`.ja.txt` のものは位置で合うことを確認する。
- 壊れた lrc があれば、移行の issue に `invalid` として出ているか確認する。

## K7-3：YouTube 取り込み結果と「あなたへのおすすめ」の見出し（Go・契約）

### 変更内容
- `YouTubePlaylistImportResult` に必須の `updatedCount`・`playlistId`・`playlistTitle` を追加。レガシーの挙動を戻し、既に Track 登録済みの動画はプレイリストへ順番どおり追加して `updatedCount` に数える（`importedCount` にも `skippedCount` にも入れない）。同じ YouTube プレイリスト内の重複は従来どおり `duplicate` でスキップ。
- `YouTubeImportItemResult` に任意の `title` を追加。提供元が曲名を返すときは、スキップされた項目にも入れる。
- `PlaylistRecommendation` に必須の `title` と任意の `description` を追加。レガシーの文言（`server/situation_playlists.go`）をそのまま使い、選ばれた値（アーティスト名・ジャンル・年代）を見出しに入れる。`most_played` の代替は「最近再生した曲」。`analysed` は新規扱いで、見出し「あなたへのおすすめ」・説明「あなたの再生傾向から選んだおすすめの曲」（レガシーに対応なし）。
- `rediscover` は種別が `analysed` のままだが、見出しは従来どおり「聴き返したい曲」。
- 既存の取り込みテスト（`flows_test.go`）の期待値を新しい挙動に合わせた：`skippedCount` 4→3、`updatedCount` 1 を追加、プレイリストの項目数 1→2。
- 取り込み処理の `prepareBatch` にあった「既存は duplicate」の分岐を削除（同一プレイリスト内の重複は `seen` で先に弾いているため）。
- 生成は `tools/apigen` のみ。`api/generated/**` は手で編集していない。

### コミット
- `d3098f4a` test: YouTube取り込みの更新件数・順序と推薦の見出しの失敗するテストを追加（`internal/officialyoutube/flows_test.go`、`internal/officialyoutube/youtube_import_counts_test.go`、`internal/playlistservice/recommendation_titles_test.go`、`red-k7-3.txt`）
- `95d888a7` feat: YouTube取り込み結果に更新件数・プレイリスト情報・曲名を、推薦に見出しと説明を契約へ追加（`api/openapi.yaml`、`api/generated/**`、`internal/officialyoutube/jobs.go`、`internal/playlistservice/recommendations.go`）
- `a674aa53` test: 取り込み結果のフィクスチャに更新件数・プレイリスト情報を追加（`api/fixtures/union-JobResult-7.json`、`tools/apigen/ts/test/fixtures.ts`）
- 本レポートの docs コミット（このセクションだけを追加）。

### テスト
Red（`red-k7-3.txt` に保存）：
- `go test -count=1 ./internal/officialyoutube ./internal/playlistservice`
  - 末尾：`FAIL	ux-music-sidecar/internal/officialyoutube [build failed]` / `FAIL	ux-music-sidecar/internal/playlistservice [build failed]`（`UpdatedCount`・`PlaylistId`・`Title` などが未定義）。

Green（最後の実行）：
- `go test -count=1 ./internal/officialyoutube ./internal/playlistservice ./internal/contracttest ./api/...`
  - 末尾：`ok  	ux-music-sidecar/internal/officialyoutube	12.518s` / `ok  	ux-music-sidecar/internal/playlistservice	1.944s` / `ok  	ux-music-sidecar/internal/contracttest	480.418s` / `ok  	ux-music-sidecar/api/fixtures	0.476s`
  - contracttest は feat の時点で通過。その後の変更はフィクスチャ 1 件（`union-JobResult-7.json`）だけで、フィクスチャ側の確認は下の 2 つで行った。
- `go vet ./internal/officialyoutube ./internal/playlistservice ./internal/contracttest ./api/... ./server`：終了コード 0、出力なし。`./internal/...` 全体は実行していない。
- `npm_config_offline=true go run -C tools/apigen . generate` を 2 回：2 回目で差分のハッシュが変わらないことを確認（冪等）。
- フィクスチャ更新前の `go test -C tools/apigen -count=1 ./...` は 2 件失敗（`TestContractCompleteness`：`union-JobResult-7.json` に `updatedCount` が無い、`TestFixtureRoundTrip`：`tools/apigen/ts/test/fixtures.ts` の型不一致）。フィクスチャを直した後の再実行：`ok  	ux-music/tools/apigen	12.026s`
- 再実行：`ok  	ux-music-sidecar/api/fixtures	0.321s` / `ok  	ux-music-sidecar/internal/officialyoutube	11.365s` / `ok  	ux-music-sidecar/internal/playlistservice	1.754s`

### 判断したこと・注意
- 既存の取り込みで Track 登録済みの動画を、従来どおり「重複」として数えず、プレイリストへ追加して `updatedCount` に数える。これは指示どおり。
- `analysed` の見出しは一つだけ。`rediscover`・`artist_spotlight`・`album_deep_cut`・`genre_mix`・`decade_mix` も種別は `analysed` だが、それぞれレガシーの見出しを使う。
- 作業ツリーには `UX-Music-Mac/**` の変更（別ワーカーによるもの）が残っている。今回のコミットには含めていない。`progress/api-redesign/p4-a1/wails-generation-data/` も触っていない。

### クライアント（Mac Swift・Wails TS）が従う変更
- `YouTubePlaylistImportResult`：`updatedCount`（integer）・`playlistId`（PlaylistId）・`playlistTitle`（string）が必須。`importedCount` の意味は「新規に登録した Track 数」に変わる（既存の Track を含まない）。
- `YouTubeImportItemResult`：`title`（string、任意）を追加。
- `PlaylistRecommendation`：`title`（string、必須）と `description`（string、任意）を追加。Mac は見出しと説明を表示に使い、種別や ID から文言を組み立てないこと。
- 生成物の変更先：`api/generated/go/types.gen.go`、`api/generated/swift/Sources/UXMAPITypes/*`、`api/generated/ts/schema.d.ts`、`api/generated/registry/*`、`api/generated/c/*`（ヘッダの SHA-256 も変わる）。

### 本番で確認すること（ホスト）
- 既に登録済みの動画を含む公式 YouTube プレイリストを、既存のプレイリストに取り込む。`updatedCount` が増え、プレイリストに登録済みの曲も順番どおり入ることを確認する。
- 取り込み結果の画面で、曲名（`title`）がスキップされた項目にも出ることを確認する。
- 推薦一覧で、各項目に見出しと説明が出ること（特に `artist_spotlight`・`genre_mix`・`decade_mix` の選ばれた値）、「あなたへのおすすめ」が出ることを確認する。
- Mac の Swift と TS の生成型が、この契約の変更でビルドできることを確認する。

## K8-1：Mac がアートワークをコントラクト経由で読む（停止報告）

### 結論
実装とテストには入らず停止した。ブリーフの停止条件（契約が `file` URL を禁じている、かつ経路を区別する層がない）に当たるため、新しい仕組みは作っていない。コードも契約も変更していない。

### 確認した事実
- `api/openapi.yaml` の `MediaLease.url` は `OriginRelativeURL`（`api/openapi.yaml:10674` 付近、`pattern: ^/[^/].*$`、説明「pinned HTTPS origin に対して解決する」）。`file://` URL は契約上不正であり、ブリーフの「`url` が format uri なら可」の前提が成り立たない。
- `internal/media/service.go` の `resolveMedia`（174 行付近）は `resource` の kind を `track` と `asset` しか処理しない。`artwork` は `default` 分岐で `apicore.InvalidRequest()` になる。つまり、アートワークを `resolveMedia` で解決する経路はそもそも存在しない。
- `MediaReady` は `assetId`・`renditionId`・`sha256`・`profile` が必須。`ArtworkRef` は `artworkId` だけを持つ。アートワークが asset を持つかは未確認で、`MediaReady` をそのまま流用できるかは判断できない。
- 経路の区別について：`application.Caller` には `Transport` があるが、`server/apiruntime_playback.go` の `ResolveMedia` 経路では `Caller` の組み立て時に transport が入っているか確認していない。bridge（`internal/nativebridge/core.go:226`）と Wails（`internal/wailsapi/facade.go:61`）はどちらも `apicore.LocalPrincipal()` を使うため、Principal だけでは区別できない。

### 判断を求める点（ホスト・設計側）
- 案 A：`MediaLease.url` の pattern を拡張して `file://` を許す。契約変更になり、LAN・Wails を含む全 transport が file URL を受け得る。bridge 限定にするには transport を契約か解決層に持ち込む必要がある。
- 案 B：アートワーク専用の operation（例：bridge のみの `readArtwork`、または既存 `GetArtworkFilePath` 相当の契約化）を追加する。`MediaLease` を変えずに済むが、operation の追加は契約変更。
- 案 C：`api/README.md:38` の方針どおり、bridge の `uxm_invoke` に byte stream adapter を入れる。Swift 側の実装が必要で、ブリーフの範囲外。

Go 側でどれを選んでも、先に「アートワークの解決を `resolveMedia` に載せるか、別 operation にするか」と「lease の url をどう表すか」を決める必要がある。

### 変更
- コードとテストの変更：なし。`red-k8-1.txt` も作っていない（Red に至っていない）。
- コミット：このレポートの追記のみ。
- 未接触：`UX-Music-Mac/**`、`api/generated/**`、`api/openapi.yaml`、`go.mod`/`go.sum`、`progress/api-redesign/p4-a1/wails-generation-data/`。

## K8-2：Mac のアートワーク読み取り（Go 側）

### 結論
- `resolveMedia` が `ArtworkRef` を解決するようになった。インポート済みと移行済みの両方に対応し、未知の ID は `not_found`。
- bridge に同期バイト読み取り `uxm_read_media`（C ABI）を追加した。Go 側と C ヘッダのみで、Mac 側は触っていない。
- OpenAPI 契約、Go / Swift / TS の生成型、LAN・Wails の挙動は変更していない。

### 変更
- `internal/media/service.go`：`resolveMedia` に `artwork` 分岐を追加した。`asset` 分岐の本体は `resolveAsset` に切り出し、両者が同じ経路で `MediaReady` を返す。`artworkAsset` は ArtworkDescriptor を ArtworkId で引き、無ければ descriptor を走査して ArtworkId が一致するものを探す（移行データ用）。original rendition の AssetId を返す。
- `internal/nativebridge/read_media.go`（新規）：`Core.ReadMedia`。readMedia を dispatcher 経由で local principal・bridge transport として実行し、`http.ServeContent` で rendition 全体または単一 Range を返す。32 MiB を超える応答は `payload_too_large`。`SetByteSource` で byte source を注入する。
- `internal/nativebridge/core.go`：Options に `Bytes` を 1 行追加。
- `api/abi/uxm_abi.h`：`int32_t uxm_read_media(const uint8_t *requestJson, uint64_t length, uxm_buffer_t *result);` を追加。`api/generated/c/uxm_abi.h` は generator が写した（差分は 6 行のみ）。
- `cmd/uxcore/abi_v2.go`：`uxm_read_media` の export と Go 側の `readMediaBody`。`v2Start` で `v2.core.SetByteSource(runtime.Media.ByteSource())` を呼ぶ。
- テスト：`internal/media/artwork_test.go`、`internal/nativebridge/read_media_test.go`、`cmd/uxcore/read_media_abi_test.go`。

ABI の規約：成功は `UXM_OK` で result に本文。失敗は `UXM_FAILED`（非 0）で result に ApiError JSON。容量不足は既存どおり `UXM_BUFFER_TOO_SMALL` で `length` に必要量を入れ、呼び出し側は長さを問い合わせてから再呼び出しする。

### コミット
- `d24a8d46` test：失敗テスト（media 3 件は artwork が invalid_request で失敗、nativebridge は未実装のためコンパイル失敗）。raw 出力は `progress/api-redesign/p4-k6/red-k8-2.txt`。
- `fce19d11` feat：resolveMedia のアートワーク解決。
- `c4e46f98` feat：uxm_read_media ABI。`cmd/uxcore` のテストはこのコミットに含む（red 先行ではない）。
- 本レポートの docs コミット。

### テストコマンドと出力の末尾
- `go test -count=1 ./internal/media ./internal/nativebridge ./cmd/uxcore`
  ```
  ok  ux-music-sidecar/internal/media 3.971s
  ok  ux-music-sidecar/internal/nativebridge 0.882s
  ok  ux-music-sidecar/cmd/uxcore 28.615s
  ```
- `go test -C tools/apigen -count=1 ./...` → `ok  ux-music/tools/apigen 11.684s`
- `go vet ./internal/... ./cmd/... ./server` → 出力なし（成功）。`gofmt -l` も出力なし。
- generator を 2 回実行：2 回目で差分なし。api/generated で変わったのは `c/uxm_abi.h` のみ。
- C harness `bash cmd/uxcore/ctest_v2/run.sh`（rc=0）
  ```
  ABI symbols: legacy=14 v2=16 union=30 OK
  C layout: all sizeof/alignof/offsetof match layout.golden.json
  C harness: N=1200 accepted=72 completed=72 rejected=1128; holder/clock/FFT/dialog-accept/dialog-cancel/cancel/late-result/exactly-once/barrier OK
  ```

### 生成型の変更（Mac・Wails が従うこと）
- Go / Swift / TS の生成型は変更なし。OpenAPI も未変更。
- C ABI に関数が 1 つ増えた：`uxm_read_media`。Mac は生成ヘッダ経由で取り込むため、そのまま見える。
- 入力は ReadMediaRequest の JSON：`path.id` は asset の ID、`path.renditionId` は lease の renditionId（`original`）、`query.lease` は `MediaLease.url` の `lease` クエリの値、`headers.Range` は任意（`bytes=a-b`）。
- `ArtworkRef` の `MediaReady` は asset resource と同じ形（assetId、renditionId = original、lease）。

### ホストで確認すること
1. Mac から `uxm_read_media` を呼び、アートワーク原本のバイト列が一致するか。Go テストは Core と Go 側の glue まで。C からの実呼び出しは追加していない（cgo は `_test.go` で使えないため）。
2. Range は単一区間のみ。複数区間は全体を返す（HTTP router と同じ）。`If-None-Match` と `If-Range` は転送しない。成功時は 200 と 206 を区別できないため、長さで判断する。
3. 32 MiB 超は `payload_too_large`。同期呼び出しなので音声 original の読み出しには使わない（転送は HTTP / stream）。
4. 同期 ABI は読み取りのたびに readMedia を 2 回 Open する（headers 用と bytes 用）。副作用はないが、大きな rendition では無駄がある。

### 残課題（ホスト判断）
- `internal/migration/identities.go:424`：移行は ArtworkDescriptors を track ID でキーしている。契約の `ArtworkId → ArtworkDescriptor` と不一致。本ブリーフの編集許可外のため未修正。移行側で ArtworkId キーに直せば、media の走査フォールバックは不要になる。現状は未解決 ID ごとに descriptor 全件を走査するため、大きなライブラリでは遅くなりうる。
- スキャナ（`internal/scanner`）は descriptor を作らない。descriptor を作るのは `importLocalFiles(artwork)` と移行だけ。スキャンだけで取り込んだアートワークは `not_found` になる。
- `api/abi/uxm_abi.h` は編集許可リストに無いが、生成ヘッダの元そのもの（generator が `api/abi` から `api/generated/c` へ写す）。`tools/apigen` に ABI テンプレートは無いため、ここを編集した。
- Mac worker の歌詞コミット（`951e8e0e`、`733f7595`）が同じブランチに入った。本作業の pathspec コミットには含めていない。`UX-Music-Mac/**` には触れていない。

## K8-3：移行の descriptor キーと、スキャンの埋め込みカバー保存

### 結論
- 移行は ArtworkDescriptors を ArtworkId キーで書くようになった。共有する asset と descriptor は一度だけ書く。media の走査フォールバックは削除し、鍵引きのみ。
- ライブラリのスキャン（scanLibrary・importLocalFiles(track)）は、埋め込みカバーを artwork として保存し、トラックとアルバムから参照する。カバーの無いトラックは artwork を持たない。
- UX-Music-Mac/** と api/openapi.yaml には触れていない。

### 1. 移行の descriptor キー（Red → Green）
- コミット：`a7534561` test（Red、raw 出力は `progress/api-redesign/p4-k6/red-k8-3a.txt`）、`71beb59f` fix（Green）。
- `internal/migration/identities.go`：`ArtworkDescriptors` を `artworkID` で書く。Assets と descriptor は `addOnce` で一度だけ書く（同じ画像を共有するトラックで重複エンティティを出さない）。
- `internal/migration/legacy.go`：planner に `written` と `addOnce` を追加。
- `internal/media/service.go`：`artworkAsset` は `ArtworkDescriptors` を鍵で引くだけ。`scanArtworkDescriptor`（走査）を削除。
- `internal/media/artwork_test.go`：移行データの fixture を、移行と同じ ArtworkId キーに直した。
- テスト `internal/migration/artwork_key_test.go`：descriptor の鍵と ArtworkId の一致、重複なし、`ArtworkDescriptors` の List を一度も呼ばずに ResolveMedia → Open でバイト列が原本と一致すること（`listCounter` で検証）。

### 2. スキャンの埋め込みカバー保存（Red → Green）
- コミット：`6570dd41` test（Red、`red-k8-3b.txt`。現段階では `Options.Artwork` が無いためコンパイル失敗）、`c0f66874` feat（Green）。
- `internal/scanner/cover.go`（新規）：最初の埋め込み picture のうち復号できるものだけを対象にする。`coverHash`、`EmbeddedCover(path, hash)`（再読込して hash を検証）。
- `internal/scanner/scanner.go`：`Song.ArtworkHash`（JSON 非出力）。`parseFile` が記録する。バイト列は保持しない（大きなカバーをメモリに溜めない）。
- `internal/libraryjobs/covers.go`（新規）：`ArtworkStore`（Put のみ）。`stageCovers` はバッチ前に、ジョブ内で画像ごとに一度だけ store へ書く（内容アドレスのため再書き込みは無害）。`attachCover` は `build` 内で、トラックの ArtworkId を設定し、ArtworkAssociations を書く。アルバムは ArtworkId が無い場合のみ設定する。asset と descriptor は ArtworkId キーで、既存なら書かない。
- `internal/libraryjobs/runner.go`・`service.go`：`Options.Artwork` と runner の `staged`、`commitBatch` の先頭で staging、`build` で attach を呼ぶ。
- テスト `internal/libraryjobs/scan_artwork_test.go`：ffmpeg で埋め込みカバー付き MP3 を二つ（同一カバー）と無しの MP3 を一つ生成し、ProductionScanner で実スキャン。descriptor は一つ、asset は一つ、二つのトラックとアルバムが同じ ArtworkId を参照、無しのトラックは参照なし。resolveMedia と Open で保存バイト列が一致。ffmpeg が無ければスキップする（この Mac では実行された）。

### 逸脱（要確認）
- `internal/phase3adapters/composition.go:207` に `Artwork: artworkStore{c}` を 1 行追加した。編集許可の一覧に無いが、これが無いと本番の libraryjobs に artwork store が渡らず、スキャンのカバー保存が動かないため。文言の変更はこの 1 行のみ。
- ProductionScanner のコメントを、画像を抽出しない記述から、カバーの hash を記録する記述に直した。

### 制約
- 埋め込み画像は最初に復号できる picture のみ。前面カバーの種別は優先しない（dhowden の Picture は最初のもの）。webp カバーは復号できないため保存しない（インポートと同じ）。
- アルバムの参照は、そのジョブで最初に ArtworkId を得たトラックのもの。既にアルバムに artwork があれば変えない。
- 内容アドレスの書き込みは、コミットが失敗しても残るが無害。

### テストコマンドと出力の末尾
- `go vet ./internal/... ./server ./cmd/...` → `VET_OK`
- `go test -count=1 ./internal/migration ./internal/media ./internal/scanner ./internal/libraryjobs ./internal/nativebridge`
  ```
  ok  ux-music-sidecar/internal/migration 7.596s
  ok  ux-music-sidecar/internal/media 5.249s
  ok  ux-music-sidecar/internal/scanner 0.306s
  ok  ux-music-sidecar/internal/libraryjobs 10.621s
  ok  ux-music-sidecar/internal/nativebridge 1.766s
  ```
- `go test -count=1 ./server -run 'Migration|Legacy|Scan|Artwork'` → `ok  ux-music-sidecar/server 25.866s`
- `gofmt -l` は対象パッケージで出力なし。

## K9-1: 一覧カーソルを無関係な書き込みで失効させない

### 原因と方針
- `internal/librarycatalog/reads.go` の `bounds` は、カーソルをグローバルリビジョン（`snapshot.Revision()`）と照合していたため、どのコミットでも全一覧のカーソルが失効した（再生・観測・出力の書き込みで必ず失効）。
- `change_log` は呼び出し側が渡す任意の記録で、エンティティ書き込みごとには書かれない。コレクションごとの最終変更の根拠にはできないため、新しい表 `collection_revisions` を追加し、コミットで書き込んだコレクションへ新リビジョンを記録する。`CREATE TABLE IF NOT EXISTS` のため既存 DB にも自動で作られる（既存データは 0 扱い、以後の変更で値が進む）。
- `Snapshot.CollectionRevision(collections...)` を追加（sqlite と JSON 候補の両方）。主キー参照のみでログを走査しないため、インデックスの追加は不要。
- カーソルは、読むコレクションの最大リビジョンに紐づける。対応表 `libraryCollections`（reads.go）は一箇所だけに置き、発行と検証の両方で同じ関数を使う。

### 変更
- `internal/repository`: `repository.go`（Snapshot に CollectionRevision）、`sqlite.go`（表と commit での記録）、`sqlite_snapshot.go`、`json_candidate.go`、`json_snapshot_candidate.go`。
- `internal/librarycatalog`: `reads.go`（trackCollections、libraryCollections、libraryRevision、bounds、page、pageRef、projectArtist）、`catalog.go`（GetAlbum、GetArtist）、`writes.go`（アルバム画像変更の pageRefAt）。
- `internal/playlistservice`: `reads.go`（page で snapshot と revision を分離、ListPlaylists は playlists のリビジョン）、`recommendations.go`（呼び出しの追従）。
- テスト：各パッケージに `cursor_scope_test.go`、repository に `collection_revision_test.go`（sqlite と JSON 候補の両方）。`catalog_test.go` の TestCatalogReads 末尾を変更（下記）。

### 判断（要確認）
- snapshotRevision の照合はグローバルリビジョンのまま。クライアントが送る値は応答の revision と同じ全体値のため、collection 単位で照合すると正しい値を送るクライアントも常に失効する。結果として、snapshotRevision を送るクライアントは無関係な書き込み後も従来どおり失効する。応答の revision も全体値のまま。
- TestCatalogReads 末尾は、空の commit で cursor_expired を期待していた（グローバル規則の固定）。空の commit はどのコレクションも変えないため、tracks の削除に変更し、tracks 変更で失効することを検証する形にした。
- アルバム画像変更（writes.go）は、この commit が albums を書くため album/<id> のリビジョンは next と一致する。そこで pageRefAt(next, next) を使う。
- tracks のカーソルは、トラック投影が読むコレクション（fileLocators、assets、cacheEntries、replicaProvenance、playlistEntries、playlists、migrationIdMappings）の変更でも失効する。投影の一貫性のための意図的な依存。ダウンロードやキャッシュ書き込みの最中は、tracks のカーソルが失効し得る。
- playlist entries は既に per-playlist の p.Revision で動いており、無関係な書き込みで失効していなかった。テストは最初から緑。
- 項目内の availability.revision は従来どおり全体リビジョン（投影値のため変更せず）。

### コミット
- `6c1f413f` test: 別コレクションの書き込みで一覧カーソルが失効しない失敗するテストを追加（赤、`red-k9-1.txt`）
- `1c5f0ae2` feat: 一覧カーソルを無関係なコミットから切り離し、コレクション単位のリビジョンに紐づける（緑）
- リファクタは不要のため無し。
- 同じブランチに他の担当者の Mac 専用コミット `b51d6efc` が間に入った。こちらは pathspec のみでコミットしたため巻き込みは無い。

### 赤の結果（red-k9-1.txt）
- ListTracks の 2 ページ目：`cursor_expired`（失敗）。ListPlaylists の 2 ページ目も同様に失敗。repository は `CollectionRevision` 未定義でビルド失敗。
- 既に緑だったもの：tracks 変更での失効、playlist entries の無関係な書き込み後の継続。

### テストコマンドと出力の末尾
- `go vet ./internal/...` → 出力なし（エラーなし）
- `go test -count=1 ./internal/repository ./internal/librarycatalog ./internal/playlistservice`
  ```
  ok  ux-music-sidecar/internal/repository 2.565s
  ok  ux-music-sidecar/internal/librarycatalog 6.303s
  ok  ux-music-sidecar/internal/playlistservice 2.738s
  ```
- `go test -count=1 -tags repository_bench_candidates ./internal/repository`
  ```
  ok  ux-music-sidecar/internal/repository 3.141s
  ```
- `go test -count=1 ./internal/contracttest -run 'Library|Playlist|Cursor'`
  ```
  ok  ux-music-sidecar/internal/contracttest 13.019s
  ```
- `go test -count=1 ./internal/contracttest`（全体、一回）
  ```
  ok  ux-music-sidecar/internal/contracttest 392.778s
  ```

### 生成型への影響
- `api/**` は変更なし。契約と生成物は変わらないため、Mac Swift と Wails TS の対応は不要。生成器も実行していない。
- cursor は不透明文字列のまま。値が紐づく対象が変わるだけで、クライアント側の変更は不要。

### 実機（host）で確認すること
- Mac で 1820 曲の listTracks を連続ページ取得し、再生中に cursor_expired にならないこと。
- ダウンロード（cacheEntries の更新）中は tracks のカーソルが失効し得る。失効するなら、その頻度と影響を確認すること。
- 再生中の playbackSessions 更新で一覧が途切れないこと。
- snapshotRevision を送る経路は従来どおり失効すること（仕様どおりかの確認）。

## K9-2: IPC ソケットの残骸によるリスナー起動失敗

### 原因と変更
- GUI を SIGTERM で終了すると `api.sock` が残り、次回起動時に `bind: address already in use` で IPC が起動しなかった。
- `internal/localipc/listen_unix.go` の `Listen` で、`ListenUnix` の前に `claimSocketPath` を挟んだ。
  - パスが無ければ何もしない。
  - ソケットでないファイルはエラーを返し、削除しない。
  - ソケットに dial して成功すれば生存中とみなし、削除せず従来どおり bind の `address already in use` で失敗させる。
  - dial が `ECONNREFUSED` または存在しない場合のみソケットを削除して待ち受ける。その他の dial エラーは削除せずエラーを返す。
- 正常終了時のソケット削除は既存実装で済んでいた。`net.ListenUnix` で作ったリスナーは `Close` で自分のソケットを unlink する。`startLocalIPC` の `defer listener.Close()` と `Serve` の終了処理がこれを呼ぶ。新しい削除処理は追加していない。テスト `TestListenRemovesSocketOnClose` で確認した。

### コミット
- `ccba3e64` test: IPC ソケットの残骸・生存中ソケット・通常ファイル・終了時削除の失敗するテストを追加
- `4db3f00e` fix: 残った IPC ソケットを待ち受け前に除去し、生存中のソケットと通常ファイルは奪わない

### Red（修正前）
- 保存先: `progress/api-redesign/p4-k6/red-k9-2.txt`
- `TestListenReplacesStaleSocket` が失敗（`bind: address already in use`）。
- `TestProductionLocalIPCReplacesStaleSocket` が失敗（`[API] local IPC unavailable: ... address already in use`）。
- `TestListenDoesNotStealLiveSocket`、`TestListenLeavesRegularFileAlone`、`TestListenRemovesSocketOnClose` は修正前から通る。既存挙動の固定化として残した。

### テストコマンドと出力の末尾
- `go test -count=1 ./internal/localipc -v`（修正後）
  ```
  --- PASS: TestLocalHTTPBridge (0.19s)
  --- PASS: TestListenReplacesStaleSocket (0.00s)
  --- PASS: TestListenDoesNotStealLiveSocket (0.00s)
  --- PASS: TestListenLeavesRegularFileAlone (0.00s)
  --- PASS: TestListenRemovesSocketOnClose (0.00s)
  PASS
  ok  	ux-music-sidecar/internal/localipc	0.574s
  ```
- `go vet ./server ./internal/localipc` → 出力なし（エラーなし）。
- `go test -count=1 ./server -run 'IPC|Socket|Serving'`
  ```
  ok  	ux-music-sidecar/server	15.183s
  ```
  内訳: TestProductionLocalIPCReplacesStaleSocket, TestProductionLocalIPCLifetime, TestRuntimeLocalIPC, TestRuntimeIPCSubscriptions など全て PASS。

### 生成型への影響
- `api/**` は変更なし。生成器は実行していない。Mac Swift・Wails TS の対応は不要。

### 実機（host）で確認すること
- GUI を SIGTERM（`kill -TERM`）で終了した後に再起動し、`[API] local IPC unavailable` が出ず、ローカル IPC が応答すること。
- 2 つ目のインスタンスを同じデータフォルダで起動したとき、インスタンスロックで止まり、既存インスタンスの `api.sock` を奪わないこと。
- 正常終了後に `<dataDir>/ipc/api.sock` が残らないこと。

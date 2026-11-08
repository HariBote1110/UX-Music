# P4-K6-M2：artwork と、M1 の残りの三点

## 結論

- artwork の bytes は、まだ契約から取れない。Mac の transport に、その経路がないためである。そこで取得の経路は旧 `GetArtworkFilePath` のまま残し、`LEGACY(P4-K6-artwork-bytes)` を付けた。
- 取得・キャッシュ・同時取得の一本化・失敗時の再試行は、`ArtworkBackend` の背後に分けた。bytes の経路が契約に移れば、差し替えだけで済む。
- M1 の残りの三点（年・artwork id・拡張子・ノーマライズの選択）は直した。

## 変えたこと

### artwork（`UX-Music-Mac/Sources/UI/Common/ArtworkView.swift`）

- `ArtworkBackend`（`imageData(artworkId:)`）を導入した。今の実装は `LegacyArtworkBackend`（`GetArtworkFilePath` でパスを得て、ファイルを読む）である。
- `ArtworkStore` は `init(backend:)` で作る。`shared` は従来どおり、旧の backend で作る。
- 同じ artwork id の bytes 取得は、同時に来た呼び出しで一度だけ行う（`fetches`）。大きさの違う表示（一覧のセルと大きい表示）は、同じ取得を待ち合わせ、それぞれの大きさでデコードする。
- 画像の在庫（`NSCache`）は従来どおり、id と大きさ（bucket）をキーにする。
- 直した不具合。従来は、取得に失敗したパスを空文字で `paths` に保存していたため、そのセッションではその id の artwork が二度と読み直されなかった。今は失敗・欠けた画像を保存しない。
- views（`ArtworkView` と呼び出し元）は変えていない。`GetArtworkFilePath` の呼び出しは、views ではなく `LegacyArtworkBackend` にある。

### 年・artwork id（`UX-Music-Mac/Sources/Core/Library/GeneratedLibraryAPI.swift`）

- `Song.year` を `Track.metadata.releaseDate.year` から写す。日付がない曲は nil のまま。
- artwork id は M1 の時点で、曲は `Track.artworkId`、アルバムは `Album.artworkId` から入っていた。nil ではなかったので、直す箇所はなかった。テストで確かめた。アーティストの artworkId は契約にないため、従来どおり空である。

### 拡張子（`UX-Music-Mac/Sources/Core/Playback/AudioInfo.swift`）

- `AudioInfo.format` は `Song.fileType` だけを見る。`fileType` は契約の `originalTechnicalMetadata.format` から来る（例：`aac` → `AAC`）。曲のパスからの拡張子の読み取りは消した。

### ノーマライズの「ライブラリから追加」（`UX-Music-Mac/Sources/Core/Normalize/NormalizeModels.swift`）

- 対象は `sourceType == .local` かつ `hasLocalAudio == true` の曲。YouTube の曲は除かれる。
- 判断。`hasLocalAudio` を条件に加えた。同期で別の端末にある（手元に音声がない）曲を、従来のパス条件と同じく除くためである。ブリーフは file 元だけを挙げていた。

## テスト

- 追加したテスト（失敗するテストを先に書いて、コミットした）。
  - `ArtworkStoreTests`（`Tests/ArtworkMemoryTests.swift`）。4 件。
    - 一覧のセルと大きい表示が、取得を一度にまとめ、それぞれの大きさでデコードする。
    - 同じ id への同時の二回の要求は、取得を一回にする。
    - 失敗した取得は placeholder（nil）になり、次の表示で再試行される。成功として保存されない。
    - 欠けた artwork は保存されず、空の id は取得しない。
  - `ContractLibraryFieldTests`（`Tests/GeneratedLibraryAPITests.swift`）。3 件。年と artwork id の写し、日付と artwork がない曲、契約の形式から出す拡張子。
  - `AudioInfoTests`（既存を更新）。拡張子はパスから読まない。
  - `NormalizeLibrarySourceTests`（既存を更新）。file 元かつ手元に音声がある曲だけを選ぶ。
- 実行。
  - 対象のクラス（`ArtworkStoreTests`・`ContractLibraryFieldTests`・`AudioInfoTests`・`NormalizeLibrarySourceTests`・`GeneratedLibraryAPITests`・`ArtworkMemoryTests`）。成功（終了コード 0）。
  - 全体。`xcodebuild test -scheme UXMusicMac -destination 'platform=macOS' -collect-test-diagnostics never`。954 件成功（176 suite）。前回の 946 件から、追加した 8 件を足した数である。
- テストの期待値を二度直した（別コミット）。ImageIO は小さい画像を拡大しうるので、期待値は縮小だけで決まるようにした。契約の形式は `aac`（`m4a` は契約にない）、曲の種別の鍵は `type` である。

## コミット（`feature/native-mac-bridge`）

1. `5c8ac1b9` test: artwork の取得・年・ids・形式・ノーマライズ選択の振る舞いテストを追加（失敗する状態）
2. `7a5f2ca7` test: 縮小の期待値を拡大しない前提に直す
3. `0b8cb132` test: 契約の形式名（aac）と曲の種別の鍵（type）に合わせて期待値を直す
4. `1cd51303` feat: artwork の取得を ArtworkBackend に分け、同一 id の取得を一度にまとめる
5. `fe1a2fe3` fix: 年・ids・拡張子・ノーマライズの選択を契約の値から取るように直す
6. このファイルのコミット（報告）

## 契約の不足

1. **artwork の bytes（LEGACY(P4-K6-artwork-bytes)）**。
   - `resolveMedia`（purpose `artwork`）の答えは `MediaReady`（lease 付き）で、bytes は入っていない。
   - bytes は `readMedia` から取るが、`api/README.md` のとおり、バイト転送は別の stream adapter の仕事である。Mac の in-process transport にはその adapter がなく、`ContractRoutes` にも `resolveMedia`・`readMedia` がない。`ContractTransport.reply(from:)` は JSON しか読めない。
   - そのため、今回は契約の artwork 経路を実装していない。旧の経路を残した。
2. **大きさの指定（variant）**。
   - descriptor の renditions には `original` と `thumbnail` がある。しかし `ArtworkRef` は `artworkId` しか持たず、rendition を選べない。
   - 大きさは従来どおり、Mac 側で ImageIO の縮小（bucket）により決める。
3. **アーティストの artwork id**（M1 からの継続）。Artist に artworkId がない。

## 振る舞いの変化

- artwork の取得失敗は、以前より再試行されやすくなった（前述の不具合の修正）。
- `Song.year` が入るようになった。アルバムや曲の情報の表示で、年が出る箇所に影響する。
- AudioInfo の形式は、パスの拡張子ではなく契約の形式（codec の鍵を大文字にしたもの）から来る。例えば `mp3` は `MP3`、`aac` は `AAC`、`alac` は `ALAC` になる。
- ノーマライズの「ライブラリから追加」は、file 元の曲のうち手元に音声があるものを選ぶ。

## 残っている M1 の問題（M2 の範囲外）

M1 の報告にある、パスが nil になって壊れる箇所は、そのまま残っている。プレイリストへの追加（`PlaylistOperations`）・削除（`SongActionTargets`）・MTP・歌詞（`LyricsStore`・`AppModel+Lyrics`・`LrcEditorStore`）は、M3 以降で扱う。

## 実機で確かめること

- アルバム・曲・再生中の artwork が出るか。一覧を開いた直後と、スクロールして戻った後に出るか。
- 取得に失敗した artwork（ファイルを移動した曲など）が placeholder になり、別の画面を開いて戻ると再度読まれるか。
- 年が、曲の情報（メタデータ）の表示に出るか。
- 音質の情報（ツールチップ）の形式が、従来と同じ表記（FLAC・MP3・AAC など）か。
- 「ライブラリから追加」のノーマライズで、ライブラリの file 元の曲だけが一覧に入るか。YouTube の曲と、手元にない曲が入らないか。

## 注意

- 作業ツリーには、他の作業者による未コミットの変更がある（`api/**`・`internal/**`）。これらには触れていない。全体テストは、その作業ツリーの状態で実行した。`api/generated/swift` の生成型が変わっているため、結果はそれに依存する。
- `progress/api-redesign/p4-k6/red-k7-1.txt` と `progress/api-redesign/p4-a1/wails-generation-data/` は、この作業に関係のない未追跡ファイルである。コミットしていない。

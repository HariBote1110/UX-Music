# P4-K6-M1：Mac のライブラリ読み取りを契約から行う

## 変えたこと

- ライブラリの読み取りを、旧 channel（`GetLibrarySongs`・`GetLibraryCollections`・`GetPlaylistSummaries`・`LoadPlayCounts`）から契約へ移した。
  - `ContractLibraryBackend`（ページ単位の list 操作）と `GeneratedLibraryBackend`（生成クライアントの実装）を `Sources/Core/Library/GeneratedLibraryAPI.swift` に置いた。
  - `ContractLibraryReader` が `listTracks`・`listAlbums`・`listArtists`・`listPlaylists`・`listPlaylistEntries` を cursor が尽きるまで読む。
  - `ContractLibraryMapping` が契約の値を Mac の `Song`・`LibraryAlbum`・`LibraryArtist`・`PlaylistSummary` に変える。Go の順序（listing 順・`trackOrder`・entries の順）をそのまま使う。
- 同名プレイリストの区別と再生を id で行うようにした。
  - `PlaylistSummary` に `id`（Playlist.id）と `revision` を加えた。
  - `GeneratedLibraryAPI.collection(for:)` の playlist は、タイトル照合をやめて `getPlaylist(id)` で引く。
  - 画面のルート `Route.playlist` を `name` から `id` に変えた。`PlaylistDetailView`・`CollectionGrids`・`DebugLaunch` も id で開く。
  - `LibraryIndex.playlist(named:)` を `playlist(id:)` に置き換えた。
  - ⌘V の貼り付け先（`SongPaste.targetPlaylist`）は id を返し、名前は index から引く。
- 再生回数を track id で引くようにした（`PlayCounts.value(for:in:)`）。旧 `play-counts-updated` の解析（`PlayCounts.parse`・`CoreEvent.playCounts`）は削除した。
- 更新の契機は契約イベントに変えた（`library.changed`・`tracksChanged`・`tracksDeleted`・`playlistChanged` で全体を読み直し、`statisticsChanged` は回数だけを読む）。
  - `LibraryStore.watchContractChanges` は topic `library` を購読し、閉じられたら 1 秒後に再購読して読み直す。
  - 旧 legacy イベントのうち、書き込み系（`scan-complete`・`songs-deleted`・`album-order-saved`・`artwork-changed`・`song-metadata-changed`・`playlists-updated`・`load-library`）は、完了を知らせる契機としてだけ残し、読み直しは契約から行う。書き込みは M3 まで legacy のままのため、この残し方が必要である。

## コミット（`feature/native-mac-bridge`）

1. `e5a70561` test: ライブラリの読み取りを契約から行う振る舞いのテストを追加（GeneratedLibraryAPITests・PlayCountsTests）
2. `f43e7111` feat: Mac のライブラリ読み取りを契約へ移し、id で扱う（実装・PlaylistOperationsTests の id 化）
3. 追加のテスト修正: 再生回数の検証を id のキーに合わせた（RemoteSongTests）

Refactor と削除を別コミットにはしていない。実装と同じコミットに含めた。

## テスト

- 対象テスト: `xcodebuild test -scheme UXMusicMac -destination 'platform=macOS' -collect-test-diagnostics never -only-testing:UXMusicMacTests/GeneratedLibraryAPITests -only-testing:UXMusicMacTests/ContractLibraryReadTests -only-testing:UXMusicMacTests/LibraryStoreContractReadTests -only-testing:UXMusicMacTests/PlayCountsTests -only-testing:UXMusicMacTests/SongPasteTests -only-testing:UXMusicMacTests/ContractTransportTests` → 26 件成功。
- 全体: `xcodebuild test -scheme UXMusicMac -destination 'platform=macOS' -collect-test-diagnostics never` → 946 件成功（以前は 941 件）。
- 追加した主なテスト（`Tests/GeneratedLibraryAPITests.swift`）:
  - 2 ページにまたがる曲・アルバム・アーティスト・プレイリスト・entries・再生回数の組み立て。
  - 順序（アルバムは `trackOrder`、プレイリストは entries の順、曲は listing 順）。
  - 同名プレイリスト 2 件の区別と、再生時に自分の id と revision を送ること。
  - 契約イベントの解析（`library.*` の 5 種と無関係な kind）。
  - `LibraryStore` が `tracks` で全体を読み、`statistics` で回数だけを読むこと。
- 「旧 channel を呼ばないこと」（テスト 5）は、記録する fake を置いて確かめてはいない。読み取りの経路は `LibraryReadSource` だけで、旧 `CoreClient` を呼ぶ箇所を削除した。テストは旧 Core が起動していない状態で `LibraryStore.react` を動かす形で、読み取りが旧 channel に依存しないことを間接的に示している。

## 振る舞いの変化

- `Song.path` は nil になる。`QueueItem.path` は空文字になる。再生は track id で行われる（`replaceQueue`・`collection`）。`QueueItem.path` を再生に使っている箇所は見当たらなかった。
- アルバムの順序・曲の順序は Go の返す順のまま（従来と同じ）。
- プレイリスト詳細へは id で開く。同名のプレイリストを開き分けられる。
- 再生回数は track id で数える。旧のパスのキーのデータは読まれなくなる。
- シャッフルの既定設定（`CollectionRef.storeKey`）は、プレイリストで key が name から id に変わる。既存のプレイリストに付けた既定のシャッフル設定は引き継がれない（Go 側の保存キーが変わるため）。
- `Song.isHiRes` は nil。`HiResRule` が `fileType`（format を大文字にしたもの）・`sampleRate`・`bitDepth` から判定する。
- `Song.year`・`hubUrl`・`sourceURL` は nil（契約に対応する値がない、または未マッピング。下記）。
- `LibraryArtist.artworkId` は空。契約の Artist に artworkId がない。
- `PlaylistSummary.pathsNotInLibrary` は nil（契約にない）。詳細画面の「ライブラリにない曲」表示は出なくなる。
- `PlaylistSummary` の Codable は、`id` がない旧形式を空の id として読めるように手で書いた。

## 契約の不足（P4-K6 の表に照らして）

- 曲にファイルのパスがない（`Song.path` = nil）。
- プレイリストの `pathsNotInLibrary` がない。
- Artist に artworkId と曲の一覧がない。曲の所属は `Track.artists[].artistId` から組み立てた。
- `TrackMetadata.releaseDate`（PartialDate）を Song.year に写していない。
- YouTube の曲について、公式リンク（`hubUrl`）を組み立てていない（`YouTubeTrackSource` の videoId から URL を作ることを避けた）。
- `LEGACY(P4-K6-*)` の印は、今回は付けていない。読み取りの経路は契約に置き換え、旧の代わりの経路は残していないため。

## path が nil になって壊れる箇所（M3 以降で扱う。今回は直していない）

- `Core/LibraryOperations/PlaylistOperations.swift`（`AddSongsToPlaylist` の payload）: path が無い曲を落とすので、プレイリストへの追加が効かなくなる。
- `Core/LibraryOperations/SongActionTargets.swift:18`: ライブラリから削除（`DeleteSongs`）に渡す path が空になる。
- `Core/Normalize/NormalizeModels.swift:150`: ライブラリの曲をノーマライズの対象にする判定が、path の接頭辞 "/" を見ているため、ライブラリの曲が 0 件になる。
- `Core/Device/MTPTransferLogic.swift` と `UI/Stores/MTPStore.swift`・`UI/Device/MTPTransferView.swift`: MTP の転送が path で動いているため止まる。
- `UI/Stores/LyricsStore.swift:48`・`UI/Stores/AppModel+Lyrics.swift:40`・`UI/Stores/LrcEditorStore.swift:188`: 歌詞の紐付けと LRC のファイル名の決定が path 依存。title によるフォールバックで動く場合もあるが、歌詞ファイル名の突き合わせは壊れる。
- `Core/Playback/AudioInfo.swift:55`: 拡張子の表示が出なくなる（小さい）。

## 実機で確かめること

- ライブラリの一覧（曲・アルバム・アーティスト・プレイリスト）が旧データと同じ件数で出るか。
- 同名のプレイリストを 2 件作り、それぞれを開いて再生すると、それぞれの曲が流れるか。
- 再生回数の列が出るか。曲を再生したあと、回数が増えて表示に反映されるか（`statisticsChanged` の経路）。
- 上の「path が nil で壊れる箇所」の各操作（プレイリスト追加・削除・ノーマライズ・MTP・歌詞）が、今回の変更で動かなくなっているかどうか。
- 書き込み（走査・追加・削除）の後に、一覧が契約の読み直しで更新されるか。

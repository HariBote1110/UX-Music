# K6：Mac の旧 channel と契約 operation の対応（2026-11-08 調査）

行番号は調査時点のもの。Mac の場所は `UX-Music-Mac/Sources/` からの相対パス。

## Mac の単位と順番

| 単位 | 中身 | 契約の不足 |
|---|---|---|
| M1 | 読み取り：曲・アルバム・アーティスト・プレイリスト・再生回数を `listTracks`・`listAlbums`・`listArtists`・`listPlaylists`（＋entries）から読む。表題での照合をやめ、id で扱う | Track にパスがない。プレイリストの `pathsNotInLibrary` がない |
| M2 | artwork：`resolveMedia`（artwork）→`readMedia` | なし（ファイルのパスではなく bytes で受け取る） |
| M3 | 書き込み：走査（`selectLocalFiles`→`setLibraryRoots`→`scanLibrary`）、ドロップ（`grantDroppedFiles`→`importLocalFiles`/`scanLibrary`）、`deleteTracks`、プレイリストの CRUD（id と revision で扱う）、`addPlaylistEntries`（album は CollectionRef）、`setAlbumTrackOrder`、`get/setCollectionPreferences` | 入力したネットワークフォルダを grant にする手段がない。追加した件数が返らない |
| M4 | 歌詞：`getLyrics`・`putLyrics`・ドロップした歌詞（`importLyrics`） | 翻訳の形式・`lyricsFileBase`・ファイル名で曲を突き合わせる規則がない |
| M5 | 設定：`getSettings`・`updateSettings` | `analysedQueue`・`importMode`・`cdRipFormat`・`gridDensity`・`youtube*`・sync 系の鍵がない。`cdRipMode` の値が違う（paranoia と secure）。旧 Mac の `visualizerMode` は書くときと読むときで鍵の綴りが違う |
| M6 | 情報の編集：`getTrackMetadata`・`updateTrackMetadata`・`reloadTrackTags`（結果は Job） | アルバム名を文字で編集する欄がない。year が PartialDate。artwork の差し替えに upload が要る |
| M7 | YouTube：`resolveYouTube`→`registerYouTube`、`importYouTubePlaylist`。おすすめ：`listPlaylistRecommendations` | 埋め込みでの登録の指定がない。プレイリスト名・項目ごとの理由・おすすめの表題と説明がない |

MTP・CD 取込・Sync・LAN は Mac 単体の実用には要らないので、K6 では扱わない。ただし、MTP は `Song.path` に頼っているので、M1 のあとは転送が動かない。

## 旧 channel と契約の対応

| 旧 channel | Mac の呼出し | 契約 | 不足 |
|---|---|---|---|
| GetLibrarySongs | UI/Stores/LibraryStore.swift:30 | listTracks | パス・customOrder・sync 系の欄がない。アルバム名は albumId から引く |
| GetLibraryCollections | LibraryStore.swift:31 | listAlbums・listArtists・listAlbumTracks | Artist に artworkId・曲の一覧がない |
| GetPlaylistSummaries | LibraryStore.swift:32,62 | listPlaylists・listPlaylistEntries | pathsNotInLibrary がない |
| LoadPlayCounts | LibraryStore.swift:39 | Track.statistics.playCount、`library.statisticsChanged` | Mac は回数をパスで引いている。track id で引くように変える |
| SetLibraryPath・ScanLibrary | LibraryStore.swift:71,86、AppModel+LibraryAdd.swift:23、AppModel+LibraryOperations.swift:156 | selectLocalFiles→setLibraryRoots→scanLibrary、grantDroppedFiles | 入力したパスを grant にできない。結果は Job |
| GetArtworkFilePath | UI/Common/ArtworkView.swift:61 | resolveMedia（artwork）→readMedia | ファイルのパスではなく bytes で受け取る |
| GetSongLyrics・SaveLrcFile・HandleLyricsDrop | LyricsStore.swift:45、LrcEditorStore.swift:61,193、AppModel+Lyrics.swift:58,75 | getLyrics・putLyrics・importLyrics | 上の M4 を参照 |
| GetSettings・SaveSettings | SettingsStore.swift:15,22、CDRipStore.swift:41,44、SyncStore.swift:284 | getSettings・updateSettings（expectedRevision と section） | 上の M5 を参照 |
| Create・Rename・DeletePlaylist | AppModel+LibraryOperations.swift:19,28,38 | createPlaylist・updatePlaylist・deletePlaylist | 名前ではなく id と revision で扱う |
| AddSongsToPlaylist・AddAlbumToPlaylist | AppModel+LibraryOperations.swift:50,63 | addPlaylistEntries（inlineTrackIds、CollectionRef の album） | 追加した件数が返らない |
| DeleteSongs | AppModel+LibraryOperations.swift:83 | deleteTracks（mode は removeMembership） | 結果は Job |
| SaveAlbumSongOrder | AppModel+LibraryOperations.swift:121 | setAlbumTrackOrder | album の revision が要る |
| SelectAndChangeAlbumArtwork | AppModel+LibraryOperations.swift:133 | selectLocalFiles→createUpload→writeUpload→commitUpload→setAlbumArtwork | 四段階に分かれる |
| Get・SetCollectionShufflePreference | ShuffleStore.swift:15,20 | get・setCollectionPreferences | 鍵は collectionId。未設定は `inherit` |
| GetSituationPlaylists | SituationStore.swift:18 | listPlaylistRecommendations・listPlaylistRecommendationTracks | 表題と説明がない |
| Get・Update・ReloadSongMetadata | MetadataEditStore.swift:17-19 | getTrackMetadata・updateTrackMetadata・reloadTrackTags | 上の M6 を参照 |
| GetYouTubeInfo・AddYouTubeLink・ImportYouTubePlaylist | AppModel+LibraryAdd.swift:52,70,91 | resolveYouTube・registerYouTube・importYouTubePlaylist | 上の M7 を参照 |

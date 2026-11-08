# P4-K6-M3a：Mac のライブラリ書き込み（場所・走査・取り込み・削除）を契約へ

担当者は報告ファイルを書かなかったので、返ってきた報告を親がまとめた。

## コミット

f888b2b3（test）、0ab90e96（test：ジョブは 202 で返る）、fb70b927（feat：ContractLibraryWriter）、ceea095a（feat：書き込みを契約へ移し、旧 channel を外す）。

## 移したもの

| 操作 | 契約での流れ |
|---|---|
| ライブラリの場所 | `selectLocalFiles`（folder・libraryRoot）→ `getLibraryRoots` → `setLibraryRoots`（選んだ grant だけを root にする）→ `scanLibrary`（rootIds） |
| 再走査 | `getLibraryRoots` → `scanLibrary`。UI の入口はまだない |
| 入力したネットワークフォルダ・フォルダのドロップ | `grantDroppedFiles` → `scanLibrary`（grantIds）。`importLocalFiles` はフォルダを受けない |
| 音声ファイルのドロップ | `grantDroppedFiles` → `importLocalFiles`（track） |
| 歌詞のドロップ | `grantDroppedFiles` → `importLyrics`（grantIds）。曲と結びつかなかった件数は skipped から出す |
| 削除 | `deleteTracks`（removeMembership。deleteFiles のときだけ trashLocalFile）。expectedRevision は直前の `listTracks` の revision |

CoreClient から ScanLibrary・SetLibraryPath・DeleteSongs・HandleLyricsDrop を消した。

## テスト

`xcodebuild test`（全体）で 962 件が通った。

## 振る舞いの変化

- 「ライブラリを管理」で選んだフォルダは、既存の場所を置き換える。
- 歌詞のドロップは、Lyrics フォルダへのコピーではなく、Go が曲と突き合わせて取り込む。
- 削除の直前にライブラリが変わると revision の衝突になり、トーストを出す。やり直しはしない。

## 実機で確かめること

- 場所の選択（取り消したときも）
- ネットワークフォルダ
- ドロップ（音声・フォルダ・歌詞）
- ライブラリからの削除で、ファイルが残ること
- 書き込みのあとに一覧が読み直されること
- 変換したデータに library root が入っているか。入っていないと、再走査しても何も起きない

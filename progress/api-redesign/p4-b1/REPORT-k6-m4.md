# P4-K6-M4：Mac の歌詞を契約へ

担当者が返してきた報告を、親がまとめた。

## コミット

283d7151（test）、951e8e0e（feat）、733f7595（refactor：旧 channel とファイル名の規則を削除）。

## 変えたこと

- 表示：`getLyrics` で読む。新しく `ContractLyrics.swift` を置いた（`LyricsBackend`）。
- LRC エディタの保存：`putLyrics`（lrc、text）。開いたときの revision を付けて送る。衝突したら送り直さず、読み直すかを尋ねる。
- 訳の保存：`putLyrics`（translation、translationFormat）。本文は送らない。
- 消したもの：
  - 旧の GetSongLyrics・SaveLrcFile・HandleLyricsDrop
  - 歌詞のファイル名の規則
  - `lyrics-added-notification`
- 歌詞の event topic が契約にない。そのため、保存したあとと、歌詞をドロップしたあとに読み直す。
- 同期した歌詞は、表示のために Swift の LRC 解析を使っている。Go の cues は使っていない。
- srt・vtt は平文として表示する。保存するときは元の形式のまま送る。

## テスト

全体で 968 件が通った。

## 実機で確かめること

- 変換した同期歌詞の時刻
- srt・vtt の表示
- エディタでの保存と衝突のモーダル
- `.ja.lrc` の訳が時刻で、`.ja.txt` の訳が位置で合うこと
- ドロップしたあとに読み直されること

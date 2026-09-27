# 曲に対応する歌詞ファイルの解決

## Decision

- 曲の `path` の最終要素から拡張子を除いた stem を先に、`title` を次に調べる。Desktop の既存動作に合わせる。LRC エディターは stem 名で保存するため、両方のファイルが存在するときも stem 側を採用する。
- 候補生成と歌詞の採用判定を `server/song_lyrics.go` に集約し、LAN API と `GetSongLyrics(songID)` で共有する。採用には `lrc` または `txt` の形式と、空白を除いて内容があることを要する。
- `GetSongLyrics` は一致した候補名を `lyricsFileBase` として返す。LAN API の応答には追加せず、従来のキーを維持する。

## Alternatives considered

- LAN API の title 優先を維持する案は、stem 名と title 名の両方に歌詞がある場合に Desktop と異なるファイルを返すため採らない。
- title のみを使う案は、stem 名で保存する LRC エディターのファイルを見逃すため採らない。YouTube 曲ではパスが URL のため stem 候補が通常一致せず、title 候補へ進む。

## Constraints / Gotchas

- stem の生成は Desktop と同様に `/` と `\` を区切りとし、最後の `.` が先頭以外にある場合だけ拡張子を除く。候補は前後の空白を除き、先に出た値を残して重複を取り除く。
- ID 検索は LAN と同じ `remoteLibrarySongByID` を使う。対象はローカルの `library` ストアにある曲で、Desktop の `GetUnifiedLibrary` が追加する同期先だけの曲は含まれない。
- `lyrics.FindLyrics` は歌詞ファイルの読み取り失敗を候補なしとして扱う。共通探索もその振る舞いを引き継ぐ。

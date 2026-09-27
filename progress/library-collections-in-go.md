# ライブラリのアルバム・アーティスト集約を Go に移植

## Decision

- `GetLibraryCollections` は `GetUnifiedLibrary` の曲列から決定的なアルバム・アーティスト一覧を返す。入力の曲 map を複製して扱い、`id` が空で `path` がある場合の補完でも元のデータを変更しない。
- レンダラーの `addSongsToLibrary` が読み込み時に呼ぶ `mergeSongsIntoLibrary` → `groupLibraryByAlbum` → `groupLibraryByArtist` と、表示時の `getAlbumSongs` / `getArtistAlbums` を基準にした。アルバムキーは trim 後のタイトルで、初出順を保つ。代表アーティストは trim した `albumartist` の種類を優先し、なければ trim した `artist` の種類で決める。複数種類なら `Various Artists`。曲順は正の `customOrder` が一曲でもあればそれを使い、未設定は 9999 とする。それ以外はディスク番号、トラック番号の順とし、同値の曲は入力順を保つ。
- アーティスト名の `albumartist || artist || 'Unknown Artist'` は **trim しない**。空文字はフォールバックし、空白だけの文字列はそのまま別アーティストとして残す。この挙動は現行 UI との一致を優先した。
- アートワーク ID は既存の `artworkIDFromStoredArtwork` で算出する。アルバムが `Unknown Album` なら曲の画像を採らず、アーティスト画像には最初の曲が属するアルバムの画像を使う。

## Alternatives considered

- 既存アルバムの画像へのフォールバックや移行時の画像削除は、レンダラーの状態に依存するため読み取り API には含めない。
- レンダラーを新 API に切り替える変更は、呼び出し側の移行と合わせて後続で行う。

## Constraints / Gotchas

- `sourceURL` が truthy の曲は集約から除外する。空配列は JSON で `[]` を返す。入力順・安定ソートを維持し、map の走査順で出力順を決めない。
- `fixture_songs.json` には空白、欠落、複数アーティスト、YouTube、ID の path 補完、曲順の同値、数値文字列、画像ファイル名の各ケースがある。`golden.json` は手で編集せず、`cd src/renderer && UX_WRITE_GOLDEN=1 npx vitest run js/core/library-model.golden.test.ts` で TypeScript の実装から再生成する。通常モードの同テストは golden と照合する。Go テストは golden に残した生の `artwork.full` を既存の ID 関数で変換して比較する。
- この環境では依存パッケージへの書き込みができないため、`node_modules` は読み取り専用の既存インストール先への gitignored シンボリックリンクとし、Vitest の runner loader とワークスペース内 cacheDir を使う。
- 数値文字列は JS の数値演算に合わせて変換する。JSON に現れないオブジェクト値、16進数表記、無効な数値文字列が混在するソート順、および JS と Go の Unicode trim の細部は対象外。

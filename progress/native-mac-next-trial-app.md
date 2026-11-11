# 新 API 版を「UX Music Next」として試用する（2026-11-12）

## Decision
- 2026-11-12 ユーザー決定: このブランチ（新 API 版）を、今の「UX Music Native」とは別のアプリ「UX Music Next」として `/Applications` に入れ、実際に使って問題を見つける。
- 名前とバンドル ID: `UX Music Next.app`、`com.uxlabs.uxMusicNext`。ビルド時に `PRODUCT_NAME`・`PRODUCT_BUNDLE_IDENTIFIER` を上書きするだけで、`project.yml` の既定値（Native）は変えない。
- データ: 今のデータフォルダ（`ux-music`）を一度だけ `ux-music-next` へ複製して使う。旧アプリのデータには書かない。以後、二つのデータは別々に変わる。
  - 置き場所は Info.plist の `UXMDataDirectoryName`（ビルド設定 `UXM_DATA_DIRECTORY_NAME`）で決め、Swift が起動設定の `userDataPath` として Go に渡す。Swift の `setenv` は Go から見えないため、環境変数ではなく起動設定を使う。
  - SQLite は `sqlite3 .backup` で写す（旧アプリが動いていても壊れない）。`.instance.lock` と `ipc/` は写さない。
- 手順は `scripts/install-native-next.sh`。

## Alternatives considered
- 同じデータを共有する：同時に起動できず、新しい版が旧形式の JSON（`writeLegacyMirror`）も書き換えるので、旧アプリに戻ったときの安全を保証できない。
- 空のデータから始める：曲の取り込みからやり直す手間が大きい。

## Constraints / Gotchas
- `native-mac-standalone-app.md` の「データを分けない」「同時起動させない」は、Wails 版と Native の関係についての決定。Next は試用のための例外で、データが別なのでロックも IPC ソケットも干渉しない。
- 複製なので、端末 ID・TLS の鍵・ペア相手の認証情報も同じものになる。二つを同時に起動して LAN に出すと、同じ端末が二つ見える。iPhone などからは、片方ずつ使う。
- LAN の port は、旧アプリが 8765 を持っていれば 8766 以降に移る。
- バンドル ID が違うので、表示の設定（UserDefaults）と、音声の取り込みなどの許可（TCC）は新しく取り直しになる。

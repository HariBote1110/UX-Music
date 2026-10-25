# UX Music Native を Wails 版と並べて置く（名称とデータフォルダの排他）

## Decision
- 2026-10-25 ユーザー決定: ネイティブ版を正式版として扱い、Wails 版（`/Applications/UX-Music.app`、`com.wails.UX-Music`）を置き換えずに別アプリ「UX Music Native」として置く。ライブラリ・設定・再生回数は共有し、同時起動は防ぐ。
- 名称: `PRODUCT_NAME` と `CFBundleDisplayName` を「UX Music Native」（`UX Music Native.app`）。バンドル ID `com.uxlabs.uxMusicMac` と署名（Apple Development／HMMQ7Z6976）は据え置き（TCC の許可を引き継ぐため）。Swift のモジュール名は `UX_Music` のまま（`PRODUCT_MODULE_NAME` で固定）。
- 排他: `internal/instancelock` がデータフォルダの `.instance.lock` に非ブロッキングの flock を取り、保持者 {app, mode, pid, startedAt} を書く。プロセスが落ちればカーネルが外す。データフォルダごとなので、`UXM_USER_DATA_PATH` が違えば干渉しない。
  - Wails: GUI と `--serve`／`--sync-serve` で取得。GUI の競合は osascript の警告で知らせて終了。単発の同期 CLI は取らない。
  - Native: `uxm_start_gui`／`uxm_run_headless` が 2 を返し、`uxm_instance_lock_holder()` で保持者 JSON。Swift はウィンドウを出す前（`applicationWillFinishLaunching`）に判定し、警告して終了。相手が Native の GUI なら、そちらを前に出して黙って終了。
  - 相手が常駐サーバー（serve／headless）なら、先に既存の引き継ぎ（launchctl bootout、だめなら `/v1/local/shutdown`）をして最大 10 秒ロックを待つ。終了時は従来どおりエージェントを戻す。

## Alternatives considered
- データを分ける: ライブラリを二重に持つことになるので不採用（ユーザー決定）。
- 同時起動を許す: library.json の上書きとポート 8765 の取り合いが起きるので不採用。

## Constraints / Gotchas
- **今 /Applications にある Wails 版はロックを知らない。** Wails 版を作り直して入れ替えるまで、古い Wails 版と Native の同時起動は防げない。
- KeepAlive の常駐サーバーは終了コード 1 でも再起動するので、bootout に失敗したときなどは再起動と競合ログが続くことがある。
- コアの起動を前倒ししたため、`AppModel` が購読する前のイベントは `CoreEvents` が最大 200 件まで再送する。
- flock は協調的な仕組みで、iCloud やネットワーク上のホームでは保証できない。

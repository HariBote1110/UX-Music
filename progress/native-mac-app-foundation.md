# ネイティブ Mac アプリの基盤

## Decision

- `UX-Music-Mac/project.yml` から Xcode プロジェクトを生成する。Go の静的ライブラリはビルド前に `scripts/build-uxcore.sh` で `DERIVED_FILE_DIR/uxcore` へ作り、手書きの `cmd/uxcore/uxcore.h` を Swift のブリッジヘッダから読む。
- Go の LAN 曲・プレイリスト変換は共通関数に抽出し、Mac の読み取り API と HTTP が同じ結果を使う。曲 ID からのキュー開始も Go が解決し、コレクションのシャッフル設定を既存の `QueueStartCollection` に任せる。
- `Sources/Bridge` だけが C ABI を呼び、`CoreClient` だけが汎用呼び出しを使う。イベント配信は `AsyncStream`、要求中の継続は MainActor 上で管理する。XCTest はアプリをホストするが、プレースホルダの起動処理をテスト環境で止めるため Go コアは起動しない。
- テスト fixture は `UX_WRITE_CATALOGUE=1 GOCACHE="$PWD/.gocache" go test ./server/ -run 'Catalogue|NativeUIFixture'` で Go から生成する。

## Alternatives considered

- 独立したテストバンドルに Swift 実装を重複登録する方法は、アプリと異なるコンパイル単位を検証するため採らない。
- `@Observable` はこの実行環境の Swift マクロプラグインが応答を返さずビルドできなかったため、計画で認められた `AsyncStream` を使う。

## Constraints / Gotchas

- C コールバックは Go スレッドで呼ばれる。C 文字列はその場で Swift の値へコピーし、MainActor へ移る前に Go を呼び返さない。
- 非同期要求のキャンセルは Swift の継続を破棄するだけで、Go の処理は続く。遅れて来た結果は要求 ID の表にないため無視する。
- macOS の `/var` と `/private/var` は同一場所を指す。アートワークのディレクトリと対象ファイルを実体パスに解決してから包含関係を調べる。
- テスト実行には macOS の `testmanagerd` が必要。このワークスペースのサンドボックスではテストランナーとの通信が拒否されるため、ホスト側で `xcodebuild test` を実行する。

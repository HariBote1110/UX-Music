# ネイティブ macOS 境界層

## Decision

- Go コアを `c-archive` として同一プロセスにリンクし、低頻度の操作は名前と JSON 引数のディスパッチャ、高頻度の再生状態と FFT は型付き C ABI に分ける。
- ネイティブ専用入口は `*App` の公開メソッドにせず、`server` のパッケージ関数にする。公開メソッドを増やすと Wails の JS バインディングとディスパッチャのカタログにも露出する。
- `Startup`、`Shutdown`、`BeforeClose` は `LifecycleMethods` でディスパッチャから除外する。これらはフロントエンドから任意に呼ぶ API ではない。
- ネイティブ起動時のデータ保存先は既定で Wails と同じ `<UserConfigDir>/ux-music`。`UXM_USER_DATA_PATH` は検証と診断のための上書きに限る。両 UI は設定とライブラリを共有し、同時起動しない。
- 応答は `apiVersion: 1` 付きの envelope とし、成功は `result`、失敗は `error.code` と `error.message`。コードは `unknown_method`、`bad_arguments`、`method_error`、`panic`、`not_started`。
- C の公開ヘッダ `cmd/uxcore/uxcore.h` を正本とし、ビルドスクリプトで cgo 生成ヘッダとの記号集合を照合する。

## Alternatives considered

- ネイティブ専用操作を `*App` の公開メソッドとして追加する案は、Wails API を意図せず拡張するため採らない。
- 全操作を個別の C 関数にする案は、境界の保守量が増えるため採らない。再生状態と FFT のみ型付きにする。
- 別のデータ保存先は二重管理を生むため採らない。

## Constraints

- `server/app_wails_adapter.go` だけが Wails runtime を import する。実際の Wails フロントエンドに登録されていない context で runtime を呼ぶと `log.Fatalf` でプロセスが終了する。ネイティブ配線ではイベント、WebView 操作、トレイ操作を Wails に渡さない。
- Wails 起動時は従来の runtime 配線に戻し、トレイの表示と終了は Wails runtime を呼ぶ。
- C へ渡す文字列はコールバック中だけ有効。Swift 側はコールバックから戻る前にコピーし、UI 更新はメインスレッドへ移す。
- 同期ディスパッチは短い操作向け。スキャン、同期、正規化などの長い操作は非同期入口から呼ぶ。Swift 側の型付きクライアントで用途別に選ぶ。

## Gotchas

- ダイアログは同期 Go 呼び出しを ID 付き要求・応答に変換する。キャンセル時は保留 ID を消し、遅れて届いた応答は無視する。
- `uxm_audio_snapshot` と `uxm_audio_fft` はディスパッチャや JSON を通らない。
- `go build .` は renderer の生成物を埋め込むため、この境界層の検証対象に含めない。

## ロックなしの再生状態

- 再生位置、サンプルレート、総サンプル数などを原子的に公開し、`Snapshot` はプレイヤーのロックを取得しない。C 入口のアプリ参照も原子的に取得する。FFT は短時間の専用ロック下で呼び出し元のバッファへ直接コピーする。
- 新しい曲・ライブ音源の開始、成功したシーク、停止で世代番号を増やす。一時停止と再開では増やさない。新しい値を保存してから世代番号を増やすため、新世代を見た読み手は先行する保存も観測できる。
- Wails の `AudioGetStatus` も同じ `Snapshot` を使い、長い再生操作中のポーリング待ちを避ける。返すキーは従来どおり。
- 公開 C ヘッダと cgo 生成ヘッダの `uxm_audio_snapshot_t` のフィールド宣言を、ビルド時に空白を正規化して照合する。

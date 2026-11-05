# K4-4: outputs.changed をホスト音声の変化で発行する

## 変更内容

- 既存の契約イベント `outputs.changed` を、ホスト音声のデバイス一覧またはシステム既定出力が変わったときに発行するようにした。契約（`api/openapi.yaml`）、生成物、新イベントの追加はない。
- `internal/playback/host_outputs.go` に `HostOutputState`（デバイス一覧のフィンガープリント、既定出力名、利用可否）と `(*Core).ObserveHostOutputs` を追加した。
  - 同一状態なら何もコミットせず、何も発行しない。
  - 状態が変わったとき（初回観測を含む）は一度だけ、既存のトランザクション経路（`mutate`）でコミットする。`outputs` トピックのイベントが発行され、その `outputsRevision` はコミット後の repository revision になる。`listOutputs` が返す revision と一致する。
  - 最後にコミットした状態は `Core` のメモリ上に保持する（`hostOutputsMu`、`hostOutputs`、`hostOutputsSeen`）。
- `TestEveryTransactionOperationIsClassified` の非発行 operation 一覧に `observeHostOutputs` を追加した。この操作は `outputs` だけを発行し、`playback.transitioned` の reason を持たないため。
- `server/app_audio.go`: レガシー監視（`StartDeviceWatcher`）がデバイス一覧の変化を検出したら `hostOutputsFingerprint` を更新し、既定出力が変わっていなければ観測を通知する。既定出力が変わった場合は `handleDefaultOutputChange` が既定への追従後に通知する（ロック取得失敗時も通知する）。
- 通知先は `App.hostOutputsObserver`（`atomic.Pointer`）。runtime 起動時（`startAPIRuntime`）に `APIRuntime.observeHostOutputs` を設定する。未設定（nil）なら何もしない。
- `APIRuntime.hostOutputAvailable` を追加し、`listOutputs` と観測の両方で同じ関数を使う（`!o.Headless && o.HostPlayer != nil`）。
- レガシーイベント `audio-devices-changed` と `audio-default-device-changed` は残した。

## 判断

- 観測状態の永続化は行わなかった。契約外の record を保存するには `storage` の collection と `openapi.yaml` の x-internal schema が必要になり、契約変更になるため。そのため、プロセス再起動後の最初の観測は必ずコミットされる（1 回の余分な `outputs.changed`）。永続化が必要なら、契約変更の判断を別途行う必要がある。
- `defaultOutputId` は従来どおり `hostAudio` のまま。
- 監視はGUI音声（`audioPlayer` と `ctx`）がある場合のみ動く。ヘッドレスでは通知されない。

## コミット

- `00208a55` test: ホスト出力の観測で outputs.changed を一度だけ発行する振る舞いのテストを追加（red: `red-k4-4.txt`、ビルド失敗を確認）
- `e5483515` test: 既定出力の変更後に既存レガシー監視がホスト出力の観測を通知するテストを追加（red: `red-k4-4-server.txt`、ビルド失敗を確認）
- `8ddde694` feat: ホスト音声の観測を outputs.changed として発行する ObserveHostOutputs を追加
- `89924793` feat: レガシー音声監視のデバイス変化を outputs.changed としてホスト出力に反映（分類テストの一覧更新と配線を含む）
- docs コミットは本ファイルの後に作成する。

## テスト結果（末尾）

- `go vet ./internal/... ./server`: exit 0（出力なし）
- `go test -count=1 -race ./internal/playback`: `ok  ux-music-sidecar/internal/playback 23.326s`
- `go test -count=1 ./server -run 'Audio|Device|APIRuntime|Playback'`: `ok  ux-music-sidecar/server 26.204s`
- `go test -count=1 ./internal/contracttest -run 'Ledger|Outputs|Playback'`: `ok  ux-music-sidecar/internal/contracttest 0.832s`
- `go test -count=1 ./internal/...`: exit 0。`ok ux-music-sidecar/internal/contracttest 353.307s` を含め、FAIL はなし。
- 生成器 `npm_config_offline=true go run -C tools/apigen . generate` を 2 回実行: どちらも exit 0。差分なし。

## クライアント（Mac Swift、Wails TS）への注意

- 生成型の変更はない。`OutputsChanged` の形（`kind`、`outputsRevision`、`defaultOutputId`、`selectedOutputId`）は従来どおり。
- `outputs.changed` を受けたら `listOutputs` を再取得する。デバイス変化時に、レガシーイベントを待たずに発行されるようになる。
- レガシーイベントは残しているため、現時点のクライアント変更は不要。移行は後続で行う。

## ホストで確認すること

- GUI 版を起動し、USB デバイスの抜き差しを行う。`outputs.changed` が変化ごとに 1 回だけ届き、`outputsRevision` が `listOutputs` の `revision` と一致すること。
- システム設定でシステム既定出力を切り替える。既定出力だけが変わった場合にも 1 回届くこと。
- 変化がないのに届かないこと（3 秒ポーリングの間に何も変わらない場合）。
- 再起動直後に 1 回余分に届くのは想定どおりか確認すること。
- ヘッドレスモードでは監視が動かないため、この通知は届かない。

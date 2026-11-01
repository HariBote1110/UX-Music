# LAN リモートのキュー操作と再生モード切替（＋曲一覧の列ずれ）

## Decision
- iPhone の Remote タブから「シャッフル／ループ切替」「キュー一覧と曲へのジャンプ」をできるようにした（2026-11-01、ユーザー決定でネイティブ版のみ対象。削除・並べ替え・次に再生は今回見送り）。
- API はすべて追加のみ:
  - `GET /v1/remote/state` に `queue: {available, shuffled, loopMode, index, count}` を常に付ける。2 秒ポーリングで重くならないよう曲一覧は含めない。
  - `GET /v1/remote/queue` で現在の再生順（シャッフル中はシャッフル後の順）の曲一覧。`path` と同期元情報は返さない（帯域とプライバシー）。
  - `POST /v1/remote/command` に `set-shuffle`（value 1/0）・`set-loop`（mode off/all/one）・`queue-jump`（value=index, songId）。
- 操作は Mac 画面のクリックと同じ `QueueSetShuffle` / `QueueSetLoopMode` / `QueueJump` を呼ぶ。`queue-state-changed` が出るので Mac 側の表示も追従し、設定保存も同じ経路になる。
- `queue-jump` は songId を一緒に受け取り、1 回のスナップショットで index と照合する。食い違えば 409 `queue_changed`（電話側の一覧が古い）→ 電話側で取り直す。

## Alternatives considered
- Wails 版にも対応 → 画面側（TS）がキューを持っていて Go キューは非アクティブなため、受け口を画面側にも作る必要がある。作業量が倍になるので見送り。Wails 版では Go キューが非アクティブなので 3 操作とも 409 `queue_unavailable` を返し、iPhone はボタンを無効表示にする。シャッフル／ループだけ Go 側に書くと画面側の状態とずれるので、それも拒否している。
- index だけでジャンプ → 電話が一覧を開いている間に PC 側でキューが変わると別の曲に飛ぶ。songId 照合を付けた。

## Constraints / Gotchas
- スナップショットから `QueueJump` までの間に競合の窓が少し残る（playqueue にロックは足していない）。実害は「意図と違う曲に飛ぶ」程度で、次の操作で直る。
- YouTube 埋め込み再生中でも新しい 3 操作は Go キューへ行く（`routeNativeEmbed` / `embedSessionActive` の分岐はトランスポート 5 操作だけを横取りする）。
- 曲一覧の列ずれ: SwiftUI では空のビュー（`if` が偽のときの結果）に `.frame(width:)` を付けても HStack 内で幅が確保されない。ハイレゾでない行の HR 欄が消えて、時間・回数が左に詰まっていた。セルは `Color.clear.frame(...).overlay { cell }` で常に幅を持たせる。

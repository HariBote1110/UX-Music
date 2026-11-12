# 出力先（物理機器）を契約に載せ、既定の変化に追従する（2026-11-12）

## Decision
- UX Music Next の試用で「出力先が正しく動かない」「出力先が変わると再生が始まらないことがある」と報告された。原因は二つ。
  - Mac 版はホスト実行（host executor）が再生を持つため、既定出力の変化を受けた `handleDefaultOutputChange` が旧経路のロックを取れず、追従せずに抜けていた。変化はそのまま消費され、古い PortAudio の機器で開こうとして失敗し、黙って停止していた。
  - 契約の出力先は `hostAudio` と `receiver/*` だけで、物理機器を選べなかった（phase4-plan の K4-4）。選択の保存もなかった。
- 追従：ホスト所有時も Player 自身の mutex で `FollowSystemDefault` を呼ぶ。失敗したら既定名を覚えず、次の 3 秒ポーリングで再試行。再生開始に失敗したら機器を引き直して 1 回だけやり直す。
- 契約：`Output.kind` に `hostDevice` を追加。`outputId` は `hostDevice/<機器名>`。`hostAudio` は「システムの既定に従う」。いまの選択は既存の `PlaybackSession.outputId` で示す。
- 機器の同一性は名前。PortAudio の番号は再初期化で変わるため使わない。
- 保存：Go が `setPlaybackOutput` 成功時に `platform.preferredOutputId` へ書き、起動時に戻す。保存した機器が無いときは既定に従い、設定は残す。Swift では保存しない。
- 機器の増減は CoreAudio の機器名一覧で検知し、変化したら PortAudio を再初期化する（PortAudio は一覧をキャッシュするため）。

## Alternatives considered
- 旧版と同じく番号を ID にする：抜き差しで別の機器を指すので不採用。そのため旧版の「隠す」設定（番号）は引き継げない。
- 選択した機器を Swift 側で保存する：Wails など他の画面と分かれるので不採用。

## Constraints / Gotchas
- `setPlaybackOutput` は claim のあとに機器を選ぶ。選択に失敗しても claim は戻さない（原子性の穴として既知）。
- 同名の機器が二つあるときは最初の一つだけを載せる。
- 実機（抜き差し・Bluetooth・名前の地域化）での確認はテストの外。

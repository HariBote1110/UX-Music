# P4-P1：再生記録を契約に寄せる（2026-11-12）

## わかったこと

- 再生の記録は二通りある。
  - 契約：host の再生エンジンが `PlayObservation` を出し、`internal/playback/reports.go` の `acceptObservations` が observation・履歴・`TrackStatistics.playCount` を書く。エンジンは `UXM_HOST_EXECUTOR=1` のときだけつながる。Mac（`cmd/uxcore/abi_v2.go:56`）は付けるが、Windows の Wails 版と `--serve` は付けない。
  - 旧：キューが曲を始めると `IncrementPlayCount`（`server/app_playlist.go:79`）が旧の `sync-play-events` の log と `playcounts` の store を書き、旧の経路ですぐ相手へ送る。
- このため Windows 版の再生は契約の再生回数に入らない。契約の `runSync` は observation を運ぶが、Windows で聴いた分は相手に届かない。
- 契約の同期は observation を track の id で突き合わせ、`(originDeviceId, deviceSequence)` の receipt で二重に数えない（`TestHistoryNoDoubleCount` など）。二台をまたいで再生回数を確かめるテストはない。
- 旧の `playcounts` はまだ読まれている：Wails の `LoadPlayCounts`・`GetSituationPlaylists`、LAN の situation playlists（iPhone の「For You」）。Mac は契約の `Track.statistics.playCount` を読む。
- 旧のすぐ送る経路（`/v1/sync/library/events`）と `/v1/remote/play-event` には、どの端末も送ってこない。iPhone は再生を報告せず、TV は契約の `appendPlayObservations` を使う。

## 決めたこと

- **一回の再生は、契約の observation 一件だけで記録する。**
  - host の再生エンジンがつながっているとき（Mac）は、エンジンの報告だけを使う。キューの旧の経路は何も記録しない。
  - つながっていないとき（Windows・`--serve`）は、キューの経路がエンジンと同じ形の observation を作り、同じ `acceptObservations` に渡す。数え方（いつ「数えた」とするか）はエンジンの報告にそろえる。
- 旧の `sync-play-events` と `playcounts` には、もう書かない。読む側（`LoadPlayCounts`・`GetSituationPlaylists`・LAN の situation playlists）は、契約の `TrackStatistics` と履歴から同じ形を作って返す。旧の回数は、一回の変換で base として入っている（F40）。
- 相手へ届けるのは `runSync` だけにする。旧のすぐ送る経路、受ける route、`/v1/remote/play-event`、旧の端末記録を読む処理（`ListSyncDevices` など）は消す。一回の変換が読む `syncKnownPeers` の鍵と、LAN の認証に使う `deviceAuthTokens` は残す。
- 二台で確かめるシナリオを足す：A で再生を記録し、B が pull すると B の `listTracks` の再生回数が 1 増える。もう一度 pull しても増えない。

## 単位

| 単位 | 内容 | 担当範囲 |
|---|---|---|
| P1 | 記録を契約の一本にし、旧の store の読み手を契約から作る。 | `server/app_playlist.go`・`app_queue.go`・`situation_playlists.go`・`app_remote_lyrics_playlists.go`・`internal/playback` |
| P2 | 二台での再生回数のシナリオ。 | `tools/e2everify/**` |
| P3 | 呼ばれなくなった旧の経路を消す。 | `server/app_sync*.go`・`app_remote_play_event.go`・`internal/uxsync` |

- P1 と P2 は並べて進める。P3 は P1 のあとに進める。

## 実装と検証（2026-11-12）

- P1（b30eb041〜0ddeacd0）：host の再生エンジンがないとき（Windows・`--serve`）は、曲が最後まで再生されたときだけ observation を一件作る。止めた・飛ばした・置き換えた再生は記録しない。Mac の再生エンジンも `ended` しか報告しないので、二つの数え方がそろう。旧の版は曲を始めた時点で数えていたが、それはやめた。旧の再生回数の読み手は、`playCountsForLegacyReaders()` で契約の統計から同じ形を作る。
- P2（60336c0d）：シナリオ 87 を足した。
- シナリオ 87 で見つけて直したもの：
  - observation の `deviceSequence` を、変更の log の通し番号と同じものとして扱っていた。B の ack が A の head を超え、A に拒まれていた（9391a54a・8a045006）。
  - 相手の失敗を変換するときに、型付きの nil の details が `details: null` になっていた。job の終わりの書き込みが拒まれ、job が `running` のまま残っていた（c3cca945〜d26a51fe）。終わりの書き込みが失敗したときは記録して一度やり直し、それでも失敗したら `internal_error` で終える。
- P3（e777005b〜5a048af1）：旧のすぐ送る経路、`/v1/sync/library/events`、`/v1/remote/play-event`、`ListSyncDevices`、旧の端末記録を読む処理を消した。TV は契約の `appendPlayObservations` で報告するので、影響はない。
- 最後の検証：
  - Go：失敗は既知の 1 件だけ。
  - renderer：テスト 516 件合格。
  - ハーネス：pass 113・fail 0。sync と pairing の検査 48 件はすべて合格（シナリオ 87 の 3 件を含む）。
  - Mac：1034 件合格。
- 残るもの：
  - 再生ごとに `FileLocators` を順に探す（性能は測っていない）。
  - 本物の音声で、曲の終わりの位置を確かめていない。

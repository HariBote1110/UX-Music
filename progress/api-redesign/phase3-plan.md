# Phase 3 全機能の契約化 — 作業単位（2026-11-03）

SSoT は [README.md](README.md)。完了条件（README §3）は「旧機能すべてに型付き fixture か明示的な削除が対応している」。この条件の検査は [p3-00/ledger.tsv](p3-00/ledger.tsv) と `internal/contracttest` の `TestLegacyCoverageLedger` が担う。最終受入では `UXM_LEDGER_STRICT=1` で GAP の残りをゼロにする。単位の詳細は [p3-00/units.md](p3-00/units.md) にある。

## 設計判断

- **GAP は新しい operation を増やさずに埋める**。P3-00 が挙げた 7 件は、どれも既存の結果 schema への任意項目の追加で表せる。

  | GAP | 埋め方 |
  |---|---|
  | `getPlaybackGainDiagnostics` / `getPerformanceDiagnostics` | `getDiagnostics` の結果に任意の playback gain と Go runtime の項目を足す |
  | `inspectTrackTagComparison` | `getTrackMetadata` の item に、file 側の metadata・不一致項目・書込不可の理由・bitrate を任意で足す |
  | `resolveYouTubeMetadata` / `listYouTubeCaptionTracks` / `getYouTubeLoudnessDiagnostics` | `resolveYouTube` の結果に author・duration・artwork・description・型付き caption・loudness（取れないときは unavailable）を任意で足す |
  | `getMtpDeviceInformation` | `MtpDevice` に manufacturer・model・version・serial・product を任意で足す（local 専用の操作なので LAN には出ない） |

- **YouTube は公式再生のみ**。取得できない値は型付きの unavailable で返し、非公式の抽出には戻さない。
- **保存先の不足は契約単位（P3-C）がまとめて x-internal schema と collection にする**。対象は次のとおり。
  - TLS の識別情報
  - peer の許可と Sync の方針
  - cache の pin と索引
  - upload の途中記録
  - sidecar の割当てと peer の到達情報
  - Sync の checkpoint と ack
  - relay の遅延通知 event

  service の単位は独自の collection を作らない。
- **各 service は新しい package を一つ占有する**。旧 `server/App` は読むだけで、公開されている低層 package（scanner・lyrics・playlist・cdrip・mtp・normalize など）を呼ぶ。`internal/application`・`server/apiruntime*.go`・`internal/contracttest/phase3_*` は合成単位（P3-16）だけが編集する。
- **書込みは 1 要求につき 1 commit**。entity・ChangeLog・receipt・Job を同じ commit で確定する。手本は `server/apiruntime_settings.go` と `internal/playback`。

## ラウンド

| ラウンド | 単位 | 前提 |
|---|---|---|
| A | P3-C 契約追補、P3-01 library の読み取りと CollectionResolver、P3-05 歌詞、P3-06 プレイリストと推薦 | なし（P3-01 と P3-06 の依存は interface の注入で切る） |
| B | P3-02 scan・import・delete、P3-03 metadata と artwork、P3-04 loudness と normalise、P3-07 pairing・TLS・credential | P3-C、P3-01 |
| C | P3-09 MTP、P3-10 CD、P3-11 platform、P3-12 YouTube 公式、P3-17 device | P3-C、P3-02（CD の取込み）、P3-07（device） |
| D | P3-15 upload、P3-18 Sync protocol、P3-14 relay | P3-C、P3-07 |
| E | P3-13 download と cache、P3-08 Sync runner | P3-15、P3-18 |
| F | P3-C3 契約追補（Round C〜E の依頼）、P3-INF 基盤追補（jobs の JobDefinition ChangeLog、FileBlobStore.DeleteBlob、GrantIssuer、media の LeaseChecker / Touch hook） | A〜E |
| G | P3-RF2 各 service が P3-C3・P3-INF を採用（syncrunner・syncprotocol・mediadownloads・relayservice・deviceservice・mtpservice・discservice・officialyoutube・platformservice） | F |
| H1 | P3-16a 合成の骨格：application の port と facade を全 operation に広げ、`internal/phase3adapters` で全 service を組み立てる（composite・共有資源・定期処理・hook・importLegacyDevicePreferences） | G |
| H2 | P3-16b 接続：`server/apiruntime*` を phase3adapters に切り替える。公開イベントの射影と非公開記録の除外、eventWatermark、特殊な body の operation、全 transport の fixture、strict 台帳 | H1 |
| H3 | 仕上げ：`readRelay`・`proposeSyncMutation` を LAN 専用に改め、bridge/Wails の skip を「非公開」の検査に置換。固定日付の時計に依存した単体テストを実時計基準に修正 | H2 |

Codex の使用上限を考え、同時に走らせるのは 4 本までとする。

## 完了（2026-11-04）

Phase 3 は H3 で完了した。受入の結果（HEAD 起点の作業ツリーで確認）:

- `UXM_LEDGER_STRICT=1` の `TestLegacyCoverageLedger` が通過。GAP の残りは 0、operation は 143。
- 全 operation を少なくとも一つの transport で実際に呼び出す（143/143）。skip は 0。
- `go test ./internal/...` は全件通過。主要 9 package は `-race` でも通過。
- `go test ./server` で落ちるのは旧 App の `TestMetadataLibrarySaveFailureRestoresFiles` だけ（Phase 4 で旧 App と一緒に撤去する）。
- 報告は [p3-16/H2.md](p3-16/H2.md)・[p3-16/H3.md](p3-16/H3.md)。下の引継ぎのうち「Phase 4 に送るもの」と Round G の依頼は未着手のまま残る。

## 合成単位（P3-16）への引継ぎ

ラウンドごとに見つかった、合成時に片付けるべき事項を書き足す。

- **Round A**
  - （P3-RF で解消）冪等キーの扱いが揃っていない。librarycatalog は RequestID が空なら invalid_request、lyricsservice は入力 hash で代用する。Round B 以降は前者に揃えたので、lyricsservice も合わせる。
  - playlist の変更が `library.changed` に変換されている（`server/apiruntime_events.go` の runtimeInvalidation）。`library.playlistChanged` への専用変換が要る（p3-06/INTEGRATION.md）。
  - librarycatalog に注入する PlaylistTracks は revision を受け取らないため、playlist 参照の revision を照合できない（p3-01/INTEGRATION.md）。
- **既存テスト**
  - `go test ./server` の TestMetadataLibrarySaveFailureRestoresFiles は Round A より前から赤い。旧 store では、この test が想定する保存失敗が起きなくなった。同じ保証は P3-03 が新しい保存層で持つので、旧 test は旧 App の撤去とあわせて削除する。
  - `go test ./server` を実行すると、package 直下に `server/repository.sqlite` が残る。相対パスの DataDir を使う test があるので、t.TempDir() に直す。
- **Round B で出た契約・基盤への依頼**（P3-C2 が契約と基盤を足し、P3-RF が各 service に採用した。tombstone の保持と回収は P3-18。残るのは PairingSecrets を公開イベントへ流さないことだけで、P3-16 が扱う）
  - internal/jobs: `Accept` が独立した commit で、Receipt と期待 revision を一緒に確定できない。受付・冪等 Receipt・revision 検査を一つの commit にする API を足す（P3-02・P3-04）。
  - JobItemResult に scan・import・delete 用の結果型がない（P3-02）。artwork import の結果型もない（P3-03）。`MetadataUpdateItemResult` には libraryOnly の理由を載せる欄がない（P3-03）。
  - `ArtworkAssignment.artworkId` が必須なので keep を表せない。clear 後の結果も表せないので、`ArtworkAssignmentResult.artworkId` を任意にする（P3-03）。
  - `fileMetadata`（TrackMetadata）に title と album がない。ファイル側の値を比較表示できない（P3-03）。
  - Sync の tombstone を保存する collection がない。今は ChangeLog の Delete だけで表している。P3-18 で保持場所を決める（P3-02）。
  - `PairingInvitation` の説明には「host 全体で 60 回/分」とある。実装は送信元ごとに 10 回/分だけなので、どちらに揃えるか決める（P3-07）。
  - `PairingSecrets` の ChangeLog には非公開の hash が入る。生の JSON を公開イベントへ流さないこと（P3-07 → P3-16）。
- **Round C で出た契約・基盤への依頼**（Round D の追補単位で扱う）
  - `NetworkStatus` に自ホストの SPKI pin・interface・peer の到達情報（PeerAuthorisationRecord の公開射影）を返す欄がない（P3-17）。
  - `SidecarAssignmentSet.primaryReceiverDeviceId` が必須なので、割当ての解除を表せない（P3-17）。
  - mDNS の TXT が SPKI pin を広告しない。広告側に `spkiFingerprint=` を足すか、QR から pin を渡す（P3-17 → P3-16）。
  - `AcceptInCommit` は JobDefinition の ChangeLog を書かない。必要なら jobs 側で足す（P3-17）。
  - YouTube のサムネイル（外部画像 URL）を表す schema がなく、artwork は unavailable で返している（P3-12）。
  - `FileSelection` は取消しと timeout を区別できない。`Dependency` は path と probe エラーを wire に出せない（P3-11）。
  - pairingservice と deviceservice が共有する SecretStore の保存場所・権限・バックアップを合成時に決める（P3-17 → P3-16）。
  - **jobs 基盤**: `AcceptInCommit` と Start・SetResult・Finish の commit が JobDefinition / JobItems の ChangeLog を書かない。呼出側は JobId を事前に知らないので補えず、`jobs.progress` や item のイベントが出ない（P3-17・P3-09・P3-10）。Job の公開イベントは jobs の Notifier から出ており、各 service は自分の item commit に ChangeLog を付けているので、実害は「全 entity 変更に ChangeLog」の規則との不整合だけ。P3-16 が internal/jobs に JobDefinition の ChangeLog を足し、jobDefinitions は公開イベントへ射影しない。
  - MTP: storage 一覧の cursor/limit、計画の TrackId 配列と転送先 storage/folder の指定、重複理由の enum（P3-09）。`pkg/mtp.Manager` は最初の 1 台しか扱えない。
  - CD: `releasesPageRef` に対応するページ型と取得 operation がない。DiscMetadata の revision と DiscTrack の title がない（P3-10）。
  - grant をプログラムから発行する口（GrantIssuer）が platformservice にない。P3-09・P3-10 は fallback の署名で宣言している（P3-16 が実装を足す）。
- **Round D・E で出た契約・基盤への依頼**（P3-14・P3-13・P3-08。契約の追補は P3-16 の前に追補単位で扱う）
  - **asset が未着の新規 track の pull ができない**: P3-18 は参照 asset のない track を deferred にする。一方 P3-13 の `DownloadTracks` は、既存の Track と ReplicaProvenance を前提にしている。このため P3-08 は deferred を残したまま止まる。catalogue と媒体の readiness を分けるか、検証済みで未適用の replica を入力に取れる download 契約が要る（P3-08・P3-13・P3-18 → P3-C）。
  - 全履歴が圧縮済みのときに、snapshot から直接復旧できない。SyncEntity は originSequence・changeId・payloadHash を持たないので、現状は resync_required で止まる。元の SyncChange を返す snapshot か、原子的な snapshot import の契約が要る（P3-08 → P3-C・P3-18）。
  - SyncCheckpointRecord に cursor と direction の欄がない。pull cursor は `pull:<peer>` の checkpoint と永久 Receipt で代用している（P3-08 → P3-C）。
  - JobItemResult に、Sync の転送結果（件数・未解決・拒否履歴・停止理由）を表す型がない。owner proposal の結果型もない（P3-08 → P3-C）。
  - relay の lease 更新操作がない。LeaseTTL（任意）と ttlSeconds=300（固定）が食い違っている。eventWatermark は ChangeLog.Sequence で代用しており、Broker の採番とは一致しない（P3-14 → P3-C・P3-16）。
  - FileBlobStore に DeleteBlob がない。P3-13 は BlobPath と os.Remove で消している。Promote と排除が並行したときのロックも共有ストア側で揃える（P3-13 → P3-15・P3-16）。
  - P3-16 が接続するもの:
    - media
      - lease の照会（LeaseChecker）、`WithLeaseGuard`、`Touch`、queue の認可 adapter（P3-13）
      - evicting のまま残った entry の起動時の照合と、参照のない blob の回収（P3-13）
      - relay の RelaySource / LeaseVerifier を readRelay に振り分ける。SessionClosed・SourceChanged・RevokeSubject・RevokeGeneration・Close の hook（P3-14）
    - sync
      - RunAuto を定期処理と peer 発見時に呼ぶ（P3-08）
    - 横断
      - Notifier と Cancel を持つ Jobs ラッパー、適用後の取消しの hook（P3-08）
      - PinningClient の重複を共通 client にまとめる（P3-13・P3-17）
- **Round G で出た契約・基盤への依頼**（P3-RF2a。次の追補か Phase 4 で扱う）
  - SyncCheckpointRecord に originWatermarks の型付き欄がない。固定 marks は SnapshotMetadata と command Receipt に置いている。
  - 再生記録の deviceSequence とカタログの ChangeLog sequence が、同じ origin の中で混ざる。marks だけでは未知 entity の重複を判定できず、ownerRevision と observation identity で判定している。
  - repository Snapshot は、全件を圧縮したあとの head と floor を返さない。圧縮の完全な検出と、消えた履歴の厳密な水位には基盤 API が要る。
  - snapshot import は全件をメモリに載せる。大規模データでの性能と、永久 Receipt の保持量は未検証。
  - 全件圧縮で保持墓標まで失ったあとの、削除済み replica の掃除方針。
  - Phase 4 に送るもの:
    - push 前の transcoding（policy の encoding は記録だけしている）
    - playlist entry の転送
    - upload が期限切れになったときの再作成
    - relay の registry・Receipt の保持上限

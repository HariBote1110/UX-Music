# go-taglib Phase 0 総合判定

## 目的／仮説

計画書 §3 方式 A が UX Music のタグ編集エンジンとして適するか判定する。事前仮説は [protocol.md](protocol.md)、追加仮説は [supplement-protocol.md](supplement-protocol.md)。**判定は採用（以下の Phase 1 制約付き）**。無条件に現行 reader と互換、runtime を一定時間後に閉じられる、再スキャンでも重複しないという前提は棄却済み。

## 環境

macOS 26.6.2 (25G83)、darwin/arm64、Go 1.25.5。go-taglib v0.15.0／TagLib 2.1.1、wazero v1.11.1-0.20260428013916-2bbd517b7633、dhowden/tag v0.0.0-20240417053706-3d75831295e8、ffmpeg 8.0.1。[詳細・環境変数](../results/environment.txt)。アプリは起動していない。変更先は metadata_research/ のみ。

## 手順

リポジトリルートから順番に実行する（初回のキャッシュコピー・環境固定は run.py）。キャッシュと TMPDIR もこの研究ディレクトリに閉じる。主 go.mod は使わない。

```sh
python3 metadata_research/tools/run.py
python3 metadata_research/tools/duplication.py
python3 metadata_research/tools/supplement.py
python3 metadata_research/tools/numbering.py
python3 metadata_research/tools/deletion.py
python3 metadata_research/tools/size.py
python3 metadata_research/tools/report.py
python3 metadata_research/tools/validate.py
```

ホスト module cache の対象 4 module を研究 cache へコピーし、独立 go.mod の replace で固定する。GOPROXY=off／GOFLAGS=-mod=mod。再実行は生成物と JSON を更新する。cold cache ディレクトリは再実行前に run.py が毎回初期化する。全 argv は [commands.json](../results/commands.json)、補足の argv は各 script を参照。6 回中先頭除外、5 回を集計。サイズ・build は決定的な成果物、race detector は補助 1 回。

## 結果

| 実験 | 仮説 | 実測結果（先頭除外） | 判定 |
|---|---|---|---|
| [1. 往復](roundtrip.md) | 各形式を scanner で再読できる | 7 形式のデコード音声 MD5 5/5 一致、既存タグ保持 5/5。WAV は reader 不可。複数値 Artist、Vorbis 系番号に不一致 | マッピング制約付き採用 |
| [2. 差し替え](safe-replace.md) | 一時コピー編集・rename 後も旧 FD が維持 | 5/5 成功、旧 FD 読取 22 回中央値（22–23 回） | 採用 |
| [3. 費用](cost.md) | 初回コストに偏り、残留を許容できる | cold 初回 134.501 ms（126.699–139.538）、warm 9.305 ms（6.883–11.212）。100 回後 RSS 約 40／20 MiB、baseline 約 8.7 MiB | 遅延初期化採用、実機予算確認必須 |
| [4. c-archive](c-archive.md) | 現行 frameworks でリンク・実行できる | build／link 成功、C→Go→ReadTags 5/5、戻り値 0 | 採用 |
| [5. 並行・破損](concurrency-corruption.md) | 並行安全、破損はエラー | 別ファイル 160 call×5 回で混線なし。破損 105 試行で panic／timeout なしだが MP3／WAV は成功扱い | 直列運用採用、エラー万能説棄却 |
| [6. 重複](reimport-duplication.md) | path 固定なら再スキャンでも重複しない | ALBUM／ALBUMARTIST 変更後の library 再スキャンで 1→2 件、各 5/5。外部未変更なら 1 件維持 | 現行経路の無変更流用は棄却 |

タグ単独の最小バイナリ追加量は **5,451,584 byte（5.199 MiB）**。RSS とディスクサイズは別指標。cold first の heap 約 16 MiB は強制 GC 後約 0.86 MiBへ減るが、RSS は OS 回収の影響が大きい。runtime／compiled module の公開 Close はない。全定量値・範囲は各ノート参照。

## 結論

**方式 A を採用する。** C++ を本体のビルドに追加する必要はなく、要求する音声・画像・主要タグとカスタムタグを研究試料では保てた。見つかった主な障害は現行 reader の読み方、再取り込みの path 計算、エラー検証の不足であり、方式 D への切替だけでは解消しない。

Phase 1 には次をそのまま制約として渡す。

1. **書込対象**: MP3、FLAC、m4a AAC／ALAC、Ogg Vorbis、Opus。WAV はライブラリのみ。YouTube／remote の扱いは既存計画どおり。Opus を除外する根拠はない。個別ファイルの読込・検証に失敗した場合は failed とする。
2. **変更分だけ opts=0 で保存**。Clear は使わない。空文字の削除は空配列で表現する。関係ない ARTIST 等を読み直して全タグ書き直しすると、既存複数値の表現を壊すため禁止。今回の保持実証は ReplayGain、ID3 TXXX、iTunes freeform atom の試験キーに限る。
3. **複数アーティスト編集は単一の連名文字列**。表示例 `歌手一 / 歌手二`。未変更の配列値は保持する。配列として本格サポートするなら scanner reader 対応を先に行う。
4. **番号の形式**: MP3／m4a は TRACKNUMBER=`3/12`、DISCNUMBER=`2/4`。FLAC／Vorbis／Opus は TRACKNUMBER=`3`、TRACKTOTAL=`12`、DISCNUMBER=`2`、DISCTOTAL=`4`。現 scanner は総数を捨て、Composer を Song に格納していないため、Phase 1 のモデル／取得 API で保持が必要（internal/scanner/scanner.go:15–32、136–145）。
5. **検証は go-taglib と dhowden/tag の両方**。変更値・画像ハッシュを確認。Composer 削除は raw 又は go-taglib の COMPOSER 欠落で確認し、Vorbis 系 Composer() の Artist フォールバックを保存値として扱わない。画像・ReadProperties の nil error を正常性判定に使わない。入力から既存の音声 properties を確かめ、出力の不変性もチェックする。
6. **m4a の表紙削除は現 reader では公開しない**。一時コピーで削除しても dhowden/tag がエラーなら rename せず failed。空 covr の扱いを reader 又は書込み側で直し、独立往復テストを通してから対応扱いにする。画像の追加／置換は確認済み。全画像削除は index 0 だけの WriteImage(nil) では不十分。
7. **安全な保存**: 同一ディレクトリの temp copy→検証→rename。元 ID/path を維持。曲単位の書込み排他、他のファイル変更処理との競合、失敗後 cleanup、権限・拡張属性維持、必要な fsync を扱う。今回はメタデータ変更後の FD バイト整合性までの実証で、実 decoder の継続再生は実機で確認する。
8. **重複対策は必須**。library 配下の既存ファイルは importSongsToLibrary のタグ由来 destination へコピーせず、そのまま同一 path/id で merge する。未変更の外部原本の再取込と、外部タグ変更後の再取込を別ケースで扱う。後者には provenance 等の方針を定める。一般的な「重複なし」を現実装のまま約束しない。
9. **初期化は最初の編集時のみ**。通常スキャン・起動時に API を呼ばない。v0.15.0 には N 秒後 Close の手段がないため、常駐保持を前提に予算を決める。強制停止／確実なメモリ回収が必要なら別 worker process 又は runtime 所有 API のある upstream／fork を検討する。Phase 1 は直列処理。panic 境界を設けるが、goroutine timeout だけで実行を止められると説明しない。
10. **ライセンス・配布**: 同梱 wasm と Go 依存のライセンスを配布一覧に追加する。Go の最小要件は 1.25（現行 1.25.5 は適合）。ライセンス本文・配布方法の最終確認と、macOS 14.2 target／Windows は実装段階で検証する。

## 次の一手／未検証

実アプリでの測定は orchestrator が行う。独立 CLI の RSS をアプリ全体の footprint に足して見積もらない。

- 同一ホスト・同じライブラリ・同じビルド設定で、変更前／依存導入後の未編集／初回編集直後／100 曲編集直後／hide＋40 秒（追加で 120 秒）を測る。最初の編集を開くだけと保存時も分ける。各条件 6 回、先頭除外の 5 回を中央値・min–max で比較する。
- `footprint <pid>` の **physical footprint 合計** を [旧 baseline-footprint.md](../../go_memory_research/notes/baseline-footprint.md) の起動直後 100 MB・hide 後約 98 MB と同じ指標で比較する。旧記録は別 macOS なので、現在の未変更ビルドの再測定を主対照とする。`untagged (VM_ALLOCATE) dirty`（旧約 43–44 MB）、native MALLOC dirty（旧約 37 MB）、peak footprint も記録する。
- 併せて `ps -o rss= -p <pid>`（KiB）と Go runtime.MemStats の HeapAlloc／HeapSys／Sys を採る。RSS はこの CLI の mach resident_size と概ね対応する指標で、physical footprint と同じ数値ではない。追加実装は今回行っていない。
- cold はタグ編集をまだ使っていないプロセスかつ compilation cache のない状態、warm はディスク cache のある新プロセス、連続編集は同一プロセスで分ける。アプリ専用のテスト TMPDIR を指定すれば実 cache を消さず比較できる。
- 暫定の判断基準として、編集後 hide＋40／120 秒の **footprint 増加 15 MiB 以下、継続編集で増加傾向なし**を提案する（製品合意済みの基準ではない）。超える場合は常駐許容を再判断。CLI の cold 一時 RSS 約 40 MiBを footprint の増加量と混同しない。
- 長い実音源、大きな表紙、破損の追加 corpus、複数表紙、バックアップ・外部 volume・TCC、再生中／シーク中の差し替え、編集後再スキャン・外部原本再取込を使い捨てライブラリで確認する。

提案コミットメッセージ: `research: go-taglibの形式互換性と実行コストを検証しPhase 1の採用条件を整理`

# ネイティブ Mac 版: 設定・EQ・出力デバイス・For You・ビジュアライザーの移植（第 2 波）

## Decision

- 2026-10-16: Web UI の再生まわりと設定をネイティブ SwiftUI 版へ移した。Go は触っていない（CoreClient ラッパー・Store・ビュー・純 Swift ロジックのみ）。状態の正本は Go のままで、設定は `SaveSettings` を書いた直後に `GetSettings` を読み直す。
- 設定画面: Web と同じアプリ内オーバーレイ（`SettingsOverlay`、カテゴリ一覧＋検索）。サイドバーの「設定」と ⌘, のどちらも `model.openSettings()` を呼び、Esc で閉じる。SwiftUI の `Settings` シーンは廃止して重複 UI を持たない。カテゴリは 一般 / 再生・オーディオ / ライブラリ / 外観 / YouTube / 詳細。検索は Web の `applyFilter` と同じ（現在のカテゴリ内を絞り、一致の無いカテゴリは薄くする）。文言は `SettingsCatalogue` に Web と同じものを持ち、ビューと検索が同じ値を使う。
- 移した設定値: Analysed Queue と有効期間（スライダー 1/3/7/14/30 日）、イースターエッグ、インポートモード、CD リッピングモード、ビジュアライザーモード、YouTube 再生モード/ダウンロード品質（`enableYoutubeAdvancedModes` のときだけ上級項目）、グリッド密度。`SaveSettings` は最上位キー単位のシャロー・マージなので `analysedQueue` は `{enabled, decayDays}` を丸ごと送る（`AppSettings.analysedQueuePatch`）。グリッド密度は旧 UserDefaults をやめて Go の `gridDensity` に統一した（旧値の移行はしない）。
- 音声: グラフィック EQ（10 バンド・7 プリセット＋カスタム・リセット・ON/OFF・Web と同じ曲線描画）を右ペインの EQ タブと設定の「再生・オーディオ」に置く（`EqualiserView` を共用）。計算は `EqualiserMaths`（Web の `eq-maths.ts` の数値と同じ）、保存は Web と同じ `equalizer = {active, preamp, bands, bass, mid, treble}` を 200ms デバウンスして `SaveSettings`、反映は `AudioSetEqualizer`（OFF のときはフラットな 0 を送る）。旧 Bass/Mid/Treble だけの保存は一度だけバンドへ畳み込む。
- 出力デバイス: 再生バーのボタン＋ポップアップ（`AudioListDevices`、先頭は「システムデフォルト」、OS 既定に★）。切り替えは `AudioSetDevice` のあと `audioOutputId` を保存。右クリックの「このデバイスを非表示にする」と、設定の「表示するデバイスを管理...」で `hiddenDeviceIds` を編集する。
- 音声情報: サンプルレート / ビット数 / ファイル形式とハイレゾのバッジ（ロスレスかつ 88.2kHz 以上または 16bit 超）。曲データ（Go のライブラリ）から `AudioInfo` が作る。
- For You: `GetSituationPlaylists` のカード（タイトル・説明・アートワーク）と空状態カード。カードを開くとプレイリスト詳細と同じ作りのページで、再生は Web と同じ `QueuePlaySongIDs("playlist", タイトル)`。カードの並びはキーの昇順。
- ビジュアライザー: 再生中の曲の行のインジケーター（Web と同じ位置）に、アクティブ（6 本・40ms ごとに `AudioGetFrequencyData`）とスタティックを描く。写像（`VisualiserMapping`）と動作の判定（`VisualiserPolicy`）は純 Swift でテスト済み。エコモード（既定オン）は「画面に見えていて再生中のときだけ」ポーリングする。
- 範囲外として手を付けていないもの: 連携（モバイルのペアリング QR・UX Sync）、UI テーマ（MusicCenter はレイアウト切替でネイティブに対応物が無い）。

## Alternatives considered

- 設定を SwiftUI の `Settings` シーン（別ウィンドウ）にする案: Web と操作が変わり、サイドバーの「設定」と二重になるため採用しない。
- EQ/設定の状態を Swift 側で正本にする案: Web が Go の設定を正本にしているので、保存後に読み直す方式にした。
- ビジュアライザーを SwiftUI の `TimelineView`/`Canvas` で描く案: 40ms ごとに SwiftUI の再描画が走り、曲一覧全体に波及しうる。レイヤー（`CAGradientLayer`）と `Timer` で独立させ、スタティックは `CAKeyframeAnimation`（Timer 無し）にした。
- デバイスの「現在」を `AudioGetCurrentDevice` だけで決める案: Go は起動時に保存済みデバイスを復元しないため、保存済みの `audioOutputId` と突き合わせて印を付ける。

## Constraints / Gotchas

- Go は `analysedQueue`・`enableEasterEggs`・`importMode` を読まない（保存のみ）。Web と同じ挙動なので移植側では何もしていない。
- Web は起動時に `equalizer`・`audioOutputId` を読み直さないが、ネイティブは `equalizer` を読んで `AudioSetEqualizer` に適用する。Web の Go 分岐のデバイスポップアップは `hiddenDeviceIds` を無視する（ネイティブは反映する）。
- Web の EQ 曲線の色指定は無効な値で実際には淡い白で描かれるため、描かれた結果に合わせた。Web のスタティック SVG は CSS で隠れているが、ネイティブは本来のアニメーションを実装した。
- 再生バーの `AudioGetFrequencyData` は音量 0 でもデータが来る（音量の前で取っている）ので、検証は音量 0 のままでも見た目まで確認できる。
- `NSWindow.occlusionState` は `open -g` で他のウィンドウの裏に起動すると `.visible` にならない。エコモードがオンだとポーリングは 0 になる（意図どおり）ので、検証でライブ描画を見るにはエコをオフにする（`defaults write com.uxlabs.uxMusicMac visualiserEcoMode -bool false`）。`--debug-eco` のような起動引数でウィンドウが出なくなる現象があったため、引数は廃止した。
- ビューの Store/画面は相互参照が多く、View 層のコミットは単体ではビルドできない粒度がある（最終コミットではビルドとテスト 200 件が通る）。
- CPU（Debug ビルド・`top` 1 秒×20 回の平均・各 3〜5 回）: 曲一覧で再生・インジケーター非表示相当（エコ・画面外でポーリング 0）が約 17%、ビジュアライザー ON が約 19.6%（差は約 2.4 ポイント）。別画面（アルバム、インジケーター無し）の再生は約 13%。基底の約 13〜17% は再生中の UI 更新ぶんで、この波の変更によるものではない。

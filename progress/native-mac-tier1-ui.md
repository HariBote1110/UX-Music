# ネイティブ Mac 版 Tier 1 画面（SwiftUI）

## Decision

- 画面の骨格は Web UI（中央の一覧と右ペイン）を基本にしつつ、左の列と再生操作は macOS 標準の部品にした（ユーザー要望）。
  - 左の列は `NavigationSplitView` の標準サイドバー（`List(selection:)`＋`.listStyle(.sidebar)`）。検索は `.searchable(placement: .sidebar)`、⌘1〜5 は表示メニュー、設定は `Settings` シーン（⌘,）、ライブラリの追加はファイルメニュー「ライブラリの場所を選択…」（⌘⇧O）とサイドバー下端の + ボタン。
  - 再生操作は Music.app と同じくウインドウのツールバーへ移し、下端の再生バーは廃止した。左に再生操作、中央にアートワーク・曲名・細いシークバーの表示、右に音量。
  - 中央の表示はウインドウ幅に比例して伸縮させる（`ToolbarLayout`）。ツールバー項目は理想幅で並ぶので、固定幅だと 1024pt で音量が「»」のあふれメニューに押し出された。
  - 右ペインは inspector 列にせず、詳細列の中の HStack に残した。inspector はツールバーを区切り、中央の再生表示の幅を削るため。
  - 配色は `UX-Music-Mac/Sources/UI/Theme.swift` にだけ置く。アプリはダーク固定（`NSApp.appearance = .darkAqua` と `.preferredColorScheme(.dark)`）。開発言語を ja にして、標準メニューや設定ウインドウの文言も日本語にした。
- 部品は SwiftUI の標準を使う。曲一覧は `Table`（ダブルクリックと Return は `contextMenu(forSelectionType:primaryAction:)`）、グリッドは `LazyVGrid(.adaptive)`、スライダーは標準の `Slider`、アイコンは SF Symbols。
- 状態の正本は Go。UI は `queue-state-changed`／`QueueGetState` と `PlaybackClock` を写すだけで、並び・まとめ方は `GetLibrarySongs`／`GetLibraryCollections`／`GetPlaylistSummaries` の順をそのまま使う。検索の絞り込みだけは UI で行う。
- シーク直後の古い位置は `generation` だけで捨てる（`PlaybackPositionFilter`）。Go は再生中の位置更新では generation を進めず、シーク・停止・曲の切り替えでだけ進めるので、シーク要求前の generation のままのスナップショットは古い時間軸と判定できる。`AudioSeek` が返っても generation が動いていなければ（デコーダ無しなど）そこで保留を解く。時間での推測はしない。
- 歌詞の解析と行送りは Mobile の `LRCParser`／`LyricsTranslationMerger`／`LyricsStageKit` を `Sources/Core/Lyrics/` へ移植した（`Sidecar…` の名前は外した）。開いた直後と 3 行以上の移動はスナップ、2 行以内はカスケード（800ms・cubic-bezier(0.34,1.56,0.64,1)・行差×40ms）。行クリックで `AudioSeek`。
- 「+ ライブラリを管理」は `SetLibraryPath`（Go がブリッジ経由でフォルダ選択を出す）→ 選んだフォルダで `ScanLibrary`、`scan-complete` で再読込。Web のポップアップ（ネットワークフォルダ・YouTube など）は Tier 2 以降。
- 音量はスライダーを離したときに `SaveSettings({"volume": v})` で保存する（`CoreClient.saveSettings` を追加。Go 側で部分マージされる）。

## Alternatives considered

- `TimelineView(.animation)` で再生バーを毎フレーム更新: `minimumInterval` を付けても表示リンクでウィンドウ全体の描き直しが走り、`sample` で主スレッドが 15〜30% 埋まった。再生中だけ 0.25 秒（低頻度モードは 1 秒）ごとに進む自前の `TimelineSchedule` にした。停止中は 1 エントリだけで何もしない。ビューの同一性は変えないので、ドラッグ中のスライダーが作り直されることはない。
- 歌詞の全行を置いて全行をアニメーション: 72 行に最大数秒の遅延付きアニメーションが掛かり、行送りのたびに描画が続いた（歌詞タブで CPU 27〜50%）。上下に半画面分の余白を含む行だけを作るようにし、12〜16%（行送りの瞬間だけ約 30%）に下がった。行は枠外でマスクされて見えないので見た目は変わらない。
- 自前のサイドバーと下端の再生バー（最初の版）: Web UI の見た目には近いが、Mac の標準の操作感（選択・キーボード操作・折り畳み・半透明）が得られないので、標準サイドバーとツールバーに置き換えた。
- アーティスト詳細で `Table` を使う: ヘッダーとアルバム列の下に置くと 1024×700 で曲一覧がほぼ見えなくなる。アーティストページだけ 1 列スクロールの軽い行にした（ダブルクリックで再生）。

## Constraints / Gotchas

- シェルから実行ファイルを直接起動すると、この Mac ではウィンドウが出ないことがあった。目視確認は `open -g -n "…/UX Music.app" --env UXM_USER_DATA_PATH=… --args …` で起動する。`-g` を付けないとアプリが前面に出て、ユーザーの打鍵が検索欄に入る。
- 目視確認用の起動引数は `Sources/App/DebugLaunch.swift`（`#if DEBUG`）。`--debug-screen`（settings で設定ウインドウ）・`--debug-play-first`・`--debug-play-title`・`--debug-seek`・`--debug-search`・`--debug-density`・`--debug-window-size`・`--debug-collapse-sidebar`・`--debug-dump-menus`（メニュー項目とショートカットを標準エラーへ）。
- `-g` で背面起動したウインドウは CGWindowList で画面外扱いになることがあるが、`screencapture -l<id>` では撮れる。非アクティブなので、サイドバーの選択色は灰色で写る。
- `Table` の列幅は `ideal` の合計が表示幅を超えると横スクロールになり、「長さ」列が隠れる。`ideal` は 1024pt 幅で収まる値にしてあり、広いウィンドウでは列が広がる。
- 検証用データ（spike-data）は 937 曲中 201 曲しかアートワークがない。グリッドの先頭がプレースホルダーなのはデータのせいで、アートワークの読み込み自体は Milky Dawn などで確認済み。
- `#expect` の中で `mutating` メソッドは呼べない（マクロ展開でコンパイルエラー）。結果を変数に受けてから比べる。

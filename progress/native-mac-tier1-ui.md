# ネイティブ Mac 版 Tier 1 画面（SwiftUI）

## Decision

- 画面の骨格は Web UI に合わせる。左サイドバー 220pt／中央／右ペイン 300pt（240〜600 でドラッグ可）、下端に全幅の角丸の再生バーを浮かせる。
  - 再生バーは `safeAreaInset(edge: .bottom)` で置き、表やグリッドはバーの下まで流れて半透明越しに見える（Web の浮いたバーと同じ見え方）。
  - 配色は `UX-Music-Mac/Sources/UI/Theme.swift` にだけ置く。アプリはダーク固定（`NSApp.appearance = .darkAqua` と `.preferredColorScheme(.dark)`）。
- 部品は SwiftUI の標準を使う。曲一覧は `Table`（ダブルクリックと Return は `contextMenu(forSelectionType:primaryAction:)`）、グリッドは `LazyVGrid(.adaptive)`、スライダーは標準の `Slider`、アイコンは SF Symbols。
- 状態の正本は Go。UI は `queue-state-changed`／`QueueGetState` と `PlaybackClock` を写すだけで、並び・まとめ方は `GetLibrarySongs`／`GetLibraryCollections`／`GetPlaylistSummaries` の順をそのまま使う。検索の絞り込みだけは UI で行う。
- シーク直後の古い位置は `generation` だけで捨てる（`PlaybackPositionFilter`）。Go は再生中の位置更新では generation を進めず、シーク・停止・曲の切り替えでだけ進めるので、シーク要求前の generation のままのスナップショットは古い時間軸と判定できる。`AudioSeek` が返っても generation が動いていなければ（デコーダ無しなど）そこで保留を解く。時間での推測はしない。
- 歌詞の解析と行送りは Mobile の `LRCParser`／`LyricsTranslationMerger`／`LyricsStageKit` を `Sources/Core/Lyrics/` へ移植した（`Sidecar…` の名前は外した）。開いた直後と 3 行以上の移動はスナップ、2 行以内はカスケード（800ms・cubic-bezier(0.34,1.56,0.64,1)・行差×40ms）。行クリックで `AudioSeek`。
- 「+ ライブラリを管理」は `SetLibraryPath`（Go がブリッジ経由でフォルダ選択を出す）→ 選んだフォルダで `ScanLibrary`、`scan-complete` で再読込。Web のポップアップ（ネットワークフォルダ・YouTube など）は Tier 2 以降。
- 音量はスライダーを離したときに `SaveSettings({"volume": v})` で保存する（`CoreClient.saveSettings` を追加。Go 側で部分マージされる）。

## Alternatives considered

- `TimelineView(.animation)` で再生バーを毎フレーム更新: `minimumInterval` を付けても表示リンクでウィンドウ全体の描き直しが走り、`sample` で主スレッドが 15〜30% 埋まった。再生中だけ 0.25 秒（低頻度モードは 1 秒）ごとに進む自前の `TimelineSchedule` にした。停止中は 1 エントリだけで何もしない。ビューの同一性は変えないので、ドラッグ中のスライダーが作り直されることはない。
- 歌詞の全行を置いて全行をアニメーション: 72 行に最大数秒の遅延付きアニメーションが掛かり、行送りのたびに描画が続いた（歌詞タブで CPU 27〜50%）。上下に半画面分の余白を含む行だけを作るようにし、12〜16%（行送りの瞬間だけ約 30%）に下がった。行は枠外でマスクされて見えないので見た目は変わらない。
- `NavigationSplitView`＋`.inspector`: サイドバーの材質や選択色を Web に寄せにくく、再生バーを全幅に通しにくいので、HStack と自前のリサイズハンドルにした。
- アーティスト詳細で `Table` を使う: ヘッダーとアルバム列の下に置くと 1024×700 で曲一覧がほぼ見えなくなる。アーティストページだけ 1 列スクロールの軽い行にした（ダブルクリックで再生）。

## Constraints / Gotchas

- シェルから実行ファイルを直接起動すると、この Mac ではウィンドウが出ないことがあった。目視確認は `open -g -n "…/UX Music.app" --env UXM_USER_DATA_PATH=… --args …` で起動する。`-g` を付けないとアプリが前面に出て、ユーザーの打鍵が検索欄に入る。
- 目視確認用の起動引数は `Sources/App/DebugLaunch.swift`（`#if DEBUG`）。`--debug-screen`・`--debug-play-first`・`--debug-play-title`・`--debug-seek`・`--debug-search`・`--debug-density`・`--debug-window-size`。
- `Table` の列幅は `ideal` の合計が表示幅を超えると横スクロールになり、「長さ」列が隠れる。`ideal` は 1024pt 幅で収まる値にしてあり、広いウィンドウでは列が広がる。
- 検証用データ（spike-data）は 937 曲中 201 曲しかアートワークがない。グリッドの先頭がプレースホルダーなのはデータのせいで、アートワークの読み込み自体は Milky Dawn などで確認済み。
- `#expect` の中で `mutating` メソッドは呼べない（マクロ展開でコンパイルエラー）。結果を変数に受けてから比べる。

# ネイティブ Mac 版 Tier 1 画面（SwiftUI）

## Decision

- 2026-10-16 にユーザーが方針を戻した: **骨格は Web UI にそろえる**。2026-09-28 に採った macOS 標準部品（`NavigationSplitView` のサイドバーとツールバーの再生操作）は、標準部品のせいでネイティブ版が Web UI から離れすぎたため取りやめた（旧判断は「Alternatives considered」へ移した）。今回の範囲は見た目と操作感だけで、設定の中身・EQ・歌詞エディタ・プレイリスト編集・YouTube・MTP・Sync・フルスクリーンなどの機能追加は含めない。
- ウインドウは Web の `index.html` と同じ並び。タイトルバーを隠して全サイズ内容にし（`.windowStyle(.hiddenTitleBar)`＋`WindowChrome`）、上端に 32px の `#3a3a3c` 帯（ドラッグ領域・ダブルクリックで拡大縮小、信号ボタンはその上）、その下に 全高フラットのサイドバー(220px・`#1a1a1c`) | 中央 | 5px のリサイザー | 右ペイン(既定 300px・240〜600・左 1px 線・`#1a1a1c`)。下端に半透明の再生バーを重ね、内容は下端へフェードする（`.container` のマスク）。ウインドウ自体の背景も `#1c1c1e` にして、システムの素材が透けないようにした。
- サイドバーは文字だけ（SF Symbols なし）。項目は 16px 太字・`#a1a1aa`、hover と選択は白＋`#3a3a3c` の角丸 4px。上に「UX Music」と検索欄（Web のインライン style どおり幅 140px、⌘F で集中）、下に全幅の「+ ライブラリを管理」と「設定」。「+ ライブラリを管理」は Web と同じ見た目のポップアップで、いまのネイティブ版でできる「ライブラリ場所設定」（`SetLibraryPath`→`ScanLibrary`）だけを置く。「設定」は既存の Settings シーン（中身は準備中のまま）を開く。
- 再生は下端のフローティングバー（`PlaybackBar`）: 左に曲を読み込んでいる間だけアートワークと曲名、中央に シャッフル・前・白い丸の再生・次・リピート（Web の SVG パスを `SVGPathParser` で描く。再生/一時停止は半三角が棒へ変わる補間）、続けて経過・長いシークバー・総時間、音声情報バッジ（ハイレゾは金）、音量。4 Hz の `TimelineSchedule` と `PlaybackPositionFilter` は従来どおり（毎フレーム更新へは戻していない）。
- 曲一覧は `Table` をやめ、Web と同じ構造の `SongList`（ヘッダー行＋`LazyVStack`）。行高 56px・区切り線なし・hover `#3a3a3c`・選択は青の半透明＋左 2px 線・再生中は白太字＋背景 `rgba(255,255,255,.1)`＋ピンク→ブルーのバー。単クリックで再生、⌘クリックで複数選択、Esc で選択解除（何も選ばれていなければ従来の「戻る」）。列は `# / 画像 / タイトル / アーティスト / アルバム / HR / 時間 / 回数`、ヘッダー右クリックで表示列を切り替え（`@AppStorage("songColumnsHidden")`）。
- 並び・まとめ方・HR 判定・コラージュ選択・列幅の計算は純関数にして Swift Testing で固めた（`TrackListOrdering`・`AlbumRun`・`HiResRule`・`PlaylistCollage`・`SongColumnLayout`・`PlayCounts`）。並びは `view-renderer.ts` の `buildSortedTrackList`（アルバムは初登場順、中はカスタム順か 盤→トラック）、連続する同じアルバムは先頭行だけにアートワーク、続く行に縦の括り線。HR は スキャナの `isHiRes` を優先し、無い曲は `player-ui.ts` の規則（ロスレス形式かつ 88.2kHz 以上か 16bit 超）。コラージュは Go の `collageArtworks` と同じ（重複とアルバム重複を除き最大 4 枚、4 枚未満は 1 枚目だけ）。
- 再生回数は既存の Go 呼び出し `LoadPlayCounts`（→ `play-counts-updated` イベント）で取れるので「回数」列を出す。Go は触っていない。
- 狭いウインドウでの列幅: Web は 1024pt 幅だと `fr` 列がほぼ潰れる。ネイティブは各列に読める下限（タイトル 90・アーティスト/アルバム 56）を設け、足りなければ HR → 回数 → アルバムの順に自動で外す（設定の表示列は変えない）。
- 詳細ページは Web どおり。見出し 32px/900、グラデの「▶ すべて再生」と丸い「≡」（Web は既定シャッフルの選択ボタンだが、ネイティブには同じ設定が無いのでシャッフル再生を起動する）、プレイリストは 2x2 コラージュ。アーティスト詳細は Web と同じくアルバムのグリッドだけ（曲一覧と再生ボタンは外した）。
- 詳細ページを開いても元の一覧は隠れて残るので（`ContentRouter`）、戻ると一覧のスクロール位置が保たれる。
- 状態の正本は Go のまま。UI は `queue-state-changed`／`QueueGetState` と `PlaybackClock` を写すだけ。アプリはダーク固定（`NSApp.appearance = .darkAqua`）。歌詞の解析と行送りは Mobile 由来の `Sources/Core/Lyrics/` のまま。「+ ライブラリを管理」と音量保存（`SaveSettings({"volume": v})`）も従来どおり。
- 配色・寸法は `Sources/UI/Theme.swift` にだけ置き、CSS の出典を短く添える。

- 再生バーは macOS 26 では本物の Liquid Glass にする（ユーザー要望、2026-10-16）。`GlassEffectContainer` の中で `glassEffect(.regular, in: .rect(cornerRadius: 16))`、再生ボタンは白の `tint` を付けた `.interactive()` の円。レイアウト・大きさ・位置は Web のまま。手作りの半透明の塗り・縁・影は 26 では使わない。macOS 14/15 は従来の見た目（`BarSurface` / `PlayButtonSurface` の 1 つの modifier で切り替え）。
- Liquid Glass は再生バーに加え、ライブラリ操作ポップアップ・詳細の戻る/「≡」丸ボタン・表示サイズ切替（小/標準/大）にも使う（ユーザー決定、2026-10-16）。`liquidGlass(in:interactive:fallback:)` 1 つで 14/15 のフラット塗りに切り替える。平らな暗い背景の上や非アクティブ時はガラスが消えるので、白の薄い tint（0.1）を足して形を保つ。選択中の切替セグメントは白 0.18 の塗りで区別する。
- 26 では Web の `.container` の下端フェード（マスク）を外す。フェードで内容が消えると、ガラスが屈折させるものがなくなるため。一覧・グリッド・詳細は元から下端まで伸びていて、下余白（`footerHeight`）だけ持つので、最後の行は余白分スクロールすればバーの上に出る。
- 背面（`-g`）起動のウインドウはガラスが非アクティブ表示になり、縁や反射が弱く、再生ボタンの白も灰色寄りになる。屈折（ぼかし）自体はスクリーンショットでも確認できる。

## Alternatives considered

- 画面の骨格は Web UI を基本にしつつ、左の列と再生操作は macOS 標準の部品にした（2026-09-28 のユーザー要望、2026-10-16 に撤回）。`NavigationSplitView` の標準サイドバー（`List(selection:)`＋`.listStyle(.sidebar)`、検索は `.searchable(placement: .sidebar)`）、再生操作は Music.app 風にウインドウのツールバーへ（左に操作・中央にアートワークと細いシークバー・右に音量、幅は `ToolbarLayout`）、曲一覧は標準 `Table`、グリッドは `LazyVGrid`、アイコンは SF Symbols、右ペインは inspector にせず詳細列内の HStack。却下の理由: Mac の標準の操作感（選択・キーボード・折り畳み・半透明）は得られたが、サイドバーの浮いた角丸パネルとシステムの素材で背景が #1c1c1e/#1a1a1c より明るく（#222223/#2a2a2b）、ツールバーのカプセルと極細シークバーも Web の下端バーと別物になり、ネイティブ版が Web UI から離れすぎた。
- `TimelineView(.animation)` で再生バーを毎フレーム更新: `minimumInterval` を付けても表示リンクでウィンドウ全体の描き直しが走り、`sample` で主スレッドが 15〜30% 埋まった。再生中だけ 0.25 秒（低頻度モードは 1 秒）ごとに進む自前の `TimelineSchedule` にした。停止中は 1 エントリだけで何もしない。ビューの同一性は変えないので、ドラッグ中のスライダーが作り直されることはない。
- 歌詞の全行を置いて全行をアニメーション: 72 行に最大数秒の遅延付きアニメーションが掛かり、行送りのたびに描画が続いた（歌詞タブで CPU 27〜50%）。上下に半画面分の余白を含む行だけを作るようにし、12〜16%（行送りの瞬間だけ約 30%）に下がった。行は枠外でマスクされて見えないので見た目は変わらない。
- 自前のサイドバーと下端の再生バー（最初の版、2026-09-28 に標準部品へ置換、2026-10-16 に今の形で復活）: 最初の版は Web UI に近いが、Mac の標準の操作感（選択・キーボード操作・折り畳み・半透明）が得られないとして一度は標準部品に置き換えた。その後、見た目が Web から離れすぎたため、キー操作（⌘1〜5・⌘[・⇧⌘O・⌘F など）は残したまま Web の骨格に戻した。
- アーティスト詳細で `Table` を使う: ヘッダーとアルバム列の下に置くと 1024×700 で曲一覧がほぼ見えなくなる。アーティストページだけ 1 列スクロールの軽い行にした（ダブルクリックで再生）。

## Constraints / Gotchas

- シェルから実行ファイルを直接起動すると、この Mac ではウィンドウが出ないことがあった。目視確認は `open -g -n "…/UX Music.app" --env UXM_USER_DATA_PATH=… --args …` で起動する。`-g` を付けないとアプリが前面に出て、ユーザーの打鍵が検索欄に入る。
- 目視確認用の起動引数は `Sources/App/DebugLaunch.swift`（`#if DEBUG`）。`--debug-screen`（settings で設定ウインドウ）・`--debug-play-first`・`--debug-play-title`・`--debug-seek`・`--debug-search`・`--debug-density`・`--debug-window-size`・`--debug-library-popup`・`--debug-dump-menus`（メニュー項目とショートカットを標準エラーへ）。
- 目視確認の色: `screencapture` の PNG はディスプレイのプロファイル（この Mac は Adobe RGB）のまま保存され、そのままのピクセルは全体が約 +6 明るい（`#1c1c1e` が `#222223` に写る）。これが以前の「ネイティブの背景が明るい」の正体の一部。ICC を sRGB へ変換して測る（PIL の `ImageCms.profileToProfile`）と main `#1c1c1e`・サイドバー `#1a1a1d`・上端帯 `#3b3b3c` で Web と一致する。Chrome で撮った Web 側の画像はタグ無しの sRGB なので、生のピクセル同士は比べられない。
- `.background(色)` は安全領域（タイトルバー）の上まで伸びて、先に置いた 32px の帯を塗りつぶす。帯は `zIndex(1)` で列の上に描く。
- ウインドウ全体のキー操作（Space・0・Esc）は `NSEvent.addLocalMonitorForEvents`（`KeyCommandMonitor`）。テキスト入力中（first responder が `NSText`）は Space と 0 を通す。
- 表示メニューは `CommandGroup(replacing: .sidebar)`。`before:` だと標準の「Toggle Sidebar」が残って、Help メニューに英語で出る。
- 余白は Web の `.view-container { padding: 10px }` に合わせて `contentPadding = 10`。24 のままだと詳細ヘッダーの文字列の幅が 44px 狭くなり、アルバム名が「ファンキーモ / ンキーベイビ…」のように細かく折り返した。`[Disc 1]` のような括弧内は、ブラウザなら 1 行に収まるが SwiftUI の `Text` は全部の空白で折るので、括弧内の空白を NBSP にする（`DetailTitleWrapping`）。
- 曲行のクリックは単一の `onTapGesture` で、修飾キーは AppKit がいま配っているイベントから読む（`ClickModifiers`、判定は純関数 `RowClick`）。⌘ 用の `highPriorityGesture(TapGesture().modifiers(.command))` を足すと、通常クリックの `onTapGesture` が発火しなくなった。Ctrl クリックは macOS では副クリック（コンテキストメニュー）なので再生も選択もしない。
- 起動直後に検索欄が first responder になり、Space と 0 が検索欄に打たれていた。`WindowChrome` が起動直後に first responder を外し、検索欄の外をクリックしたら編集を終える（Web の input の blur 相当）。編集中の Esc も編集を終えるだけ。
- 入力の検証は `--debug-input-script <file>`（`Sources/App/DebugInputScript.swift`）。合成 `NSEvent` を自アプリの `NSApp.sendEvent` にだけ渡し（CGEvent をシステムへ投げない）、状態を `[input] label: …` で標準エラーに出す。`open -g -n --stderr <file> …` で取れる。コマンドは `key`・`click`・`rightclick`・`scroll`・`scrollto`・`menu-pick`・`log`・`sleep`・`quit`。座標はウインドウ左上原点の pt。
- 背面アプリのウインドウは通常クリックを「有効化のクリック」として捨てる（⌘クリックは届く）。ハーネスは DEBUG だけ `NSView.acceptsFirstMouse(for:)` を true に差し替えて通す。`NSApp.sendEvent` へ直接渡した合成イベントでは `NSApp.currentEvent` が更新されないので、ハーネスは `ClickModifiers.debugOverride` に修飾キーを入れて配る（SwiftUI のタップは修飾キーを持たない）。
- コンテキストメニューは追跡が同期ブロックする。ハーネスは `NSMenu.didBeginTrackingNotification` で項目を記録し、`menu-pick` の項目は `performActionForItem`（クリックではなくハンドラ呼び出し）で実行してから、common モードのタイマーで `cancelTracking()` する。
- 一覧のスクロール量は SwiftUI から読めないので（macOS 14）、ハーネスはウインドウ内の `NSScrollView` の `contentView.bounds.origin.y` を読む。
- `-g` で背面起動したウインドウは CGWindowList で画面外扱いになることがあるが、`screencapture -l<id>` では撮れる。非アクティブなので、信号ボタンは灰色で写る。設定ウインドウは別ウインドウなので、`screencapture -l` には最大のウインドウではなく 460x312 のものの ID を渡す。
- 検証用データ（spike-data）は 937 曲中 201 曲しかアートワークがない。グリッドの先頭がプレースホルダーなのはデータのせいで、アートワークの読み込み自体は Milky Dawn などで確認済み。
- `#expect` の中で `mutating` メソッドは呼べない（マクロ展開でコンパイルエラー）。結果を変数に受けてから比べる。
- スクロールインジケーターは再生バーの上端で止める（2026-10-17）。内容はバーの下までスクロールさせたまま、`contentMargins(.bottom, footerHeight, for: .scrollIndicators)` を `Theme` の共通 modifier（`scrollIndicatorsAboveFloatingBar`）で本文と右ペインに 1 回ずつ掛ける。横スクロール（LRC エディタのタイムライン）にも効くので、バーの下に伸びない LRC エディタ側には掛けない。確認は `defaults write com.uxlabs.uxMusicMac AppleShowScrollBars -string Always` で従来型スクロールバーにして撮った（終わったら delete）。
- オン/オフは手作りのピルをやめ、`Toggle` + `.toggleStyle(.switch)` + `.labelsHidden()`（設定の Analysed Queue・イースターエッグ・出力デバイスの表示、EQ の ON/OFF）。ラジオ・分割選択（インポート／CD リッピング／ビジュアライザーモード・密度）はそのまま。ビジュアライザーのエコモードには UI が無い（AppStorage のみ）ので対象外。
- 右ペインを 600 まで広げると本文（1024 幅で約 197pt）の左が欠けた。原因は 3 つ: (1) 曲一覧の固定列（#・画像・タイトル）だけで 238pt 要り、行が枠を超えて中央寄せで溢れた → `SongColumnLayout` を、アーティスト・画像・# の順にも外し、フロアを割るときは按分し直して常に幅に収める。(2) 詳細ヘッダーの「画像 200＋テキスト（再生ボタン列 190）」が 434pt 要った → `ViewThatFits` で狭いと画像を上に積む。(3) `ContentRouter` の ZStack に隠れて残る一覧のグリッド（最小 200pt）が ZStack を広げ、上の詳細ページまで押し広げていた → 各ページに `.frame(minWidth: 0)`、グリッドは列の最小幅を利用可能幅で頭打ち。本文は左寄せでクリップ。
- 右ペインの開閉は Web と同じ（`init-listeners.ts`）: 専用ボタンもショートカットも無く、リサイザー（5px の縁）を 150pt 未満までドラッグすると畳まれ、畳んだ状態で縁をクリックすると開く。永続化はしない（幅だけ保持）。畳んでいる間だけフッターに 40px の角丸アートワークを出す（`#footer-artwork-container`）。タイトル・アーティストは MusicCenter テーマ専用で、既定テーマには幅による出し分けも無いので、従来のフッターの曲名表示は廃止した。
- 表示メニューにも「右ペインを隠す／表示」（⌘⌥S、`RightPaneToggle`）を追加（2026-10-17）。同じ `isRightPaneCollapsed` を 0.25 秒のアニメーション付きで反転し、幅は保持。設定ページ・全画面ビューは画面全体を覆って右ペインが見えないので無効化。⌘⌥S は他の項目と衝突しない（`--debug-dump-menus` で確認）。ハーネスは `key s cmd alt`・`menus` に対応し、非アクティブ（`-g`）のアプリでは ⌘ キーをウインドウ→メニューバーの順に渡す。非アクティブだと SwiftUI がメニューのタイトルと有効状態を更新しない（検証はキー入力の結果の状態で行った）。

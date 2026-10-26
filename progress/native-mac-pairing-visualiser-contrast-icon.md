# ネイティブ Mac：連携経路・ビジュアライザー・密度・文字・アイコン

## 決定（Decision）

### 1. Tailscale／複数ホストの連携経路

調査したデスクトップ経路は同一で、ネイティブ版だけの欠落は確認できなかった。本番 Go ロジック／ブリッジ API は変更していない。

| 経路 | 根拠・比較結果 |
| --- | --- |
| 起動・待受 | `cmd/uxcore/main.go:245` → `server/app_native_adapter.go:10` → 共通 `server/app.go:133,147`。Wails の `Startup` も同じ `startup` を呼ぶ。`server/app_remote.go:104` は `0.0.0.0` に同期 bind する。 |
| モバイル QR | Web の `src/renderer/js/utils/init-settings.ts:102,106` と Swift の `Sources/UI/Stores/SyncStore.swift:95` は同じ `GetPairingQRDataURL`／`GetPairingURL` を呼ぶ。両 Go メソッドは `server/app_remote.go:1044,1049` で `BuildPairingURL` を使う。 |
| 複数アドレス | `server/app_remote.go:226,1014` は loopback／link-local 以外の全 IPv4 を `hosts=` に含める。100.64.0.0/10 を除外する条件はない。`host=` は先頭候補、`port=` は実際の待受ポート。 |
| HTTP ルート | `server/app_remote.go:173` の共通 handler が identity、pairing、remote、sync を登録。`server/app_pairing.go:85` の start／confirm／redeem も共通。 |
| 手動ホスト | Web の `src/renderer/index.html:738`／`js/features/ux-sync-settings.ts:243,270` に対応する入力欄が `Sources/UI/Settings/UXSyncSheet.swift:136` に存在。`SyncStore.swift:170` → `Core/Sync/UXSyncSettings.swift:135,160` → `CoreClient.startSyncPairing`。IP、ホスト名、ポート付きホスト、HTTP(S) URL を受け取る。 |
| mDNS | 共通 `server/app_remote.go:168` → `server/app_sync.go:600` → `internal/uxsync/mdns_network.go:16`。`zeroconf.Register` の interface 引数は両版とも `nil`。ネイティブ専用の IF 制限はない。 |
| 接続先の固定選択 | デスクトップ Web に専用 picker はない。iOS の `Services/ConnectionCandidatePolicy.swift:12` が `preferredHost` を優先し、未固定時は primary＋fallback。`Models/ServerConfig.swift` は QR の `hosts=` を取り込む。デスクトップ側に同じ picker を追加する必要はない。 |

`progress/mobile-qr-pairing-multi-nic.md`／`mobile-sync-failover.md` の設計とも一致する。表内の `Sources/` は `UX-Music-Mac/Sources/` を指す。

追加した `TestNativeLANPairingUsesAllInterfacesAndSharedRoutes` は実 listener の wildcard bind、mDNS に渡すポート、identity、ネイティブ Dispatcher の `GetPairingURL`、全 IF 候補、実ポート、redeem によるトークン発行を検証する。audio／tray を起動せず、共通 LAN サーバーと実 HTTP を使う。これは既存動作の回帰テストであり、修正前も成功する。欠落がない箇所について失敗するテストを捏造していない。

Go 全体テストでは既存 `TestSyncContactRecoversAndPersistsStalePeerPort` が単独でも失敗した。原因は fixture が「8765 は到達不能」と仮定していたのに、起動済み実機アプリが `/v1/identity` に応答したこと。候補範囲の空き2ポートを fixture が確保し、旧接続先は明示的に 503、復旧先は期待 device ID を返す形に変更した。元の「復旧した URL が保存される」assertion は維持。変更前の失敗、変更後の成功を実行確認した。

### 2. ビジュアライザーの色

原因は `Sources/UI/Visualiser/VisualiserBars.swift` の修正前52–53行でピンク／青を固定していたこと。Web は `src/renderer/js/ui/utils.ts:464,518` でジャケットの頻出2色を32単位に量子化し、`--eq-color-1/2` を更新、`styles/views.css:429` がバーに適用する。色専用の保存設定キーは存在しない。`visualizerMode` は active／static の切替、`uiTheme` は Web のレイアウト切替であり、色設定の新設はしなかった。

`VisualiserColours.resolve` は既存 `ArtworkPalette` の結果を使い、チャンネルを0…255に制限。ジャケットなし／読込失敗は従来のピンク／青。既存の全画面用 bitmap 抽出を `ArtworkPaletteImage` に移して共有した。全画面の30%暗色混合はバーには適用しない。再生曲の artwork ID に追従する task と、活動状態が変わらなくても既存 layer に色を反映する `configure` を接続した。static の灰色 SVG 相当は Web と同じまま。

`VisualiserColoursTests` は、抽出色の採用、fallback、256→255の制限、同じ idle 状態での layer 更新／fallback 復帰、static layer の色維持を検証する。テストを先に追加した。修正前は resolver／色引数が存在せず Red。既存実装の固定色では期待する RGB に更新できない。Swift テスト本体の実行はホストで行う。

### 3. グリッド密度

原因は `Sources/UI/Common/CommonViews.swift:63` の自作ボタン／thumb／gesture。標準 `Picker`＋`.pickerStyle(.segmented)` に変更した。binding は `settings.values.gridDensity` を読み、既存 `SettingsStore.save("gridDensity", …)` に保存する。小／標準／大、選択値の読み上げを維持し、操作は標準コントロールに任せる。

`DensityThumb`、preference key、他の利用箇所がなかった `SegmentThumbMotion` とその専用テストを削除した。新しい業務ロジックはないので重複テストは追加しない。既存 `AppSettingsTests` の保存値読取、`CollectionGridLayoutTests` の各密度のレイアウト検証を残している。

### 4. 文字のコントラスト

原因は `Sources/UI/Theme.swift` の旧 secondary `#A1A1AA`／muted `#71717A` と、歌詞行の二重 opacity、各ビューの独自の灰色。旧トークンの `bgHover` に対する比率は secondary 約3.79:1、muted 約2.01:1。

secondary を `#E0E0E6`、muted を `#C0C0C8` に変更。検索 placeholder、MTP、EQ目盛、連携URL、設定説明／ライセンス、サイドバー／全画面の歌詞／翻訳／キューをトークンへ揃え、文字への opacity の重ね掛けを取り除いた。検索不一致カテゴリは透明度で薄めず muted で区別する。

ガラス上の文字には `Theme.glassTextBacking`（bgDark の80%）を文字と glass の間に敷く `readableGlass` を適用した。再生バーの macOS 14/15 fallback は bgDark とした。ガラスの輪郭は残るが文字領域は以前より暗い。密度 Picker はこの独自処理を使わず標準描画のまま。

Python でソースのトークンを読んで WCAG の sRGB 線形化式から計算。基本6背景、再生／選択／選択ホバーの合成18背景、白背景上のガラス backing、全画面の最大輝度背景とその7%白ホバーを対象にした。

| トークン | 旧値での最小比 | 新値での最小比 | 要件 |
| --- | ---: | ---: | ---: |
| primary | 6.0354:1 | 6.0354:1 | ≥4.5 |
| secondary | 2.3549:1 | 4.5910:1 | ≥4.5 |
| muted | 1.2488:1 | 3.3382:1 | ≥3 |

最小となる背景は全画面の最大輝度＋キューホバー。`ThemeContrastTests` は実際の SwiftUI Color を sRGB に変換して同じ token／surface 組合せを検証する。先にテストを追加した。旧 secondary／muted は各 assertion を満たさず Red（Swift 実行はホスト）。Python による旧値での未達、新値での合格は実行済み。disabled 表現とスクロール端の fade mask はこの token の保証対象には含めない。

### 5. アプリアイコン

原因は asset catalogue と AppIcon のターゲット指定がなかったこと。`build/appicon.png` は `sips` で1024×1024を確認。デザインを変更せず sips で全10構成を生成し、Contents.json と `project.yml` の `ASSETCATALOG_COMPILER_APPICON_NAME: AppIcon` を追加した。全出力の pixelWidth／pixelHeight、構成数10をコードで検証済み。

| point size | @1x pixels | @2x pixels |
| --- | --- | --- |
| 16 | 16×16 | 32×32 |
| 32 | 32×32 | 64×64 |
| 128 | 128×128 | 256×256 |
| 256 | 256×256 | 512×512 |
| 512 | 512×512 | 1024×1024 |

画像は表示していない。見た目は元の Wails アイコンと同じ図柄で、各解像度へ縮小したもの。資産／設定のみなので新しい Swift ロジックテストは追加しない。

## 代替案（Alternatives considered）

- デスクトップに新たな Tailscale 専用 API／ホスト固定 picker を追加：共通経路に差分がなく、iOS 側の接続先固定と役割が重なるため採用しない。
- 色設定キーを独自追加：Web の実装はジャケット由来の CSS 変数なので採用しない。既存抽出器を共有して追従する。
- 密度用の独自 glass fallback／ドラッグ処理を維持：標準 Picker を使うユーザー判断に従い削除。
- すべての文字を白にする：secondary／hint の階層は残し、合成背景を含む測定で必要な明度を選んだ。
- ガラス上の明度を背景コンテンツ任せにする：明るいジャケットの通過で比率が下がるため、暗い backing を追加。

## 制約・注意点（Constraints / Gotchas）

- Go の最終確認は `go test ./server/... ./internal/... ./pkg/...` が終了コード0。重複 `-lobjc` の linker warning は既存のもの。
- 変更した Swift 24ファイルの `swiftc -parse` と `git diff --check` は合格。Swift の型検査／Swift Testing／実表示はホストで確認する。xcodegen、xcodebuild、アプリ起動、GUI、git 書込は行っていない。
- 実 Tailscale 越しの到達性／OS のローカルネットワーク許可／ファイアウォールはこの HTTP テストでは再現しない。mDNS 広告関数には fake を注入しているため Bonjour の実広告もホスト確認が必要。
- QR画像と表示URLは両UIとも別々に BuildPairingURL を呼び、別シークレットになる。どちらも有効な既存挙動であり、今回の対象にしなかった。
- glass の実描画・境界ハイライト、システム Picker、Dock のアイコン反映はスクリーン上で確認する。計算は sRGB のトークン／合成背景に対するもので、OS の描画結果をスクリーンから測定した値ではない。
- ユーザー指定外で選んだ点は、色をジャケット由来に統一したこと、glass backing 80%、再生バー旧OS背景の不透明化、ポート復旧 fixture の自己所有化。
- バージョンは package.json と package-lock.json のルート／packages[""] を全て `1.0.0-Beta-94a` に更新。

### ホストでの確認

1. `xcodegen generate` の後、`xcodebuild test -project UX-Music-Mac/UXMusicMac.xcodeproj -scheme UXMusicMac -destination 'platform=macOS'`。新しい VisualiserColoursTests／ThemeContrastTests が収録されることを確認。
2. 設定 → 連携 → QR。Mac／iPhone の Tailscale を有効にし、表示URLの `hosts=` に Mac の100.64〜100.127帯アドレスがあること、`port=` が LAN 状態表示と一致することを確認。iPhoneでQR登録し、別ネットワークから既知Tailscaleホストを固定してライブラリ／再生操作を確認。必要なら別端末から `http://<MacのTailscale IPv4>:<表示port>/v1/identity` の応答を確認する。
3. 設定 → 連携 → UX Sync設定 → 端末。「IP / ホスト」に相手のTailscale IP／MagicDNS名、「ポート」に相手の実ポートを指定し、6桁コード取得→確定を確認。同一LANでは自動探索の候補アドレスとコード取得も確認。
4. 曲一覧で異なる色のジャケット付きの2曲を切り替え、アクティブバーがそれぞれの色になることを確認。ジャケットなしではピンク／青。設定 → 外観の active／static を再生中に切り替え、static の灰色バーと active の現在色が即時反映されることを確認。スクロールで一旦隠して戻した場合も確認。
5. アルバム／アーティスト／プレイリストと設定の密度 Picker を確認。小／標準／大で全グリッドが連動し、再起動後も選択が残ること。macOS 26ではシステムの glass セグメント、14.2では標準の旧描画になること。キーボードとVoiceOverで名称・選択値・各選択肢が操作できること。
6. 設定カード、検索欄、ライセンス、連携URL／sheet、MTPの使用量／パンくず／一覧、EQ目盛、出力先popup、通知、メタデータmodal、歌詞翻訳／非アクティブ行、全画面キューを確認。明るいジャケットを再生バーの下へスクロールし、文字の読みやすさと glass の縁を確認。全画面は白に近いジャケットでも確認する。
7. ビルドしたアプリの Finder／Dock／起動中表示に既存 Wails と同じアイコンが付くことを確認。小サイズでも空の汎用アイコンにならないこと。

### コミット案と正確なファイル対象

すべてリポジトリルート相対。コミットはホスト側で実施する。以下のグループはファイルが重複しない。

1a. `test: ネイティブ連携の全IF待受とQR交換を検証`
```text
server/app_native_pairing_test.go
```
1b. `test: ポート復旧テストの接続先をfixtureで確保`
```text
server/app_sync_reachability_test.go
```
1には本番の fix コミットは不要。1b は再現した既存テスト失敗の修正。

2a. `test: ビジュアライザーの色解決と既存レイヤー更新を検証`
```text
UX-Music-Mac/Tests/VisualiserColoursTests.swift
```
2b. `fix: ビジュアライザーの色をジャケットに追従`
```text
UX-Music-Mac/Sources/Core/Visualiser/VisualiserColours.swift
UX-Music-Mac/Sources/UI/Common/ArtworkPaletteImage.swift
UX-Music-Mac/Sources/UI/Stores/FullscreenStore.swift
UX-Music-Mac/Sources/UI/Visualiser/VisualiserBars.swift
UX-Music-Mac/Sources/UI/Library/SongList.swift
```

3a. `test: 廃止する密度サムの専用テストを削除`
```text
UX-Music-Mac/Tests/SegmentThumbMotionTests.swift
```
3b. `fix: グリッド密度を標準セグメントPickerに変更`
```text
UX-Music-Mac/Sources/UI/Common/CommonViews.swift
UX-Music-Mac/Sources/Core/Presentation/SegmentThumbMotion.swift
```
削除ファイルも pathspec に含める。

4a. `test: 文字トークンと合成背景のコントラストを検証`
```text
UX-Music-Mac/Tests/ThemeContrastTests.swift
```
4b. `fix: 灰色面とガラス上の文字コントラストを改善`
```text
UX-Music-Mac/Sources/UI/Theme.swift
UX-Music-Mac/Sources/UI/Common/ModalViews.swift
UX-Music-Mac/Sources/UI/Common/ToastView.swift
UX-Music-Mac/Sources/UI/Device/MTPBrowserView.swift
UX-Music-Mac/Sources/UI/Device/MTPCommonViews.swift
UX-Music-Mac/Sources/UI/Device/MTPDeviceControl.swift
UX-Music-Mac/Sources/UI/Equaliser/EqualiserView.swift
UX-Music-Mac/Sources/UI/Fullscreen/FullscreenView.swift
UX-Music-Mac/Sources/UI/Library/CollectionGrids.swift
UX-Music-Mac/Sources/UI/Lyrics/LrcEditorView.swift
UX-Music-Mac/Sources/UI/NowPlaying/LyricsPane.swift
UX-Music-Mac/Sources/UI/NowPlaying/PlaybackBar.swift
UX-Music-Mac/Sources/UI/NowPlaying/RightPaneView.swift
UX-Music-Mac/Sources/UI/Root/SidebarView.swift
UX-Music-Mac/Sources/UI/Settings/IntegrationSettingsView.swift
UX-Music-Mac/Sources/UI/Settings/SettingsView.swift
```

5. `fix: macOSアプリアイコンの全サイズとターゲット指定を追加`
```text
UX-Music-Mac/project.yml
UX-Music-Mac/Sources/App/Assets.xcassets/Contents.json
UX-Music-Mac/Sources/App/Assets.xcassets/AppIcon.appiconset/Contents.json
UX-Music-Mac/Sources/App/Assets.xcassets/AppIcon.appiconset/icon_16x16@1x.png
UX-Music-Mac/Sources/App/Assets.xcassets/AppIcon.appiconset/icon_16x16@2x.png
UX-Music-Mac/Sources/App/Assets.xcassets/AppIcon.appiconset/icon_32x32@1x.png
UX-Music-Mac/Sources/App/Assets.xcassets/AppIcon.appiconset/icon_32x32@2x.png
UX-Music-Mac/Sources/App/Assets.xcassets/AppIcon.appiconset/icon_128x128@1x.png
UX-Music-Mac/Sources/App/Assets.xcassets/AppIcon.appiconset/icon_128x128@2x.png
UX-Music-Mac/Sources/App/Assets.xcassets/AppIcon.appiconset/icon_256x256@1x.png
UX-Music-Mac/Sources/App/Assets.xcassets/AppIcon.appiconset/icon_256x256@2x.png
UX-Music-Mac/Sources/App/Assets.xcassets/AppIcon.appiconset/icon_512x512@1x.png
UX-Music-Mac/Sources/App/Assets.xcassets/AppIcon.appiconset/icon_512x512@2x.png
```
5の test コミットはなし。sips による実寸検証を実行済み。

共通記録：`chore: Beta-94aへ更新しネイティブ修正の判断を記録`
```text
src/renderer/package.json
src/renderer/package-lock.json
progress/native-mac-pairing-visualiser-contrast-icon.md
progress/INDEX.md
```

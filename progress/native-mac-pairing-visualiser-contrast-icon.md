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

`dd6edab3` の全体的な明色化（secondary `#E0E0E6`／muted `#C0C0C8`）は、曲番号・アルバム／アートワークのグループ表示まで白くして情報階層を失わせたため、ユーザーに却下された。暗い背景では Web の `base.css:4,6` と同じ secondary `#A1A1AA`／muted `#71717A` に戻す。明るい色は新しい `textSecondaryRaised`／`textMutedRaised` として灰色面・設定カード・glass・全画面アートワーク上に限定する。背景・配置・フォント・バージョンは変更しない。

`Theme.swift:8,9` が base、`:10,11` が Raised。共有 `IconButtonStyle` の既定は base のまま（`:123`）、Raised を明示した glass ボタンにも従来の白ホバーを適用する（`:138`）。

**Raised へ移した全利用箇所**

| 利用箇所（`UX-Music-Mac/Sources/UI/` 基準） | 面と判断 |
| --- | --- |
| `CDRip/CDRipView.swift:143, 148, 153, 171, 180, 241, 263, 267` | bgMedium の画像プレースホルダー、形式／品質、進行・結果カード。 |
| `CDRip/CDSheets.swift:40, 41, 207` | bgMedium シートの見出し・注記・AI説明。 |
| `Common/CommonViews.swift:287` | コレクションの glass シャッフルボタン。 |
| `Common/ModalViews.swift:25, 132, 182, 223, 255, 327, 337, 365` | 入力／翻訳 glass の説明、bgMedium 曲順モーダルの説明・副題、bgLight ボタン／字幕選択。 |
| `Device/MTPBrowserView.swift:98, 119` | #2A2A2A のパンくず欄の区切り・非現在フォルダー。 |
| `Device/MTPDeviceControl.swift:15, 43` | glass 再生バー上のボタン、glass／bgLight ポップアップの使用量。 |
| `Equaliser/EqualiserView.swift:34, 69, 92, 93, 172` | EQ パネルのリセット、bgLight プリセット矢印、周波数・ゲイン・目盛・ポイント。 |
| `Fullscreen/FullscreenView.swift:91, 154, 272, 300, 324, 326, 376, 380` | アートワーク由来背景上のアーティスト、時刻、タブ、案内、プレーン歌詞・翻訳、キュー曲名・アーティスト。 |
| `Lyrics/LrcEditorView.swift:173, 201, 271, 416, 439, 593, 604` | bgMedium 操作欄の時刻、タイムラインカードの説明・目盛・未配置案内／チップ、glass ヘルプ本文・閉じる。 |
| `MetadataEdit/MetadataEditSheet.swift:50, 76, 149, 152, 200, 202, 244, 288, 317, 367, 412, 448, 466` | bgMedium シートの副題、読込・失敗・保存状態、項目ラベル、クリアアイコン、区切り、変更表示、ファイル情報、bgLight ボタン・破棄確認。 |
| `Normalize/NormalizeView.swift:177, 200` | bgMedium 保存カードの出力先、ラジオの輪郭。 |
| `NowPlaying/LyricsPane.swift:108, 109` | 全画面スタイルの非アクティブ本文・翻訳。右ペインとは色設定を分ける。 |
| `NowPlaying/PlaybackBar.swift:103, 120, 151, 199, 269, 270, 356, 380` | glass 再生バーの前後／モード／音量／出力ボタン、時刻、通常音質バッジ・輪郭。 |
| `Root/SidebarView.swift:18, 201` | #2A2A2A 検索欄の placeholder、glass／bgLight ライブラリアクション。 |
| `Settings/IntegrationSettingsView.swift:49, 58, 63, 87` | 設定カードの連携URL、LAN状態／詳細、利用可能表示。 |
| `Settings/SettingsView.swift:102, 163, 214, 223, 250, 277, 371, 384, 395` | bgLight 設定ナビ、設定カード（bgDark の内側を含む）の説明・ラジオ・トグル・有効期間・ライセンス。検索不一致は Raised muted、opacity は戻さない。 |
| `Settings/UXSyncSheet.swift:42, 57, 90, 103, 148, 192, 235, 272` | bgLight シートの副題・タブ、設定カード内の状態・ラベル・端末情報・ペアリング状態・転送ログ。 |

**base のまま維持／復元した全利用箇所**

| 利用箇所（`UX-Music-Mac/Sources/UI/` 基準） | 面と判断 |
| --- | --- |
| `CDRip/CDRipView.swift:50, 94, 96, 219, 337` | 暗い画面の空状態、アルバム情報、暗い disabled ボタン、トラック状態。 |
| `CDRip/CDSheets.swift:128, 129, 130, 134, 166, 170` | bgDark 候補一覧の待機・検索・空状態・アーティスト・年。ホバー時も元の階層を維持。 |
| `Common/CommonViews.swift:16, 91, 96, 208` | 暗い画面のヘッダー副題、空状態、コレクション詳細。 |
| `Common/ModalViews.swift:268` | 翻訳 TextEditor の bgDark 内の placeholder。 |
| `Device/MTPBrowserView.swift:33, 76, 159, 181` | #1A1A1A 上の使用量ヘッダー（淡い青グラデーション）、#222222 の閉じる、暗いファイル一覧の空状態・副列。 |
| `Device/MTPTransferView.swift:13, 29, 134, 148` | 暗い画面の端末名・スキャン状態、転送パネル内 bgDark 一覧の注記・詳細。 |
| `Library/CollectionGrids.swift:42` | アートワーク下のグリッド副題。ファイル変更なし。 |
| `Library/SituationViews.swift:46, 71` | For You のカード説明・空状態。カード背景は bgMedium だが、明示指定を優先して従来トークンのまま。ファイル変更なし。 |
| `Library/SongList.swift:96, 191, 252, 266` | 列見出し、曲番号、アルバム連続行のアートワーク括弧線、DLバッジ。バッジ自体は bgLight でも明示指定を優先して従来トークン。ファイル変更なし。 |
| `Lyrics/LrcEditorView.swift:101, 206, 463, 518, 550` | bgDark ヘッダーのアーティスト、暗い倍率カプセル、歌詞一覧の案内・時刻、bgDark 貼付欄の placeholder。 |
| `MetadataEdit/MetadataEditSheet.swift:386, 392` | bgDark のジャケット削除／複数画像プレースホルダー。 |
| `Normalize/NormalizeView.swift:104, 169, 238, 297, 342, 370` | 暗いドロップ案内、bgDarkest フォルダー選択／disabled ボタン、暗い一覧の空状態・待機状態・補足。 |
| `NowPlaying/LyricsPane.swift:60, 228` | bgDark 相当の右ペインの歌詞なし案内、プレーン歌詞本文。 |
| `NowPlaying/PlaybackBar.swift:308` | 独立した rgba(18,18,20,0.95) tooltip のラベル。 |
| `NowPlaying/QueuePane.swift:39` | sidebarBackground のキューアーティスト。ファイル変更なし。 |
| `NowPlaying/RightPaneView.swift:100` | sidebarBackground の非選択タブ。 |
| `Root/SidebarView.swift:48, 103, 126, 135` | sidebarBackground のプレイリスト件数、ナビ・プレイリスト行、節見出し。 |
| `Settings/IntegrationSettingsView.swift:14` | bgDarkest の共有 PillButton。 |
| `Settings/SettingsView.swift:51, 72, 309` | bgDarkest の閉じる／デバイス管理、bgDark 検索欄の placeholder。 |
| `Settings/UXSyncSheet.swift:112` | bgDarkest の接続入力欄の placeholder。 |

右ペインの独自表現も復元した。`NowPlaying/RightPaneView.swift:50` のアーティストは旧 `#B3B3B3`。`NowPlaying/LyricsPane.swift:96,97,156,164,178` は sidebar の非アクティブ本文を白62%（ホバー100%）、翻訳をアクティブ78%／非アクティブ58%、行全体を非アクティブ42%へ戻す。プレーン翻訳（`:230`）も白52%へ戻す。全画面は同じ描画器の別スタイル（`:108,109`）で Raised、不透明のまま。

`dd6edab3`／`edd39316` の変更箇所をすべて確認した。`readableGlass` は保持し、`Common/ModalViews.swift:56,290`、`Common/ToastView.swift:57`、`Device/MTPCommonViews.swift:20`、`Device/MTPDeviceControl.swift:54`、`Library/CollectionGrids.swift:289`、`Lyrics/LrcEditorView.swift:607`、`NowPlaying/PlaybackBar.swift:410`、`Root/SidebarView.swift:184` の backing は戻さない。Toast／MTP pill／新規プレイリスト／エディタ pill／出力デバイス行は既存 primary のままで変更不要。再生バーの backing／旧OS fallback も保持した（`NowPlaying/PlaybackBar.swift:47,52`）。

曖昧な面は元の色を優先した。MTP の薄いグラデーション付きヘッダー・暗い toolbar、独立した暗い音声 tooltip、暗い倍率カプセル、各シート内の暗い入力／一覧、設定の bgDarkest ボタンは base。For You と曲一覧DLバッジは背景色より「従来トークンのまま」という明示指定を優先する。

**Python で計算した比率**

ソースの RGB を読み、sRGB チャンネルの alpha 合成後に WCAG の線形化式で計算。base の基準は bgDarkest／bgDark（sidebarBackground も追加）で secondary ≥4.5:1、muted ≥3:1。Raised は従来と同じ基本6背景＋再生／選択／選択ホバー18合成背景＋白上の backing＋全画面2背景の計27背景で同じ基準を満たす。以下の base 列は Raised 専用面では参考値であり、適用を推奨するものではない。

| 背景 | base secondary | base muted | Raised secondary | Raised muted |
| --- | ---: | ---: | ---: | ---: |
| bgDarkest | 7.0511:1 | 3.7392:1 | 13.7465:1 | 9.9953:1 |
| bgDark | 6.6388:1 | 3.5206:1 | 12.9428:1 | 9.4109:1 |
| bgMedium | 5.4378:1 | 2.8837:1 | 10.6014:1 | 7.7084:1 |
| bgLight | 4.4282:1 | 2.3483:1 | 8.6330:1 | 6.2772:1 |
| bgHover | 3.7915:1 | 2.0107:1 | 7.3918:1 | 5.3747:1 |
| sidebarBackground | 6.7804:1 | 3.5957:1 | 13.2189:1 | 9.6116:1 |
| bgDarkest＋再生 | 5.3411:1 | 2.8324:1 | 10.4128:1 | 7.5713:1 |
| bgDarkest＋選択 | 5.2134:1 | 2.7647:1 | 10.1638:1 | 7.3902:1 |
| bgDarkest＋選択＋ホバー | 4.1431:1 | 2.1971:1 | 8.0772:1 | 5.8730:1 |
| bgDark＋再生 | 4.9420:1 | 2.6208:1 | 9.6347:1 | 7.0055:1 |
| bgDark＋選択 | 4.8878:1 | 2.5920:1 | 9.5290:1 | 6.9287:1 |
| bgDark＋選択＋ホバー | 3.9219:1 | 2.0798:1 | 7.6460:1 | 5.5595:1 |
| bgMedium＋再生 | 3.9686:1 | 2.1046:1 | 7.7370:1 | 5.6257:1 |
| bgMedium＋選択 | 4.0799:1 | 2.1636:1 | 7.9541:1 | 5.7835:1 |
| bgMedium＋選択＋ホバー | 3.3819:1 | 1.7934:1 | 6.5931:1 | 4.7940:1 |
| bgLight＋再生 | 3.2554:1 | 1.7263:1 | 6.3465:1 | 4.6146:1 |
| bgLight＋選択 | 3.4648:1 | 1.8374:1 | 6.7548:1 | 4.9115:1 |
| bgLight＋選択＋ホバー | 2.9693:1 | 1.5746:1 | 5.7889:1 | 4.2092:1 |
| bgHover＋再生 | 2.8269:1 | 1.4991:1 | 5.5112:1 | 4.0073:1 |
| bgHover＋選択 | 3.0812:1 | 1.6340:1 | 6.0070:1 | 4.3677:1 |
| bgHover＋選択＋ホバー | 2.7075:1 | 1.4358:1 | 5.2784:1 | 3.8380:1 |
| sidebarBackground＋再生 | 5.0735:1 | 2.6905:1 | 9.8911:1 | 7.1919:1 |
| sidebarBackground＋選択 | 4.9952:1 | 2.6490:1 | 9.7385:1 | 7.0810:1 |
| sidebarBackground＋選択＋ホバー | 3.9945:1 | 2.1183:1 | 7.7875:1 | 5.6624:1 |
| 白背景＋glass backing | 3.4844:1 | 1.8478:1 | 6.7930:1 | 4.9393:1 |
| 全画面・白アートワーク | 2.8221:1 | 1.4966:1 | 5.5019:1 | 4.0005:1 |
| 全画面・白アートワーク＋7%白ホバー | 2.3549:1 | 1.2488:1 | 4.5910:1 | 3.3382:1 |

通常の曲行ホバーは不透明 bgLight なので base secondary 4.4282:1／muted 2.3483:1。暗いリストの再生・選択合成では muted が3:1未満、選択＋ホバーでは secondary も4.5:1未満となる。元の階層を優先する明示指示に従い、色・背景を変更せず未達を記録する。

**テスト・検証と残る確認**

`ThemeContrastTests.swift:30` に元の2色の RGB 一致、`:39` に暗い3背景の基準、`:47` に暗いリストの6合成＋通常ホバーの実測比率、`:65` に Raised 25背景、`:77` に全画面2背景のテストを置いた。テストを先に編集し、変更前のトークンが元の RGB と一致しないことを Python で確認した（Red）。実装後は元の RGB、一致テスト内の6合成期待値、全27背景の Raised 基準を Python で検証済み（Green）。Swift Testing 本体はホストで実行する。

変更した Swift 20ファイルの `swiftc -parse` と `git diff --check` を実施。型検査、`xcodebuild test`、macOS の glass 合成・実画面はホストで確認する。全画面キューの既存行 opacity（通常0.5／ホバー0.85、`Fullscreen/FullscreenView.swift:386`）、disabled、端の fade は変更せず、上表の不透明トークンの保証対象には含めない。曲一覧では曲番号・列見出し・グループ括弧線・グリッド副題が旧灰色、設定カード／ポップアップ／再生バーでは明るい文字のままであることをスクリーンショットで確認する。

**今回のコミット案（ホスト側で実施、バージョン更新なし）**

1. `test: 暗色面の元の文字色と面別コントラストを検証`

```text
UX-Music-Mac/Tests/ThemeContrastTests.swift
```

2. `fix: 暗色面の文字階層を戻し灰色面とガラス用の色を分離`

```text
UX-Music-Mac/Sources/UI/CDRip/CDRipView.swift
UX-Music-Mac/Sources/UI/CDRip/CDSheets.swift
UX-Music-Mac/Sources/UI/Common/CommonViews.swift
UX-Music-Mac/Sources/UI/Common/ModalViews.swift
UX-Music-Mac/Sources/UI/Device/MTPBrowserView.swift
UX-Music-Mac/Sources/UI/Device/MTPDeviceControl.swift
UX-Music-Mac/Sources/UI/Equaliser/EqualiserView.swift
UX-Music-Mac/Sources/UI/Fullscreen/FullscreenView.swift
UX-Music-Mac/Sources/UI/Lyrics/LrcEditorView.swift
UX-Music-Mac/Sources/UI/MetadataEdit/MetadataEditSheet.swift
UX-Music-Mac/Sources/UI/Normalize/NormalizeView.swift
UX-Music-Mac/Sources/UI/NowPlaying/LyricsPane.swift
UX-Music-Mac/Sources/UI/NowPlaying/PlaybackBar.swift
UX-Music-Mac/Sources/UI/NowPlaying/RightPaneView.swift
UX-Music-Mac/Sources/UI/Root/SidebarView.swift
UX-Music-Mac/Sources/UI/Settings/IntegrationSettingsView.swift
UX-Music-Mac/Sources/UI/Settings/SettingsView.swift
UX-Music-Mac/Sources/UI/Settings/UXSyncSheet.swift
UX-Music-Mac/Sources/UI/Theme.swift
progress/native-mac-pairing-visualiser-contrast-icon.md
```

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
- secondary／muted を全体的に明るくする：一覧の情報階層が失われたためユーザーに却下された。§4の base／Raised 分離に置き換えた。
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

### 前回変更時のコミット案とファイル対象（履歴）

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

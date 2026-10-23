# ネイティブアプリで YouTube タップが無音になる原因

## 目的 / 仮説
- 目的: `EmbedStartAudioTap` が established=true を返し、ページも再生中なのに `AudioGetFrequencyData` の最大値と `AudioDebugOutputRMS` が 0 のままになる原因を特定する。Phase 0（NativeSpike）では同じタップで FFT に信号が乗っていた。
- H1 PID 網羅: 音を出しているプロセスがタップ対象に入っていない。反証: 出力中の WebKit ヘルパーが全てタップ対象 PID に含まれる。
- H2 TCC: オーディオキャプチャの許可が無く、タップが 0 を返す。反証: tccd のログに拒否が無く、許可済みの記録がある。
- H3 サンプルレート不一致（集約入力 44100Hz がタップの 48000Hz を上書き）。反証: 信号の出た Phase 0 の構成でも同じ上書きが出る。
- H4 二重タップ（ローカル＋中継）の干渉。反証: 中継を無効にしても無音のまま。
- H5 今日の OS／WebKit での退行。反証: Phase 0 のスパイクを今日そのまま動かして信号が出る。

## 環境
- Mac mini（Apple M4）、macOS 26.6.2（25G83）、Xcode 26.5
- ネイティブ版: `UX Music.app`（bundle id `com.uxlabs.uxMusicMac`、ad-hoc 署名）、ブランチ feature/native-mac-bridge、HEAD f91fd9a6。データは scratchpad の fixture-data-4b（アプリ音量 0）
- スパイク: `research.uxmusic.NativeSpike`（2026-09-27 ビルドのバイナリをそのまま使用）
- 出力デバイス: WH-1000XM6（44100Hz）。他アプリ（Safari、Gemini、Discord）も同時に音声を出している環境

## 手順と結果

### H5（対照を最初に実施）: 棄却
`NativeSpike --bench-youtube --exit-after 2` を今日そのまま実行。
- `[Audio] WebView tap: targeting own WebKit helper PIDs [97492 97491 97490]`、`aggregate input format 44100Hz/2ch overrides tap-reported 48000Hz/2ch`、`Process tap started` → 信号のあるフレーム 481/503、最大ビン数 285。
- 結論: 今日の OS／WebKit でもタップは動く。環境起因ではない。ただしこの実行で tccd に `research.uxmusic.NativeSpike` の AudioCapture 認可プロンプトと Create イベント（03:33:48〜49）が出た（許可の記録が作られている。私は操作していない）。タップ成立が 200ms から 1541ms に伸びたのはこのため。

### H3: 棄却
- 信号の出たスパイクでも同じ「44100Hz が 48000Hz を上書き」のログが出る。レート不一致は無音の原因ではない。

### H1: 棄却
- ネイティブ版で `embed-load`（ミュート再生）と `play-title`（タップ＋unmute）を実行し、`audioprocs` で再生中のプロセスを列挙。
- ネイティブ版の自アプリ帰属の WebKit ヘルパーは 3 つだけ（GPU・Networking・WebContent）。出力中（IsRunningOutput=1）なのは GPU（例: pid 97624、責任 PID=アプリ自身）だけで、Go がタップ対象に選んだ PID `[97626 97625 97624]` に含まれている。スパイクと同じ構成。
- 「WebKit が約 6 プロセス」に見えたのは、Safari・Gemini など他アプリのヘルパー（責任 PID が別）を含めて数えたため。クロスオリジン iframe 専用の WebContent は出力しておらず、WebKit の音声は GPU プロセスが一括して出している。
- 結論: タップ対象の取りこぼしは無い。ヘルパー側で未タップのまま出力しているプロセスは無かった。

### H2: 採用
- `log show` で `subsystem == "com.apple.TCC"` を見ると、ネイティブ版がタップを作る瞬間（03:34:55.171 に AUTHREQ_PROMPTING、03:34:55.421）に tccd が次のように拒否している。
  `Refusing authorization request for service kTCCServiceAudioCapture and subject Sub:{com.uxlabs.uxMusicMac} ... without NSAudioCaptureUsageDescription key`
- ビルド済み Info.plist を確認すると `NSAudioCaptureUsageDescription` が無い（`NSMicrophoneUsageDescription` と `LSApplicationCategoryType` は入っている）。`project.yml` と `project.pbxproj` には `INFOPLIST_KEY_NSAudioCaptureUsageDescription` があるが、`GENERATE_INFOPLIST_FILE=YES` の自動生成では、この名前の INFOPLIST_KEY_ 設定は Info.plist に出力されない。スパイクは実体の `Info.plist` ファイルを持ち、そこに同キーを書いている。
- `AudioHardwareCreateProcessTap` と集約デバイス作成は拒否されても成功するため、`established=true` になるのにサンプルは常に 0 になる。プロンプトも出ないので「TCC の通知が無い」と整合する。
- 結論: 無音の原因は、ネイティブ版 Info.plist に NSAudioCaptureUsageDescription が無く、tccd が許可要求を拒否していること。

### H4: 未検証（不要になったため）
- 中継タップの無効化は行っていない。原因が H2 で説明できるため。修正後にまだ無音なら再度検証する。

## 結論
- 根本原因は H2（Info.plist にオーディオキャプチャ用途説明キーが生成されない）。H1・H3・H5 は棄却。H4 は未検証。
- 修正後の陽性対照（実際に信号が出ること）はまだ取れていない。許可プロンプトにユーザーの承認が要るため（TCC の許可は研究者が変更しない規則）。
- 生音漏れ: 自アプリ帰属で出力中のプロセスは GPU だけで、それはタップ対象に入っていた。未タップのプロセスが出力した形跡は無い。ただし「許可が拒否されたタップでも CATapMutedWhenTapped のミュートが効くか」は聴感・録音では確認できていない（実機での聴感確認が必要）。

## 次の一手
1. 修正案: `UX-Music-Mac/project.yml` で実体の plist を使う。`targets.UXMusicMac.info`（path と properties）で `NSAudioCaptureUsageDescription` と `NSMicrophoneUsageDescription` を持つ Info.plist を生成するか、`INFOPLIST_FILE` に部分 plist を指定して `GENERATE_INFOPLIST_FILE=YES` とマージさせる。`INFOPLIST_KEY_NSAudioCaptureUsageDescription` の行は効かないので削除する。再生成後、ビルド済みアプリの `plutil -p` で確認する。
2. 初回のタップ開始時に出る「システムオーディオ録音」の許可プロンプトで、ユーザーが許可を押す。
3. ad-hoc 署名はビルドごとにコード署名が変わるので、許可が引き継がれず再度プロンプトが出る可能性がある。頻繁に再ビルドする間は、安定した開発用署名 ID を使うことを検討する。
4. 安全策の追加案: タップ成立後に一定時間（例 2 秒）の IO 入力がすべて 0 なら、ログに「許可の確認」を出し、unmute 済みなら再びミュートに戻す（Go 側 `EmbedStartAudioTap`）。
5. 修正後に `play-title` で FFT 最大値 > 0 と RMS > 0 を確認する。

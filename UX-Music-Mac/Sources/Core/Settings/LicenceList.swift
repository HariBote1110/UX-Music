// Generated from the licence list in `src/renderer/index.html` (settings page > 詳細 > ライセンス情報).
// Keep in step with the web UI: `main_licence_list_test.go` checks the HTML against the linked Go modules.

enum LicenceList {
    struct Entry: Equatable, Sendable { let name: String; let licence: String; let note: String; let isProprietary: Bool }
    struct Section: Equatable, Sendable { let title: String; let entries: [Entry] }

    static let sections: [Section] = [
        Section(title: "UX Music", entries: [
            Entry(name: "UX Music", licence: "GPL-3.0", note: "UX Music Project", isProprietary: false)
        ]),
        Section(title: "バンドルバイナリ", entries: [
            Entry(name: "cdparanoia", licence: "GPL-2.0", note: "Monty Montgomery & the Xiph.Org Foundation", isProprietary: false),
            Entry(name: "libusb", licence: "LGPL-2.1+", note: "libusb contributors", isProprietary: false),
            Entry(name: "TagLib 2.1.1", licence: "LGPL-2.1", note: "WebAssembly 版を同梱（go.senan.xyz/taglib 経由）", isProprietary: false)
        ]),
        Section(title: "外部プログラム（同梱せず、実行時に利用）", entries: [
            Entry(name: "FFmpeg / FFprobe", licence: "ユーザー環境のインストール", note: "PATH 上の実行ファイルを利用（同梱なし。ライセンスはユーザー自身のビルドに依存）", isProprietary: true),
            Entry(name: "XLD (X Lossless Decoder)", licence: "ユーザー環境のインストール", note: "tmkk（同梱なし。/Applications/XLD.app を呼び出すのみ）", isProprietary: true)
        ]),
        Section(title: "Goライブラリ", entries: [
            Entry(name: "github.com/bitly/go-simplejson", licence: "MIT", note: "", isProprietary: false),
            Entry(name: "github.com/cenkalti/backoff", licence: "MIT", note: "", isProprietary: false),
            Entry(name: "github.com/dhowden/tag", licence: "BSD-2-Clause", note: "", isProprietary: false),
            Entry(name: "github.com/dlclark/regexp2", licence: "MIT", note: "", isProprietary: false),
            Entry(name: "github.com/dop251/goja", licence: "MIT", note: "", isProprietary: false),
            Entry(name: "github.com/ganeshrvel/go-mtpfs", licence: "BSD-3-Clause", note: "Copyright (c) 2012 Google Inc.", isProprietary: false),
            Entry(name: "github.com/go-audio/audio · github.com/go-audio/riff · github.com/go-audio/wav", licence: "Apache-2.0", note: "", isProprietary: false),
            Entry(name: "github.com/go-sourcemap/sourcemap", licence: "BSD-2-Clause", note: "", isProprietary: false),
            Entry(name: "github.com/google/pprof", licence: "Apache-2.0", note: "", isProprietary: false),
            Entry(name: "github.com/google/uuid", licence: "BSD-3-Clause", note: "", isProprietary: false),
            Entry(name: "github.com/gordonklaus/portaudio", licence: "MIT", note: "", isProprietary: false),
            Entry(name: "github.com/grandcat/zeroconf", licence: "MIT", note: "", isProprietary: false),
            Entry(name: "github.com/hajimehoshi/go-mp3", licence: "Apache-2.0", note: "", isProprietary: false),
            Entry(name: "github.com/hanwen/usb", licence: "BSD-3-Clause", note: "Copyright (c) 2012 Google Inc.", isProprietary: false),
            Entry(name: "github.com/icza/bitio", licence: "Apache-2.0", note: "", isProprietary: false),
            Entry(name: "github.com/kkdai/youtube/v2", licence: "MIT", note: "", isProprietary: false),
            Entry(name: "github.com/leaanthony/go-ansi-parser", licence: "MIT", note: "", isProprietary: false),
            Entry(name: "github.com/leaanthony/slicer", licence: "MIT", note: "", isProprietary: false),
            Entry(name: "github.com/leaanthony/u", licence: "MIT", note: "", isProprietary: false),
            Entry(name: "github.com/mewpkg/term", licence: "Unlicense", note: "", isProprietary: false),
            Entry(name: "github.com/miekg/dns", licence: "BSD-3-Clause", note: "", isProprietary: false),
            Entry(name: "github.com/mjibson/go-dsp", licence: "ISC", note: "", isProprietary: false),
            Entry(name: "github.com/pkg/errors", licence: "BSD-2-Clause", note: "", isProprietary: false),
            Entry(name: "github.com/rivo/uniseg", licence: "MIT", note: "", isProprietary: false),
            Entry(name: "github.com/skip2/go-qrcode", licence: "MIT", note: "", isProprietary: false),
            Entry(name: "github.com/tetratelabs/wazero", licence: "Apache-2.0", note: "", isProprietary: false),
            Entry(name: "github.com/wailsapp/go-webview2", licence: "MIT", note: "", isProprietary: false),
            Entry(name: "github.com/wailsapp/wails/v2", licence: "MIT", note: "", isProprietary: false),
            Entry(name: "go.senan.xyz/taglib", licence: "LGPL-2.1", note: "v0.15.0 · TagLib の WebAssembly 版", isProprietary: false),
            Entry(name: "golang.org/x/crypto", licence: "BSD-3-Clause", note: "", isProprietary: false),
            Entry(name: "golang.org/x/net", licence: "BSD-3-Clause", note: "", isProprietary: false),
            Entry(name: "golang.org/x/sys", licence: "BSD-3-Clause", note: "", isProprietary: false),
            Entry(name: "golang.org/x/text", licence: "BSD-3-Clause", note: "", isProprietary: false)
        ]),
        Section(title: "フロントエンド", entries: [
            Entry(name: "Vite", licence: "MIT", note: "", isProprietary: false),
            Entry(name: "TypeScript", licence: "Apache-2.0", note: "Microsoft", isProprietary: false)
        ])
    ]
}

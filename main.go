package main

import (
	"embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"

	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/diagnostics"
	"ux-music-sidecar/internal/instancelock"
	"ux-music-sidecar/server"
)

//go:embed all:src/renderer/dist
var assets embed.FS
var crashLog *os.File

func main() {
	// Diagnostics-only pprof server, opt-in via UXMUSIC_PPROF (loopback-gated,
	// see internal/diagnostics/pprof.go). Started here, before the GUI/
	// `--serve` branch below, so both entry points are covered from one place.
	diagnostics.StartPprofIfEnabled(os.Getenv("UXMUSIC_PPROF"))

	// UserDataPath の初期化 (AssetHandler でも使用するため wails.Run の前に実行)
	configDir, _ := os.UserConfigDir()
	userDataPath := os.Getenv("UXM_USER_DATA_PATH")
	if userDataPath == "" {
		userDataPath = filepath.Join(configDir, "ux-music")
	}
	config.SetUserDataPath(userDataPath)
	var crashErr error
	crashLog, crashErr = diagnostics.EnableCrashOutput(filepath.Join(userDataPath, "logs"))
	if crashErr != nil {
		println("Warning: could not enable crash output:", crashErr.Error())
	}

	// Resident server modes must lock before RunSyncCLI starts the server.
	// One-shot sync CLI commands deliberately do not acquire the instance lock.
	// KeepAlive=true restarts even exit 1: GUI handoff must boot out the agent;
	// the conflict exit alone does not prevent a launchd restart loop.
	serve := len(os.Args) > 1 && (os.Args[1] == "--serve" || os.Args[1] == "--sync-serve")
	if serve {
		release, err := instancelock.Acquire(config.GetUserDataPath(), instancelock.Holder{App: "wails", Mode: "serve"})
		if err != nil {
			fmt.Fprintln(os.Stderr, "起動できません:", err)
			os.Exit(1)
		}
		defer release()
	}
	if handled, err := server.RunSyncCLI(os.Args[1:]); handled {
		if err != nil {
			println("Error:", err.Error())
			os.Exit(1)
		}
		return
	}

	release, bootedOut, lockErr := server.AcquireGUIInstanceLock(config.GetUserDataPath(), "wails")
	if lockErr != nil {
		message := "データフォルダーのロックを取得できません。\n" + lockErr.Error()
		var conflict *instancelock.ConflictError
		if errors.As(lockErr, &conflict) {
			message = instanceConflictMessage(conflict.Holder)
		}
		fmt.Fprintln(os.Stderr, message)
		if runtime.GOOS == "darwin" {
			script := `display alert "UX-Music を起動できません" message ` + strconv.Quote(message) + ` as critical`
			if err := exec.Command("/usr/bin/osascript", "-e", script).Run(); err != nil {
				fmt.Fprintln(os.Stderr, "起動エラーの表示に失敗しました:", err)
			}
		}
		os.Exit(1)
	}
	defer release()
	server.SetServerMode(server.ModeGUI)

	// Create an instance of the app structure
	app := server.NewAppWithResidentHandoff(bootedOut)

	// Create application with options
	err := wails.Run(&options.App{
		Title:  "UX-Music",
		Width:  1024,
		Height: 768,
		AssetServer: &assetserver.Options{
			Assets:  assets,
			Handler: newAssetHandler(),
		},
		BackgroundColour: &options.RGBA{R: 27, G: 38, B: 54, A: 1},
		// HideWindowOnClose keeps the process (audio playback, the LAN API
		// on port 8765, the YouTube embed relay) running in the background
		// when the window's close button is clicked: macOS hides the window
		// natively instead of closing it, and clicking the Dock icon
		// re-shows it via AppKit's default unhide behaviour. See
		// progress/background-window-close.md for the investigation.
		HideWindowOnClose: true,
		OnStartup:         app.Startup,
		OnShutdown:        app.Shutdown,
		OnBeforeClose:     app.BeforeClose,
		// AppMenu supplies the standard "Quit <App>" item bound to Cmd+Q,
		// which is what lets the app really quit (as opposed to hiding via
		// HideWindowOnClose above).
		Menu: menu.NewMenuFromItems(menu.AppMenu(), menu.EditMenu()),
		Bind: []interface{}{
			app,
		},
		Debug: options.Debug{
			OpenInspectorOnStartup: true,
		},
		DragAndDrop: &options.DragAndDrop{
			EnableFileDrop:     true,
			DisableWebViewDrop: true,
		},
		Mac: &mac.Options{
			TitleBar: &mac.TitleBar{
				TitlebarAppearsTransparent: true,
				HideTitle:                  true,
				HideTitleBar:               false,
				FullSizeContent:            true,
				UseToolbar:                 false,
			},
			WindowIsTranslucent: false,
		},
	})

	if err != nil {
		println("Error:", err.Error())
	}
}

func instanceConflictMessage(holder *instancelock.Holder) string {
	if holder != nil {
		switch holder.App {
		case "native":
			if holder.Mode == "headless" {
				return "UX Music Native のヘッドレスモードが起動中です。終了してから開いてください。"
			}
			return "UX Music Native が起動中です。終了してから開いてください。"
		case "wails":
			if holder.Mode == "serve" {
				return "UX-Music のサーバーモードが起動中です。終了してから開いてください。"
			}
			return "UX-Music が起動中です。終了してから開いてください。"
		}
	}
	return "同じデータフォルダーを使用するアプリが起動中です。終了してから開いてください。"
}

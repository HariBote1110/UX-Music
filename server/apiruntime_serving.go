package server

import (
	"context"
	"fmt"
	"path/filepath"

	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/localipc"
	"ux-music-sidecar/internal/platformservice"
	"ux-music-sidecar/internal/wailsapi"
)

func (a *App) logLegacyAPIFallback() {
	a.apiServingFallback.Do(func() {
		fmt.Println("[API] runtime unavailable; serving legacy API only")
	})
}

// startLocalIPC uses the private-directory ACL and same-UID peer authentication
// supplied by localipc. ServeLocalIPC also observes the runtime's shutdown.
func (a *App) startLocalIPC(ctx context.Context) <-chan struct{} {
	if a.apiRuntime == nil {
		a.logLegacyAPIFallback()
		return nil
	}
	path := filepath.Join(config.GetUserDataPath(), "ipc", "api.sock")
	listener, err := localipc.Listen(path)
	if err != nil {
		fmt.Printf("[API] local IPC unavailable: %v\n", err)
		return nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer listener.Close()
		if err := a.apiRuntime.ServeLocalIPC(ctx, listener); err != nil {
			fmt.Printf("[API] local IPC stopped: %v\n", err)
		}
	}()
	return done
}

type appAPIEmitter struct{ app *App }

func (e appAPIEmitter) Emit(_ context.Context, name string, data ...any) {
	// The binding is assembled before OnStartup supplies the Wails context.
	// One Emit call is one frontend event: forward the payload as a single
	// value (nil for none, the slice for several) instead of dropping an
	// empty call or splitting a multi-value call into several events.
	switch len(data) {
	case 0:
		e.app.emit(name, nil)
	case 1:
		e.app.emit(name, data[0])
	default:
		e.app.emit(name, data)
	}
}

// WailsBindings prepares the runtime before Wails reflects its bound objects.
// App.Startup reuses it; App.Shutdown closes its lifetime.
func WailsBindings(app *App) []interface{} {
	return wailsBindings(context.Background(), app)
}

func wailsBindings(ctx context.Context, app *App) []interface{} {
	if app.apiRuntime == nil && ctx.Err() == nil {
		app.initialiseGUIAudio()
	}
	if app.apiDialogs == nil {
		app.apiDialogs = newWailsDialogPresenter(app)
	}
	app.startAPIRuntime(ctx)
	bindings := []interface{}{app}
	if app.apiRuntime == nil {
		app.logLegacyAPIFallback()
		return bindings
	}
	facade := app.apiRuntime.Wails(appAPIEmitter{app})
	return append(bindings, facade, &WailsAPI{facade: facade, lifetime: app.apiRuntime.ctx})
}

// NativeAPIRuntime prepares the App runtime before native clients can invoke it.
// A dialog presenter must be supplied before the first construction; it is
// injected into the runtime's own platform service rather than replacing it.
func NativeAPIRuntime(app *App, ctx context.Context, dialogs platformservice.DialogPresenter) *APIRuntime {
	if app.apiRuntime == nil {
		if ctx.Err() == nil {
			app.initialiseGUIAudio()
		}
		app.apiDialogs = dialogs
		app.startAPIRuntime(ctx)
	}
	return app.apiRuntime
}

// WailsAPI supplies the Go context that Wails v2 does not inject into methods.
// The internal facade remains bound as well for the Phase 4 transition.
type WailsAPI struct {
	facade   *wailsapi.Facade
	lifetime context.Context
}

func (a *WailsAPI) Invoke(requestJSON string) (string, error) {
	return a.facade.Invoke(a.lifetime, requestJSON)
}

func (a *WailsAPI) InvokeUpload(requestJSON string, body []byte) (string, error) {
	return a.facade.InvokeUpload(a.lifetime, requestJSON, body)
}

func (a *WailsAPI) Subscribe(requestJSON string) (string, error) {
	return a.facade.Subscribe(a.lifetime, requestJSON)
}

func (a *WailsAPI) Unsubscribe(id string) error { return a.facade.Unsubscribe(id) }

func (a *WailsAPI) CancelRequest(id string) bool { return a.facade.CancelRequest(id) }

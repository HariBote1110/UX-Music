package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"path/filepath"
	"reflect"
	"strings"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/pathutil"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/pkg/mtp"

	"golang.org/x/text/width"
)

func (a *App) MTPInitialize() error {
	return a.mtpManager.Initialize()
}

func (a *App) MTPFetchDeviceInfo() (map[string]interface{}, error) {
	return a.mtpManager.FetchDeviceInfo()
}

func (a *App) MTPFetchStorages() ([]mtp.Storage, error) {
	return a.mtpManager.FetchStorages()
}

func (a *App) MTPWalk(opts mtp.WalkOptions) (interface{}, error) {
	fmt.Printf("[Wails] MTPWalk called: StorageID=%d, Path=%s\n", opts.StorageID, opts.FullPath)
	res, err := a.mtpManager.Walk(opts)
	if err != nil {
		fmt.Printf("[Wails] MTPWalk error: %v\n", err)
		return nil, err
	}
	return map[string]interface{}{
		"data": res,
	}, nil
}

func runMTPTransfer(state *mtp.ConnectionState, run func() error) error {
	state.Mu.Lock()
	if state.ReconnectSuppressed {
		state.Mu.Unlock()
		return errors.New("デバイスは取り外されています。")
	}
	state.ActiveTransfers.Add(1)
	state.Mu.Unlock()
	defer state.ActiveTransfers.Add(-1)
	return run()
}

func (a *App) MTPUploadFiles(opts mtp.TransferOptions) error {
	releasePaths, err := reserveMetadataPaths(opts.Sources...)
	if err != nil {
		return err
	}
	defer releasePaths()
	return runMTPTransfer(&a.mtpManager.ConnectionState, func() error {
		return a.mtpManager.UploadFiles(opts, func(data interface{}) {
			a.emit("mtp-upload-preprocess", data)
		}, func(prog mtp.TransferProgress) {
			a.emit("mtp-upload-progress", prog)
		})
	})
}

func (a *App) MTPDownloadFiles(opts mtp.TransferOptions) error {
	releasePaths, err := reserveMetadataPaths(opts.Destination)
	if err != nil {
		return err
	}
	defer releasePaths()
	return runMTPTransfer(&a.mtpManager.ConnectionState, func() error {
		return a.mtpManager.DownloadFiles(opts, func(data interface{}) {
			a.emit("mtp-download-preprocess", data)
		}, func(prog mtp.TransferProgress) {
			a.emit("mtp-download-progress", prog)
		})
	})
}

type mtpStructuredUploadOps interface {
	MakeDirectory(mtp.MakeDirOptions) error
	UploadFiles(mtp.TransferOptions, func(interface{}), func(mtp.TransferProgress)) error
}

func mtpStorageID(value interface{}) (uint32, bool) {
	if number, ok := value.(json.Number); ok {
		if !json.Valid([]byte(number)) {
			return 0, false
		}
		rational, ok := new(big.Rat).SetString(string(number))
		if !ok || !rational.IsInt() || !rational.Num().IsUint64() || rational.Num().Uint64() > math.MaxUint32 {
			return 0, false
		}
		return uint32(rational.Num().Uint64()), true
	}
	if value == nil {
		return 0, false
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n := v.Int()
		if n < 0 || n > math.MaxUint32 {
			return 0, false
		}
		return uint32(n), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n := v.Uint()
		if n > math.MaxUint32 {
			return 0, false
		}
		return uint32(n), true
	case reflect.Float32, reflect.Float64:
		n := v.Float()
		if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > math.MaxUint32 || math.Trunc(n) != n {
			return 0, false
		}
		return uint32(n), true
	}
	return 0, false
}

func (a *App) MTPUploadFilesWithStructure(data map[string]interface{}) (map[string]interface{}, error) {
	return uploadMTPFilesWithStructure(data, a.mtpManager, &a.mtpManager.ConnectionState, a.emit)
}

func uploadMTPFilesWithStructure(data map[string]interface{}, ops mtpStructuredUploadOps, state *mtp.ConnectionState, emit func(string, interface{})) (map[string]interface{}, error) {
	storageID, validID := mtpStorageID(data["storageId"])
	transferList, validList := data["transferList"].([]interface{})
	if !validID || !validList {
		return nil, errors.New("転送内容が正しくありません。")
	}

	fmt.Printf("[Wails] MTPUploadFilesWithStructure: storage=%d, items=%d\n", storageID, len(transferList))

	groups := make(map[string][]string)
	successCount, errorCount := 0, 0
	transferErrors := make([]string, 0)
	addError := func(name, reason string) {
		errorCount++
		if len(transferErrors) < 20 {
			transferErrors = append(transferErrors, name+": "+reason)
		}
	}
	for i, item := range transferList {
		m, ok := item.(map[string]interface{})
		src, validSource := m["source"].(string)
		dest, validDestination := m["destination"].(string)
		if !ok || !validSource || strings.TrimSpace(src) == "" || !validDestination || strings.TrimSpace(dest) == "" {
			name := fmt.Sprintf("項目%d", i+1)
			if validSource && strings.TrimSpace(src) != "" {
				name = filepath.Base(src)
			}
			addError(name, "転送元または転送先が正しくありません。")
			continue
		}
		groups[dest] = append(groups[dest], src)
	}
	allSources := []string{}
	for _, sources := range groups {
		allSources = append(allSources, sources...)
	}
	releasePaths, reserveErr := reserveMetadataPaths(allSources...)
	if reserveErr != nil {
		return nil, reserveErr
	}
	defer releasePaths()
	// Keep the batch active across directory creation and gaps between groups.
	err := runMTPTransfer(state, func() error {
		for dest, sources := range groups {
			parts := strings.Split(strings.Trim(dest, "/"), "/")
			currentPath := ""
			for _, part := range parts {
				currentPath += "/" + part
				_ = ops.MakeDirectory(mtp.MakeDirOptions{
					StorageID: storageID,
					FullPath:  currentPath,
				})
			}
			err := ops.UploadFiles(mtp.TransferOptions{
				StorageID:   storageID,
				Sources:     sources,
				Destination: dest,
			}, func(data interface{}) {
				emit("mtp-upload-preprocess", data)
			}, func(prog mtp.TransferProgress) {
				emit("mtp-upload-progress", prog)
			})
			if err != nil {
				fmt.Printf("[Wails] Upload error to %s: %v\n", dest, err)
				for _, src := range sources {
					addError(filepath.Base(src), err.Error())
				}
			} else {
				successCount += len(sources)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"successCount": successCount,
		"errorCount":   errorCount,
		"errors":       transferErrors,
	}, nil
}

func (a *App) MTPDeleteFile(opts mtp.DeleteOptions) error {
	return a.mtpManager.DeleteFile(opts)
}

func (a *App) SelectMTPDownloadFolder() (string, error) {
	return a.dialogs.OpenDirectoryDialog(a.ctx, DialogOptions{
		Title: "ダウンロード先フォルダを選択",
	})
}

func (a *App) MTPMakeDirectory(opts mtp.MakeDirOptions) error {
	return a.mtpManager.MakeDirectory(opts)
}

func (a *App) MTPSelectDownloadFolder() (string, error) {
	return a.dialogs.OpenDirectoryDialog(a.ctx, DialogOptions{
		Title: "ダウンロード先フォルダを選択",
	})
}

func (a *App) MTPDispose() error {
	return a.mtpManager.Dispose()
}

func (a *App) MTPEject() error {
	return ejectMTP(a.mtpManager, &a.mtpManager.ConnectionState, a.mtpMonitorConnected, a.mtpMonitorOnDisconnected)
}

func ejectMTP(ops mtpMonitorOps, state *mtp.ConnectionState, isConnected func() bool, onDisconnected func()) error {
	// Refuse without waiting for a monitor probe that may itself wait for USB I/O.
	if !isConnected() {
		return nil
	}
	if state.ActiveTransfers.Load() > 0 {
		return errors.New("転送中は取り外せません。")
	}
	state.Mu.Lock()
	defer state.Mu.Unlock()
	if !isConnected() {
		return nil
	}
	if state.ActiveTransfers.Load() > 0 {
		return errors.New("転送中は取り外せません。")
	}
	err := ops.Dispose()
	state.ReconnectSuppressed = true
	onDisconnected()
	return err
}

func (a *App) MTPGetUntransferredSongs(librarySongs []interface{}) (map[string]interface{}, error) {
	fmt.Printf("[Wails] MTPGetUntransferredSongs started: processing %d library songs\n", len(librarySongs))

	a.mtpMu.Lock()
	connected := a.mtpConnected
	a.mtpMu.Unlock()

	if !connected {
		// An empty success here is indistinguishable from "every song is already
		// on the device", so a caller whose connection view is stale renders
		// exactly that (the Mac UI's 「すべての曲が転送済みです」). Fail
		// instead: the scan only means something against a live device.
		// Behaviour change for the Wails UI as well — it previously received
		// the empty result while disconnected; now the call rejects.
		fmt.Println("[Wails] MTPGetUntransferredSongs: device not connected")
		return nil, errors.New("デバイスが接続されていません。")
	}

	a.resolveMTPUntransferredPaths(librarySongs)
	return getMTPUntransferredSongs(a.mtpManager, librarySongs)
}

// resolveMTPUntransferredPaths fills in the local path of songs that arrived
// without one. The contract library the Mac UI reads deliberately carries no
// file paths (its Song model has no path at all), so the UI can only send the
// track id; Go resolves the path from the library catalogue's file locators,
// keyed by track id — the same resolution the contract's MTP transfer plan
// performs. A song whose id has no locator keeps its empty path and is then
// skipped by the scan, exactly as pathless songs were before, and a song that
// already carries a path (the legacy library, the debug script) is untouched.
// Without an API runtime there is no catalogue to ask, so nothing changes.
func (a *App) resolveMTPUntransferredPaths(librarySongs []interface{}) {
	pending := make(map[string][]map[string]interface{})
	for _, song := range librarySongs {
		sMap, ok := song.(map[string]interface{})
		if !ok {
			continue
		}
		if path, _ := sMap["path"].(string); path != "" {
			continue
		}
		if id, _ := sMap["id"].(string); id != "" {
			pending[id] = append(pending[id], sMap)
		}
	}
	if len(pending) == 0 || a.apiRuntime == nil || a.apiRuntime.repo == nil {
		return
	}
	snap, err := a.apiRuntime.repo.Snapshot(context.Background())
	if err != nil {
		return
	}
	defer snap.Close()
	for id, songs := range pending {
		locator, err := runtimeRead[api.FileLocator](snap, storage.FileLocators, id)
		if err != nil || locator.Path == "" {
			continue
		}
		for _, sMap := range songs {
			sMap["path"] = locator.Path
		}
	}
}

type mtpSongScanOps interface {
	FetchStorages() ([]mtp.Storage, error)
	Walk(mtp.WalkOptions) ([]mtp.FileInfo, error)
}

func getMTPUntransferredSongs(ops mtpSongScanOps, librarySongs []interface{}) (map[string]interface{}, error) {
	deviceFilesMap := make(map[string][]map[string]interface{})
	deviceFilesList := make([]map[string]interface{}, 0)

	storages, err := ops.FetchStorages()
	if err != nil || len(storages) == 0 {
		return nil, fmt.Errorf("failed to fetch storages: %v", err)
	}
	storageID := storages[0].ID

	var rootWalkErr error
	var scanDir func(string)
	scanDir = func(path string) {
		items, err := ops.Walk(mtp.WalkOptions{
			StorageID:       storageID,
			FullPath:        path,
			SkipHiddenFiles: true,
		})
		if err != nil {
			fmt.Printf("[Wails] scanDir error (%s): %v\n", path, err)
			if path == "/Music/" {
				rootWalkErr = err
			}
			return
		}

		for _, item := range items {
			if item.IsFolder {
				if item.Path != "" {
					scanDir(item.Path)
				}
			} else {
				normName := normalizeFileNameGo(item.Name)
				fileInfo := map[string]interface{}{
					"name":           item.Name,
					"normalizedName": normName,
					"size":           item.Size,
					"path":           item.Path,
				}
				deviceFilesList = append(deviceFilesList, fileInfo)
				deviceFilesMap[normName] = append(deviceFilesMap[normName], fileInfo)
			}
		}
	}

	scanDir("/Music/")
	// A failed root walk leaves the device side of the comparison unknown:
	// treating it as an empty device would report songs the device already has
	// as untransferred and send them again. A missing /Music is the exception —
	// a fresh device has nothing, which the empty list already says.
	if rootWalkErr != nil && !strings.Contains(rootWalkErr.Error(), "path not found") {
		return nil, fmt.Errorf("デバイスのファイル一覧を取得できませんでした: %w", rootWalkErr)
	}
	fmt.Printf("[Wails] Scan complete: %d files found on device\n", len(deviceFilesList))

	untransferredSongs := make([]interface{}, 0)
	for _, song := range librarySongs {
		sMap, ok := song.(map[string]interface{})
		if !ok {
			continue
		}

		pathStr, _ := sMap["path"].(string)
		if pathStr == "" {
			continue
		}

		fileName := filepath.Base(pathStr)
		normName := normalizeFileNameGo(fileName)

		if _, exists := deviceFilesMap[normName]; !exists {
			sMap["_reason"] = fmt.Sprintf("名前不一致: \"%s\"", normName)
			sMap["_normalizedName"] = normName
			untransferredSongs = append(untransferredSongs, sMap)
		}
	}

	fmt.Printf("[Wails] Found %d untransferred songs\n", len(untransferredSongs))
	return map[string]interface{}{
		"untransferredSongs": untransferredSongs,
		"deviceFilesList":    deviceFilesList,
	}, nil
}

func normalizeFileNameGo(fileName string) string {
	name := pathutil.NFC(fileName)
	name = width.Fold.String(name)
	name = strings.ToLower(name)
	return name
}

func (a *App) GetMTPDevices() (interface{}, error) {
	fmt.Println("[Wails] GetMTPDevices called")
	a.mtpMu.Lock()
	connected := a.mtpConnected
	a.mtpMu.Unlock()

	if !connected {
		return map[string]interface{}{
			"device":   nil,
			"storages": []interface{}{},
		}, nil
	}

	deviceInfo, _ := a.mtpManager.FetchDeviceInfo()
	storages, _ := a.mtpManager.FetchStorages()

	storagesForUI := make([]map[string]interface{}, 0)
	for _, s := range storages {
		storagesForUI = append(storagesForUI, map[string]interface{}{
			"id":          s.ID,
			"free":        s.Info.FreeSpaceInBytes,
			"total":       s.Info.MaxCapability,
			"description": s.Info.StorageDescription,
		})
	}

	deviceName := "MTP Device"
	if deviceInfo != nil {
		if mtpInfo, ok := deviceInfo["mtpDeviceInfo"].(map[string]interface{}); ok {
			if name, ok := mtpInfo["Model"].(string); ok && name != "" {
				deviceName = name
			}
		}
	}

	return map[string]interface{}{
		"device": map[string]interface{}{
			"name": deviceName,
		},
		"storages": storagesForUI,
	}, nil
}

type mtpMonitorOps interface {
	Initialize() error
	FetchDeviceInfo() (map[string]interface{}, error)
	FetchStorages() ([]mtp.Storage, error)
	Dispose() error
}

func completeMTPConnection(ops mtpMonitorOps, onConnected func(interface{})) bool {
	fmt.Println("[MTP Monitor] Device connected, fetching info...")

	deviceInfo, err := ops.FetchDeviceInfo()
	if err != nil {
		fmt.Printf("[MTP Monitor] Failed to fetch device info: %v\n", err)
		ops.Dispose()
		return false
	}

	storages, err := ops.FetchStorages()
	if err != nil {
		fmt.Printf("[MTP Monitor] Failed to fetch storages: %v\n", err)
		ops.Dispose()
		return false
	}
	fmt.Printf("[MTP Monitor] Fetched %d storages: %+v\n", len(storages), storages)

	storagesForUI := make([]map[string]interface{}, 0)
	for _, storage := range storages {
		storagesForUI = append(storagesForUI, map[string]interface{}{
			"id":          storage.ID,
			"free":        storage.Info.FreeSpaceInBytes,
			"total":       storage.Info.MaxCapability,
			"description": storage.Info.StorageDescription,
		})
	}

	deviceName := "MTP Device"
	if deviceInfo != nil {
		if mtpInfo, ok := deviceInfo["mtpDeviceInfo"].(map[string]interface{}); ok {
			if name, ok := mtpInfo["Model"].(string); ok && name != "" {
				deviceName = name
			}
		}
		if deviceName == "MTP Device" {
			if usbInfo, ok := deviceInfo["usbDeviceInfo"].(map[string]interface{}); ok {
				if name, ok := usbInfo["Product"].(string); ok && name != "" {
					deviceName = name
				}
			}
		}
	}

	payload := map[string]interface{}{
		"device": map[string]interface{}{
			"name":          deviceName,
			"mtpDeviceInfo": deviceInfo,
		},
		"storages": storagesForUI,
	}

	fmt.Printf("[MTP Monitor] Device connected: %s\n", deviceName)
	onConnected(payload)
	return true
}

func disconnectMTP(ops mtpMonitorOps, onDisconnected func()) {
	fmt.Println("[MTP Monitor] Device disconnected")
	ops.Dispose()
	onDisconnected()
}

func (a *App) mtpMonitorConnected() bool {
	a.mtpMu.Lock()
	defer a.mtpMu.Unlock()
	return a.mtpConnected
}
func (a *App) mtpMonitorOnConnected(payload interface{}) {
	a.mtpMu.Lock()
	a.mtpConnected = true
	a.mtpMu.Unlock()
	a.emit("mtp-device-connected", payload)
}
func (a *App) mtpMonitorOnDisconnected() {
	a.mtpMu.Lock()
	a.mtpConnected = false
	a.mtpMu.Unlock()
	a.emit("mtp-device-disconnected", nil)
}

func (a *App) startMTPMonitor() {
	events := make(chan bool, 16)
	stopWatcher, err := mtp.WatchUSB(func(arrived bool) {
		select {
		case events <- arrived:
		default:
		}
	})
	if err == nil {
		stopMonitor := make(chan struct{})
		done := make(chan struct{})
		monitor := mtpHotplugMonitor{
			ops:            a.mtpManager,
			state:          &a.mtpManager.ConnectionState,
			events:         events,
			settle:         500 * time.Millisecond,
			retryDelays:    []time.Duration{time.Second, 2 * time.Second},
			isConnected:    a.mtpMonitorConnected,
			onConnected:    a.mtpMonitorOnConnected,
			onDisconnected: a.mtpMonitorOnDisconnected,
		}
		go func() { defer close(done); monitor.run(stopMonitor) }()
		a.mtpHotplugStop = func() { stopWatcher(); close(stopMonitor); <-done }
		fmt.Println("[MTP Monitor] Started USB hotplug monitoring")
		return
	}
	if errors.Is(err, mtp.ErrHotplugUnsupported) {
		fmt.Printf("[MTP Monitor] USB hotplug unavailable: %v; using polling\n", err)
	} else {
		fmt.Printf("[MTP Monitor] USB hotplug failed: %v; using polling\n", err)
	}
	a.startMTPPolling()
}

func (a *App) startMTPPolling() {
	go func() {
		const (
			minInterval       = 5 * time.Second
			maxInterval       = 60 * time.Second
			connectedInterval = 5 * time.Second
		)

		currentInterval := minInterval
		ticker := time.NewTicker(currentInterval)
		defer ticker.Stop()

		fmt.Println("[MTP Monitor] Started polling for MTP devices")

		for range ticker.C {
			switch pollMTP(a.mtpManager, &a.mtpManager.ConnectionState, a.mtpMonitorConnected, a.mtpMonitorOnConnected, a.mtpMonitorOnDisconnected) {
			case mtpPollDisconnected:
				currentInterval = minInterval
				ticker.Reset(currentInterval)
			case mtpPollFailed:
				currentInterval *= 2
				if currentInterval > maxInterval {
					currentInterval = maxInterval
				}
				ticker.Reset(currentInterval)
			case mtpPollConnected:
				currentInterval = connectedInterval
				ticker.Reset(currentInterval)
			}
		}
	}()
}

type mtpPollResult int

const (
	mtpPollUnchanged mtpPollResult = iota
	mtpPollDisconnected
	mtpPollFailed
	mtpPollConnected
)

// pollMTP performs one polling tick, sharing the same guard as ejection.
func pollMTP(ops mtpMonitorOps, state *mtp.ConnectionState, isConnected func() bool, onConnected func(interface{}), onDisconnected func()) mtpPollResult {
	state.Mu.Lock()
	defer state.Mu.Unlock()
	if isConnected() {
		if _, err := ops.FetchStorages(); err != nil {
			disconnectMTP(ops, onDisconnected)
			return mtpPollDisconnected
		}
		return mtpPollUnchanged
	}
	if err := ops.Initialize(); err != nil {
		state.ReconnectSuppressed = false
		return mtpPollFailed
	}
	if state.ReconnectSuppressed {
		_ = ops.Dispose()
		return mtpPollUnchanged
	}
	if completeMTPConnection(ops, onConnected) {
		return mtpPollConnected
	}
	return mtpPollUnchanged
}

type mtpHotplugMonitor struct {
	state          *mtp.ConnectionState
	ops            mtpMonitorOps
	events         <-chan bool
	settle         time.Duration
	retryDelays    []time.Duration
	isConnected    func() bool
	onConnected    func(interface{})
	onDisconnected func()
}

// run settles arrival bursts before connecting, retries failed arrivals twice,
// and checks or cancels pending work when a device leaves.
func (m mtpHotplugMonitor) run(stop <-chan struct{}) {
	if m.state == nil {
		m.state = &mtp.ConnectionState{}
	}
	fmt.Println("[MTP Monitor] Hotplug initial connection attempt")
	m.state.Mu.Lock()
	if !m.state.ReconnectSuppressed {
		if err := m.ops.Initialize(); err == nil {
			completeMTPConnection(m.ops, m.onConnected)
		}
	}
	m.state.Mu.Unlock()
	var timer *time.Timer
	var timerC <-chan time.Time
	attempts := 0
	cancelTimer := func() {
		if timer != nil {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer = nil
			timerC = nil
		}
	}
	defer cancelTimer()
	schedule := func(delay time.Duration) { cancelTimer(); timer = time.NewTimer(delay); timerC = timer.C }
	for {
		select {
		case <-stop:
			return
		default:
		}
		select {
		case <-stop:
			return
		case arrived := <-m.events:
			select {
			case <-stop:
				return
			default:
			}
			m.state.Mu.Lock()
			if arrived {
				fmt.Println("[MTP Monitor] USB device arrived")
				if !m.isConnected() && !m.state.ReconnectSuppressed {
					attempts = 0
					schedule(m.settle)
				}
			} else {
				fmt.Println("[MTP Monitor] USB device left")
				m.state.ReconnectSuppressed = false
				if m.isConnected() {
					if _, err := m.ops.FetchStorages(); err != nil {
						disconnectMTP(m.ops, m.onDisconnected)
					}
				} else {
					cancelTimer()
					attempts = 0
				}
			}
			m.state.Mu.Unlock()
		case <-timerC:
			timer = nil
			timerC = nil
			m.state.Mu.Lock()
			if m.isConnected() || m.state.ReconnectSuppressed {
				m.state.Mu.Unlock()
				continue
			}
			attempts++
			fmt.Printf("[MTP Monitor] Hotplug connection attempt %d\n", attempts)
			if err := m.ops.Initialize(); err == nil {
				if completeMTPConnection(m.ops, m.onConnected) {
					attempts = 0
					m.state.Mu.Unlock()
					continue
				}
			}
			if attempts <= len(m.retryDelays) {
				schedule(m.retryDelays[attempts-1])
			}
			m.state.Mu.Unlock()
		}
	}
}

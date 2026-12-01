package server

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/pkg/mtp"
)

func TestMTPStructuredUploadMalformedPayload(t *testing.T) {
	for _, data := range []map[string]interface{}{
		nil, {}, {"storageId": "7", "transferList": []interface{}{}},
		{"storageId": 7.0}, {"storageId": 7.0, "transferList": "bad"},
		{"storageId": -1.0, "transferList": []interface{}{}},
		{"storageId": 1.5, "transferList": []interface{}{}},
		{"storageId": math.Inf(1), "transferList": []interface{}{}},
		{"storageId": json.Number("4294967296"), "transferList": []interface{}{}},
		{"storageId": true, "transferList": []interface{}{}},
		{"storageId": math.NaN(), "transferList": []interface{}{}},
		{"storageId": int64(-1), "transferList": []interface{}{}},
		{"storageId": uint64(1 << 32), "transferList": []interface{}{}},
		{"storageId": json.Number("bad"), "transferList": []interface{}{}},
		{"storageId": json.Number("7.0000000000000001"), "transferList": []interface{}{}},
		{"storageId": json.Number("-1"), "transferList": []interface{}{}},
		{"storageId": 7, "transferList": nil},
	} {
		t.Run("invalid", func(t *testing.T) {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("payload panicked: %v", p)
				}
			}()
			_, err := (&App{mtpManager: mtp.NewManager()}).MTPUploadFilesWithStructure(data)
			if err == nil || err.Error() != "転送内容が正しくありません。" {
				t.Errorf("error = %v", err)
			}
		})
	}
}

type fakeMTPAPI struct {
	fakeMTPOps
	uploads     []mtp.TransferOptions
	uploadErr   error
	walkRootErr error
	directories []string
	files       []mtp.FileInfo
	onUpload    func()
}

func (f *fakeMTPAPI) UploadFiles(o mtp.TransferOptions, pre func(interface{}), progress func(mtp.TransferProgress)) error {
	f.uploads = append(f.uploads, o)
	if f.onUpload != nil {
		f.onUpload()
	}
	pre("preparing")
	progress(mtp.TransferProgress{Name: "song"})
	return f.uploadErr
}
func (f *fakeMTPAPI) MakeDirectory(o mtp.MakeDirOptions) error {
	f.directories = append(f.directories, o.FullPath)
	return nil
}
func (f *fakeMTPAPI) Walk(opts mtp.WalkOptions) ([]mtp.FileInfo, error) {
	if opts.FullPath == "/Music/" && f.walkRootErr != nil {
		return nil, f.walkRootErr
	}
	return f.files, nil
}

func TestMTPStructuredUploadNumbersAndItems(t *testing.T) {
	for _, id := range []interface{}{float64(7), int(7), int64(7), uint32(7), json.Number("7"), json.Number("7.0"), json.Number("7e0")} {
		f := &fakeMTPAPI{}
		state := &mtp.ConnectionState{}
		events := []string{}
		result, err := uploadMTPFilesWithStructure(map[string]interface{}{"storageId": id, "transferList": []interface{}{
			map[string]interface{}{"source": "/local/song.mp3", "destination": "/Music/Album"},
			nil, "bad", map[string]interface{}{"source": 42, "destination": "/Music"},
			map[string]interface{}{"source": "", "destination": "/Music"},
			map[string]interface{}{"source": "/local/bad.mp3", "destination": ""},
		}}, f, state, func(name string, _ interface{}) { events = append(events, name) })
		if err != nil || result["successCount"] != 1 || result["errorCount"] != 5 {
			t.Fatalf("id %v: result=%v err=%v", id, result, err)
		}
		if len(result["errors"].([]string)) != 5 || !strings.Contains(result["errors"].([]string)[4], "bad.mp3") {
			t.Fatalf("errors = %v", result["errors"])
		}
		want := []mtp.TransferOptions{{StorageID: 7, Sources: []string{"/local/song.mp3"}, Destination: "/Music/Album"}}
		if !reflect.DeepEqual(f.uploads, want) || !reflect.DeepEqual(f.directories, []string{"/Music", "/Music/Album"}) {
			t.Fatalf("uploads=%v directories=%v", f.uploads, f.directories)
		}
		if !reflect.DeepEqual(events, []string{"mtp-upload-preprocess", "mtp-upload-progress"}) {
			t.Fatalf("events=%v", events)
		}
	}
}

func TestMTPStructuredUploadErrorsLimited(t *testing.T) {
	list := []interface{}{map[string]interface{}{"source": "/local/failure.mp3", "destination": "/Music"}}
	for i := 0; i < 25; i++ {
		list = append(list, nil)
	}
	f := &fakeMTPAPI{uploadErr: errors.New("転送失敗")}
	result, err := uploadMTPFilesWithStructure(map[string]interface{}{"storageId": 7, "transferList": list}, f, &mtp.ConnectionState{}, func(string, interface{}) {})
	if err != nil || result["successCount"] != 0 || result["errorCount"] != 26 || len(result["errors"].([]string)) != 20 {
		t.Fatalf("result=%v err=%v", result, err)
	}
	result, err = uploadMTPFilesWithStructure(map[string]interface{}{"storageId": 7, "transferList": list[:1]}, f, &mtp.ConnectionState{}, func(string, interface{}) {})
	if err != nil || !strings.Contains(result["errors"].([]string)[0], "failure.mp3: 転送失敗") {
		t.Fatalf("result=%v err=%v", result, err)
	}
}

func TestMTPEjectDisconnectedAndEvent(t *testing.T) {
	a := &App{mtpManager: mtp.NewManager(), ctx: context.Background()}
	var events []string
	a.playCountsEmitter = func(_ context.Context, name string, payload interface{}) {
		if payload != nil {
			t.Errorf("payload=%v", payload)
		}
		events = append(events, name)
	}
	if err := a.MTPEject(); err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatal(events)
	}
	a.mtpConnected = true
	if err := a.MTPEject(); err != nil {
		t.Fatal(err)
	}
	if err := a.MTPEject(); err != nil {
		t.Fatal(err)
	}
	if a.mtpMonitorConnected() || !reflect.DeepEqual(events, []string{"mtp-device-disconnected"}) {
		t.Fatalf("events=%v", events)
	}
}

func TestMTPEjectDuringTransfers(t *testing.T) {
	state := &mtp.ConnectionState{}
	ops := &fakeMTPOps{present: true}
	entered, release, done := make(chan struct{}, 2), make(chan struct{}), make(chan struct{}, 2)
	for i := 0; i < 2; i++ {
		go func() {
			_ = runMTPTransfer(state, func() error { entered <- struct{}{}; <-release; return errors.New("failed") })
			done <- struct{}{}
		}()
	}
	<-entered
	<-entered
	connected := true
	disconnected := 0
	eject := func() error {
		return ejectMTP(ops, state, func() bool { return connected }, func() { connected = false; disconnected++ })
	}
	if err := eject(); err == nil || err.Error() != "転送中は取り外せません。" {
		t.Fatalf("error=%v", err)
	}
	_, _, disposed := ops.counts()
	if disposed != 0 || disconnected != 0 {
		t.Fatal("ejected during transfer")
	}
	close(release)
	<-done
	<-done
	if err := eject(); err != nil {
		t.Fatal(err)
	}
	if !state.ReconnectSuppressed || disconnected != 1 {
		t.Fatal("eject did not suppress reconnection")
	}
	if err := runMTPTransfer(state, func() error { t.Error("transfer after eject"); return nil }); err == nil {
		t.Fatal("transfer after eject accepted")
	}
}

func TestMTPPollingEjectLifecycle(t *testing.T) {
	state := &mtp.ConnectionState{}
	ops := &fakeMTPOps{present: true}
	connected := true
	connections, disconnects := 0, 0
	isConnected := func() bool { return connected }
	onConnected := func(interface{}) { connected = true; connections++ }
	onDisconnected := func() { connected = false; disconnects++ }
	if err := ejectMTP(ops, state, isConnected, onDisconnected); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		pollMTP(ops, state, isConnected, onConnected, onDisconnected)
	}
	if connected || connections != 0 || disconnects != 1 {
		t.Fatalf("connected=%v connections=%d disconnects=%d", connected, connections, disconnects)
	}
	ops.present = false
	pollMTP(ops, state, isConnected, onConnected, onDisconnected)
	if state.ReconnectSuppressed {
		t.Fatal("failed attempt did not clear suppression")
	}
	ops.present = true
	pollMTP(ops, state, isConnected, onConnected, onDisconnected)
	if !connected || connections != 1 || disconnects != 1 {
		t.Fatal("replug did not reconnect")
	}
}

func TestMTPHotplugEjectLifecycle(t *testing.T) {
	a := &App{mtpManager: mtp.NewManager(), ctx: context.Background()}
	ops := &fakeMTPOps{present: true}
	state := &a.mtpManager.ConnectionState
	events, stop, done := make(chan bool, 16), make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	connections, disconnects := 0, 0
	a.playCountsEmitter = func(_ context.Context, name string, _ interface{}) {
		mu.Lock()
		defer mu.Unlock()
		if name == "mtp-device-connected" {
			connections++
		} else if name == "mtp-device-disconnected" {
			disconnects++
		}
	}
	monitor := mtpHotplugMonitor{ops: ops, state: state, events: events, settle: time.Millisecond, retryDelays: []time.Duration{time.Millisecond}, isConnected: a.mtpMonitorConnected, onConnected: a.mtpMonitorOnConnected, onDisconnected: a.mtpMonitorOnDisconnected}
	go func() { defer close(done); monitor.run(stop) }()
	defer func() { close(stop); <-done }()
	awaitMTP(t, a.mtpMonitorConnected)
	if err := ejectMTP(ops, state, a.mtpMonitorConnected, a.mtpMonitorOnDisconnected); err != nil {
		t.Fatal(err)
	}
	events <- true
	time.Sleep(30 * time.Millisecond)
	n, _, _ := ops.counts()
	if n != 1 || a.mtpMonitorConnected() {
		t.Fatalf("reconnected after eject: attempts=%d", n)
	}
	events <- false
	events <- true
	awaitMTP(t, a.mtpMonitorConnected)
	mu.Lock()
	defer mu.Unlock()
	if connections != 2 || disconnects != 1 {
		t.Fatalf("connections=%d disconnects=%d", connections, disconnects)
	}
}

func TestMTPUntransferredRootWalkFailureIsAnError(t *testing.T) {
	f := &fakeMTPAPI{walkRootErr: errors.New("usb timeout")}
	if _, err := getMTPUntransferredSongs(f, []interface{}{map[string]interface{}{"path": "/local/new.mp3"}}); err == nil {
		t.Fatal("a failed /Music walk must fail the scan, not read as an empty device")
	}
}

func TestMTPUntransferredMissingMusicFolderReadsAsEmpty(t *testing.T) {
	f := &fakeMTPAPI{walkRootErr: errors.New("mtp: path not found: /Music/")}
	local := map[string]interface{}{"path": "/local/new.mp3"}
	result, err := getMTPUntransferredSongs(f, []interface{}{local})
	if err != nil || len(result["untransferredSongs"].([]interface{})) != 1 {
		t.Fatalf("result=%v err=%v", result, err)
	}
}

func TestMTPGetUntransferredSongsRequiresConnection(t *testing.T) {
	a := &App{}
	if _, err := a.MTPGetUntransferredSongs([]interface{}{map[string]interface{}{"path": "/local/new.mp3"}}); err == nil {
		t.Fatal("disconnected scan must fail, not return an empty success that reads as all-transferred")
	}
}

func TestMTPUntransferredSkipsRemoteSongs(t *testing.T) {
	local := map[string]interface{}{"path": "/local/new.mp3"}
	songs := []interface{}{nil, "bad", map[string]interface{}{"syncAvailability": "remote"}, map[string]interface{}{"path": nil}, map[string]interface{}{"path": 42}, map[string]interface{}{"path": ""}, map[string]interface{}{"path": "/local/ＳＯＮＧ.MP3"}, local}
	f := &fakeMTPAPI{files: []mtp.FileInfo{{Name: "song.mp3", Path: "/Music/song.mp3"}}}
	result, err := getMTPUntransferredSongs(f, songs)
	if err != nil || !reflect.DeepEqual(result["untransferredSongs"], []interface{}{local}) {
		t.Fatalf("result=%v err=%v", result, err)
	}
	if len(result["deviceFilesList"].([]map[string]interface{})) != 1 {
		t.Fatal(result)
	}
}

func TestMTPEjectRefusesWhileMonitorWaitsForTransfer(t *testing.T) {
	a := &App{mtpManager: mtp.NewManager(), mtpConnected: true}
	state := &a.mtpManager.ConnectionState
	state.ActiveTransfers.Add(1)
	state.Mu.Lock()
	done := make(chan error, 1)
	go func() { done <- a.MTPEject() }()
	var err error
	select {
	case err = <-done:
		state.Mu.Unlock()
	case <-time.After(250 * time.Millisecond):
		state.Mu.Unlock()
		<-done
		t.Fatal("ejection waited for monitor I/O during transfer")
	}
	state.ActiveTransfers.Add(-1)
	if err == nil || err.Error() != "転送中は取り外せません。" {
		t.Fatalf("error=%v", err)
	}
}

func TestMTPTransferEntryPointsRespectEjection(t *testing.T) {
	a := &App{mtpManager: mtp.NewManager(), mtpConnected: true}
	if err := a.MTPEject(); err != nil {
		t.Fatal(err)
	}
	for _, transfer := range []func(mtp.TransferOptions) error{a.MTPUploadFiles, a.MTPDownloadFiles} {
		if err := transfer(mtp.TransferOptions{}); err == nil || err.Error() != "デバイスは取り外されています。" {
			t.Fatalf("error=%v", err)
		}
	}
	if a.mtpManager.ConnectionState.ActiveTransfers.Load() != 0 {
		t.Fatal("transfer counter leaked")
	}
}

func TestMTPStructuredUploadEmptyAndInvalidItems(t *testing.T) {
	for _, list := range [][]interface{}{{}, {nil, map[string]interface{}{}, map[string]interface{}{"source": "a.mp3", "destination": 7}}} {
		f := &fakeMTPAPI{}
		result, err := uploadMTPFilesWithStructure(map[string]interface{}{"storageId": 7, "transferList": list}, f, &mtp.ConnectionState{}, func(string, interface{}) {})
		if err != nil || result["successCount"] != 0 || result["errorCount"] != len(list) || len(f.uploads) != 0 {
			t.Fatalf("result=%v err=%v uploads=%v", result, err, f.uploads)
		}
		if len(list) == 0 && !reflect.DeepEqual(result["errors"], []string{}) {
			t.Fatalf("errors=%v", result["errors"])
		}
	}
}

func TestMTPStructuredUploadGuardsEveryGroup(t *testing.T) {
	state := &mtp.ConnectionState{}
	connected := true
	f := &fakeMTPAPI{}
	f.onUpload = func() {
		err := ejectMTP(f, state, func() bool { return connected }, func() { connected = false })
		if err == nil || err.Error() != "転送中は取り外せません。" {
			t.Errorf("error=%v", err)
		}
	}
	result, err := uploadMTPFilesWithStructure(map[string]interface{}{"storageId": 7, "transferList": []interface{}{
		map[string]interface{}{"source": "/local/a.mp3", "destination": "/Music/A"},
		map[string]interface{}{"source": "/local/b.mp3", "destination": "/Music/B"},
	}}, f, state, func(string, interface{}) {})
	if err != nil || result["successCount"] != 2 || len(f.uploads) != 2 || !connected {
		t.Fatalf("result=%v err=%v", result, err)
	}
	if state.ActiveTransfers.Load() != 0 {
		t.Fatal("transfer counter leaked")
	}
}

func TestMTPEjectConcurrentCallsEmitOnce(t *testing.T) {
	a := &App{mtpManager: mtp.NewManager(), mtpConnected: true, ctx: context.Background()}
	var mu sync.Mutex
	events := 0
	a.playCountsEmitter = func(_ context.Context, name string, payload interface{}) {
		mu.Lock()
		defer mu.Unlock()
		if name != "mtp-device-disconnected" || payload != nil {
			t.Errorf("event=%s payload=%v", name, payload)
		}
		events++
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := a.MTPEject(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if events != 1 || a.mtpMonitorConnected() {
		t.Fatalf("events=%d", events)
	}
}

// mtpLocatorRepository is a read-only repository stub whose file locators
// resolve the given track ids to local paths.
type mtpLocatorRepository struct{ locators map[string]string }

func (r mtpLocatorRepository) Snapshot(context.Context) (repository.Snapshot, error) {
	return mtpLocatorSnapshot{locators: r.locators}, nil
}

func (r mtpLocatorRepository) Commit(context.Context, repository.CommitRequest) (repository.CommitResult, error) {
	return repository.CommitResult{}, errors.New("read only")
}

func (r mtpLocatorRepository) Subscribe(func(repository.CommitResult)) func() { return func() {} }
func (r mtpLocatorRepository) Close() error                                   { return nil }

type mtpLocatorSnapshot struct{ locators map[string]string }

func (s mtpLocatorSnapshot) Revision() string                    { return "1" }
func (s mtpLocatorSnapshot) CollectionRevision(...string) string { return "1" }
func (s mtpLocatorSnapshot) Get(collection, id string) ([]byte, bool) {
	if collection != storage.FileLocators {
		return nil, false
	}
	path, ok := s.locators[id]
	if !ok {
		return nil, false
	}
	raw, err := json.Marshal(map[string]string{"path": path})
	return raw, err == nil
}
func (s mtpLocatorSnapshot) List(string, repository.ListOptions) ([]repository.Entity, string) {
	return nil, ""
}
func (s mtpLocatorSnapshot) Receipt(string) (repository.Receipt, bool) {
	return repository.Receipt{}, false
}
func (s mtpLocatorSnapshot) PendingOutbox() []repository.OutboxMessage { return nil }
func (s mtpLocatorSnapshot) Job(string) (repository.JobRecord, bool) {
	return repository.JobRecord{}, false
}
func (s mtpLocatorSnapshot) ScanStream(string, string, int) ([]repository.StreamEntry, string) {
	return nil, ""
}
func (s mtpLocatorSnapshot) ChangeLog(string, int) ([]repository.ChangeLogEntry, string) {
	return nil, ""
}
func (s mtpLocatorSnapshot) Err() error   { return nil }
func (s mtpLocatorSnapshot) Close() error { return nil }

// The contract library carries no file paths, so the Mac UI sends track ids
// with empty paths. The scan must resolve those ids against the catalogue's
// file locators, or every contract song is silently dropped and the scan
// reports an empty success that the UI renders as "all transferred".
func TestMTPResolveUntransferredPathsFromCatalogue(t *testing.T) {
	repo := mtpLocatorRepository{locators: map[string]string{"track-1": "/music/one.flac"}}
	a := &App{apiRuntime: &APIRuntime{repo: repo}}
	resolved := map[string]interface{}{"id": "track-1"}
	resolvedDup := map[string]interface{}{"id": "track-1", "path": ""}
	unresolvable := map[string]interface{}{"id": "gone", "path": ""}
	alreadyPathed := map[string]interface{}{"id": "track-1", "path": "/already/here.flac"}
	noID := map[string]interface{}{"path": "/no/id.flac"}
	songs := []interface{}{resolved, resolvedDup, unresolvable, alreadyPathed, noID, "bad", nil}

	a.resolveMTPUntransferredPaths(songs)

	if resolved["path"] != "/music/one.flac" || resolvedDup["path"] != "/music/one.flac" {
		t.Fatalf("paths not resolved: %v / %v", resolved["path"], resolvedDup["path"])
	}
	if unresolvable["path"] != "" {
		t.Fatalf("unresolvable song gained a path: %v", unresolvable["path"])
	}
	if alreadyPathed["path"] != "/already/here.flac" || noID["path"] != "/no/id.flac" {
		t.Fatalf("existing paths must be untouched: %v / %v", alreadyPathed["path"], noID["path"])
	}

	// After resolution the scan itself sees the song and reports it missing
	// from a device that does not hold it.
	f := &fakeMTPAPI{files: []mtp.FileInfo{{Name: "other.mp3", Path: "/Music/other.mp3"}}}
	result, err := getMTPUntransferredSongs(f, []interface{}{resolved})
	if err != nil {
		t.Fatal(err)
	}
	if got := result["untransferredSongs"].([]interface{}); len(got) != 1 || got[0].(map[string]interface{})["path"] != "/music/one.flac" {
		t.Fatalf("scan did not report the resolved song: %v", result["untransferredSongs"])
	}

	// Without an API runtime there is nothing to resolve against; the call
	// must leave the songs alone rather than fail.
	bare := []interface{}{map[string]interface{}{"id": "track-1"}}
	(&App{}).resolveMTPUntransferredPaths(bare)
	if _, ok := bare[0].(map[string]interface{})["path"]; ok {
		t.Fatal("path appeared without a runtime")
	}
}

package server

import (
	"sync"
	"testing"

	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/pkg/playqueue"
)

func TestQueueSettingsSaveAndRestore(t *testing.T) {
	newTempUserDataStore(t)
	if err := store.Instance.Save("settings", map[string]interface{}{"other": "retained"}); err != nil {
		t.Fatal(err)
	}
	app, _ := newQueueTestApp(t)
	app.QueueSetShuffle(true)
	app.QueueSetLoopMode("one")
	settings, err := store.Instance.LoadMap("settings")
	if err != nil {
		t.Fatal(err)
	}
	if settings["isShuffled"] != true || settings["playbackMode"] != "loop-one" || settings["other"] != "retained" {
		t.Fatalf("settings = %#v", settings)
	}
	restored, _ := newQueueTestApp(t)
	state := restored.ensureQueue().Snapshot()
	if !state.Shuffled || state.LoopMode != playqueue.LoopOne || state.Active {
		t.Fatalf("restored state = %+v", state)
	}
	app.QueueSetLoopMode("all")
	settings, _ = store.Instance.LoadMap("settings")
	if settings["playbackMode"] != "loop-all" {
		t.Fatalf("all mode settings = %#v", settings)
	}
	app.QueueSetLoopMode("unknown")
	settings, _ = store.Instance.LoadMap("settings")
	if settings["playbackMode"] != "normal" || app.ensureQueue().LoopMode() != playqueue.LoopAll {
		t.Fatalf("invalid mode settings = %#v, queue = %s", settings, app.ensureQueue().LoopMode())
	}
}

func TestQueueRestoreDefaultsForMissingAndInvalidSettings(t *testing.T) {
	newTempUserDataStore(t)
	missing := (&App{}).ensureQueue().Snapshot()
	if missing.Shuffled || missing.LoopMode != playqueue.LoopOff {
		t.Fatalf("missing settings restored %+v", missing)
	}
	for _, settings := range []map[string]interface{}{
		{},
		{"isShuffled": "true", "playbackMode": "invalid"},
	} {
		if err := store.Instance.Save("settings", settings); err != nil {
			t.Fatal(err)
		}
		app := &App{}
		state := app.ensureQueue().Snapshot()
		if state.Shuffled || state.LoopMode != playqueue.LoopOff {
			t.Fatalf("settings %#v restored %+v", settings, state)
		}
	}
}

// Cases mirror src/renderer/js/features/collection-shuffle.test.ts.
func TestResolveEffectiveShuffle(t *testing.T) {
	for _, tc := range []struct {
		baseline   bool
		preference string
		newQueue   bool
		want       bool
	}{
		{false, "", true, false},
		{false, "on", true, true},
		{true, "off", true, false},
		{true, "off", false, true},
	} {
		if got := resolveEffectiveShuffle(tc.baseline, tc.preference, tc.newQueue); got != tc.want {
			t.Fatalf("resolveEffectiveShuffle(%v, %q, %v) = %v, want %v", tc.baseline, tc.preference, tc.newQueue, got, tc.want)
		}
	}
}

func TestQueueStartCollectionUsesPreferenceWithoutSavingBaseline(t *testing.T) {
	newTempUserDataStore(t)
	app, _ := newQueueTestApp(t)
	app.queueItemStarter = func(playqueue.Item) error { return nil }
	if err := store.Instance.Save("settings", map[string]interface{}{"isShuffled": false}); err != nil {
		t.Fatal(err)
	}
	for _, preference := range []struct{ kind, key, value string }{
		{"album", "on-key", "on"},
		{"album", "off-key", "off"},
		{"playlist", "list", "on"},
	} {
		if err := app.SetCollectionShufflePreference(preference.kind, preference.key, preference.value); err != nil {
			t.Fatal(err)
		}
	}
	items := []map[string]interface{}{{"id": "a", "path": "/music/a.mp3"}}
	for _, tc := range []struct {
		kind, key string
		want      bool
	}{
		{"album", "on-key", true},
		{"album", "off-key", false},
		{"album", "absent", false},
		{"playlist", "list", true},
		{"", "on-key", false},
		{"album", "", false},
	} {
		if err := app.QueueStartCollection(items, 0, tc.kind, tc.key); err != nil {
			t.Fatal(err)
		}
		if got := app.ensureQueue().Snapshot().Shuffled; got != tc.want {
			t.Fatalf("%s:%s shuffled = %v, want %v", tc.kind, tc.key, got, tc.want)
		}
		settings, err := store.Instance.LoadMap("settings")
		if err != nil || settings["isShuffled"] != false {
			t.Fatalf("baseline changed: %#v, %v", settings, err)
		}
	}
	if err := app.SaveSettings(map[string]interface{}{"isShuffled": true}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		kind, key string
		want      bool
	}{
		{"album", "absent", true},
		{"album", "off-key", false},
	} {
		if err := app.QueueStartCollection(items, 0, tc.kind, tc.key); err != nil {
			t.Fatal(err)
		}
		if got := app.ensureQueue().Snapshot().Shuffled; got != tc.want {
			t.Fatalf("true baseline %s:%s shuffled = %v, want %v", tc.kind, tc.key, got, tc.want)
		}
		settings, err := store.Instance.LoadMap("settings")
		if err != nil || settings["isShuffled"] != true {
			t.Fatalf("true baseline changed: %#v, %v", settings, err)
		}
	}
}

func TestEnsureQueueConcurrentRestore(t *testing.T) {
	newTempUserDataStore(t)
	if err := store.Instance.Save("settings", map[string]interface{}{"isShuffled": true, "playbackMode": "loop-all"}); err != nil {
		t.Fatal(err)
	}
	app := &App{}
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			state := app.ensureQueue().Snapshot()
			if !state.Shuffled || state.LoopMode != playqueue.LoopAll {
				t.Errorf("concurrent state = %+v", state)
			}
		}()
	}
	wg.Wait()
}

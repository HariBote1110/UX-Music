package phase3adapters

import (
	"context"
	"encoding/json"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func TestImportLegacyDevicePreferences(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	f := application.New(c.Ports())
	d, err := apicore.NewDispatcher(apicore.Options{Capabilities: f, ValidateResponses: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.RegisterAll(d); err != nil {
		t.Fatal(err)
	}
	q := api.ImportLegacyDevicePreferencesRequest{Body: api.LegacyDevicePreferenceImport{MigrationId: "migration_test", TargetDeviceId: c.host, DefaultRepeat: "all", DefaultShuffle: true}}
	var commits atomic.Int32
	stop := c.options.Repository.Subscribe(func(repository.CommitResult) { commits.Add(1) })
	defer stop()
	snap, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := snap.ChangeLog("", 10000)
	snap.Close()
	invoke := func(id string, in api.ImportLegacyDevicePreferencesRequest) (apicore.Result, *apicore.APIError) {
		return d.Invoke(ctx, apicore.Request{OperationID: "importLegacyDevicePreferences", RequestID: id, Principal: apicore.LocalPrincipal(), Transport: registry.Bridge, Input: encoded(in)})
	}
	first, e := invoke("preferences-test", q)
	if e != nil {
		t.Fatal(e)
	}
	same, e := invoke("preferences-test", q)
	if e != nil || !reflect.DeepEqual(first.Body, same.Body) {
		t.Fatal(same, e)
	}
	changed := q
	changed.Body.DefaultRepeat = "off"
	if _, e = invoke("preferences-test", changed); e == nil || e.Code != "precondition_failed" {
		t.Fatal(e)
	}
	if _, e = invoke("", q); e == nil || e.Code != "invalid_request" {
		t.Fatal(e)
	}
	if commits.Load() != 1 {
		t.Fatalf("commits: %d", commits.Load())
	}
	snap, err = c.options.Repository.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	after, _ := snap.ChangeLog("", 10000)
	want := []repository.ChangeLogEntry{}
	for _, entity := range []repository.EntityChange{{Collection: storage.DevicePlaybackDefaults, ID: q.Body.TargetDeviceId, Value: encoded(q.Body)}} {
		want = append(want, repository.ChangeLogEntry{Collection: entity.Collection, ID: entity.ID, Value: entity.Value})
	}
	delta := after[len(before):]
	for i := range delta {
		delta[i].Sequence = ""
	}
	if !reflect.DeepEqual(delta, want) {
		t.Fatalf("changes: %+v", delta)
	}
	key := "phase3:devicePreferences:" + digest([]any{apicore.Local, "", "", "preferences-test"})
	if _, ok := snap.Receipt(key); !ok {
		t.Fatal("request receipt absent")
	}
	if _, ok := snap.Receipt("migration:devicePreferences:" + q.Body.TargetDeviceId); !ok {
		t.Fatal("migration receipt absent")
	}
	spec, err := openapi3.NewLoader().LoadFromData(registry.Spec)
	if err != nil {
		t.Fatal(err)
	}
	op, _ := registry.Lookup("importLegacyDevicePreferences")
	var value any
	if err = json.Unmarshal(encoded(first.Body), &value); err != nil {
		t.Fatal(err)
	}
	if err = spec.Components.Schemas[op.ResponseSchema].Value.VisitJSON(value); err != nil {
		t.Fatal(err)
	}
}

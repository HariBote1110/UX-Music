package platformservice

import (
	"context"
	"encoding/json"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/nativebridge"
)

// TestNativeDialogsWithoutFiltersStaysFilterless covers F350: a selection
// request with no filters must reach the broker without a Filters list, so
// it cannot be read as an allow-list that allows nothing; an explicitly
// empty filter list stays an empty list.
func TestNativeDialogsWithoutFiltersStaysFilterless(t *testing.T) {
	type invocation struct {
		id   uint64
		opts []byte
	}
	sent := make(chan invocation, 1)
	broker := nativebridge.NewDialogBroker(func(id uint64, kind string, opts []byte) { sent <- invocation{id, opts} }, func() bool { return true })
	adapter := NativeDialogs{Broker: broker}
	filtersOf := func(req api.FileSelectionRequest) (any, bool) {
		done := make(chan error, 1)
		go func() {
			_, e := adapter.Select(context.Background(), req)
			done <- e
		}()
		got := <-sent
		var opts struct {
			Filters []struct{ DisplayName, Pattern string }
		}
		var raw map[string]json.RawMessage
		if e := json.Unmarshal(got.opts, &raw); e != nil {
			t.Fatal(e)
		}
		if e := json.Unmarshal(got.opts, &opts); e != nil {
			t.Fatal(e)
		}
		broker.Resolve(got.id, []byte(`{"cancelled":true}`))
		if e := <-done; e != nil {
			t.Fatal(e)
		}
		v, present := raw["Filters"]
		if !present || string(v) == "null" {
			return nil, false
		}
		return opts.Filters, true
	}
	if v, present := filtersOf(api.FileSelectionRequest{Kind: "file", Purpose: "import"}); present {
		t.Fatalf("filterless request carried filters %v", v)
	}
	empty := []string{}
	if _, present := filtersOf(api.FileSelectionRequest{Kind: "file", Purpose: "import", Filters: &empty}); !present {
		t.Fatal("explicitly empty filter list was dropped")
	}
	filters := []string{"*.flac"}
	v, present := filtersOf(api.FileSelectionRequest{Kind: "file", Purpose: "import", Filters: &filters})
	if !present {
		t.Fatal("filter list missing")
	}
	list, ok := v.([]struct{ DisplayName, Pattern string })
	if !ok || len(list) != 1 || list[0].Pattern != "*.flac" {
		t.Fatalf("filters=%v", v)
	}
}

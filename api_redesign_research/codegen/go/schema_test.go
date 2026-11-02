package spike

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

func TestSchemaTransportMetadata(t *testing.T) {
	doc, e := openapi3.NewLoader().LoadFromFile("../openapi.yaml")
	if e != nil {
		t.Fatal(e)
	}
	want := map[string]bool{"listTracks": true, "updateTrackMetadata": true, "subscribeEvents": true, "readMedia": true, "invoke": true}
	for _, path := range doc.Paths.Map() {
		for _, op := range path.Operations() {
			if !want[op.OperationID] {
				t.Fatalf("unexpected operation %s", op.OperationID)
			}
			delete(want, op.OperationID)
			raw, e := json.Marshal(op.Extensions["x-transports"])
			if e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(semantic(t, raw), []any{"lan", "bridge", "wails"}) {
				t.Fatal("transports mismatch")
			}
		}
	}
	if len(want) != 0 {
		t.Fatal("missing operations", want)
	}
	sse := doc.Paths.Value("/v1/events").Get.Responses.Status(200).Value.Content["text/event-stream"]
	if sse.Extensions["x-event-schema"] != "EventEnvelope" {
		t.Fatal("missing SSE extension")
	}
	media := doc.Paths.Value("/v1/assets/{assetId}/renditions/{renditionId}").Get.Responses.Status(206).Value.Content["audio/*"]
	if media.Schema.Value.Format != "binary" {
		t.Fatal("media must remain binary")
	}
}

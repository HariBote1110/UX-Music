package syncrunner

import (
	"encoding/json"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
)

// A peer failure without details must convert into an ApiError that the contract accepts,
// so the job that carries it can be finished as failed with the peer's original code.
func TestPeerFailureWithoutDetailsIsValidApiError(t *testing.T) {
	var f api.FailureResponse
	body := `{"apiMajor":1,"requestId":"sync_read_test","error":{"code":"invalid_request","message":"invalid request","retryable":false}}`
	if err := json.Unmarshal([]byte(body), &f); err != nil {
		t.Fatal(err)
	}
	e := peerFailure(f)
	if e.Code != "invalid_request" {
		t.Fatalf("want invalid_request, got %s", e.Code)
	}
	dto := e.ErrorDTO()
	raw, err := json.Marshal(dto)
	if err != nil {
		t.Fatal(err)
	}
	var value any
	if err = json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	spec, err := openapi3.NewLoader().LoadFromData(registry.Spec)
	if err != nil {
		t.Fatal(err)
	}
	if err = spec.Components.Schemas["ApiError"].Value.VisitJSON(value); err != nil {
		t.Fatalf("ApiError rejected %s: %v", raw, err)
	}
}

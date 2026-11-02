package spike

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"uxm-api-spike/gen"
)

type fixture struct {
	File        string
	Schema      string
	Expectation string
}

func fixtures(t *testing.T) []fixture {
	t.Helper()
	b, e := os.ReadFile("../fixtures/manifest.json")
	if e != nil {
		t.Fatal(e)
	}
	var f []fixture
	if e = json.Unmarshal(b, &f); e != nil {
		t.Fatal(e)
	}
	return f
}
func rawFixture(t *testing.T, f fixture) []byte {
	t.Helper()
	b, e := os.ReadFile(filepath.Join("../fixtures", f.File))
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func model(name string) any {
	switch name {
	case "Track":
		return &gen.Track{}
	case "TrackMetadataPatchNullable":
		return &gen.TrackMetadataPatchNullable{}
	case "TrackMetadataPatchActions":
		return &gen.TrackMetadataPatchActions{}
	case "ApiError":
		return &gen.ApiError{}
	case "CallRequest":
		return &gen.CallRequest{}
	case "CallResponse":
		return &gen.CallResponse{}
	case "EventEnvelope":
		return &gen.EventEnvelope{}
	case "Job":
		return &gen.Job{}
	case "MediaResolution":
		return &gen.MediaResolution{}
	case "TrackPage":
		return &gen.TrackPage{}
	}
	panic(name)
}
func semantic(t *testing.T, b []byte) any {
	t.Helper()
	var v any
	if e := json.Unmarshal(b, &v); e != nil {
		t.Fatal(e)
	}
	return v
}
func TestFixtures(t *testing.T) {
	doc, e := openapi3.NewLoader().LoadFromFile("../openapi.yaml")
	if e != nil {
		t.Fatal(e)
	}
	if e = doc.Validate(context.Background()); e != nil {
		t.Fatal(e)
	}
	for _, f := range fixtures(t) {
		t.Run(f.File, func(t *testing.T) {
			b := rawFixture(t, f)
			v := semantic(t, b)
			validation := doc.Components.Schemas[f.Schema].Value.VisitJSON(v)
			m := model(f.Schema)
			decode := json.Unmarshal(b, m)
			if f.Expectation == "reject" {
				if decode == nil && validation == nil {
					t.Fatal("invalid fixture accepted by both decoder and schema validator")
				}
				t.Logf("decode=%v; schema=%v", decode, validation)
				return
			}
			if decode != nil {
				t.Fatal(decode)
			}
			if f.Expectation == "acceptUnknown" {
				if validation == nil {
					t.Fatal("unknown kind must fail schema validation")
				}
				return
			}
			if validation != nil {
				t.Fatal(validation)
			}
			out, e := json.Marshal(m)
			if e != nil {
				t.Fatal(e)
			}
			if f.File == "valid/Track.extra.json" {
				return
			} // A dedicated test asserts the known field loss.
			if !reflect.DeepEqual(v, semantic(t, out)) {
				t.Fatalf("roundtrip mismatch: %s", out)
			}
		})
	}
}
func TestUnsupportedUnknownTrackFieldRoundtrip(t *testing.T) {
	f := fixture{File: "valid/Track.extra.json"}
	b := rawFixture(t, f)
	var v gen.Track
	if e := json.Unmarshal(b, &v); e != nil {
		t.Fatal(e)
	}
	out, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	expected := semantic(t, b).(map[string]any)
	delete(expected, "futureField")
	if !reflect.DeepEqual(expected, semantic(t, out)) {
		t.Fatalf("unexpected output %s", out)
	}
}

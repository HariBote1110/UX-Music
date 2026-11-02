package spike

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"uxm-api-spike/gen"
	"uxm-api-spike/pointergen"
)

func TestNullableTriState(t *testing.T) {
	for _, f := range fixtures(t) {
		if f.Schema != "TrackMetadataPatchNullable" || f.Expectation != "accept" {
			continue
		}
		t.Run(f.File, func(t *testing.T) {
			b := rawFixture(t, f)
			expected := semantic(t, b).(map[string]any)
			var p gen.TrackMetadataPatchNullable
			if e := json.Unmarshal(b, &p); e != nil {
				t.Fatal(e)
			}
			for wire, field := range map[string]string{"title": "Title", "albumId": "AlbumId", "durationSeconds": "DurationSeconds"} {
				v := reflect.ValueOf(p).FieldByName(field)
				value, present := expected[wire]
				specified := v.MethodByName("IsSpecified").Call(nil)[0].Bool()
				null := v.MethodByName("IsNull").Call(nil)[0].Bool()
				if specified != present || null != (present && value == nil) {
					t.Fatalf("%s state mismatch", wire)
				}
				if present && value != nil {
					out := v.MethodByName("Get").Call(nil)
					if !out[1].IsNil() {
						t.Fatal(out[1])
					}
					encoded, e := json.Marshal(out[0].Interface())
					if e != nil {
						t.Fatal(e)
					}
					if !reflect.DeepEqual(semantic(t, encoded), value) {
						t.Fatal("value mismatch")
					}
				}
			}
		})
	}
}
func TestUnsupportedDefaultPointersLoseNull(t *testing.T) {
	for _, f := range fixtures(t) {
		if f.Schema != "TrackMetadataPatchNullable" || f.Expectation != "accept" {
			continue
		}
		t.Run(f.File, func(t *testing.T) {
			b := rawFixture(t, f)
			expected := semantic(t, b).(map[string]any)
			var p pointergen.TrackMetadataPatchNullable
			if e := json.Unmarshal(b, &p); e != nil {
				t.Fatal(e)
			}
			for k, v := range expected {
				if v == nil {
					delete(expected, k)
				}
			}
			out, e := json.Marshal(p)
			if e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(expected, semantic(t, out)) {
				t.Fatalf("pointer behaviour changed: %s", out)
			}
		})
	}
}
func TestActionTriState(t *testing.T) {
	for _, f := range fixtures(t) {
		if f.Schema != "TrackMetadataPatchActions" || f.Expectation != "accept" {
			continue
		}
		t.Run(f.File, func(t *testing.T) {
			b := rawFixture(t, f)
			expected := semantic(t, b).(map[string]any)
			var p gen.TrackMetadataPatchActions
			if e := json.Unmarshal(b, &p); e != nil {
				t.Fatal(e)
			}
			for wire, field := range map[string]string{"title": "Title", "albumId": "AlbumId", "durationSeconds": "DurationSeconds"} {
				v := reflect.ValueOf(p).FieldByName(field)
				want, present := expected[wire]
				if v.IsNil() == present {
					t.Fatal("presence mismatch")
				}
				if !present {
					continue
				}
				a := v.Interface().(*gen.StringPatchAction)
				kind, e := a.Discriminator()
				if e != nil || kind != want.(map[string]any)["kind"] {
					t.Fatal("kind mismatch")
				}
				if _, e = a.ValueByDiscriminator(); e != nil {
					t.Fatal(e)
				}
			}
		})
	}
}

// Exercise generated dispatch, As*, and From* on every nested known union.
func TestDiscriminatorHelpers(t *testing.T) {
	for _, f := range fixtures(t) {
		if f.Expectation != "accept" || strings.Contains(f.File, ".extra.") {
			continue
		}
		t.Run(f.File, func(t *testing.T) {
			m := model(f.Schema)
			if e := json.Unmarshal(rawFixture(t, f), m); e != nil {
				t.Fatal(e)
			}
			checkUnions(t, reflect.ValueOf(m))
		})
	}
}
func checkUnions(t *testing.T, v reflect.Value) {
	t.Helper()
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return
		}
		v = v.Elem()
	}
	if v.Kind() == reflect.Struct {
		dispatch := v.MethodByName("ValueByDiscriminator")
		if dispatch.IsValid() {
			results := dispatch.Call(nil)
			if !results[1].IsNil() {
				t.Fatal(results[1])
			}
			branch := reflect.ValueOf(results[0].Interface())
			name := branch.Type().Name()
			as := v.MethodByName("As" + name).Call(nil)
			if !as[1].IsNil() {
				t.Fatal(as[1])
			}
			fresh := reflect.New(v.Type())
			from := fresh.MethodByName("From" + name).Call([]reflect.Value{as[0]})
			if !from[0].IsNil() {
				t.Fatal(from[0])
			}
			original, _ := json.Marshal(v.Interface())
			out, _ := json.Marshal(fresh.Interface())
			if !reflect.DeepEqual(semantic(t, original), semantic(t, out)) {
				t.Fatalf("helper mismatch %s", name)
			}
			checkUnions(t, branch)
			return
		}
		for i := 0; i < v.NumField(); i++ {
			if v.Field(i).CanInterface() {
				checkUnions(t, v.Field(i))
			}
		}
	} else if v.Kind() == reflect.Slice {
		for i := 0; i < v.Len(); i++ {
			checkUnions(t, v.Index(i))
		}
	}
}
func TestUnknownKindDetectableAndPreserved(t *testing.T) {
	for _, f := range fixtures(t) {
		if f.Expectation != "acceptUnknown" {
			continue
		}
		b := rawFixture(t, f)
		var e gen.EventEnvelope
		if err := json.Unmarshal(b, &e); err != nil {
			t.Fatal(err)
		}
		expected := semantic(t, b).(map[string]any)["payload"].(map[string]any)["kind"]
		kind, err := e.Payload.Discriminator()
		if err != nil || kind != expected {
			t.Fatal("unknown discriminator lost")
		}
		if _, err = e.Payload.ValueByDiscriminator(); err == nil {
			t.Fatal("unknown dispatch must fail")
		}
		out, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(semantic(t, b), semantic(t, out)) {
			t.Fatal("unknown payload lost")
		}
	}
}
func TestUnsupportedDecodeValidation(t *testing.T) {
	for _, f := range fixtures(t) {
		if f.Expectation != "reject" {
			continue
		}
		t.Run(f.File, func(t *testing.T) {
			err := json.Unmarshal(rawFixture(t, f), model(f.Schema))
			wantError := strings.Contains(f.File, "nan-string")
			if (err != nil) != wantError {
				t.Fatalf("decode behaviour changed: %v", err)
			}
		})
	}
}

func TestUnsupportedAsHelpersDoNotValidateKind(t *testing.T) {
	var track gen.Track
	for _, f := range fixtures(t) {
		if f.File == "valid/Track.local.json" {
			if err := json.Unmarshal(rawFixture(t, f), &track); err != nil {
				t.Fatal(err)
			}
		}
	}
	wrong, err := track.Source.AsYouTubeTrackSource()
	if err != nil {
		t.Fatal("As helper unexpectedly validates the branch:", err)
	}
	if string(wrong.Kind) == "youtube" {
		t.Fatal("wrong branch was silently relabelled")
	}
	if _, err = track.Source.ValueByDiscriminator(); err != nil {
		t.Fatal(err)
	}
}

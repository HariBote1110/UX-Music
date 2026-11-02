package main

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"
)

func TestP1IntegrationContract(t *testing.T) {
	d := document(t)
	for name, fields := range map[string][]string{
		"EventEnvelope":      {"resourceId"},
		"EventSubscription":  {"lanes"},
		"JobDefinition":      {"jobId", "operationId", "ownerKind", "ownerDeviceId", "scopes", "input", "progressRevision", "progress", "itemPages"},
		"CredentialRecord":   {"secretRef", "needsPairing", "legacyPeerAddress"},
		"LegacyDeviceRecord": {"deviceId", "legacyAddress", "needsPairing"},
		"ReplicaProvenance":  {"unverifiedArtworkName", "originCountRaw", "quarantined", "originalValue"},
		"MigrationCommit":    {"appliedRevision", "backupRef", "summary"},
		"MigrationIdMapping": {"migrationId", "legacyKey", "newId", "kind"},
	} {
		t.Run(name, func(t *testing.T) {
			r := d.Components.Schemas[name]
			if r == nil {
				t.Fatalf("missing schema %s", name)
			}
			for _, field := range fields {
				if r.Value.Properties[field] == nil {
					t.Errorf("missing property %s.%s", name, field)
				}
			}
		})
	}
	if r := d.Components.Schemas["EventEnvelope"].Value.Properties["resourceId"]; r != nil && !r.Value.Type.Is("string") {
		t.Error("resourceId must be an opaque string")
	}
	if !slices.Contains(d.Components.Schemas["EventEnvelope"].Value.Required, "resourceId") {
		t.Error("resourceId must be required")
	}
	if r := d.Components.Schemas["EventSubscription"].Value.Properties["lanes"]; r != nil {
		if !r.Value.Type.Is("array") || r.Value.Items == nil || r.Value.Items.Ref != "#/components/schemas/EventLane" {
			t.Error("lanes must be an array of EventLane")
		}
	}
	for _, pair := range [][2]string{{"EventSubscription", "lanes"}, {"SelectionStatistic", "lastSkippedAt"}, {"TrackMetadata", "releaseDate"}} {
		for _, field := range d.Components.Schemas[pair[0]].Value.Required {
			if field == pair[1] {
				t.Errorf("%s.%s must be optional", pair[0], pair[1])
			}
		}
	}
	if d.Components.Schemas["TrackMetadata"].Value.Properties["releaseDate"].Value.Nullable {
		t.Error("releaseDate must not be nullable")
	}
	for _, name := range []string{"legacyAddress", "needsPairing"} {
		if d.Components.Schemas["Device"].Value.Properties[name] != nil {
			t.Errorf("private migration field on Device: %s", name)
		}
	}
}

func TestP1StorageValues(t *testing.T) {
	d := document(t)
	for _, pair := range [][2]string{{"JobDefinition", "input"}, {"ReplicaProvenance", "originalValue"}} {
		t.Run(pair[0]+"."+pair[1], func(t *testing.T) {
			r := d.Components.Schemas[pair[0]]
			if r == nil || r.Value.Properties[pair[1]] == nil {
				t.Fatal("missing JSON value property")
			}
			for _, value := range []any{nil, false, 1.25, "raw", []any{nil, true}, map[string]any{"raw": nil}} {
				if err := r.Value.Properties[pair[1]].Value.VisitJSON(value); err != nil {
					t.Errorf("JSON value %v rejected: %v", value, err)
				}
			}
		})
	}
	for name, value := range map[string]map[string]any{
		"JobDefinition":      {"jobId": "job_fixture", "operationId": "scanLibrary", "ownerKind": "local", "scopes": []any{}, "progressRevision": "0", "itemPages": float64(0)},
		"LegacyDeviceRecord": {"deviceId": "dev_fixture", "needsPairing": false},
		"MigrationIdMapping": {"migrationId": "migration_fixture", "legacyKey": "old", "newId": "new", "kind": "track"},
		"SelectionStatistic": {"score": 0.125, "algorithmVersion": "legacy"},
	} {
		t.Run(name, func(t *testing.T) {
			r := d.Components.Schemas[name]
			if r == nil {
				t.Fatal("missing schema", name)
			}
			if err := r.Value.VisitJSON(value); err != nil {
				t.Fatal(err)
			}
			for _, field := range r.Value.Required {
				original := value[field]
				delete(value, field)
				if err := r.Value.VisitJSON(value); err == nil {
					t.Errorf("missing required field %s accepted", field)
				}
				value[field] = original
			}
			if name == "JobDefinition" {
				value["itemPages"] = float64(-1)
				if err := r.Value.VisitJSON(value); err == nil {
					t.Error("negative itemPages accepted")
				}
			}
		})
	}
	summary := d.Components.Schemas["MigrationCommit"].Value.Properties["summary"]
	if summary == nil {
		t.Fatal("missing migration summary")
	}
	value := map[string]any{"entityCounts": map[string]any{"tracks": float64(3)}, "historyAppends": float64(1), "issues": float64(0)}
	if err := summary.Value.VisitJSON(value); err != nil {
		t.Fatal(err)
	}
	value["entityCounts"] = map[string]any{"tracks": float64(-1)}
	if err := summary.Value.VisitJSON(value); err == nil {
		t.Error("negative entity count accepted")
	}
}

func TestP1InternalExposure(t *testing.T) {
	d := document(t)
	for _, name := range []string{"JobDefinition", "LegacyDeviceRecord", "MigrationIdMapping"} {
		r := d.Components.Schemas[name]
		if r == nil || r.Value.Extensions["x-internal"] != true {
			t.Errorf("%s must exist and be x-internal", name)
		}
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(b, &obj); err != nil {
		t.Fatal(err)
	}
	for id, op := range operations(d) {
		t.Run(id, func(t *testing.T) {
			seen := map[string]bool{}
			var visit func(any)
			visit = func(v any) {
				switch v := v.(type) {
				case map[string]any:
					if v["x-internal"] == true {
						t.Error("operation reaches an internal schema")
					}
					if ref, ok := v["$ref"].(string); ok && strings.HasPrefix(ref, "#/") && !seen[ref] {
						seen[ref] = true
						visit(jsonPointer(t, obj, ref))
					}
					for _, child := range v {
						visit(child)
					}
				case []any:
					for _, child := range v {
						visit(child)
					}
				}
			}
			b, err := json.Marshal(op)
			if err != nil {
				t.Fatal(err)
			}
			var value any
			if err := json.Unmarshal(b, &value); err != nil {
				t.Fatal(err)
			}
			visit(value)
			for _, key := range []string{"x-request-schema", "x-response-schema"} {
				visit(jsonPointer(t, obj, "#/components/schemas/"+ext[string](t, op, key)))
			}
		})
	}
}

func TestAllNumbersUseFloat64(t *testing.T) {
	d := document(t)
	b, err := json.Marshal(d.Components.Schemas)
	if err != nil {
		t.Fatal(err)
	}
	var schemas any
	if err := json.Unmarshal(b, &schemas); err != nil {
		t.Fatal(err)
	}
	var visit func(any, string)
	visit = func(v any, path string) {
		switch v := v.(type) {
		case map[string]any:
			if v["type"] == "number" && v["format"] != "double" {
				t.Errorf("%s must use format double", path)
			}
			for key, child := range v {
				visit(child, path+"/"+key)
			}
		case []any:
			for _, child := range v {
				visit(child, path)
			}
		}
	}
	visit(schemas, "schemas")
	f, err := parser.ParseFile(token.NewFileSet(), "types.gen.go", read(t, "api/generated/go/types.gen.go"), 0)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	ast.Inspect(f, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			if id.Name == "float32" {
				t.Error("generated Go must use float64 for every number, including array items")
			}
			if id.Name == "float64" {
				count++
			}
		}
		return true
	})
	if count == 0 {
		t.Error("generated Go has no float64 numbers")
	}
}

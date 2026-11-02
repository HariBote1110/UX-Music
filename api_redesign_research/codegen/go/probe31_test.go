package spike

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"reflect"
	"testing"

	"uxm-api-spike/gen"
	"uxm-api-spike/probe31"
)

func TestOpenAPI31ProbeGeneratesNullableSameTypes(t *testing.T) {
	a, b := reflect.TypeOf(gen.TrackMetadataPatchNullable{}), reflect.TypeOf(probe31.TrackMetadataPatchNullable{})
	for i := 0; i < a.NumField(); i++ {
		if a.Field(i).Type != b.Field(i).Type || a.Field(i).Tag != b.Field(i).Tag {
			t.Fatalf("field differs: %s", a.Field(i).Name)
		}
	}
	for _, f := range fixtures(t) {
		if f.Schema != "TrackMetadataPatchNullable" || f.Expectation != "accept" {
			continue
		}
		var p probe31.TrackMetadataPatchNullable
		raw := rawFixture(t, f)
		if e := json.Unmarshal(raw, &p); e != nil {
			t.Fatal(e)
		}
		out, e := json.Marshal(p)
		if e != nil {
			t.Fatal(e)
		}
		if !reflect.DeepEqual(semantic(t, raw), semantic(t, out)) {
			t.Fatalf("3.1 roundtrip %s", f.File)
		}
	}
}

func TestOpenAPI31ProbeModelDeclarationsMatch(t *testing.T) {
	declarations := func(path string) map[string]string {
		t.Helper()
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, decl := range file.Decls {
			g, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range g.Specs {
				v, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				var b bytes.Buffer
				if err := format.Node(&b, fset, v); err != nil {
					t.Fatal(err)
				}
				out[v.Name.Name] = b.String()
			}
		}
		return out
	}
	baseline := declarations("gen/api.gen.go")
	probe := declarations("probe31/models.gen.go")
	for name, decl := range probe {
		if baseline[name] != decl {
			t.Fatalf("3.1 model differs: %s\n%s\n%s", name, baseline[name], decl)
		}
	}
	t.Logf("all %d model and parameter declarations match", len(probe))
}

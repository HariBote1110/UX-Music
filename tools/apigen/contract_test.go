package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

const root = "../.."

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, e := os.ReadFile(filepath.Join(root, path))
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func document(t *testing.T) *openapi3.T {
	t.Helper()
	d, e := openapi3.NewLoader().LoadFromFile(filepath.Join(root, "api/openapi.yaml"))
	if e != nil {
		t.Fatal(e)
	}
	if e = d.Validate(context.Background()); e != nil {
		t.Fatal(e)
	}
	return d
}
func section(t *testing.T, path, start, end string) string {
	t.Helper()
	s := string(read(t, path))
	a := strings.Index(s, start)
	if a < 0 {
		t.Fatal(start)
	}
	s = s[a+len(start):]
	b := strings.Index(s, end)
	if b < 0 {
		t.Fatal(end)
	}
	return s[:b]
}
func ledger(t *testing.T, kind string) map[string]string {
	t.Helper()
	out := map[string]string{}
	r := regexp.MustCompile("(?m)^\\| " + kind + " \\| `([^`]+)` \\| ([^|]+) \\|")
	for _, m := range r.FindAllStringSubmatch(string(read(t, "api/OVERRIDES.md")), -1) {
		out[m[1]] = strings.TrimSpace(m[2])
	}
	return out
}
func catalogue(t *testing.T) map[string]string {
	t.Helper()
	s := section(t, "progress/api-redesign/contract-decisions.md", "## 4. 改訂後の操作カタログ", "### 4.1")
	out := map[string]string{}
	for _, m := range regexp.MustCompile("`([A-Za-z]+)`（(query|command|job|userInteraction|subscription|transfer)）").FindAllStringSubmatch(s, -1) {
		if _, ok := out[m[1]]; ok {
			t.Fatal("duplicate catalogue ID", m[1])
		}
		out[m[1]] = m[2]
	}
	for id := range ledger(t, "remove-operation") {
		if _, ok := out[id]; !ok {
			t.Fatal("removal absent from catalogue", id)
		}
		delete(out, id)
	}
	for id, c := range ledger(t, "change-operation") {
		if _, ok := out[id]; !ok {
			t.Fatal("change absent", id)
		}
		out[id] = c
	}
	for id, c := range ledger(t, "add-operation") {
		if _, ok := out[id]; ok {
			t.Fatal("addition already exists", id)
		}
		out[id] = c
	}
	return out
}
func operations(d *openapi3.T) map[string]*openapi3.Operation {
	out := map[string]*openapi3.Operation{}
	for _, p := range d.Paths.Map() {
		for _, o := range p.Operations() {
			out[o.OperationID] = o
		}
	}
	return out
}
func ext[T any](t *testing.T, o *openapi3.Operation, k string) T {
	t.Helper()
	var v T
	b, e := json.Marshal(o.Extensions[k])
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(b, &v); e != nil {
		t.Fatal(k, e)
	}
	return v
}

type fixtureRow struct {
	File, Schema, Expectation, Pointer, Field string
	UnknownFields                             []string
}

func manifest(t *testing.T) []fixtureRow {
	t.Helper()
	var rows []fixtureRow
	for _, name := range []string{"manifest.json", "manifest-p3-c2.json", "manifest-p3-c3.json"} {
		var part []fixtureRow
		if e := json.Unmarshal(read(t, "api/fixtures/"+name), &part); e != nil {
			t.Fatal(e)
		}
		rows = append(rows, part...)
	}
	return rows
}
func jsonPointer(t *testing.T, value any, pointer string) any {
	t.Helper()
	for _, key := range strings.Split(strings.TrimPrefix(pointer, "#/"), "/") {
		m, ok := value.(map[string]any)
		if !ok {
			t.Fatal("non-object pointer", pointer)
		}
		var found bool
		value, found = m[strings.ReplaceAll(strings.ReplaceAll(key, "~1", "/"), "~0", "~")]
		if !found {
			t.Fatal("unresolved pointer", pointer)
		}
	}
	return value
}
func errorCodes(t *testing.T) []string {
	s := section(t, "progress/api-redesign/astra-proposal.md", "### 7.1 error registry", "### 7.2")
	var out []string
	for _, m := range regexp.MustCompile("`([a-z]+(?:_[a-z]+)*)`").FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	sort.Strings(out)
	return out
}
func eventPayloads(t *testing.T) map[string][]string {
	s := section(t, "progress/api-redesign/contract-decisions.md", "## 1. イベント台帳", "## 2.")
	out := map[string][]string{}
	for _, m := range regexp.MustCompile("`([a-z.]+) / ([A-Za-z]+)`、`([A-Za-z]+)").FindAllStringSubmatch(s, -1) {
		out[m[1]+"."+m[2]] = append(out[m[1]+"."+m[2]], m[3])
	}
	for _, m := range regexp.MustCompile("availability / changed（([A-Za-z]+)）").FindAllStringSubmatch(s, -1) {
		if m[1] == "AvailabilityChanged" {
			out["availability.changed"] = []string{m[1]}
		}
	}
	return out
}
func TestContractCompleteness(t *testing.T) {
	d := document(t)
	checkBoundarySemantics(t, d)
	want := catalogue(t)
	got := operations(d)
	count := 0
	for _, p := range d.Paths.Map() {
		for _, o := range p.Operations() {
			count++
			if want[o.OperationID] != ext[string](t, o, "x-call-class") {
				t.Errorf("unexpected operation/class %s", o.OperationID)
			}
		}
	}
	if count != len(got) || len(got) != len(want) {
		t.Fatalf("operation set: actual=%d unique=%d expected=%d", count, len(got), len(want))
	}
	for id := range want {
		if got[id] == nil {
			t.Error("missing", id)
		}
	}
	for kind, names := range eventPayloads(t) {
		r, ok := d.Components.Schemas["EventPayload"].Value.Discriminator.Mapping[kind]
		if !ok {
			t.Error("missing event kind", kind)
			continue
		}
		for _, name := range names {
			if r.Ref != "#/components/schemas/"+name && !referencesSchema(d.Components.Schemas[strings.TrimPrefix(r.Ref, "#/components/schemas/")].Value, name, map[*openapi3.Schema]bool{}) {
				t.Errorf("event %s does not reach named payload %s", kind, name)
			}
		}
	}
	if len(d.Components.Schemas["EventPayload"].Value.Discriminator.Mapping) != len(eventPayloads(t)) {
		t.Error("extra event kinds")
	}

	var codes []string
	for _, v := range d.Components.Schemas["ErrorCode"].Value.Enum {
		codes = append(codes, v.(string))
	}
	sort.Strings(codes)
	if !reflect.DeepEqual(codes, errorCodes(t)) {
		t.Fatalf("error codes %v != %v", codes, errorCodes(t))
	}
	raw, e := json.Marshal(d)
	if e != nil {
		t.Fatal(e)
	}
	var obj any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	fields := map[string]bool{}
	failures := map[string]bool{}
	members := map[string]bool{}
	for _, f := range manifest(t) {
		var v any
		if err := json.Unmarshal(read(t, "api/fixtures/"+f.File), &v); err != nil {
			t.Fatal(err)
		}
		s := d.Components.Schemas[f.Schema]
		if s == nil {
			t.Fatal("missing fixture schema", f.Schema)
		}
		err := s.Value.VisitJSON(v)
		if f.Expectation == "unknownKind" {
			if err == nil {
				t.Error("unknown kind accepted")
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", f.File, err)
		}
		if f.Field != "" {
			jsonPointer(t, obj, f.Pointer)
			prefix := "#/components/schemas/" + f.Schema + "/properties/"
			if !strings.HasPrefix(f.Pointer, prefix) {
				t.Fatal("field fixture points outside its storage schema", f.Field)
			}
			key := strings.TrimPrefix(f.Pointer, prefix)
			if _, ok := v.(map[string]any)[key]; !ok {
				t.Fatal("field fixture omits its storage property", f.Field)
			}
			fields[f.Field] = true
		}
		if f.Schema == "FailureResponse" {
			failures[v.(map[string]any)["error"].(map[string]any)["code"].(string)] = true
		}
		for _, ref := range s.Value.OneOf {
			if ref.Value.VisitJSON(v) == nil {
				members[f.Schema+":"+ref.Ref] = true
			}
		}
	}
	for _, m := range regexp.MustCompile(`(?m)^\|(F[0-9]+)\|`).FindAllStringSubmatch(section(t, "progress/api-redesign/contract-decisions.md", "## 2. 保存項目台帳", "### 2.1"), -1) {
		if !fields[m[1]] {
			t.Error("missing field fixture", m[1])
		}
	}
	for _, c := range codes {
		if !failures[c] {
			t.Error("missing error fixture", c)
		}
	}
	for name, s := range d.Components.Schemas {
		for _, r := range s.Value.OneOf {
			if !members[name+":"+r.Ref] {
				t.Error("uncovered union member", name, r.Ref)
			}
		}
	}
	t.Logf("operations=%d eventKinds=%d errorCodes=%d", len(got), len(eventPayloads(t)), len(codes))
}
func TestExposure(t *testing.T) {
	d := document(t)
	checkCatalogueTransports(t, d)
	scopes := map[string]bool{}
	for path, p := range d.Paths.Map() {
		for _, o := range p.Operations() {
			tr := ext[[]string](t, o, "x-transports")
			ss := ext[[]string](t, o, "x-scopes")
			if len(tr) == 0 || ext[string](t, o, "x-call-class") == "" {
				t.Error(o.OperationID)
			}
			has := func(xs []string, s string) bool {
				for _, x := range xs {
					if x == s {
						return true
					}
				}
				return false
			}
			if (has(ss, "local") || has(ss, "devices.manage")) && has(tr, "lan") {
				t.Error("LAN exposure", o.OperationID)
			}
			if strings.Contains(path, "/local/") && !has(ss, "local") {
				t.Error("local scope", o.OperationID)
			}
			if has(ss, "local") && !strings.HasPrefix(path, "/v1/local/") {
				t.Error("local namespace", o.OperationID)
			}
			for _, s := range ss {
				if s != "local" && s != "devices.manage" && s != "public" && s != "authenticated" {
					scopes[s] = true
				}
			}
			for _, key := range []string{"x-capabilities", "x-gui-only"} {
				if _, ok := o.Extensions[key]; !ok {
					t.Error("missing", key, o.OperationID)
				}
			}
		}
	}
	for id := range ledger(t, "remove-operation") {
		if operations(d)[id] != nil {
			t.Error("removed", id)
		}
	}
	b := string(read(t, "api/generated/registry/registry.go"))
	start := strings.Index(b, "var DefaultDeviceScopes")
	if start < 0 {
		t.Fatal("missing defaults")
	}
	b = b[start:]
	for s := range scopes {
		if !strings.Contains(b, `"`+s+`"`) {
			t.Error("default missing", s)
		}
	}
	for _, s := range []string{"local", "devices.manage"} {
		if strings.Contains(b, `"`+s+`"`) {
			t.Error("forbidden default", s)
		}
	}
	if !scopes["library.write"] {
		t.Error("library.write missing")
	}
}
func run(t *testing.T, dir, name string, args ...string) []byte {
	t.Helper()
	c := exec.Command(name, args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GOPROXY=off", "GOFLAGS=-mod=mod")
	b, e := c.CombinedOutput()
	if e != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, e, b)
	}
	return b
}
func tree(t *testing.T, path string) map[string]string {
	t.Helper()
	out := map[string]string{}
	e := filepath.WalkDir(path, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() && (d.Name() == ".build" || d.Name() == ".swiftpm") {
			return filepath.SkipDir
		}
		if d.Name() == "Package.resolved" {
			return nil
		}
		if !d.IsDir() {
			b, e := os.ReadFile(p)
			if e != nil {
				return e
			}
			r, _ := filepath.Rel(path, p)
			out[r] = string(b)
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	return out
}
func TestGeneratedReproducibility(t *testing.T) {
	document(t)
	a, b := t.TempDir(), t.TempDir()
	run(t, ".", "go", "run", ".", "generate", "--output", a)
	run(t, ".", "go", "run", ".", "generate", "--output", b)
	x, y := tree(t, a), tree(t, b)
	if !reflect.DeepEqual(x, y) {
		t.Fatal("generation is nondeterministic")
	}
	if !reflect.DeepEqual(x, tree(t, filepath.Join(root, "api/generated"))) {
		t.Fatal("committed generation differs")
	}
	if !bytes.Equal(read(t, "api/openapi.yaml"), []byte(x["registry/openapi.yaml"])) {
		t.Fatal("embedded spec differs")
	}
}
func TestFixtureRoundTrip(t *testing.T) {
	document(t)
	run(t, "ts", "npx", "--no-install", "tsc", "--noEmit")
	run(t, "ts", "npx", "--no-install", "tsx", "test/fixtures.ts")
	run(t, "ts", "npx", "--no-install", "tsc", "--noEmit", "--strict", "--target", "ES2022", "--module", "NodeNext", "--skipLibCheck", "test/node.d.ts", "../../../api/fixtures/p3-c2.ts")
	run(t, "ts", "npx", "--no-install", "tsx", "../../../api/fixtures/p3-c2.ts")
	run(t, "ts", "npx", "--no-install", "tsc", "--noEmit", "--strict", "--target", "ES2022", "--module", "NodeNext", "--skipLibCheck", "test/node.d.ts", "../../../api/fixtures/p3-c3.ts")
	run(t, "ts", "npx", "--no-install", "tsx", "../../../api/fixtures/p3-c3.ts")
	run(t, root, "go", "test", "./api/fixtures", "-count=1")
}
func TestABILayout(t *testing.T) {
	document(t)
	dir := t.TempDir()
	run(t, ".", "go", "run", ".", "generate", "--output", dir)
	if !bytes.Equal(read(t, "api/generated/c/layout.golden.json"), mustRead(t, filepath.Join(dir, "c/layout.golden.json"))) {
		t.Fatal("ABI layout drift")
	}
	var v map[string]struct{ Size, Alignment int }
	if err := json.Unmarshal(read(t, "api/generated/c/layout.golden.json"), &v); err != nil {
		t.Fatal(err)
	}
	var baseline struct{ Size, Alignment int }
	if err := json.Unmarshal(read(t, "api_redesign_research/cabi/layout.golden.json"), &baseline); err != nil {
		t.Fatal(err)
	}
	if v["uxm_clock_t"].Size != baseline.Size || v["uxm_clock_t"].Alignment != baseline.Alignment {
		t.Fatal("clock ABI changed")
	}
}
func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	return b
}

func referencesSchema(s *openapi3.Schema, name string, seen map[*openapi3.Schema]bool) bool {
	if s == nil || seen[s] {
		return false
	}
	seen[s] = true
	var refs openapi3.SchemaRefs
	refs = append(refs, s.OneOf...)
	for _, r := range s.Properties {
		refs = append(refs, r)
	}
	for _, r := range refs {
		if r.Ref == "#/components/schemas/"+name || referencesSchema(r.Value, name, seen) {
			return true
		}
	}
	return false
}

func TestContractBoundarySemantics(t *testing.T) { checkBoundarySemantics(t, document(t)) }
func checkBoundarySemantics(t *testing.T, d *openapi3.T) {
	t.Helper()
	for _, pair := range [][2]string{{"SetString", "string"}, {"SetNumber", "number"}, {"SetInteger", "integer"}, {"SetBoolean", "boolean"}, {"SetStringList", "array"}} {
		s := d.Components.Schemas[pair[0]].Value.Properties["value"].Value
		if !s.Type.Is(pair[1]) {
			t.Errorf("%s has wrong value type", pair[0])
		}
	}
	for n, s := range d.Components.Schemas {
		if s.Value.Nullable {
			t.Error("nullable is forbidden", n)
		}
		if strings.HasSuffix(n, "Patch") {
			for k, r := range s.Value.Properties {
				if k == "expectedRevision" {
					continue
				}
				if len(r.Value.OneOf) > 0 && (r.Value.Discriminator == nil || r.Value.Discriminator.PropertyName != "kind") {
					t.Error("patch discriminator", n, k)
				}
			}
		}
	}
	for _, id := range []string{"redeemPairingInvitation", "confirmPairingSession"} {
		if ext[string](t, operations(d)[id], "x-response-schema") != "DeviceCredential" {
			t.Error("pairing result", id)
		}
	}
	if _, ok := d.Components.Schemas["PairingSession"].Value.Properties["code"]; ok {
		t.Error("public pairing code leak")
	}
	if d.Components.Schemas["QueueSource"].Value.OneOf == nil || len(d.Components.Schemas["QueueSource"].Value.OneOf) != 2 {
		t.Error("queue source must have exactly two alternatives")
	}
	if !reflect.DeepEqual(d.Components.Schemas["OfflineTargetKind"].Value.Enum, []any{"iPhone", "watch"}) {
		t.Error("offline target kinds")
	}
	for _, s := range []string{"Revision", "Sequence", "ByteSize"} {
		v := d.Components.Schemas[s].Value
		if v.Pattern != "^(0|[1-9][0-9]*)$" || !v.Type.Is("string") {
			t.Error("decimal counter", s)
		}
	}
	for _, o := range operations(d) {
		for status, r := range o.Responses.Map() {
			if !strings.HasPrefix(status, "2") {
				if r.Ref != "#/components/responses/Failure"+status || r.Value.Content["application/json"].Schema.Ref != "#/components/schemas/FailureResponse" {
					t.Error("untyped failure", o.OperationID, status)
				}
			}
		}
	}
	for _, bad := range []string{"/wear", "wearAuthToken", "syncAuthTokens", "remoteSong", "syncedTrack"} {
		if bytes.Contains(read(t, "api/openapi.yaml"), []byte(bad)) {
			t.Error("legacy contract name", bad)
		}
	}
}

func checkCatalogueTransports(t *testing.T, d *openapi3.T) {
	t.Helper()
	methods := map[string]string{}
	for _, p := range d.Paths.Map() {
		for method, o := range p.Operations() {
			methods[o.OperationID] = method
		}
	}
	catalogueSection := section(t, "progress/api-redesign/contract-decisions.md", "## 4. 改訂後の操作カタログ", "### 4.1")
	for _, line := range strings.Split(catalogueSection, "\n") {
		ids := regexp.MustCompile("`([A-Za-z]+)`（(?:query|command|job|userInteraction|subscription|transfer)）").FindAllStringSubmatch(line, -1)
		if len(ids) == 0 {
			continue
		}
		cols := strings.Split(line, "|")
		for _, id := range ids {
			o := operations(d)[id[1]]
			if o == nil {
				continue
			}
			cell := cols[3]
			if strings.Contains(cell, "、") {
				for _, piece := range strings.Split(cell, "、") {
					if strings.HasPrefix(piece, methods[id[1]]+" ") {
						cell = strings.SplitN(piece, " ", 2)[1]
					}
				}
			}
			entries := strings.Split(cell, "/")
			if len(entries) != 3 {
				t.Fatalf("unrecognised transport cell: %s", cell)
			}
			var want []string
			for i, transport := range []string{"lan", "bridge", "wails"} {
				if entries[i] != "—" && entries[i] != "local IPC" {
					want = append(want, transport)
				}
			}
			got := ext[[]string](t, o, "x-transports")
			sort.Strings(want)
			sort.Strings(got)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("catalogue transports for %s: %v != %v", id[1], got, want)
			}
		}
	}
}

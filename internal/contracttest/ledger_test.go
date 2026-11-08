package contracttest

import (
	"bufio"
	"encoding/csv"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/getkin/kin-openapi/openapi3"
	"ux-music-sidecar/api/generated/registry"
)

func TestLegacyCoverageLedger(t *testing.T) {
	root := filepath.Join("..", "..")
	dir := filepath.Join(root, "progress", "api-redesign", "p3-00")
	f, err := os.Open(filepath.Join(dir, "ledger.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.Comma = '\t'
	header, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(header, []string{"source", "legacyName", "legacyRef", "disposition", "target", "phase3Unit", "reason"}) {
		t.Fatalf("invalid ledger header: %q", header)
	}
	spec, err := openapi3.NewLoader().LoadFromFile(filepath.Join(root, "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	payload := spec.Components.Schemas["EventPayload"].Value
	if payload.Discriminator == nil || len(payload.Discriminator.Mapping) == 0 {
		t.Fatal("event kind catalogue is empty")
	}
	expected := map[string]int{"lanRoute": 26, "tvosRoute": 3, "appMethod": 155, "cAbi": 14, "event": 44, "rendererListener": 6, "dto": 82, "musicApi": 39}
	inventory := legacyInventoryNames(t, root)
	for source, want := range expected {
		if len(inventory[source]) != want {
			t.Fatalf("inventory %s count = %d, want %d; review the baseline", source, len(inventory[source]), want)
		}
	}
	counts, seen, covered := map[string]int{}, map[string]bool{}, map[string]bool{}
	refPattern := regexp.MustCompile(`^.+:[1-9][0-9]*$`)
	forbidden := []string{"/wear", "wearAuthToken", "syncAuthTokens"}
	gaps := 0
	for line := 2; ; line++ {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("line %d: %v", line, err)
		}
		source, name, ref, disposition, target, unit, reason := row[0], row[1], row[2], row[3], row[4], row[5], row[6]
		for _, value := range row {
			if !utf8.ValidString(value) || strings.ContainsAny(value, "\r\n") {
				t.Errorf("line %d: invalid single-line UTF-8 value", line)
			}
		}
		if _, ok := expected[source]; !ok {
			t.Errorf("line %d: unknown source %q", line, source)
		}
		counts[source]++
		key := source + ":" + name
		if !inventory[source][name] {
			t.Errorf("line %d: legacy item %q is absent from the inventory", line, key)
		}
		if name == "" || seen[key] {
			t.Errorf("line %d: empty or duplicate legacy item %q", line, key)
		}
		seen[key] = true
		if !refPattern.MatchString(ref) {
			t.Errorf("line %d: invalid legacy reference %q", line, ref)
		}
		for _, token := range forbidden {
			if strings.Contains(target, token) {
				t.Errorf("line %d: forbidden target %q", line, target)
			}
			if strings.Contains(name, token) && disposition != "deleted" {
				t.Errorf("line %d: forbidden legacy name must be deleted", line)
			}
		}
		if disposition == "deleted" || disposition == "transportInternal" {
			if strings.TrimSpace(reason) == "" {
				t.Errorf("line %d: %s requires a reason", line, disposition)
			}
			if target != "-" {
				t.Errorf("line %d: %s target must be -", line, disposition)
			}
			if disposition == "deleted" && unit != "-" {
				t.Errorf("line %d: deleted unit must be -", line)
			}
		} else if disposition != "operation" && disposition != "event" && disposition != "schema" {
			t.Errorf("line %d: invalid disposition %q", line, disposition)
		}
		if disposition != "deleted" && (unit == "" || unit == "-") {
			t.Errorf("line %d: missing implementation unit", line)
		}
		if disposition == "operation" || disposition == "event" || disposition == "schema" {
			targets := map[string]bool{}
			for _, id := range strings.Split(target, "|") {
				if id == "" || targets[id] {
					t.Errorf("line %d: empty or repeated target", line)
				}
				targets[id] = true
				if strings.HasPrefix(id, "GAP:") {
					if disposition != "operation" || strings.TrimPrefix(id, "GAP:") == "" {
						t.Errorf("line %d: invalid GAP target", line)
					}
					gaps++
					t.Logf("GAP %s -> %s (unit %s, %s)", key, id, unit, ref)
					continue
				}
				switch disposition {
				case "operation":
					if _, ok := registry.Lookup(id); !ok {
						t.Errorf("line %d: unknown operation %q", line, id)
					}
					covered[id] = true
				case "event":
					if _, ok := payload.Discriminator.Mapping[id]; !ok {
						t.Errorf("line %d: unknown event kind %q", line, id)
					}
				case "schema":
					if _, ok := spec.Components.Schemas[id]; !ok {
						t.Errorf("line %d: unknown schema %q", line, id)
					}
				}
			}
		}
	}
	for source, want := range expected {
		if counts[source] != want {
			t.Errorf("%s count = %d, want %d", source, counts[source], want)
		}
	}
	additions := map[string]bool{}
	for _, path := range []string{filepath.Join(dir, "new-operations.txt"), filepath.Join(root, "progress", "api-redesign", "p4-k1", "new-operations.txt"), filepath.Join(root, "progress", "api-redesign", "p4-k3", "new-operations.txt"), filepath.Join(root, "progress", "api-redesign", "p4-k5", "new-operations.txt")} {
		newFile, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer newFile.Close()
		scanner := bufio.NewScanner(newFile)
		for scanner.Scan() {
			id := scanner.Text()
			if id == "" || strings.TrimSpace(id) != id || additions[id] {
				t.Errorf("invalid or duplicate new operation %q", id)
			}
			additions[id] = true
			for _, token := range forbidden {
				if strings.Contains(id, token) {
					t.Errorf("forbidden new operation %q", id)
				}
			}
			if _, ok := registry.Lookup(id); !ok {
				t.Errorf("unknown new operation %q", id)
			}
			if covered[id] {
				t.Errorf("new operation %q already has a legacy predecessor", id)
			}
		}
		if err := scanner.Err(); err != nil {
			t.Fatal(err)
		}
	}
	for _, op := range registry.Operations {
		if !covered[op.ID] && !additions[op.ID] {
			t.Errorf("operation %q has no legacy predecessor or explicit new-operation entry", op.ID)
		}
	}
	if gaps > 0 && os.Getenv("UXM_LEDGER_STRICT") == "1" {
		t.Errorf("strict ledger has %d unresolved GAP targets", gaps)
	}
	t.Logf("legacy rows: %v; operations: %d; new operations: %d; GAP targets: %d", counts, len(registry.Operations), len(additions), gaps)
}

// The inventory fixes identities as well as counts; replacing one missing item
// with an invented name must not make the coverage check pass.
func legacyInventoryNames(t *testing.T, root string) map[string]map[string]bool {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "progress", "api-redesign", "inventory.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	quoted := regexp.MustCompile("`([^`]+)`")
	symbol := regexp.MustCompile(`\b(uxm_\w+)\(`)
	out := map[string]map[string]bool{}
	for _, span := range []struct{ source, start, end string }{
		{"lanRoute", "### 1.1 ", "### 1.8 "},
		{"tvosRoute", "## 2. ", "## 3. "},
		{"appMethod", "### 3.1 ", "### 3.2 "},
		{"musicApi", "### 3.2 ", "### 3.3 "},
		{"cAbi", "### 4.2 ", "### 4.3 "},
		{"event", "## 5. ", "### 5.1 "},
		{"rendererListener", "### 5.1 ", "### 5.2 "},
		{"dto", "### 6.1 ", "### 6.2 "},
	} {
		start, end := strings.Index(text, span.start), strings.Index(text, span.end)
		if start < 0 || end <= start {
			t.Fatalf("inventory section missing for %s", span.source)
		}
		out[span.source] = map[string]bool{}
		for _, line := range strings.Split(text[start:end], "\n") {
			if !strings.HasPrefix(line, "|") {
				continue
			}
			cell := 1
			if span.source == "lanRoute" || span.source == "tvosRoute" {
				cell = 2
			}
			cells := strings.Split(line, "|")
			if len(cells) <= cell || !strings.HasPrefix(cells[cell], "`") {
				continue
			}
			match := quoted.FindStringSubmatch(cells[cell])
			if len(match) != 2 {
				t.Fatalf("invalid inventory row: %s", line)
			}
			name := match[1]
			switch span.source {
			case "appMethod":
				name, _, _ = strings.Cut(name, "(")
			case "cAbi":
				match = symbol.FindStringSubmatch(name)
				if len(match) != 2 {
					t.Fatalf("invalid C ABI inventory row: %s", line)
				}
				name = match[1]
			}
			if out[span.source][name] {
				t.Fatalf("duplicate inventory item %s:%s", span.source, name)
			}
			out[span.source][name] = true
		}
	}
	start, end := strings.Index(text, "### 1.10 "), strings.Index(text, "### 1.11 ")
	if start < 0 || end <= start || !strings.Contains(text[start:end], "`/embed`") {
		t.Fatal("loopback /embed inventory entry is missing")
	}
	out["lanRoute"]["/embed"] = true
	return out
}

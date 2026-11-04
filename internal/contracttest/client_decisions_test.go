package contracttest

import (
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
)

func TestClientDecisionLedger(t *testing.T) {
	root := filepath.Join("..", "..")
	ledger := os.Getenv("UXM_DECISIONS_FILE")
	if ledger == "" {
		ledger = filepath.Join(root, "progress", "api-redesign", "p4-00", "decisions.tsv")
	}
	f, err := os.Open(ledger)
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
	if !slices.Equal(header, []string{"id", "client", "path", "symbol", "kind", "resolution", "status"}) {
		t.Fatalf("invalid decision ledger header: %q", header)
	}
	spec, err := openapi3.NewLoader().LoadFromFile(filepath.Join(root, "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	operations := map[string]bool{}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			operations[op.OperationID] = true
		}
	}
	clients := []string{"mac", "ios", "watch", "tv", "wails"}
	kinds := []string{"selection", "order", "next", "previous", "shuffle", "repeat", "gain", "prefetch", "cacheEviction", "downloadFirst", "embedPolicy"}
	clientCounts, kindCounts := map[string]int{}, map[string]int{}
	seen := map[string]bool{}
	idPattern := regexp.MustCompile(`^D[0-9]{3,}$`)
	symbolPattern := regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)
	total, unresolved := 0, 0
	reportOpen := t.Logf
	if os.Getenv("UXM_DECISIONS_STRICT") == "1" {
		reportOpen = t.Errorf
	}
	for line := 2; ; line++ {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("line %d: %v", line, err)
		}
		total++
		valid := true
		for _, value := range row {
			if value == "" || strings.TrimSpace(value) != value || !utf8.ValidString(value) || strings.ContainsAny(value, "\r\n") {
				t.Errorf("line %d: invalid single-line UTF-8 value %q", line, value)
				valid = false
			}
		}
		id, client, path, symbol, kind, resolution, status := row[0], row[1], row[2], row[3], row[4], row[5], row[6]
		if !idPattern.MatchString(id) || seen[id] {
			t.Errorf("line %d: invalid or duplicate id %q", line, id)
			valid = false
		}
		seen[id] = true
		if !slices.Contains(clients, client) {
			t.Errorf("%s: unknown client %q", id, client)
			valid = false
		}
		if !slices.Contains(kinds, kind) {
			t.Errorf("%s: unknown kind %q", id, kind)
			valid = false
		}
		clientCounts[client]++
		kindCounts[kind]++
		if !filepath.IsLocal(path) || filepath.ToSlash(filepath.Clean(path)) != path || strings.Contains(path, `\`) {
			t.Errorf("%s: invalid repository-relative path %q", id, path)
			valid = false
		}
		if !symbolPattern.MatchString(symbol) {
			t.Errorf("%s: invalid identifier %q", id, symbol)
			valid = false
		}
		if resolution != "delete" {
			op, delegated := strings.CutPrefix(resolution, "delegate:")
			if !delegated || !operations[op] {
				t.Errorf("%s: unknown resolution or operationId %q", id, resolution)
				valid = false
			}
		}
		if status != "open" && status != "resolved" {
			t.Errorf("%s: invalid status %q", id, status)
			valid = false
		}
		if !valid {
			continue
		}
		source, err := os.ReadFile(filepath.Join(root, path))
		if err != nil && !os.IsNotExist(err) {
			t.Errorf("%s: read source: %v", id, err)
			continue
		}
		present := clientDecisionUnresolved(string(source), symbol, id)
		if (status == "open") != present {
			t.Errorf("%s: status mismatch: status=%s, symbol present=%t (%s:%s)", id, status, present, path, symbol)
		}
		if present {
			unresolved++
			reportOpen("open %s [%s/%s] %s:%s -> %s", id, client, kind, path, symbol, resolution)
		}
	}
	if total == 0 {
		t.Error("decision ledger is empty")
	}
	for _, client := range clients {
		t.Logf("client %s: %d rows", client, clientCounts[client])
	}
	for _, kind := range kinds {
		t.Logf("kind %s: %d rows", kind, kindCounts[kind])
	}
	t.Logf("decision rows: %d; resolved: %d; open: %d", total, total-unresolved, unresolved)
}

// Keep quoted URLs intact while removing line comments from Swift and TypeScript.
var clientDecisionTokens = regexp.MustCompile("\"(?:\\\\.|[^\"\\\\])*\"|'(?:\\\\.|[^'\\\\])*'|`(?:\\\\.|[^`\\\\])*`|//[^\\r\\n]*")

func clientDecisionIdentifierPresent(source, symbol string) bool {
	source = clientDecisionTokens.ReplaceAllStringFunc(source, func(token string) string {
		if strings.HasPrefix(token, "//") {
			return ""
		}
		return token
	})
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(symbol) + `\b`).MatchString(source)
}

func TestClientDecisionIdentifier(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		present      bool
	}{
		{"identifier", "func choose() {}", true},
		{"longer identifier", "func chooseNext() {}", false},
		{"line comment", "// choose\nfunc other() {}", false},
		{"trailing comment", "func other() {} // choose", false},
		{"URL before identifier", `let url = "https://example.test"; choose() // comment`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := clientDecisionIdentifierPresent(tc.source, "choose"); got != tc.present {
				t.Errorf("identifier present = %t, want %t", got, tc.present)
			}
		})
	}
}

func TestClientDecisionDelegation(t *testing.T) {
	for _, tc := range []struct {
		name, source, resolution string
		unresolved               bool
	}{
		{"thin call", "// P4-DELEGATED(D009)\nfunc choose() { callGo() }", "delegate:commandPlayback", false},
		{"block comment", "/* P4-DELEGATED(D009) */\nfunc choose() {}", "delegate:commandPlayback", false},
		{"different id", "// P4-DELEGATED(D0090)\nfunc choose() {}", "delegate:commandPlayback", true},
		{"quoted marker", `let text = "P4-DELEGATED(D009)"; choose()`, "delegate:commandPlayback", true},
		{"deleted resolution", "// P4-DELEGATED(D009)\nfunc choose() {}", "delete", false},
		{"unmarked", "func choose() {}", "delegate:commandPlayback", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := clientDecisionUnresolved(tc.source, "choose", "D009"); got != tc.unresolved {
				t.Fatalf("unresolved=%t want %t", got, tc.unresolved)
			}
		})
	}
}

func clientDecisionUnresolved(source, symbol, id string) bool {
	if !clientDecisionIdentifierPresent(source, symbol) {
		return false
	}
	for _, token := range clientDecisionComments.FindAllString(source, -1) {
		if (strings.HasPrefix(token, "//") || strings.HasPrefix(token, "/*")) && strings.Contains(token, "P4-DELEGATED("+id+")") {
			return false
		}
	}
	return true
}

var clientDecisionComments = regexp.MustCompile(clientDecisionTokens.String() + `|/\*(?s:.*?)\*/`)
